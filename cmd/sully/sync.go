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
		"alone; only `sully file --backfill` files it. Mail that arrives afterwards is filed as it comes.\n\n" +
		"After recording, a sync prepares up to 500 messages for search by meaning, when that is switched on\n" +
		"and its model answers: it reads each message's text from your mail app's copy, asks the model for\n" +
		"a list of numbers that stands for the text, keeps the numbers and drops the text. When the model\n" +
		"does not answer, the sync says so in one line and is still a good sync. `sully embed` does the rest.\n",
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
	// PreparedForSearch counts the messages this sync made searchable by meaning; WaitingForSearch the
	// ones still waiting (`sully embed` works through them). Both are 0 when search by meaning is off.
	PreparedForSearch int `json:"prepared_for_search"`
	WaitingForSearch  int `json:"waiting_for_search"`
	// NotRead names the mail apps in use that did not answer (thunderbird, when it is closed). Their
	// mail is read the next time.
	NotRead []string `json:"not_read"`
}

// clientsOf names the mail apps in a list of the ones that did not answer.
func clientsOf(away []awayApp) []string {
	out := []string{}
	for _, w := range away {
		out = append(out, w.client)
	}
	return out
}

// syncEmbedRound is how many messages one `sully sync` prepares for search by meaning at most, so that
// a first sync of a large mailbox still ends. `sully embed` and the watcher do the rest.
var syncEmbedRound = 500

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
	accounts, since, first, away, err := look(ctx, mail, db, cfg, start)
	if err != nil {
		return err
	}
	if inUse(accounts) == 0 {
		return errors.New("no Gmail or Outlook account is in use, so there is nothing to read. Run `sully accounts` to see what your mail app has")
	}

	res, away, runErr := readNew(ctx, mail, away, db, syncer.Options{
		Full: *full, Refresh: refreshRoles, Now: a.now,
		Progress: func(p syncer.Progress) {
			a.errf("%s: %s read, %d new\n", p.Account, count(p.Seen, "message"), p.New)
		},
	})
	// A mail app that did not answer is one plain line while another one did: its mail is read next time.
	for _, w := range away {
		a.errf("%s, so its mail was not read this time.\n", w.why())
	}
	if runErr == nil {
		_ = db.SetMeta(ctx, metaLastSync, a.now().UTC().Format(time.RFC3339))
		// Who writes how often, for `sully subs` and the model's tools. Worked out from the index alone.
		if err := refreshSenderStats(ctx, db, a.now(), true); err != nil {
			a.errf("sully could not work out who writes how often (%v); `sully subs` may show an older list.\n", err)
		}
	}
	// Recording comes first; preparing mail for search by meaning comes after, in a bounded round. A
	// search model that does not answer is one plain line, never a failed sync.
	var search prepared
	if runErr == nil && cfg.Embed.Enabled {
		var err error
		search, err = a.prepareForSearch(ctx, db, mail, cfg, syncEmbedRound, func(done int) {
			a.errf("prepared %s for search by meaning\n", count(done, "message"))
		})
		if err != nil && ctx.Err() == nil {
			a.errf("Search by meaning: %s.\n", prepareProblem(err, cfg))
		}
		if search.StartedOver {
			a.errf("Note: %s. `sully embed` does it in one go.\n", startedOverNote)
		}
	}

	if *asJSON {
		if err := a.printJSON(syncView{
			Accounts: res.Accounts, Folders: res.Folders, MessagesRead: res.Seen, New: res.New,
			CheckedAgain: res.Refreshed, MovedByYou: res.Left, FirstSync: first, FilingSince: since.Format(time.RFC3339),
			PreparedForSearch: search.Done, WaitingForSearch: search.Waiting, NotRead: clientsOf(away),
		}); err != nil {
			return err
		}
		return runErr
	}
	a.out("Read %s: %s new to sully, in %s.\n", count(res.Accounts, "account"), count(res.New, "message"), count(res.Folders, "folder"))
	if res.Left > 0 {
		a.out("%s had left the Inbox or Sent since the last look (moved or deleted by you); sully leaves them where they are.\n", count(res.Left, "message"))
	}
	switch {
	case search.Done > 0 && search.Waiting > 0:
		a.out("Prepared %s for search by meaning; %s waiting (`sully embed` does them all).\n", count(search.Done, "message"), countAre(search.Waiting, "more message"))
	case search.Done > 0:
		a.out("Prepared %s for search by meaning.\n", count(search.Done, "message"))
	case search.Waiting > 0:
		a.out("%s not prepared for search by meaning yet (`sully embed` does that).\n", countAre(search.Waiting, "message"))
	}
	if first {
		a.out("\nThis was sully's first look at your mail. The mail that was already in your Inbox stays there:\n" +
			"`sully file --backfill` shows what filing it would do, and asks before moving anything.\n" +
			"Mail that arrives from now on is filed by `sully watch` (set it up with `sully schedule install`).\n")
	}
	return runErr
}
