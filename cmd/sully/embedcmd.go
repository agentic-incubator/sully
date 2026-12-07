package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/agentic-incubator/sully/internal/config"
)

var embedCommand = command{
	name: "embed",
	usage: []usageLine{
		{"embed [--limit N] [--json]", "prepare mail for search by meaning (catch up)"},
		{"embed --scheduled", "the nightly job: prepare what waits, until embed.until"},
	},
	notes: "Search by meaning finds mail by what it is about, not only by its words. To make a message\n" +
		"searchable that way, sully reads its text from your mail app's copy, asks a small model (the\n" +
		"embedding model) for a list of numbers that stands for the text, keeps the numbers in its index and\n" +
		"drops the text. The text is never written to disk.\n\n" +
		"This happens in the background. `sully watch` prepares new mail after filing it, a hundred\n" +
		"messages at a time. The nightly job (`sully schedule install` sets it up) prepares everything else\n" +
		"that waits, between embed.at and embed.until (02:00 and 06:00 unless you change them): it does\n" +
		"nothing when nothing waits, stops at embed.until, and carries on the next night.\n\n" +
		"This command works through everything that is still waiting now, newest first, and shows how far\n" +
		"it is. You can stop it with Ctrl-C and run it again: it carries on where it stopped.\n\n" +
		"  --limit N     prepare at most N messages\n" +
		"  --scheduled   what the nightly job runs: outside embed.at to embed.until, or with nothing\n" +
		"                waiting, it does nothing and says so in one line\n\n" +
		"After you change embed.at, run `sully schedule install` again; embed.until is read each night.\n" +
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
	scheduled := fs.Bool("scheduled", false, "")
	if err := noWords(a.parse(fs, args)); err != nil {
		return err
	}
	if *scheduled {
		if err := optionsFor(fs, "embed --scheduled", "scheduled"); err != nil {
			return err
		}
		return runNightlyEmbed(ctx, a)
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

// nightlyRound is how many messages the nightly job asks for at a time. Between rounds it looks at the
// clock as well as inside one, so it stops near embed.until however large the backlog is.
var nightlyRound = 500

// runNightlyEmbed is `sully embed --scheduled`, started each night at embed.at by the job that
// `sully schedule install` sets up. It prepares the mail still waiting for search by meaning and stops
// at embed.until; the next night carries on where it stopped.
//
// Every way of having nothing to do (search by meaning off, no index yet, outside the night, nothing
// waiting) is one line and a clean exit, so that the job does not look broken in `sully schedule show`.
// A computer that slept through embed.at starts the job when it wakes; outside the night that does
// nothing. A model that does not answer is a failed run: that is worth seeing.
func runNightlyEmbed(ctx context.Context, a *app) error {
	cfg, err := a.config()
	if err != nil {
		return err
	}
	say := func(format string, args ...any) {
		a.out("%s %s\n", a.now().In(a.zone).Format("2006-01-02 15:04"), sprintf(format, args...))
	}
	if !cfg.Embed.Enabled {
		say("search by meaning is switched off (embed.enabled), so there is nothing to prepare")
		return nil
	}
	night, err := cfg.Embed.Night()
	if err != nil {
		return err
	}
	now := a.now().In(a.zone)
	// A timer may fire a little early and still be on time, so a start in the minute before embed.at
	// counts as in the night.
	if !night.Contains(now) && !night.Contains(now.Add(time.Minute)) {
		say("it is not between %s and %s (embed.at and embed.until), so nothing was prepared", cfg.Embed.At, cfg.Embed.Until)
		return nil
	}
	db, err := a.existingIndex()
	if errors.Is(err, errNoIndex) {
		say("sully has not read your mail yet, so there is nothing to prepare")
		return nil
	}
	if err != nil {
		return err
	}
	waiting, startOver, err := searchBacklog(ctx, db, cfg)
	if err != nil {
		return fmt.Errorf("could not count the mail waiting for search by meaning: %w", err)
	}
	if waiting == 0 && !startOver {
		say("nothing is waiting for search by meaning")
		return nil
	}
	mail, err := a.bridge()
	if err != nil {
		return err
	}
	end := nightEnd(now, night)
	say("preparing %s for search by meaning until %s", count(waiting, "message"), cfg.Embed.Until)
	run, stop := context.WithCancel(ctx)
	defer stop()
	late := func() bool { return !a.now().Before(end) }
	var done, left int
	var runErr error
	for !late() {
		got, err := a.prepareForSearch(run, db, mail, cfg, nightlyRound, func(int) {
			if late() {
				stop() // the round ends after the step that is under way
			}
		})
		done, left = done+got.Done, got.Waiting
		if got.StartedOver {
			say("%s", startedOverNote)
		}
		if err != nil {
			if run.Err() == nil || ctx.Err() != nil {
				runErr = err
			}
			break
		}
		if got.Done == 0 || left == 0 {
			break
		}
	}
	switch {
	case ctx.Err() != nil:
		say("stopped after preparing %s; the next night carries on", count(done, "message"))
		return ctx.Err()
	case runErr != nil:
		say("prepared %s, then stopped: %s", count(done, "message"), prepareProblem(runErr, cfg))
		return fmt.Errorf("stopped early: %s", prepareProblem(runErr, cfg))
	case left > 0 && late():
		say("it is %s (embed.until): prepared %s, and %s still waiting for the next night", cfg.Embed.Until, count(done, "message"), countAre(left, "message"))
	case left > 0:
		say("prepared %s; %s still waiting for the next night", count(done, "message"), countAre(left, "message"))
	default:
		say("prepared %s; nothing is waiting", count(done, "message"))
	}
	return nil
}

// nightEnd is the first moment at or after now, in now's time zone, at which the night ends.
func nightEnd(now time.Time, night config.Quiet) time.Time {
	end := time.Date(now.Year(), now.Month(), now.Day(), night.End/60, night.End%60, 0, 0, now.Location())
	if !end.After(now) {
		end = end.AddDate(0, 0, 1)
	}
	return end
}
