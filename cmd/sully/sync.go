package main

import (
	"context"
	"errors"
	"time"

	"github.com/agentic-incubator/sully/internal/syncer"
)

var syncCommand = command{
	name: "sync",
	usage: []usageLine{
		{"sync [--full] [--json]", "read what is new in your mail app into sully's index"},
	},
	notes: "sully records who wrote, when, the subject, the folder and attachment names. --full reads everything\n" +
		"again instead of only what is new.\n\n" +
		"The first sync also notes the time. Mail that was already in your Inbox before that moment is left\n" +
		"alone; only `sully file --backfill` files it. Mail that arrives afterwards is filed as it comes.\n",
	run: runSync,
}

// syncView is `sully sync --json`.
type syncView struct {
	Accounts     int    `json:"accounts"`      // accounts read without a problem
	Folders      int    `json:"folders"`       // folders recorded for them
	MessagesRead int    `json:"messages_read"` // new or changed messages read from the mail app
	New          int    `json:"new"`           // of those, new to sully
	CheckedAgain int    `json:"checked_again"` // Inbox and Sent mail looked at again for changes
	MovedByYou   int    `json:"moved_by_you"`  // mail that left the Inbox or Sent by your own hand
	FirstSync    bool   `json:"first_sync"`
	FilingSince  string `json:"filing_since"` // mail that arrived before this is the backlog
}

func runSync(ctx context.Context, a *app, args []string) error {
	fs := a.flags()
	full := fs.Bool("full", false, "")
	asJSON := fs.Bool("json", false, "")
	if err := noWords(a.parse(fs, args)); err != nil {
		return err
	}
	start := a.now()
	cfg, err := a.config()
	if err != nil {
		return err
	}
	mail, err := a.bridge()
	if err != nil {
		return err
	}
	db, err := a.index()
	if err != nil {
		return err
	}
	accounts, since, first, err := look(ctx, mail, db, cfg, start)
	if err != nil {
		return err
	}
	if inUse(accounts) == 0 {
		return errors.New("no Gmail or Outlook account is in use, so there is nothing to read. Run `sully accounts` to see what your mail app has")
	}

	res, runErr := syncer.Run(ctx, mail, db, syncer.Options{
		Full: *full, Refresh: refreshRoles, Now: a.now,
		Progress: func(p syncer.Progress) {
			a.errf("%s: %s read, %d new\n", p.Account, count(p.Seen, "message"), p.New)
		},
	})
	if runErr == nil {
		_ = db.SetMeta(ctx, metaLastSync, a.now().UTC().Format(time.RFC3339))
		// Who writes how often, for `sully subs` and the model's tools. Worked out from the index alone.
		if err := refreshSenderStats(ctx, db, a.now(), true); err != nil {
			a.errf("sully could not work out who writes how often (%v); `sully subs` may show an older list.\n", err)
		}
	}

	if *asJSON {
		if err := a.printJSON(syncView{
			Accounts: res.Accounts, Folders: res.Folders, MessagesRead: res.Seen, New: res.New,
			CheckedAgain: res.Refreshed, MovedByYou: res.Left, FirstSync: first, FilingSince: since.Format(time.RFC3339),
		}); err != nil {
			return err
		}
		return runErr
	}
	a.out("Read %s: %s new to sully, in %s.\n", count(res.Accounts, "account"), count(res.New, "message"), count(res.Folders, "folder"))
	if res.Left > 0 {
		a.out("%s had left the Inbox or Sent since the last look (moved or deleted by you); sully leaves them where they are.\n", count(res.Left, "message"))
	}
	if first {
		a.out("\nThis was sully's first look at your mail. The mail that was already in your Inbox stays there:\n" +
			"`sully file --backfill` shows what filing it would do, and asks before moving anything.\n" +
			"Mail that arrives from now on is filed by `sully watch` (set it up with `sully schedule install`).\n")
	}
	return runErr
}
