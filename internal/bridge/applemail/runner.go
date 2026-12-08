package applemail

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"regexp"
	"strings"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
	"github.com/agentic-incubator/sully/internal/bridge"
)

// Runner runs one of sully's Mail scripts with one JSON argument and returns what it printed.
// The default runs osascript; tests pass their own.
type Runner interface {
	Run(ctx context.Context, script string, argJSON string) ([]byte, error)
}

// RunError is returned by the default Runner when osascript itself fails. Stderr holds what it said.
type RunError struct {
	Stderr string
	Err    error
}

func (e *RunError) Error() string {
	if e.Stderr == "" {
		return e.Err.Error()
	}
	return e.Err.Error() + ": " + e.Stderr
}

func (e *RunError) Unwrap() error { return e.Err }

// ErrTooSlow means Mail did not answer in time. The change may or may not have happened: check the
// index again before trying it a second time.
var ErrTooSlow = errors.New("waited too long for Mail to answer")

// maxScriptOutput caps what is read back from a script (a message body at most).
const maxScriptOutput = 32 << 20

// osascriptRunner runs: osascript -l JavaScript - <json>, with the script on standard input. The "-"
// is what lets a script read from standard input still receive an argument (see man osascript). The
// new_mailbox script and the archive pass's scripts are AppleScript, and run with -l AppleScript instead
// (scripts.LanguageOf).
type osascriptRunner struct {
	path string
}

func (r osascriptRunner) Run(ctx context.Context, script, argJSON string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, r.path, "-l", scripts.LanguageOf(script), "-", argJSON)
	cmd.Stdin = strings.NewReader(script)
	var stdout, stderr cappedBuffer
	stdout.limit, stderr.limit = maxScriptOutput, 64<<10
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%w: the osascript program was not found (it is part of macOS)", bridge.ErrUnsupported)
		}
		return stdout.Bytes(), &RunError{Stderr: strings.TrimSpace(stderr.String()), Err: err}
	}
	return stdout.Bytes(), nil
}

// refusingRunner is used when the bridge reads a Mail folder that is not ~/Library/Mail and was
// given no stand-in for osascript. It keeps a made-up folder from ever being acted on in the real Mail.
type refusingRunner struct{}

const scriptsOffText = "sully is reading a Mail folder that is not the usual one (" + EnvMailDir + "), so it will not talk to the real Mail"

func (refusingRunner) Run(context.Context, string, string) ([]byte, error) {
	return nil, fmt.Errorf("%w: %s. Unset %s, or set %s to a stand-in as well", bridge.ErrUnsupported, scriptsOffText, EnvMailDir, EnvOsascript)
}

// cappedBuffer keeps the first limit bytes written to it and drops the rest.
type cappedBuffer struct {
	bytes.Buffer
	limit int
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	if room := c.limit - c.Len(); room > 0 {
		if len(p) > room {
			c.Buffer.Write(p[:room])
		} else {
			c.Buffer.Write(p)
		}
	}
	return len(p), nil
}

// envelope is the one shape every script answers with.
type envelope struct {
	OK    bool            `json:"ok"`
	Data  json.RawMessage `json:"data"`
	Error *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// runScript runs one embedded script and decodes its data into out (which may be nil).
// It never opens Mail: a closed Mail comes back as bridge.ErrClientNotRunning.
func (b *Bridge) runScript(ctx context.Context, name string, arg, out any) error {
	source, err := scripts.Source(name)
	if err != nil {
		return err
	}
	argJSON, err := json.Marshal(arg)
	if err != nil {
		return err
	}

	b.scriptMu.Lock()
	defer b.scriptMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	runCtx, cancel := context.WithTimeout(ctx, b.scriptTimeout)
	defer cancel()
	stdout, err := b.runner.Run(runCtx, source, string(argJSON))
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if runCtx.Err() != nil {
			return fmt.Errorf("%w (no answer within %s)", ErrTooSlow, b.scriptTimeout)
		}
		if errors.Is(err, bridge.ErrUnsupported) {
			return err
		}
		return mapScriptError(codeInText(err.Error()), err.Error())
	}

	var env envelope
	if err := json.Unmarshal(bytes.TrimSpace(stdout), &env); err != nil {
		return fmt.Errorf("could not read Mail's answer to the %q step: %w", name, err)
	}
	if !env.OK {
		code, message := "SCRIPT_ERROR", ""
		if env.Error != nil {
			code, message = env.Error.Code, env.Error.Message
		}
		if code == "SCRIPT_ERROR" || code == "" {
			if found := codeInText(message); found != "" {
				code = found
			}
		}
		return mapScriptError(code, message)
	}
	if out == nil || len(env.Data) == 0 {
		return nil
	}
	if err := json.Unmarshal(env.Data, out); err != nil {
		return fmt.Errorf("could not read Mail's answer to the %q step: %w", name, err)
	}
	return nil
}

var appleErrorNumber = regexp.MustCompile(`\((-\d{3,5})\)`)

// codeInText finds an Apple error number written as "(-1743)" in a message.
//
// UNVERIFIED: that osascript -l JavaScript prints errors as "execution error: Error: ... (-1743)" on
// macOS 27. mail-mcp reports that a refusal can also show up as a bare "Error: An error occurred."
// with no number; that case cannot be told apart here and is reported as a general problem.
func codeInText(text string) string {
	if m := appleErrorNumber.FindStringSubmatch(text); m != nil {
		return m[1]
	}
	return ""
}

// mapScriptError turns a script's error code (an Apple Event number or one of the scripts' own
// words) into the errors every bridge reports, with words a person can act on.
func mapScriptError(code, message string) error {
	if err := menuScriptError(code); err != nil {
		return err
	}
	if err := archiveScriptError(code); err != nil {
		return err
	}
	lower := strings.ToLower(message)
	switch {
	case code == "-1743" || code == "-1744" || strings.Contains(lower, "not authorized") || strings.Contains(lower, "not allowed to send"):
		// errAEEventNotPermitted / errAEEventWouldRequireUserConsent
		return fmt.Errorf("%w: macOS has not allowed sully to control Mail. %s", bridge.ErrPermission, automationFix)
	case code == "-600" || code == "MAIL_NOT_RUNNING":
		// procNotFound
		return fmt.Errorf("%w: Mail is closed. Open Mail and try again", bridge.ErrClientNotRunning)
	case code == "-1728" || code == "NOT_FOUND" || code == "MAILBOX_MISSING" || code == "ACCOUNT_MISSING":
		// errAENoSuchObject
		return fmt.Errorf("%w: %s", bridge.ErrNotFound, firstNonEmpty(message, "Mail could not find that account, folder or message"))
	case code == "-1712" || code == "TIMEOUT":
		// errAETimeout
		return fmt.Errorf("%w. Mail may still be busy syncing; try again in a few minutes", ErrTooSlow)
	case code == "MAILBOX_NOT_CONFIRMED":
		return fmt.Errorf("asked Mail to create the folder, but it did not show up in time. Check the folder list in Mail, then try again (%s)", message)
	case code == "BAD_REQUEST":
		return fmt.Errorf("sully asked Mail for something it could not understand: %s", message)
	}
	if message == "" {
		message = "no details given"
	}
	return fmt.Errorf("problem reported by Mail (%s): %s", firstNonEmpty(code, "unknown"), message)
}
