package main

import (
	"context"
	"errors"
	"time"

	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/embed"
	"github.com/agentic-incubator/sully/internal/store"
	"github.com/agentic-incubator/sully/internal/syncer"
)

var syncCommand = command{
	name: "sync",
	usage: []usageLine{
		{"sync [--full] [--json]", "read what is new in your mail app into sully's index"},
	},
	notes: "sully records who wrote, when, the subject, the folder and attachment names. --full reads everything\n" +
		"again instead of only what is new.\n\n" +
		"The first sync also notes the time, which tells the mail that was already there from new mail.\n" +
		"sully reads your mail and never changes it.\n\n" +
		"A sync only records. When search by meaning is switched on, it says in one line how many messages\n" +
		"wait to be prepared for it. They are prepared in the background: `sully watch` does new mail as it\n" +
		"comes, and the nightly job does the rest between embed.at and embed.until (both set up by\n" +
		"`sully schedule install`). `sully embed` does them all now.\n",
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
	// PreparedForSearch is always 0: a sync no longer prepares mail for search by meaning. It stays so
	// that scripts written for 0.1.0 still find it. WaitingForSearch counts the messages waiting to be
	// prepared (all of them when the model or its settings changed); 0 when search by meaning is off.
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

// searchBacklog counts the messages waiting to be prepared for search by meaning, without asking the
// model anything. startOver is true when the index's numbers were made by another model or with other
// settings: then the next round drops them all, and every message counts as waiting.
func searchBacklog(ctx context.Context, db *store.DB, cfg config.Config) (waiting int, startOver bool, err error) {
	made, recorded, err := embed.ReadScheme(ctx, db.Reader())
	if err != nil {
		return 0, false, err
	}
	model := cfg.Embed.Model
	if startOver = recorded && !made.MadeFor(cfg.Embed.Model, cfg.Embed.Dims); startOver {
		model = "" // every stored vector has a model name, so this counts every message
	}
	waiting, err = db.EmbedWaiting(ctx, model)
	return waiting, startOver, err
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
	// A sync only records. Preparing mail for search by meaning reads every body and waits on a model,
	// so it happens in the background; the sync only says how much waits.
	var waiting int
	var startOver bool
	if runErr == nil && cfg.Embed.Enabled {
		var err error
		if waiting, startOver, err = searchBacklog(ctx, db, cfg); err != nil {
			a.errf("sully could not count the mail waiting for search by meaning (%v).\n", err)
		}
	}

	if *asJSON {
		if err := a.printJSON(syncView{
			Accounts: res.Accounts, Folders: res.Folders, MessagesRead: res.Seen, New: res.New,
			CheckedAgain: res.Refreshed, MovedByYou: res.Left, FirstSync: first, FilingSince: since.Format(time.RFC3339),
			WaitingForSearch: waiting, NotRead: clientsOf(away),
		}); err != nil {
			return err
		}
		return runErr
	}
	a.out("Read %s: %s new to sully, in %s.\n", count(res.Accounts, "account"), count(res.New, "message"), count(res.Folders, "folder"))
	if res.Left > 0 {
		a.out("%s had left the Inbox or Sent since the last look (moved or deleted by you); sully leaves them where they are.\n", count(res.Left, "message"))
	}
	if waiting > 0 {
		a.out("%s %s.\n", searchWaitingLine(waiting, startOver), howSearchCatchesUp(cfg))
	}
	if first {
		a.out("\nThis was sully's first look at your mail. Mail that arrives from now on is recorded by\n" +
			"`sully watch` (set it up with `sully schedule install`). sully never moves or changes your mail.\n")
	}
	return runErr
}

// searchWaitingLine is the start of the one line a sync prints about search by meaning.
func searchWaitingLine(waiting int, startOver bool) string {
	if startOver {
		return "The model for search by meaning, or its settings, changed, so all " + count(waiting, "message") + " wait to be prepared again:"
	}
	return countAre(waiting, "message") + " waiting for search by meaning:"
}

// howSearchCatchesUp says how the mail waiting for search by meaning gets prepared.
func howSearchCatchesUp(cfg config.Config) string {
	return "the background jobs prepare them (new mail as it is filed, the rest each night from " + cfg.Embed.At +
		" once `sully schedule install` set that up), or `sully embed` does them all now"
}

// quickSync reads what is new in the mail app into sully's index, the way `sully sync` does, and
// returns how many messages were new. The brief does it first, so that mail the person read, moved or
// deleted since the last look is seen. It does not prepare mail for search by meaning: `sully sync`,
// `sully embed` and the watcher do that.
//
// It is only called once the line between old mail and new exists, so it never draws that line.
func (a *app) quickSync(ctx context.Context, db *store.DB, cfg config.Config) (int, error) {
	mail, err := a.bridge()
	if err != nil {
		return 0, err
	}
	accounts, _, _, away, err := look(ctx, mail, db, cfg, a.now())
	if err != nil {
		return 0, err
	}
	if inUse(accounts) == 0 {
		return 0, errNoAccountInUse
	}
	res, away, err := readNew(ctx, mail, away, db, syncer.Options{Refresh: refreshRoles, Now: a.now})
	for _, w := range away {
		a.errf("%s, so sully works from what it last knew of the mail there.\n", w.why())
	}
	if err != nil {
		return res.New, err
	}
	_ = db.SetMeta(ctx, metaLastSync, a.now().UTC().Format(time.RFC3339))
	if res.New > 0 || res.Left > 0 {
		a.errf("Read what is new in your mail app first: %s", count(res.New, "new message"))
		if res.Left > 0 {
			a.errf(", and %s had left the Inbox or Sent by your own hand", count(res.Left, "message"))
		}
		a.errf(".\n")
	}
	return res.New, nil
}
