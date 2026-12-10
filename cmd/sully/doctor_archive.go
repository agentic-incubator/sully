package main

import (
	"context"
	"errors"
	"slices"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/applemail"
	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/store"
)

// checkArchive says whether the archive pass could use Mail's Archive command: macOS must let sully
// control System Events and use Accessibility. It runs when the pass is scheduled, or when a Gmail
// account in Apple Mail is in use. The look is harmless: it asks System Events whether Mail's Message
// menu has an Archive item, clicks nothing and never opens Mail.
//
// A missing permission is a problem when the pass is scheduled (it would stop each time), and a note
// otherwise (it matters only when the person runs `sully archive`).
func checkArchive(ctx context.Context, a *app, cfg config.Config) []checkView {
	if !slices.Contains(clientsInUse(cfg, ""), config.ClientAppleMail) {
		return nil
	}
	scheduled := cfg.Archive.Scheduled()
	if !scheduled && !gmailInAppleMail(ctx, a) {
		return nil
	}
	c := checkView{Name: "Archive pass (Gmail in Apple Mail)"}
	when := cfg.Archive.Describe()
	mail, err := openMailBridge(config.ClientAppleMail)
	if err != nil {
		return nil // the mail app's own checks already say why
	}
	defer closeBridge(mail)
	arch, ok := mail.(bridge.Archiver)
	if !ok {
		return nil
	}
	err = arch.ArchiveAccess(ctx)
	switch {
	case err == nil:
		c.OK = true
		c.Detail = "macOS lets sully use Mail's Archive command. It runs " + when + "."
		return []checkView{c}
	case errors.Is(err, bridge.ErrClientNotRunning):
		c.OK, c.Warning = true, true
		c.Detail = "Mail is closed, so sully could not check the permissions the archive pass needs. It runs " + when + "."
		c.Fix = "Open Mail and run `sully doctor` again."
		return []checkView{c}
	}
	if errors.Is(err, applemail.ErrNeedsAccessibility) || errors.Is(err, applemail.ErrNeedsAutomation) {
		c.Detail = "The archive pass could not use Mail's Archive command: sully needs a permission it does not have yet.\n" +
			"  What happened: " + err.Error() + "\n" +
			"  What to do: switch it on as the line above says, quit and reopen the app you run sully from, then run\n" +
			"  sully again."
	} else {
		c.Detail = "The archive pass could not use Mail's Archive command: " + explain(err)
	}
	c.Fix = "Grant the permission named above, then run `sully doctor` again."
	if !scheduled {
		// Only `sully archive` needs it, and only if the person wants it.
		c.OK, c.Warning = true, true
		c.Detail += " This matters only if you run `sully archive`."
	}
	return []checkView{c}
}

// gmailInAppleMail reports whether sully's index has a Gmail account in use in Apple Mail. It opens
// the index read-only and never creates it.
func gmailInAppleMail(ctx context.Context, a *app) bool {
	path, err := a.indexFile()
	if err != nil {
		return false
	}
	db, err := store.OpenReadOnly(path)
	if err != nil {
		return false
	}
	defer db.Close()
	accounts, err := db.Accounts(ctx)
	if err != nil {
		return false
	}
	for _, acct := range accounts {
		if acct.Enabled && acct.Provider == bridge.ProviderGmail && acct.Client == bridge.ClientAppleMail {
			return true
		}
	}
	return false
}
