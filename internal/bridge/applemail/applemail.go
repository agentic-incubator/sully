// Package applemail is sully's bridge to Apple Mail on a Mac.
//
// It reads what Mail already keeps on the computer, and never signs in to a mail server:
//
//   - message metadata comes from Mail's "Envelope Index" SQLite file, opened read-only;
//   - body text comes from Mail's .emlx files, read into memory and never written anywhere;
//   - the two filing changes, "create this folder" and "move this message", are asked of Mail itself
//     through the small scripts in bridges/applemail, run by osascript. Mail then syncs them;
//   - one more, only when the person turned the archive pass on: on Gmail, take a message sully filed
//     out of the Inbox through Mail's own Archive command (archive.go).
//
// Nothing in this package writes to Mail's files, and no script can send, delete, reply, forward or
// change a flag (TestNeverSends and TestArchiveScripts check every script).
//
// UNVERIFIED: none of this has been run against a real Mail store yet. It is built from the cited
// facts in the research sheet (see docs/bridges.md for the sources and their licences) and tested
// against made-up fixtures and a stand-in for osascript. Every spot that only a real Mac can confirm
// carries an "UNVERIFIED:" comment.
//
// Credits: the .emlx layout and the Accounts4.sqlite account mapping follow msgvault (MIT, Wes
// McKinney); the scripting patterns follow mail-mcp (MIT, Daniel Strobusch) and the projects named
// in each script.
package applemail

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
)

// Environment variables that override where the bridge looks. Tests and CI on Linux set them.
const (
	EnvMailDir    = "SULLY_MAIL_DIR"
	EnvAccountsDB = "SULLY_ACCOUNTS_DB"
	EnvOsascript  = "SULLY_OSASCRIPT"
)

const (
	defaultOsascript     = "osascript"
	defaultMoveChunk     = 25
	defaultScriptTimeout = 120 * time.Second
)

// Options configures the bridge. The zero value works on a Mac.
//
// For MailDir, AccountsDB and Osascript the order is: the field here, else the environment variable,
// else the default.
type Options struct {
	// MailDir is Mail's data folder. Default ~/Library/Mail; SULLY_MAIL_DIR overrides the default.
	//
	// A bridge that reads a Mail folder other than ~/Library/Mail never talks to the real Mail: unless
	// Runner or Osascript is set as well, every script is refused with bridge.ErrUnsupported. The
	// message numbers in a made-up folder mean nothing to the real Mail, or worse, something else.
	// Passing the default path itself changes nothing.
	MailDir string
	// AccountsDB is the system accounts file. Default ~/Library/Accounts/Accounts4.sqlite;
	// SULLY_ACCOUNTS_DB overrides the default.
	AccountsDB string
	// Runner runs a script. Default: osascript.
	Runner Runner
	// Osascript is the osascript program. Default "osascript"; SULLY_OSASCRIPT overrides the default
	// (tests point it at tools/fakeosascript).
	Osascript string
	// MoveChunk is how many messages one script run moves. Default 25.
	MoveChunk int
	// ScriptTimeout is the longest one script run may take. Default two minutes.
	ScriptTimeout time.Duration
	// MoveCheckTries and MoveCheckEvery bound the wait, after each batch of moves, for Mail's index to
	// show where the messages went. Defaults: 40 checks, a quarter of a second apart.
	MoveCheckTries int
	MoveCheckEvery time.Duration
	// Launch opens Mail in the background when a change is asked for and Mail is closed. The default
	// runs "open -g -j -a Mail", and only on a Mac that reads ~/Library/Mail with no runner or
	// program overridden (here or in the environment), so a test can never open the real Mail.
	Launch func(ctx context.Context) error
}

// Bridge is the Apple Mail implementation of bridge.Bridge and bridge.Doctor.
type Bridge struct {
	mailDir       string
	accountsDB    string
	runner        Runner
	osascript     string
	customRunner  bool
	scriptsOff    bool // reading a Mail folder that is not the default, with no stand-in for osascript
	launch        func(ctx context.Context) error
	moveChunk     int
	scriptTimeout time.Duration

	moveCheckTries int
	moveCheckEvery time.Duration

	// Seams for tests.
	sleep     func(ctx context.Context, d time.Duration) error
	osVersion func(ctx context.Context) (string, error)
	lookPath  func(file string) (string, error)
	now       func() time.Time

	scriptMu sync.Mutex // one script at a time: Mail answers Apple Events one by one anyway

	mu  sync.Mutex
	idx *index

	headers headerCache // header reads remembered between listings (see messages.go)

	menuMu   sync.Mutex
	menuHold map[string]menuHold // per account: a New Mailbox failure, and until when not to try again
}

// Seams for tests: which system this is and where the home folder is.
var (
	goos        = runtime.GOOS
	userHomeDir = os.UserHomeDir
)

// New returns a bridge. It does not touch Mail or any file until a method is called.
//
// On a computer that is not a Mac it returns an error wrapping bridge.ErrUnsupported, unless a
// location or runner is overridden (as tests and CI do).
func New(o Options) (*Bridge, error) {
	envMail, envAccounts, envOsa := os.Getenv(EnvMailDir), os.Getenv(EnvAccountsDB), os.Getenv(EnvOsascript)
	overridden := o.MailDir != "" || o.AccountsDB != "" || o.Osascript != "" || o.Runner != nil ||
		envMail != "" || envAccounts != "" || envOsa != ""
	if goos != "darwin" && !overridden {
		return nil, fmt.Errorf("%w: Apple Mail only runs on a Mac. On Linux, sully works through Thunderbird instead", bridge.ErrUnsupported)
	}

	b := &Bridge{
		mailDir:       firstNonEmpty(o.MailDir, envMail),
		accountsDB:    firstNonEmpty(o.AccountsDB, envAccounts),
		osascript:     firstNonEmpty(o.Osascript, envOsa, defaultOsascript),
		moveChunk:     o.MoveChunk,
		scriptTimeout: o.ScriptTimeout,
		launch:        o.Launch,

		moveCheckTries: o.MoveCheckTries,
		moveCheckEvery: o.MoveCheckEvery,
		sleep:          sleepCtx,
		osVersion:      macOSVersion,
		lookPath:       exec.LookPath,
		now:            time.Now,
	}
	home, homeErr := userHomeDir()
	if b.mailDir == "" || b.accountsDB == "" {
		if homeErr != nil {
			return nil, fmt.Errorf("could not find your home folder: %w", homeErr)
		}
		if b.mailDir == "" {
			b.mailDir = filepath.Join(home, "Library", "Mail")
		}
		if b.accountsDB == "" {
			b.accountsDB = filepath.Join(home, "Library", "Accounts", "Accounts4.sqlite")
		}
	}
	// Is this the real Mail's own folder? Only then may scripts reach the real Mail.
	usualMailDir := homeErr == nil && filepath.Clean(b.mailDir) == filepath.Join(home, "Library", "Mail")
	scriptsReplaced := o.Runner != nil || o.Osascript != "" || envOsa != ""
	if b.moveChunk <= 0 {
		b.moveChunk = defaultMoveChunk
	}
	if b.scriptTimeout <= 0 {
		b.scriptTimeout = defaultScriptTimeout
	}
	if b.moveCheckTries <= 0 {
		b.moveCheckTries = defaultMoveCheckTries
	}
	if b.moveCheckEvery <= 0 {
		b.moveCheckEvery = defaultMoveCheckEvery
	}
	switch {
	case o.Runner != nil:
		b.runner, b.customRunner = o.Runner, true
	case !usualMailDir && !scriptsReplaced:
		b.runner, b.scriptsOff = refusingRunner{}, true
	default:
		b.runner = osascriptRunner{path: b.osascript}
	}
	if b.launch == nil && goos == "darwin" && usualMailDir && !scriptsReplaced {
		b.launch = openMailInBackground
	}
	return b, nil
}

// Close releases the read-only handle on Mail's index. The bridge can still be used afterwards.
func (b *Bridge) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.idx == nil {
		return nil
	}
	err := b.idx.db.Close()
	b.idx = nil
	return err
}

// Client implements bridge.Source.
func (b *Bridge) Client() string { return bridge.ClientAppleMail }

// ClientLink implements bridge.Source: a link that opens the message in Mail.
//
// UNVERIFIED: the message:// form is from a 2007 write-up (daringfireball.net) and has not been
// opened on macOS 27. The Message-ID must sit between encoded angle brackets.
func (b *Bridge) ClientLink(messageID string) string {
	id := bridge.CleanMessageID(messageID)
	if id == "" {
		return ""
	}
	return "message://%3C" + url.PathEscape(id) + "%3E"
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// openMailInBackground starts Mail without bringing it to the front (-g) and hidden (-j).
func openMailInBackground(ctx context.Context) error {
	out, err := exec.CommandContext(ctx, "open", "-g", "-j", "-a", "Mail").CombinedOutput()
	if err != nil {
		return fmt.Errorf("could not open Mail: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// macOSVersion asks the system for its version, for example "27.2".
func macOSVersion(ctx context.Context) (string, error) {
	if goos != "darwin" {
		return "", fmt.Errorf("%w: this computer is not a Mac", bridge.ErrUnsupported)
	}
	out, err := exec.CommandContext(ctx, "sw_vers", "-productVersion").Output()
	if err != nil {
		return "", fmt.Errorf("could not read the macOS version: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}
