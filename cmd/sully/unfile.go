package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/filer"
	"github.com/agentic-incubator/sully/internal/store"
)

var unfileCommand = command{
	name: "unfile",
	usage: []usageLine{
		{"unfile --since D | --folder F | --all [--yes] [--json]", "move filed mail back to where it came from"},
	},
	notes: "sully keeps a log of every message it files, and this command uses it to move mail back to the\n" +
		"Inbox (or to Sent, for mail you sent). Say which mail:\n\n" +
		"  --since D    mail filed since then: 7d, 24h, or a date like 2026-12-01\n" +
		"  --folder F   mail filed into one folder, for example 2026/12\n" +
		"  --all        everything sully ever filed\n" +
		"  --yes        do not ask (for scripts)\n\n" +
		"It says how many messages would move and asks first. Mail you move back stays where you put it:\n" +
		"sully does not file it again unless you run `sully file --refile`.\n",
	run: runUnfile,
}

// unfileView is `sully unfile --json`.
type unfileView struct {
	Found    int         `json:"found"`     // filed messages that match
	Ran      bool        `json:"ran"`       // false: nothing was asked of the mail app
	NeedsYes bool        `json:"needs_yes"` // true: nothing was moved because nobody said yes
	Report   *reportView `json:"report,omitempty"`
}

func runUnfile(ctx context.Context, a *app, args []string) error {
	fs := a.flags()
	sinceText := fs.String("since", "", "")
	folder := fs.String("folder", "", "")
	all := fs.Bool("all", false, "")
	yes := fs.Bool("yes", false, "")
	asJSON := fs.Bool("json", false, "")
	if err := noWords(a.parse(fs, args)); err != nil {
		return err
	}
	opts := filer.UnfileOptions{Folder: strings.TrimSpace(*folder), All: *all}
	switch {
	case !*all && *sinceText == "" && opts.Folder == "":
		return usagef("say which mail to move back: --since 7d, --folder 2026/12, or --all")
	case *all && (*sinceText != "" || opts.Folder != ""):
		return usagef("--all means everything: leave out --since and --folder, or leave out --all")
	}
	if *sinceText != "" {
		since, err := parseSince(*sinceText, a.now(), a.zone)
		if err != nil {
			return usageError{msg: err.Error()}
		}
		opts.Since = since
	}
	cfg, err := a.config()
	if err != nil {
		return err
	}
	db, err := a.existingIndex()
	if err != nil {
		return err
	}
	f, err := a.newFiler(ctx, db, cfg.File)
	if err != nil {
		return err
	}
	entries, err := db.FilingLog(ctx, store.FilingFilter{Since: opts.Since, ToFolder: opts.Folder, OnlyActive: true})
	if err != nil {
		return fmt.Errorf("read sully's filing log: %w", err)
	}
	view := unfileView{Found: len(entries)}
	if len(entries) == 0 {
		if *asJSON {
			return a.printJSON(view)
		}
		a.out("sully has filed no mail that matches, so there is nothing to move back.\n")
		return nil
	}
	if !*asJSON {
		a.out("%s would move back to where they came from.\n", count(len(entries), "message"))
	}
	answer, err := a.mayProceed(ctx, *yes, fmt.Sprintf("Move %s back?", count(len(entries), "message")))
	if err != nil {
		return err
	}
	if answer != goAhead {
		view.NeedsYes = true
		if *asJSON {
			if err := a.printJSON(view); err != nil {
				return err
			}
		}
		if answer == unattended {
			a.errf("%s\n", needsYes)
			return errReported
		}
		a.errf("Nothing was moved.\n")
		return nil
	}

	mail, err := a.bridge()
	if err != nil {
		return err
	}
	f.Client = mail
	f.Progress = func(e filer.Event) {
		a.errf("moved back %d of %d (now: %s)\n", e.Moved, e.Total, e.Folder)
	}
	// Once per mail app, as filing does it, so a mail app that is closed holds back only its own mail.
	report, _, runErr := mail.perApp(ctx, nil, func(accountIDs []int64) (filer.Report, error) {
		if accountIDs == nil {
			return f.Unfile(ctx, opts)
		}
		var total filer.Report
		for _, id := range accountIDs {
			o := opts
			o.AccountID = id
			report, err := f.Unfile(ctx, o)
			total = addReports(total, report)
			if err != nil {
				return total, err
			}
		}
		return total, nil
	})
	view.Ran = true
	view.Report = viewOfReport(report)
	if *asJSON {
		if err := a.printJSON(view); err != nil {
			return err
		}
	} else {
		printReport(a, report, "Moved back", "move back")
	}
	return afterRun(ctx, a, report, runErr)
}

// parseSince reads what the person typed after --since: a length of time counted back from now
// ("7d", "24h"), or a day ("2026-12-01", from its first minute in the computer's time zone).
func parseSince(text string, now time.Time, zone *time.Location) (time.Time, error) {
	text = strings.TrimSpace(text)
	if day, err := time.ParseInLocation("2006-01-02", text, zone); err == nil {
		return day, nil
	}
	if moment, err := time.Parse(time.RFC3339, text); err == nil {
		return moment, nil
	}
	back, err := config.ParseDuration(text)
	if err != nil || back <= 0 {
		return time.Time{}, fmt.Errorf("--since takes a length of time like 7d or 24h, or a date like 2026-12-01; got %q", text)
	}
	return now.Add(-back.Std()), nil
}
