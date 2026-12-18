package applemail

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
	"github.com/agentic-incubator/sully/internal/bridge"
)

// Names of the checks Doctor returns, in order.
const (
	CheckMacOS      = "macOS version"
	CheckMailData   = "Mail's data folder"
	CheckIndex      = "Mail's index layout"
	CheckAccounts   = "Accounts on this Mac"
	CheckOsascript  = "osascript"
	CheckAutomation = "Permission to control Mail"
	CheckRunning    = "Mail is open"
)

// doctorPingTimeout keeps the check quick even when Mail is not answering.
const doctorPingTimeout = 15 * time.Second

// Doctor implements bridge.Doctor: it checks, without changing anything and without opening Mail,
// everything the bridge needs, and says in plain words what to do about each thing that is missing.
func (b *Bridge) Doctor(ctx context.Context) []bridge.Check {
	checks := []bridge.Check{b.checkMacOS(ctx)}
	checks = append(checks, b.checkIndex(ctx)...)
	checks = append(checks, b.checkAccountsDB(ctx), b.checkOsascript())
	checks = append(checks, b.checkMail(ctx)...)
	return checks
}

func (b *Bridge) checkMacOS(ctx context.Context) bridge.Check {
	c := bridge.Check{Name: CheckMacOS}
	version, err := b.osVersion(ctx)
	if err != nil {
		c.Detail = "This computer does not look like a Mac."
		c.Fix = "Apple Mail only runs on a Mac. On Linux, sully works through Thunderbird: `sully bridge install --client thunderbird`."
		return c
	}
	major, _ := strconv.Atoi(strings.SplitN(version, ".", 2)[0])
	switch {
	case major == 15 || major == 26 || major == 27:
		c.OK = true
		c.Detail = "macOS " + version
	case major > 27:
		c.OK = true
		c.Detail = "macOS " + version + " is newer than the versions sully was built for (15, 26 and 27). The index check below says whether it still fits."
	default:
		c.Detail = "macOS " + version
		c.Fix = "sully's Apple Mail support is built for macOS 15, 26 and 27. Update macOS, or use Thunderbird: `sully bridge install --client thunderbird`."
	}
	return c
}

// checkIndex returns the "data folder" and "index layout" checks.
func (b *Bridge) checkIndex(ctx context.Context) []bridge.Check {
	data := bridge.Check{Name: CheckMailData}
	layout := bridge.Check{Name: CheckIndex}
	ix, err := b.inspectIndex(ctx)
	if err != nil {
		data.Detail = err.Error()
		switch {
		case errors.Is(err, bridge.ErrPermission):
			data.Fix = fullDiskAccessFix
		case errors.Is(err, bridge.ErrNotFound):
			data.Fix = "Open Mail, add your Gmail or Outlook account, and let it download your mail. Then run this check again."
		default:
			data.Fix = "Quit and reopen Mail, then run this check again."
		}
		layout.Detail = "Not checked: Mail's data could not be read."
		layout.Fix = "Fix the check above first."
		return []bridge.Check{data, layout}
	}
	defer func() { _ = ix.db.Close() }()
	data.OK = true
	data.Detail = "Found and readable (folder " + ix.vname + ")."

	if missing := ix.schema.missing(); len(missing) > 0 {
		layout.Detail = "This version of Mail keeps its index in a layout sully does not know yet. Expected but not found: " + strings.Join(missing, ", ") + "."
		layout.Fix = "This macOS version isn't supported yet. Please report it with the layout report (it lists table and column names only, never mail)."
		return []bridge.Check{data, layout}
	}
	layout.OK = true
	switch ix.schema.variant() {
	case VariantMacOS26:
		layout.Detail = "Recognised: the macOS 26 and 27 layout."
	default:
		layout.Detail = "Recognised: the macOS 15 layout. Message ids are read from each message's file, which is a little slower."
	}
	if !ix.schema.hasLabels() {
		layout.Detail += " No Gmail label table (normal when no Gmail account is set up)."
	}
	return []bridge.Check{data, layout}
}

func (b *Bridge) checkAccountsDB(ctx context.Context) bridge.Check {
	c := bridge.Check{Name: CheckAccounts}
	info, err := readAccountsDB(ctx, b.accountsDB)
	if err != nil {
		c.Detail = err.Error() + " sully will ask Mail for the account names instead, which only works while Mail is open."
		c.Fix = fullDiskAccessFix
		return c
	}
	c.OK = true
	c.Detail = fmt.Sprintf("Readable (%d entries).", len(info))
	return c
}

func (b *Bridge) checkOsascript() bridge.Check {
	c := bridge.Check{Name: CheckOsascript}
	if b.customRunner {
		c.OK = true
		c.Detail = "Using a custom script runner."
		return c
	}
	if b.scriptsOff {
		c.Detail = "Switched off: " + scriptsOffText + "."
		c.Fix = "Unset " + EnvMailDir + " to use your own Mail, or set " + EnvOsascript + " to a stand-in for testing."
		return c
	}
	if _, err := b.lookPath(b.osascript); err != nil {
		c.Detail = "The osascript program was not found. It is part of macOS and is how sully asks Mail for accounts and for the text of a message."
		c.Fix = "Check that /usr/bin is on your PATH. On Linux, use Thunderbird: `sully bridge install --client thunderbird`."
		return c
	}
	c.OK = true
	c.Detail = "Found."
	return c
}

// checkMail returns the "permission to control Mail" and "Mail is open" checks, from one ping.
func (b *Bridge) checkMail(ctx context.Context) []bridge.Check {
	automation := bridge.Check{Name: CheckAutomation}
	running := bridge.Check{Name: CheckRunning}

	pingCtx, cancel := context.WithTimeout(ctx, doctorPingTimeout)
	defer cancel()
	var ping pingResult
	err := b.runScript(pingCtx, scripts.Ping, struct{}{}, &ping)

	const openMail = "Open Mail. sully also opens it in the background when it needs to file mail."
	switch {
	case err == nil && ping.Running:
		running.OK, running.Detail = true, "Yes."
		automation.OK = true
		automation.Detail = "Allowed."
		if ping.Version != "" {
			automation.Detail = "Allowed (Mail " + ping.Version + ")."
		}
	case err == nil || errors.Is(err, bridge.ErrClientNotRunning):
		running.Detail, running.Fix = "Mail is closed.", openMail
		automation.Detail = "Not checked: this can only be tested while Mail is open."
		automation.Fix = "Open Mail and run this check again. The first time, macOS asks whether sully may control Mail: choose Allow."
	case errors.Is(err, bridge.ErrPermission):
		running.OK, running.Detail = true, "Yes."
		automation.Detail = "macOS has not allowed sully to control Mail."
		automation.Fix = automationFix
	case errors.Is(err, bridge.ErrUnsupported):
		running.Detail, running.Fix = "Not checked: scripts cannot be run here.", "Fix the osascript check above first."
		automation.Detail, automation.Fix = "Not checked: scripts cannot be run here.", "Fix the osascript check above first."
	default:
		running.Detail = "Could not tell: " + err.Error()
		running.Fix = "Quit and reopen Mail, then run this check again."
		automation.Detail = "Could not tell: " + err.Error()
		automation.Fix = "If macOS asked whether sully may control Mail and you chose Don't Allow: " + automationFix
	}
	return []bridge.Check{automation, running}
}

var _ bridge.Doctor = (*Bridge)(nil)

// pingResult is what the ping script answers.
type pingResult struct {
	Running    bool   `json:"running"`
	Scriptable bool   `json:"scriptable"`
	Version    string `json:"version"`
}
