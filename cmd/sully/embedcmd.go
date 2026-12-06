package main

import (
	"context"
	"errors"
	"fmt"
)

var embedCommand = command{
	name: "embed",
	usage: []usageLine{
		{"embed [--limit N] [--json]", "prepare mail for search by meaning (catch up)"},
	},
	notes: "Search by meaning finds mail by what it is about, not only by its words. To make a message\n" +
		"searchable that way, sully reads its text from your mail app's copy, asks a small model (the\n" +
		"embedding model) for a list of numbers that stands for the text, keeps the numbers in its index and\n" +
		"drops the text. The text is never written to disk.\n\n" +
		"`sully sync` and the background service do this for new mail, a few hundred messages at a time.\n" +
		"This command works through everything that is still waiting, newest first, and shows how far it is.\n" +
		"You can stop it with Ctrl-C and run it again: it carries on where it stopped.\n\n" +
		"  --limit N   prepare at most N messages\n\n" +
		"With local-only on, the model must be on this computer; sully refuses any other address. The\n" +
		"settings are under [embed]: `sully config show`. To switch search by meaning off:\n" +
		"sully config set embed.enabled false\n",
	run: runEmbed,
}

// embedView is `sully embed --json`.
type embedView struct {
	Prepared int    `json:"prepared"` // messages made searchable by meaning in this run
	Waiting  int    `json:"waiting"`  // messages still waiting afterwards
	Model    string `json:"model"`
	Problem  string `json:"problem"` // why it stopped early, or ""
	// StartedOver is true when the model or its settings had changed: what was prepared the earlier way
	// was dropped, and all mail waits again.
	StartedOver bool `json:"started_over"`
}

func runEmbed(ctx context.Context, a *app, args []string) error {
	fs := a.flags()
	limit := fs.Int("limit", 0, "")
	asJSON := fs.Bool("json", false, "")
	if err := noWords(a.parse(fs, args)); err != nil {
		return err
	}
	if *limit < 0 {
		return usagef("--limit takes a number of messages, like 500")
	}
	cfg, err := a.config()
	if err != nil {
		return err
	}
	if !cfg.Embed.Enabled {
		return errors.New("search by meaning is switched off, so there is nothing to prepare. To switch it on: sully config set embed.enabled true")
	}
	db, err := a.existingIndex()
	if err != nil {
		return err
	}
	mail, err := a.bridge()
	if err != nil {
		return err
	}
	total := 0
	if waiting, err := db.EmbedQueue(ctx, cfg.Embed.Model, 0); err == nil {
		total = len(waiting)
		if *limit > 0 && *limit < total {
			total = *limit
		}
	}
	got, runErr := a.prepareForSearch(ctx, db, mail, cfg, *limit, func(done int) {
		a.errf("prepared %d of %d\n", done, max(total, done))
	})
	view := embedView{Prepared: got.Done, Waiting: got.Waiting, Model: cfg.Embed.Model, StartedOver: got.StartedOver}
	if got.StartedOver && !*asJSON {
		a.out("Note: %s.\n", startedOverNote)
	}
	if runErr != nil {
		if ctx.Err() != nil {
			view.Problem = "stopped"
		} else {
			view.Problem = prepareProblem(runErr, cfg)
		}
	}
	if *asJSON {
		if err := a.printJSON(view); err != nil {
			return err
		}
	} else {
		switch {
		case view.Prepared == 0 && view.Waiting == 0 && runErr == nil:
			a.out("All your mail is already prepared for search by meaning.\n")
		case view.Waiting == 0:
			a.out("Prepared %s for search by meaning. Nothing is waiting.\n", count(view.Prepared, "message"))
		default:
			a.out("Prepared %s for search by meaning. %s still waiting.\n", count(view.Prepared, "message"), countAre(view.Waiting, "message"))
		}
	}
	switch {
	case runErr == nil:
		return nil
	case ctx.Err() != nil:
		return ctx.Err()
	}
	return fmt.Errorf("stopped early: %s", view.Problem)
}
