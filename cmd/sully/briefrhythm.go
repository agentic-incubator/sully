package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/brief"
	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/store"
)

// The weekly and monthly briefs and the yearly review ([rhythms] in the settings): the briefs a
// scheduled run writes beside the main one, and `sully brief --rhythm`, `--month` and `--next`.

// checkRhythmFlags checks --rhythm and --month, and makes --month imply --rhythm monthly.
func checkRhythmFlags(f *briefFlags) error {
	f.rhythm = strings.ToLower(strings.TrimSpace(f.rhythm))
	if f.month != "" {
		switch f.rhythm {
		case "", config.RhythmMonthly:
			f.rhythm = config.RhythmMonthly
		default:
			return usagef("--month is for the monthly brief, not the %s one", f.rhythm)
		}
	}
	switch f.rhythm {
	case "":
		return nil
	case config.RhythmWeekly, config.RhythmMonthly:
	case config.RhythmYearly:
		return usagef("the yearly review is written with `sully review --year %d` (after `sully extract --year %d` reads its receipts)", time.Now().Year()-1, time.Now().Year()-1)
	default:
		return usagef("--rhythm is weekly or monthly, got %q", f.rhythm)
	}
	switch {
	case f.scheduled:
		return usagef("--rhythm and --scheduled don't go together: a scheduled run writes every rhythm that is due by itself")
	case f.since != "":
		return usagef("--rhythm and --since don't go together: a weekly or monthly brief covers its own span of time")
	}
	return nil
}

// handRhythm sets up a weekly or monthly brief asked for by hand. It covers what the scheduled one
// would, and is noted as written by hand, so it moves no schedule.
func handRhythm(ctx context.Context, db *store.DB, f briefFlags, now time.Time, opts brief.Options) (brief.Options, error) {
	opts.Rhythm = f.rhythm
	switch f.rhythm {
	case config.RhythmWeekly:
		last, err := lastRhythmEnd(ctx, db, config.RhythmWeekly)
		if err != nil {
			return opts, err
		}
		w := brief.WeeklyWindow(now, last)
		opts.Since, opts.Until = w.Start, w.End
	case config.RhythmMonthly:
		start := time.Date(now.Year(), now.Month()-1, 1, 0, 0, 0, 0, now.Location())
		if f.month != "" {
			m, err := config.ParseMonth(f.month, now.Location())
			if err != nil {
				return opts, usagef("--month: %v", err)
			}
			start = m
		}
		w := brief.MonthWindow(start)
		if w.End.After(now) {
			return opts, usagef("--month: %s has not ended yet; a monthly brief covers a whole month", start.Format("January 2006"))
		}
		opts.Since, opts.Until, opts.Label = w.Start, w.End, start.Format("2006-01")
	}
	return opts, nil
}

// lastRhythmEnd says where the window of a rhythm's last scheduled brief ended. The zero time means
// there was none.
func lastRhythmEnd(ctx context.Context, db *store.DB, rhythm string) (time.Time, error) {
	rec, err := db.LastRhythmBrief(ctx, rhythm)
	if errors.Is(err, store.ErrNotFound) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("sully could not read from its index when the last %s brief was written: %w", rhythm, err)
	}
	return rec.WindowEnd, nil
}

// dueRhythms lists the weekly and monthly briefs and the yearly reviews due at now, in that order, and
// says in plain words why each rhythm that is on but not due is not.
func dueRhythms(ctx context.Context, db *store.DB, cfg config.Config, now time.Time) ([]brief.RhythmRun, []string, error) {
	r := cfg.Rhythms
	var runs []brief.RhythmRun
	var notes []string
	if r.Weekly.Enabled {
		last, err := lastRhythmEnd(ctx, db, config.RhythmWeekly)
		if err != nil {
			return nil, nil, err
		}
		if run, due, why := brief.WeeklyDue(now, last, r, cfg.Brief); due {
			runs = append(runs, run)
		} else {
			notes = append(notes, why)
		}
	}
	if r.Monthly.Enabled {
		last, err := lastRhythmEnd(ctx, db, config.RhythmMonthly)
		if err != nil {
			return nil, nil, err
		}
		due, why, err := brief.MonthlyDue(now, last, r, cfg.Brief, func(start time.Time) (bool, error) {
			return db.HasRhythmBrief(ctx, config.RhythmMonthly, start)
		})
		if err != nil {
			return nil, nil, fmt.Errorf("sully could not read from its index which monthly briefs were written: %w", err)
		}
		if len(due) == 0 {
			notes = append(notes, why)
		}
		runs = append(runs, due...)
	}
	if r.Yearly.Enabled {
		due, why, err := brief.YearlyDue(now, r, cfg.Brief, func(y int) (bool, error) {
			return db.HasRhythmBrief(ctx, config.RhythmYearly, brief.YearWindow(y, now.Location()).Start)
		})
		if err != nil {
			return nil, nil, fmt.Errorf("sully could not read from its index which yearly reviews were written: %w", err)
		}
		if len(due) == 0 {
			notes = append(notes, why)
		}
		runs = append(runs, due...)
	}
	return runs, notes, nil
}

// writeRhythm writes one brief of an extra rhythm that is due.
func writeRhythm(ctx context.Context, a *app, deps brief.Deps, cfg config.Config, db *store.DB, run brief.RhythmRun, f briefFlags, now time.Time) (briefView, error) {
	view := briefView{Scheduled: true, DryRun: f.dryRun, Deliveries: []deliveryView{}, ReadsMessageText: cfg.Engine.MayReadBodies(),
		Rhythm: run.Rhythm, Label: run.Label}
	if run.Rhythm == config.RhythmYearly {
		return writeReview(ctx, a, cfg, db, run, f, now, view)
	}
	res, err := brief.Run(ctx, deps, brief.Options{Now: now, DryRun: f.dryRun, Scheduled: true,
		Rhythm: run.Rhythm, Label: run.Label, Since: run.Window.Start, Until: run.Window.End})
	fill(&view, res, f, a.zone)
	return view, err
}

// writeReview writes the yearly review of the year a run covers: first it reads that year's receipts
// that were not read yet (`sully extract`), then it writes the review (`sully review`), and notes it so
// that it is written once. An engine that may not be shown mail reads no receipts: the review then
// adds up what was read before.
func writeReview(ctx context.Context, a *app, cfg config.Config, db *store.DB, run brief.RhythmRun, f briefFlags, now time.Time, view briefView) (briefView, error) {
	view.WindowStart, view.WindowEnd = run.Window.Start.Format(time.RFC3339), run.Window.End.Format(time.RFC3339)
	if !f.dryRun { // reading receipts notes what it read: a dry run notes nothing
		ex, runErr, err := extractYear(ctx, a, run.Year, 0, time.Time{})
		switch {
		case errors.Is(err, errEngineMayNotRead):
			view.Reason = "no receipts were read, because the engine is not on this computer; the review adds up what was read before"
		case err != nil:
			return view, err
		case runErr != nil:
			return view, fmt.Errorf("the receipts of %d could not all be read (%s); the review waits for the next run, which goes on where this one stopped", run.Year, ex.Problem)
		default:
			view.Reason = fmt.Sprintf("%s read, %s kept", count(ex.Read, "receipt-like mail"), count(ex.Purchases, "purchase"))
		}
	}
	rv, err := reviewYear(ctx, a, reviewFlags{year: run.Year, dryRun: f.dryRun})
	if err != nil {
		return view, err
	}
	view.Title = fmt.Sprintf("Review of %d", run.Year)
	if !rv.Written {
		view.Written = f.dryRun
		return view, nil
	}
	view.Written, view.Path = true, rv.MarkdownFile
	view.Deliveries = append(view.Deliveries,
		deliveryView{Format: config.FormatMarkdown, Where: rv.MarkdownFile, OK: true},
		deliveryView{Format: config.FormatHTML, Where: rv.HTMLFile, OK: true})
	id, err := db.RecordBrief(ctx, store.BriefRecord{
		WindowStart: run.Window.Start.UTC(), WindowEnd: run.Window.End.UTC(), Engine: cfg.Engine.Preset, Model: cfg.Engine.Model,
		Path: rv.MarkdownFile, Scheduled: true, Rhythm: config.RhythmYearly, CreatedAt: now.UTC(),
	})
	if err != nil {
		return view, fmt.Errorf("the review is at %s, but sully could not note that it was written, so the next run writes it again: %w", rv.MarkdownFile, err)
	}
	view.Recorded = id != 0
	return view, nil
}

// rhythmTitle names a brief of an extra rhythm: "weekly brief", "monthly brief for November 2026",
// "review of 2025".
func rhythmTitle(v briefView) string {
	switch v.Rhythm {
	case config.RhythmMonthly:
		if m, err := time.Parse("2006-01", v.Label); err == nil {
			return "monthly brief for " + m.Format("January 2006")
		}
		return "monthly brief"
	case config.RhythmYearly:
		return "review of " + v.Label
	case "":
		return "brief"
	}
	return v.Rhythm + " brief"
}

// nextView is `sully brief --next --json`: one row for each brief.
type nextView struct {
	Briefs []nextRow `json:"briefs"`
}

type nextRow struct {
	Rhythm  string `json:"rhythm"` // "main", weekly, monthly or yearly
	On      bool   `json:"on"`
	When    string `json:"when"`    // in plain words
	DueNow  bool   `json:"due_now"` // a scheduled run now would write it
	Next    string `json:"next"`    // RFC 3339; "" for the main brief, whose reason says it
	Covers  string `json:"covers"`  // what it covers, in plain words
	Problem string `json:"problem"` // a setting that needs a fix
}

// briefNext says when each brief is next due. It reads the settings and the index, and writes nothing.
func briefNext(ctx context.Context, a *app, asJSON bool) error {
	cfg, err := a.config()
	if err != nil {
		return err
	}
	db, err := a.existingIndex()
	if err != nil {
		return err
	}
	now := a.now().In(a.zone)
	rows, err := nextRows(ctx, db, cfg, now)
	if err != nil {
		return err
	}
	if asJSON {
		return a.printJSON(nextView{Briefs: rows})
	}
	t := newTable(a.stdout)
	t.row("BRIEF", "WHEN", "NEXT", "COVERS")
	for _, r := range rows {
		next := r.Next
		switch {
		case r.Problem != "":
			next = "needs a fix: " + r.Problem
		case !r.On:
			next = "off"
		case r.DueNow:
			next = "due now"
		case next != "":
			if t, err := time.Parse(time.RFC3339, next); err == nil {
				next = t.In(a.zone).Format("Mon 2 Jan 2006 15:04")
			}
		}
		t.row(r.Rhythm, r.When, next, r.Covers)
	}
	t.flush()
	if !cfg.Rhythms.Any() {
		a.out("The weekly and monthly briefs and the yearly review are off: `sully config set rhythms.weekly.enabled true` turns one on.\n")
	}
	return nil
}

// nextRows works out the rows of `sully brief --next`, from the same rules a scheduled run goes by.
func nextRows(ctx context.Context, db *store.DB, cfg config.Config, now time.Time) ([]nextRow, error) {
	last, err := lastTimersBrief(ctx, db)
	if err != nil {
		return nil, err
	}
	due, reason := brief.Due(now, last, cfg.Brief)
	mainRow := nextRow{Rhythm: "main", On: true, When: "every " + strings.TrimPrefix(cfg.Brief.Every.Words(), "1 ") + " (brief.every)", DueNow: due,
		Covers: "the mail since the last brief"}
	if !due {
		mainRow.Covers = reason
	}
	rows := []nextRow{mainRow}
	runs, _, err := dueRhythms(ctx, db, cfg, now)
	if err != nil {
		return nil, err
	}
	for _, name := range config.AllRhythms {
		row := nextRow{Rhythm: name, On: cfg.Rhythms.On(name), When: cfg.Rhythms.Describe(name, cfg.Brief)}
		switch name {
		case config.RhythmWeekly:
			row.Covers = "the mail since the last weekly brief"
		case config.RhythmMonthly:
			row.Covers = "the calendar month just ended"
		case config.RhythmYearly:
			row.Covers = "the year just ended, after reading its receipts"
		}
		var labels []string
		for _, run := range runs {
			if run.Rhythm == name {
				row.DueNow = true
				if run.Label != "" {
					labels = append(labels, run.Label)
				}
			}
		}
		if len(labels) > 0 {
			row.Covers = strings.Join(labels, ", ")
		}
		if next, err := brief.NextRhythm(now, name, cfg.Rhythms, cfg.Brief); err != nil {
			row.Problem = err.Error()
		} else {
			row.Next = next.Format(time.RFC3339)
		}
		rows = append(rows, row)
	}
	return rows, nil
}
