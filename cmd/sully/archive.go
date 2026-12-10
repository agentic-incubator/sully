package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/agentic-incubator/sully/internal/archive"
	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/store"
)

var archiveCommand = command{
	name: "archive",
	usage: []usageLine{
		{"archive [--dry-run] [--account EMAIL] [--limit N] [--json]", "take mail sully filed out of a Gmail Inbox (Apple Mail)"},
	},
	notes: "On Gmail, Apple Mail can only add a label when sully files a message: the message gets its month\n" +
		"label (2026/12) and stays in the Inbox too. This command finishes the job. For each message sully\n" +
		"filed that is still in a Gmail Inbox, it opens the message in Mail and uses Mail's own\n" +
		"Message > Archive, which takes the Inbox label off and keeps the month label. Nothing else is\n" +
		"changed, and mail sully did not file is never touched.\n\n" +
		"It goes one message at a time, checks after each one that only that message left the Inbox, and\n" +
		"stops at the first thing that does not go as planned. Mail needs to be open. macOS asks once to let\n" +
		"sully control System Events and use Accessibility; `sully doctor` checks both.\n\n" +
		"  --dry-run    list what would be archived, and change nothing\n" +
		"  --account    work on one Gmail account only\n" +
		"  --limit      the most messages to archive this time (default: archive.batch, 50)\n\n" +
		"It only runs when you run it, or on the schedule you chose with `sully config set archive.every`\n" +
		"(nightly, weekly or monthly) and then `sully schedule install`. Outlook mail and Thunderbird need\n" +
		"no archive pass: their moves are real moves.\n\n" +
		"Archived mail is not gone. Find it in Mail by searching All Mailboxes, with `sully find`, or by\n" +
		"searching on the Gmail website.\n",
	run: runArchive,
}

// archiveView is `sully archive --json`. It counts and names accounts and folders, never a message.
type archiveView struct {
	DryRun           bool                 `json:"dry_run"`
	Waiting          int                  `json:"waiting"` // filed by sully and still in a Gmail Inbox, before this run
	Archived         int                  `json:"archived"`
	WouldArchive     int                  `json:"would_archive"`
	LeftAlone        int                  `json:"left_alone"`
	Remaining        int                  `json:"remaining"`
	Stopped          bool                 `json:"stopped"`
	Reason           string               `json:"reason,omitempty"`
	PermissionNeeded bool                 `json:"permission_needed"`
	ClientNotRunning bool                 `json:"client_not_running"`
	NotNeeded        []string             `json:"not_needed"` // Gmail accounts whose mail app moves for real
	Accounts         []archiveAccountView `json:"accounts"`
}

type archiveAccountView struct {
	Email    string `json:"email"`
	Waiting  int    `json:"waiting"`
	Archived int    `json:"archived"`
	Skipped  int    `json:"left_alone"`
}

func runArchive(ctx context.Context, a *app, args []string) error {
	fs := a.flags()
	dryRun := fs.Bool("dry-run", false, "")
	account := fs.String("account", "", "")
	limitText := fs.String("limit", "", "")
	asJSON := fs.Bool("json", false, "")
	scheduled := fs.Bool("scheduled", false, "") // the schedule's own run; not in the help
	if err := noWords(a.parse(fs, args)); err != nil {
		return err
	}
	cfg, err := a.config()
	if err != nil {
		return err
	}
	if *scheduled && !cfg.Archive.Scheduled() {
		// A schedule left behind after archive.every went back to on-demand: do nothing.
		a.errf("archive.every is %s, so the scheduled archive pass did nothing. Run `sully schedule install` to take its schedule away.\n", cfg.Archive.Every)
		return nil
	}
	limit := cfg.Archive.Batch
	if *limitText != "" {
		n, err := strconv.Atoi(*limitText)
		if err != nil || n < 1 {
			return usagef("--limit takes a whole number of 1 or more, not %q", *limitText)
		}
		limit = n
	}

	db, err := a.existingIndex()
	if err != nil {
		return err
	}
	opts := archive.Options{DryRun: *dryRun, Limit: limit}
	if *account != "" {
		id, err := accountID(ctx, db, *account)
		if err != nil {
			return err
		}
		opts.AccountIDs = []int64{id}
	}
	mail, err := a.bridge()
	if err != nil {
		return err
	}
	pass := &archive.Pass{
		Store: db,
		For: func(ctx context.Context, acct store.Account) (bridge.Archiver, error) {
			if acct.Client != bridge.ClientAppleMail {
				return nil, fmt.Errorf("%w: %s moves Gmail mail out of the Inbox itself", bridge.ErrUnsupported, clientName(acct.Client))
			}
			b, err := mail.forAccount(ctx, acct.ClientRef)
			if err != nil {
				// Not "not needed": the account is in Apple Mail, which sully can't reach now.
				return nil, fmt.Errorf("could not reach Apple Mail for %s: %s", acct.Email, err.Error())
			}
			arch, ok := b.(bridge.Archiver)
			if !ok {
				return nil, fmt.Errorf("%w: %s has no archive pass", bridge.ErrUnsupported, clientName(b.Client()))
			}
			return arch, nil
		},
		Lock: a.filingLock,
		Now:  a.now,
	}
	if !*asJSON {
		pass.Progress = func(it archive.Item) {
			switch it.Outcome {
			case archive.Skipped, archive.Failed:
				a.out("  %-13s %s, %s: %s\n", it.Outcome, it.Email, it.Folder, it.Reason)
			default:
				a.out("  %-13s %s, keeps the label %s\n", it.Outcome, it.Email, it.Folder)
			}
		}
	}
	rep, runErr := pass.Run(ctx, opts)
	if *asJSON {
		if err := a.printJSON(viewOfArchive(rep)); err != nil {
			return err
		}
	} else {
		printArchive(a, rep)
	}
	switch {
	case runErr == nil:
		return nil
	case rep.Paused || ctx.Err() != nil:
		a.errf("Stopped: run the same command again to carry on. What was archived stays archived.\n")
		return errReported
	case rep.NeedsPermission:
		a.errf("sully: stopped, because a permission is missing: %s\n", explain(runErr))
		return errReported
	case rep.ClientDown:
		a.errf("sully: stopped, because Mail is not open. Open Mail and run `sully archive` again.\n")
		return errReported
	case errors.Is(runErr, bridge.ErrUnexpected):
		a.errf("sully: stopped at the first surprise, and changed nothing more: %s\n", explain(runErr))
		return errReported
	}
	return runErr
}

func viewOfArchive(r archive.Report) archiveView {
	v := archiveView{
		DryRun: r.DryRun, Waiting: r.Waiting, Archived: r.Archived, LeftAlone: r.Skipped, Remaining: r.Remaining,
		Stopped: r.Stopped, Reason: r.Reason, PermissionNeeded: r.NeedsPermission, ClientNotRunning: r.ClientDown,
		NotNeeded: append([]string{}, r.NotNeeded...), Accounts: []archiveAccountView{},
	}
	for _, it := range r.Items {
		if it.Outcome == archive.WouldArchive {
			v.WouldArchive++
		}
	}
	for _, c := range r.Accounts {
		v.Accounts = append(v.Accounts, archiveAccountView{Email: c.Email, Waiting: c.Waiting, Archived: c.Archived, Skipped: c.Skipped})
	}
	return v
}

// printArchive sums a run up in plain counts.
func printArchive(a *app, r archive.Report) {
	for _, email := range r.NotNeeded {
		a.out("%s needs no archive pass: its mail app moves Gmail mail out of the Inbox itself.\n", email)
	}
	if r.Waiting == 0 {
		if !r.Stopped { // stopped before anything was found: the error says why
			a.out("Nothing to archive: no mail sully filed is still in a Gmail Inbox.\n")
		}
		return
	}
	if r.DryRun {
		a.out("Would archive %s of the %s that sully filed and that are still in a Gmail Inbox. Nothing was changed.\n",
			count(len(r.Items), "message"), count(r.Waiting, "message"))
	} else {
		a.out("Archived %s. They keep their month label and left the Inbox.\n", count(r.Archived, "message"))
		if r.Skipped > 0 {
			a.out("Left alone: %s (the reason is on each line above).\n", count(r.Skipped, "message"))
		}
	}
	if r.Remaining > 0 {
		a.out("Still in the Inbox: %s. Run `sully archive` again for more.\n", count(r.Remaining, "message"))
	}
	if r.Waiting >= 1000 && (r.DryRun || r.Remaining > 0) {
		a.out("Tip: `sully archive` works through large backlogs in paced batches (stop and resume anytime), or for a one-time Gmail backlog you can search `in:inbox has:userlabels` on the Gmail website and click Archive.\n")
	}
	if !r.DryRun && r.Archived > 0 {
		a.out("Archived mail is not gone: search All Mailboxes in Mail, use `sully find`, or search on the Gmail website.\n")
	}
}
