package applemail

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
	"github.com/agentic-incubator/sully/internal/bridge"
)

// ---- creating a folder on an Exchange account ----
//
// On an Exchange account (Outlook.com, Hotmail, Microsoft 365; "ews" in Mail's index) a folder that
// Mail's scripting creates stays on the Mac: it shows in Mail, but it never reaches the server, even
// after a full resync (seen on macOS 27). A folder made with Mail's own Mailbox > New Mailbox command
// does reach the server. So on these accounts sully makes each missing level through that menu
// command (bridges/applemail/new_mailbox.applescript), one level at a time, and never falls back to
// the scripted way: a folder that exists only on the Mac would take mail out of the server's view.
//
// A click is a blunt tool, so the result is checked in Mail's index, which sully reads and never
// writes: after each level, the folder must show up with exactly the path asked for, in this account,
// and no other folder may appear anywhere. Anything else is ErrUnexpected, and filing stops.

// The New Mailbox menu item and the quote marks Mail puts around names in the dialog's sentence. The
// script gets them from here because its guard allows only plain ASCII outside comments.
const (
	newMailboxMenuItem = "New Mailbox…"
	dialogOpenQuote    = "“"
	dialogCloseQuote   = "”"
)

// After a folder made through the menu shows in the index, sully keeps looking this many more times
// (at the move check's pace), so a second folder appearing at the same moment is seen too. How long
// it waits for the folder itself is the move check's: moveCheckTries times moveCheckEvery.
const menuFolderSettleTries = 4

// Errors for the two permissions Mail's menu commands (New Mailbox, Archive) need beyond those filing needs. Both are a
// bridge.ErrPermission.
var (
	ErrNeedsAutomation    = fmt.Errorf("%w (Automation for System Events)", bridge.ErrPermission)
	ErrNeedsAccessibility = fmt.Errorf("%w (Accessibility)", bridge.ErrPermission)
)

// Where to grant them.
//
// UNVERIFIED: the Accessibility link is undocumented; it is the form the Automation link uses. Which
// app needs the switch under launchd (the background service) is not confirmed: macOS usually asks
// for the program itself, sully, rather than Terminal.
const (
	AccessibilityLink = "x-apple.systempreferences:com.apple.settings.PrivacySecurity.extension?Privacy_Accessibility"

	systemEventsFix = "Open System Settings > Privacy & Security > Automation, find the app you run sully from " +
		"(for example Terminal; for the background service or the scheduled archive pass, sully itself) and switch on System Events under it. " +
		"Shortcut: open \"" + AutomationLink + "\""
	accessibilityFix = "Open System Settings > Privacy & Security > Accessibility and switch on the app you run sully from " +
		"(for example Terminal; for the background service or the scheduled archive pass, sully itself; use + to add it if it is not listed). " +
		"Shortcut: open \"" + AccessibilityLink + "\""
)

// menuScriptError words the new_mailbox script's own codes. It returns nil for a code that is not one
// of its own, so mapScriptError carries on with the codes every script shares.
func menuScriptError(code string) error {
	const why = "which it needs to use Mail's own menu commands (New Mailbox for Outlook folders, Archive for filed Gmail mail)"
	switch code {
	case "NEEDS_AUTOMATION":
		return fmt.Errorf("%w: macOS has not allowed sully to control System Events, %s. %s", ErrNeedsAutomation, why, systemEventsFix)
	case "NEEDS_ACCESSIBILITY":
		return fmt.Errorf("%w: macOS has not allowed sully to use the menus of other apps, %s. %s", ErrNeedsAccessibility, why, accessibilityFix)
	case "NO_VIEWER":
		return fmt.Errorf("%w: Mail has no main window open, which sully needs to create a folder on an Outlook account. Open one with Window > Message Viewer and try again", bridge.ErrRefused)
	case "SHEET_IN_THE_WAY":
		return fmt.Errorf("%w: a dialog is open in Mail, so sully did not create the folder; close it and try again", bridge.ErrRefused)
	case "NO_MENU_ITEM":
		return fmt.Errorf("%w: Mail's Mailbox menu has no New Mailbox item that sully can use, so it did not click anything", bridge.ErrUnexpected)
	case "WRONG_PLACE":
		return fmt.Errorf("%w: Mail's New Mailbox dialog did not say it would put the folder where sully wants it (sully reads the dialog in English only), so sully cancelled it", bridge.ErrUnexpected)
	case "NOT_CREATED":
		return fmt.Errorf("%w: Mail's New Mailbox dialog stayed open after OK, so sully cancelled it; the folder was not made", bridge.ErrUnexpected)
	}
	return nil
}

// accountScheme returns the kind of account from Mail's index ("imap", "ews" ...), or "" when the
// index has no folder of that account.
func accountScheme(boxes []mailbox, account string) string {
	for _, mb := range boxes {
		if mb.account == account {
			return mb.scheme
		}
	}
	return ""
}

// hasBox reports whether the index lists a folder at path in the account.
func hasBox(boxes []mailbox, account, path string) bool {
	for _, mb := range boxes {
		if mb.account == account && mb.path == path {
			return true
		}
	}
	return false
}

// menuHoldFor is how long sully leaves Mail's New Mailbox command alone for an account after it
// failed there. The watcher tries again every few minutes, and each try brings Mail to the front, so
// a failure that needs the person (a permission, a Mac in another language) is not repeated sooner.
const menuHoldFor = time.Hour

type menuHold struct {
	until time.Time
	err   error
}

// ensureByMenu makes sure path exists in an Exchange account, creating each missing level through
// Mail's New Mailbox command and checking each one in the index before the next.
func (b *Bridge) ensureByMenu(ctx context.Context, ix *index, account, path string) error {
	parts := strings.Split(path, "/")
	for i := range parts {
		level := strings.Join(parts[:i+1], "/")
		before, err := ix.mailboxes(ctx)
		if err != nil {
			return err
		}
		if hasBox(before, account, level) {
			continue
		}
		if held := b.heldMenu(account); held != nil {
			return held
		}
		err = b.newMailboxByMenu(ctx, account, parts[:i], parts[i])
		if err == nil {
			err = b.confirmMenuFolder(ctx, ix, before, account, level)
		}
		if err != nil {
			if ctx.Err() == nil && !errors.Is(err, bridge.ErrClientNotRunning) {
				b.holdMenu(account, err)
			}
			return err
		}
	}
	return nil
}

// heldMenu returns the error that put the account's New Mailbox command on hold, or nil.
func (b *Bridge) heldMenu(account string) error {
	b.menuMu.Lock()
	defer b.menuMu.Unlock()
	h, ok := b.menuHold[account]
	if !ok || !b.now().Before(h.until) {
		return nil
	}
	return fmt.Errorf("%w (sully tried Mail's New Mailbox command for this account at %s and waits until %s before trying again; restart sully to try sooner)",
		h.err, h.until.Add(-menuHoldFor).Format("15:04"), h.until.Format("15:04"))
}

func (b *Bridge) holdMenu(account string, err error) {
	b.menuMu.Lock()
	defer b.menuMu.Unlock()
	if b.menuHold == nil {
		b.menuHold = map[string]menuHold{}
	}
	b.menuHold[account] = menuHold{until: b.now().Add(menuHoldFor), err: err}
}

// newMailboxByMenu runs the new_mailbox script for one level.
func (b *Bridge) newMailboxByMenu(ctx context.Context, account string, parent []string, leaf string) error {
	paths := make([]string, len(parent))
	for i := range parent {
		paths[i] = strings.Join(parent[:i+1], "/")
	}
	arg := struct {
		AccountID    string   `json:"accountId"`
		ParentLevels []string `json:"parentLevels"`
		ParentPaths  []string `json:"parentPaths"`
		Leaf         string   `json:"leaf"`
		MenuItem     string   `json:"menuItem"`
		OpenQuote    string   `json:"openQuote"`
		CloseQuote   string   `json:"closeQuote"`
		Timeout      int      `json:"timeout"`
	}{account, append([]string{}, parent...), paths, leaf, newMailboxMenuItem, dialogOpenQuote, dialogCloseQuote, b.innerTimeoutSeconds()}
	var data struct {
		Clicked bool `json:"clicked"`
		Existed bool `json:"existed"`
	}
	return b.runScriptWithMail(ctx, scripts.NewMailbox, arg, &data)
}

// confirmMenuFolder waits until the index lists the folder at path in the account, then checks that
// it is the only folder that appeared since before.
func (b *Bridge) confirmMenuFolder(ctx context.Context, ix *index, before []mailbox, account, path string) error {
	seen := make(map[int64]bool, len(before))
	for _, mb := range before {
		seen[mb.rowid] = true
	}
	settled := 0
	for try := 0; ; try++ {
		now, err := ix.mailboxes(ctx)
		if err != nil {
			return err
		}
		var extra []mailbox
		found := false
		for _, mb := range now {
			if seen[mb.rowid] {
				continue
			}
			if mb.account == account && mb.path == path && !found {
				found = true
				continue
			}
			extra = append(extra, mb)
		}
		if len(extra) > 0 {
			return fmt.Errorf("%w: after sully asked Mail's New Mailbox command for one folder, %d other folder(s) appeared as well; sully stopped. Check your folders in Mail", bridge.ErrUnexpected, len(extra))
		}
		if found {
			settled++
			if settled > menuFolderSettleTries {
				return nil
			}
		}
		if !found && try >= b.moveCheckTries {
			return fmt.Errorf("%w: Mail's New Mailbox command did not make the folder sully asked for in time. Check your folders in Mail, then try again", bridge.ErrUnexpected)
		}
		if err := b.sleep(ctx, b.moveCheckEvery); err != nil {
			return err
		}
	}
}
