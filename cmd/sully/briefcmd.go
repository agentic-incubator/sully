package main

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/brief"
	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/recipe"
	"github.com/agentic-incubator/sully/internal/review"
	"github.com/agentic-incubator/sully/internal/store"
)

var briefCommand = command{
	name: "brief",
	usage: []usageLine{
		{"brief [--now] [--since D] [--dry-run] [--print] [--json]", "write a brief of your mail since the last one"},
		{"brief --rhythm weekly|monthly [--month YYYY-MM] [--dry-run]", "write a weekly or monthly brief now"},
		{"brief --next [--json]", "when each brief is next due, and what it will cover"},
		{"brief sections [--json]", "the sections a brief can have, and their options"},
		{"brief preview [--open] [--json]", "try your brief's settings on a made-up mailbox"},
	},
	notes: "A brief is a short read of your mail: what needs you, dates, money, what moved, and what was filed.\n" +
		"The engine you chose writes it (`sully engine show`); it is offered no tools, so it can only write.\n" +
		"sully then checks the text: a link stays only if it was in your mail, and mail that looked like\n" +
		"instructions to an AI is listed under Heads-up. The brief goes where brief.deliver says: a Markdown\n" +
		"file or a page in brief.output_dir, a note in Obsidian, a page in Notion. sully sends no mail.\n\n" +
		"`sully brief` reads what is new in your mail app first, then covers the mail since the last brief\n" +
		"ended, or one interval (brief.every) when there was none. It exits with 1 when the brief could be\n" +
		"delivered nowhere; then nothing is noted, and the next brief covers the same mail.\n\n" +
		"  --now         write one now, whatever the schedule says (this is what `sully brief` does anyway)\n" +
		"  --since D     cover the mail since then instead: 24h, 7d, or a date like 2026-12-01\n" +
		"  --dry-run     write it to brief.output_dir only and note nothing: the next brief covers the same\n" +
		"                mail again\n" +
		"  --no-sync     skip the look at your mail app, and write from what sully already knows\n" +
		"  --print       also print the brief itself (with --json: in the field \"markdown\")\n" +
		"  --scheduled   what the background job runs (`sully schedule install`): write a brief only when\n" +
		"                one is due by brief.every, brief.at, brief.days and brief.quiet, and there is mail\n" +
		"                to write about. When none is due it says so in one line and exits with 0. It also\n" +
		"                writes the weekly and monthly briefs and the yearly review that are due ([rhythms])\n" +
		"  --rhythm R    write the weekly or monthly brief now, by hand: weekly covers the mail since the\n" +
		"                last scheduled weekly brief (at most four weeks back), monthly the calendar month\n" +
		"                just ended. It does not move the schedule. The yearly review is `sully review`\n" +
		"  --month M     the monthly brief of a past month, written as 2026-11 (implies --rhythm monthly)\n" +
		"  --next        say when each brief is next due and what it will cover; write nothing\n\n" +
		"An engine on this computer reads the text of the mail that matters most. An engine that is not on\n" +
		"this computer writes from senders and subjects alone, unless you turn `engine.tools` on.\n\n" +
		"`sully brief sections` lists every section with its options, as they go into the settings file.\n" +
		"`sully brief preview` writes a brief from a made-up mailbox that ships with sully, so you can try\n" +
		"your settings and your engine safely: none of your mail is read, and nothing is noted. The preview\n" +
		"goes to brief.output_dir under a name that starts with \"preview-\". --open also makes the page and\n" +
		"opens it.\n",
	run: runBrief,
}

// candidateView is one section's count of the messages the engine was handed for it.
type candidateView struct {
	Section string `json:"section"`
	Count   int    `json:"count"`
}

// candidates lists the counts by section name, so the order is the same each run.
func candidates(by map[string]int) []candidateView {
	out := make([]candidateView, 0, len(by))
	for name, n := range by {
		out = append(out, candidateView{Section: name, Count: n})
	}
	slices.SortFunc(out, func(a, b candidateView) int { return strings.Compare(a.Section, b.Section) })
	return out
}

// briefView is `sully brief --json` and `sully brief preview --json`.
type briefView struct {
	// Written is true when a brief was written and reached at least one place.
	Written bool `json:"written"`
	// Skipped is true when a scheduled run wrote nothing; Reason says why, in plain words.
	Skipped   bool   `json:"skipped"`
	Reason    string `json:"reason"`
	Scheduled bool   `json:"scheduled"`
	DryRun    bool   `json:"dry_run"`
	Preview   bool   `json:"preview"`
	// Synced says whether sully read what is new in the mail app first.
	Synced      bool   `json:"synced"`
	NewMessages int    `json:"new_messages"`
	WindowStart string `json:"window_start"` // "" when nothing was written
	WindowEnd   string `json:"window_end"`
	Title       string `json:"title"`
	// WindowMessages is how many messages were received and sent in the window: the number at the top
	// of the brief. Messages is how many of them the engine was shown one by one; MessagesRead how many
	// of those it was given the text of, and MessagesCut how many of those texts were cut short.
	WindowMessages int `json:"window_messages"`
	Messages       int `json:"messages"`
	MessagesRead   int `json:"messages_read"`
	MessagesCut    int `json:"messages_cut"`
	// Candidates counts, for each section the engine writes, the messages it was handed for that
	// section: a section that lists fewer left some out.
	Candidates []candidateView `json:"candidates,omitempty"`
	// ReadsMessageText says whether the engine was allowed to be given the text of messages.
	ReadsMessageText bool `json:"reads_message_text"`
	// LinksRemoved counts links the engine wrote that were in none of the mail; Flagged counts the
	// messages listed under Heads-up.
	LinksRemoved int            `json:"links_removed"`
	Flagged      int            `json:"flagged"`
	Deliveries   []deliveryView `json:"deliveries"`
	Path         string         `json:"path"`     // the first place the brief went
	Recorded     bool           `json:"recorded"` // noted in the index, so the next brief starts where this one ended
	Opened       bool           `json:"opened"`
	Markdown     string         `json:"markdown,omitempty"` // with --print
	// Rhythm is "" for the main brief, or weekly, monthly or yearly. Label names a monthly brief's month
	// or a review's year.
	Rhythm string `json:"rhythm,omitempty"`
	Label  string `json:"label,omitempty"`
	// Also lists the weekly and monthly briefs and the yearly review a scheduled run wrote, or tried to,
	// after the main brief. Problem says why one failed; the others were still written.
	Also    []briefView `json:"also,omitempty"`
	Problem string      `json:"problem,omitempty"`
}

// deliveryView is one place a brief went, or did not.
type deliveryView struct {
	Format  string `json:"format"`
	Where   string `json:"where"`
	OK      bool   `json:"ok"`
	Problem string `json:"problem"`
}

// briefFlags is what the person asked of `sully brief`.
type briefFlags struct {
	since, rhythm, month            string
	dryRun, scheduled, noSync, open bool
	asJSON, print, next             bool
}

func runBrief(ctx context.Context, a *app, args []string) error {
	fs := a.flags()
	var f briefFlags
	now := fs.Bool("now", false, "")
	fs.StringVar(&f.since, "since", "", "")
	fs.BoolVar(&f.dryRun, "dry-run", false, "")
	fs.BoolVar(&f.scheduled, "scheduled", false, "")
	fs.BoolVar(&f.noSync, "no-sync", false, "")
	fs.BoolVar(&f.open, "open", false, "")
	fs.BoolVar(&f.asJSON, "json", false, "")
	fs.BoolVar(&f.print, "print", false, "")
	fs.StringVar(&f.rhythm, "rhythm", "", "")
	fs.StringVar(&f.month, "month", "", "")
	fs.BoolVar(&f.next, "next", false, "")
	words, err := a.parse(fs, args)
	if err != nil {
		return err
	}
	switch {
	case len(words) == 0:
		switch {
		case *now && f.scheduled:
			return usagef("--now and --scheduled don't go together: --scheduled writes a brief only when one is due")
		case f.since != "" && f.scheduled:
			return usagef("--since and --scheduled don't go together: a scheduled brief starts where the last one ended")
		case f.open:
			return usagef("--open is for `sully brief preview`. A brief you asked for is at the place sully prints")
		}
		if f.next {
			if *now || f.since != "" || f.scheduled || f.dryRun || f.rhythm != "" || f.month != "" || f.print {
				return usagef("--next only says when each brief is due; it takes --json and nothing else")
			}
			return briefNext(ctx, a, f.asJSON)
		}
		if err := checkRhythmFlags(&f); err != nil {
			return err
		}
		return briefNow(ctx, a, f)
	case len(words) == 1 && words[0] == "sections":
		return briefSections(a, f.asJSON)
	case len(words) == 1 && words[0] == "preview":
		return briefPreview(ctx, a, f)
	}
	return usagef("`sully brief` takes sections, preview, or nothing: got %q", strings.Join(words, " "))
}

// lastTimersBrief says where the window of the last brief the timer wrote ended, for working out when
// the next one is due. Until the timer's first brief is noted it is the last brief of any kind, which
// is the rule brief.Run goes by. The zero time means there was no brief at all.
func lastTimersBrief(ctx context.Context, db *store.DB) (time.Time, error) {
	last, err := lastBriefEnd(ctx, db, true)
	if err != nil || !last.IsZero() {
		return last, err
	}
	return lastBriefEnd(ctx, db, false)
}

// lastBriefEnd says where the last brief's window ended: the last of all, or the last that ran on the
// schedule. The zero time means there was none.
func lastBriefEnd(ctx context.Context, db *store.DB, scheduledOnly bool) (time.Time, error) {
	read := db.LastBrief
	if scheduledOnly {
		read = db.LastScheduledBrief
	}
	rec, err := read(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("sully could not read from its index when the last brief was written: %w", err)
	}
	return rec.WindowEnd, nil
}

// checkRecipe reads the brief's settings the way a brief does, so that a mistake in them is found
// before any mail is read.
func checkRecipe(cfg config.Config) error {
	if _, err := recipe.FromConfig(cfg.Brief); err != nil {
		return fmt.Errorf("the brief's settings need a fix before a brief can be written: %w\n"+
			"  What to do: `sully brief sections` lists every section and its options, and `sully config edit` opens the settings", err)
	}
	return nil
}

// briefNow writes one brief from the person's mail.
func briefNow(ctx context.Context, a *app, f briefFlags) error {
	cfg, err := a.config()
	if err != nil {
		return err
	}
	if err := checkRecipe(cfg); err != nil {
		return err
	}
	// The settings are checked before anything is opened or sent: an engine that would break
	// local-only is never built.
	eng, err := a.writingModel(cfg)
	if err != nil {
		return err
	}
	db, err := a.existingIndex()
	if err != nil {
		return err
	}
	if _, err := filingSince(ctx, db); err != nil {
		return err // sully has not looked at the mail yet: `sully sync` comes first
	}
	now := a.now().In(a.zone)
	view := briefView{Scheduled: f.scheduled, DryRun: f.dryRun, Deliveries: []deliveryView{}, ReadsMessageText: cfg.Engine.MayReadBodies()}
	opts := brief.Options{Now: now, DryRun: f.dryRun, Scheduled: f.scheduled}

	mainDue := true
	var rhythms []brief.RhythmRun
	if f.scheduled {
		// A run that is not due stops here: it asks the mail app and the engine for nothing. brief.Run
		// asks the same question again, from the same two rows of the index.
		last, err := lastTimersBrief(ctx, db)
		if err != nil {
			return err
		}
		var reason string
		mainDue, reason = brief.Due(now, last, cfg.Brief)
		var notes []string
		if rhythms, notes, err = dueRhythms(ctx, db, cfg, now); err != nil {
			return err
		}
		if !mainDue {
			view.Skipped, view.Reason = true, reason
			if len(rhythms) == 0 {
				for _, n := range notes {
					view.Reason += "; " + n
				}
				return a.briefDone(view, f)
			}
		}
	}
	if f.rhythm != "" {
		if opts, err = handRhythm(ctx, db, f, now, opts); err != nil {
			return err
		}
	}
	if f.since != "" {
		if opts.Since, err = config.ParseSince(f.since, now, a.zone); err != nil {
			return usagef("--since: %v", err)
		}
	}

	if !f.noSync {
		n, err := a.quickSync(ctx, db, cfg)
		if err != nil {
			return fmt.Errorf("sully could not read what is new in your mail app, so no brief was written: mail that came in since the last look would be missing from it, now and later (--no-sync writes one from what sully already knows): %w", err)
		}
		view.Synced, view.NewMessages = true, n
	}

	l, err := a.lookup() // the same index, through its read-only side
	if err != nil {
		return err
	}
	deps := brief.Deps{
		Config: cfg, Index: l.q, Model: eng,
		Records: db,
		// What a brief covers starts where the last brief of any kind ended, so no mail is told twice.
		// When a scheduled one is due is counted from the briefs the timer wrote, so a brief written by
		// hand in between does not move the day of a weekly one.
		LastBrief:     func(ctx context.Context) (time.Time, error) { return lastBriefEnd(ctx, db, false) },
		LastScheduled: func(ctx context.Context) (time.Time, error) { return lastBriefEnd(ctx, db, true) },
		Purchases:     db.PurchasesBetween,
		Logf:          func(format string, args ...any) { a.errf(format+"\n", args...) },
		// Kept (what each filing rule kept in the Inbox in the window) is left out: the filer counts what
		// its rules keep in the whole Inbox, not in a span of time, so there is no honest number to give.
	}
	// Message text is read only for an engine that may be given it: one on this computer, or any other
	// once the person turned engine.tools on. That is the rule `sully ask` goes by.
	if cfg.Engine.MayReadBodies() {
		mail, err := a.bridge()
		if err != nil {
			return err
		}
		deps.Mail = mail
		// The window's receipts are read for amounts before the brief is written, so that the Money
		// section lists each amount with the mail it came from. Same rule: only for an engine that may
		// read message text.
		x := review.NewExtractor(reviewDeps(a, cfg, l, db, mail, eng))
		deps.ReadReceipts = func(ctx context.Context, start, end time.Time) (brief.ReceiptRun, error) {
			return readReceipts(ctx, a, x, start, end)
		}
	}
	var problems []error
	if mainDue {
		res, err := brief.Run(ctx, deps, opts)
		fill(&view, res, f, a.zone)
		view.Rhythm, view.Label = opts.Rhythm, opts.Label
		if err != nil {
			if !f.scheduled || len(rhythms) == 0 {
				return err
			}
			// The other briefs are still written; the run fails at the end.
			view.Problem = err.Error()
			problems = append(problems, err)
		}
	}
	for _, run := range rhythms {
		v, err := writeRhythm(ctx, a, deps, cfg, db, run, f, now)
		if err != nil {
			v.Problem = err.Error()
			problems = append(problems, fmt.Errorf("%s: %w", rhythmTitle(v), err))
		}
		view.Also = append(view.Also, v)
	}
	if err := a.briefDone(view, f); err != nil {
		return err
	}
	return errors.Join(problems...)
}

// briefPreview writes a brief from the made-up sample mailbox. It opens neither sully's index nor the
// mail app: the settings and the engine are all it uses.
func briefPreview(ctx context.Context, a *app, f briefFlags) error {
	switch {
	case f.since != "" || f.scheduled || f.dryRun:
		return usagef("`sully brief preview` takes --open, --print and --json only: it always covers the made-up mailbox's one day and notes nothing")
	}
	cfg, err := a.config()
	if err != nil {
		return err
	}
	if err := checkRecipe(cfg); err != nil {
		return err
	}
	eng, err := a.writingModel(cfg)
	if err != nil {
		return err
	}
	if f.open && !slices.Contains(cfg.Brief.Deliver, config.FormatHTML) {
		cfg.Brief.Deliver = append(slices.Clone(cfg.Brief.Deliver), config.FormatHTML) // the page is what gets opened
	}
	view := briefView{Preview: true, Deliveries: []deliveryView{}, ReadsMessageText: true}
	res, err := brief.Preview(ctx, brief.Deps{
		Config: cfg, Model: eng,
		Logf: func(format string, args ...any) { a.errf(format+"\n", args...) },
	}, brief.Options{Now: a.now().In(a.zone)})
	fill(&view, res, f, a.zone)
	if err != nil {
		return err
	}
	if f.open {
		page := view.Path
		for _, d := range view.Deliveries {
			if d.OK && d.Format == config.FormatHTML {
				page = d.Where
			}
		}
		program, err := opener(runtime.GOOS)
		if err != nil {
			return fmt.Errorf("the preview is at %s, but sully can't open files on this kind of computer", page)
		}
		if err := launch(ctx, program, page); err != nil {
			return fmt.Errorf("the preview is at %s, but it could not be opened: %w", page, err)
		}
		view.Opened = true
	}
	return a.briefDone(view, f)
}

// fill copies what a run did into the view.
func fill(view *briefView, res brief.Result, f briefFlags, zone *time.Location) {
	view.Skipped, view.Reason = res.Skipped, res.Reason
	if !res.Window.End.IsZero() {
		view.WindowStart, view.WindowEnd = res.Window.Start.In(zone).Format(time.RFC3339), res.Window.End.In(zone).Format(time.RFC3339)
	}
	view.Title, view.WindowMessages, view.Messages, view.MessagesRead, view.MessagesCut = res.Title, res.Total, res.Messages, res.Read, res.Cut
	view.Candidates = candidates(res.Candidates)
	view.LinksRemoved, view.Flagged = res.Guard.LinksRemoved, res.Guard.Flagged
	view.Path, view.Recorded = res.Path, res.RecordID != 0
	for _, d := range res.Deliveries {
		dv := deliveryView{Format: d.Format, Where: d.Where, OK: d.Err == nil}
		if d.Err != nil {
			dv.Problem = d.Err.Error()
		} else {
			view.Written = true
		}
		view.Deliveries = append(view.Deliveries, dv)
	}
	if f.print && view.Written {
		view.Markdown = res.Markdown
	}
}

// briefDone prints what a run did. With --print (and no --json) standard output carries the brief
// itself, and everything else goes to standard error.
func (a *app) briefDone(v briefView, f briefFlags) error {
	if f.asJSON {
		return a.printJSON(v)
	}
	a.printBrief(v, f)
	for _, also := range v.Also {
		a.printBrief(also, f)
	}
	return nil
}

// printBrief prints what one brief of a run did.
func (a *app) printBrief(v briefView, f briefFlags) {
	say := a.out
	if f.print {
		say = a.errf
	}
	name := "brief"
	if v.Rhythm != "" {
		name = rhythmTitle(v)
	}
	switch {
	case v.Problem != "":
		say("The %s was not written: %s\n", name, v.Problem)
		return
	case v.Skipped && v.Rhythm != "":
		say("No %s this time: %s.\n", name, strings.TrimSuffix(v.Reason, "."))
		return
	case v.Skipped:
		say("No brief this time: %s.\n", strings.TrimSuffix(v.Reason, "."))
		return
	}
	what := "Wrote the " + name
	switch {
	case v.Preview:
		what = "Wrote a preview from the made-up mailbox"
	case v.DryRun:
		what = "Wrote the " + name + " as a dry run (nothing was noted, so the next one covers the same mail)"
	}
	say("%s: %s.\n", what, briefSpan(v, a.zone))
	t := newTable(a.stdout)
	if f.print {
		t = newTable(a.stderr)
	}
	for _, d := range v.Deliveries {
		if d.OK {
			t.row("  "+d.Format, d.Where)
		} else {
			t.row("  "+d.Format, "not delivered: "+d.Problem)
		}
	}
	t.flush()
	say("%s\n", guardLine(v))
	if v.Preview {
		say("None of your mail was read for this. `sully brief` writes the real one.\n")
	}
	if !v.ReadsMessageText && !v.Preview {
		say("The engine is not on this computer, so it wrote from senders and subjects alone (`sully help brief` says how to change that).\n")
	}
	if v.Opened {
		say("Opened the preview.\n")
	}
	if f.print {
		a.out("%s\n", strings.TrimRight(v.Markdown, "\n"))
	}
}

// briefSpan says which mail a brief covers.
func briefSpan(v briefView, zone *time.Location) string {
	start, errStart := time.Parse(time.RFC3339, v.WindowStart)
	end, errEnd := time.Parse(time.RFC3339, v.WindowEnd)
	if errStart != nil || errEnd != nil {
		return count(v.Messages, "message")
	}
	const layout = "Mon 2 Jan 15:04"
	return fmt.Sprintf("mail from %s to %s (%s)", start.In(zone).Format(layout), end.In(zone).Format(layout), briefCounts(v))
}

// briefCounts says how much of the window's mail the engine saw. The first number is the one at the
// top of the brief: every message received and sent in the window.
func briefCounts(v briefView) string {
	s := count(v.WindowMessages, "message")
	if v.WindowMessages == 0 {
		return s
	}
	s += fmt.Sprintf("; the engine was shown %d", v.Messages)
	if v.MessagesRead > 0 {
		s += fmt.Sprintf(", %d with their text", v.MessagesRead)
		if v.MessagesCut > 0 {
			s += fmt.Sprintf(" (%d cut short)", v.MessagesCut)
		}
	}
	return s
}

// guardLine is the one line about what sully's check took out of the engine's text.
func guardLine(v briefView) string {
	var parts []string
	if v.LinksRemoved > 0 {
		parts = append(parts, fmt.Sprintf("sully took out %s the engine wrote (%s not in your mail)", count(v.LinksRemoved, "link"), wasOrWere(v.LinksRemoved)))
	}
	if v.Flagged > 0 {
		parts = append(parts, fmt.Sprintf("%s listed under Heads-up because %s looked like instructions to an AI", countAre(v.Flagged, "message"), itOrThey(v.Flagged)))
	}
	if len(parts) == 0 {
		return "Checked: nothing had to be taken out of the engine's text."
	}
	return "Checked: " + strings.Join(parts, "; ") + "."
}

func itOrThey(n int) string {
	if n == 1 {
		return "it"
	}
	return "they"
}

// sectionsView is `sully brief sections --json`.
type sectionsView struct {
	Sections []recipe.SectionInfo `json:"sections"`
	// Skipped and Order are the person's own choices, from the settings file.
	Skipped []string `json:"skipped"`
	Length  string   `json:"length"`
	// Problem is what is wrong with the brief's settings, or "".
	Problem string `json:"problem"`
}

// briefSections lists the catalog. It reads the settings only to mark what the person switched off,
// and opens nothing else.
func briefSections(a *app, asJSON bool) error {
	cfg, err := a.config()
	if err != nil {
		return err
	}
	view := sectionsView{Sections: recipe.Sections(), Skipped: append([]string{}, cfg.Brief.Skip...), Length: cfg.Brief.Length}
	if _, err := recipe.FromConfig(cfg.Brief); err != nil {
		view.Problem = err.Error()
	}
	if asJSON {
		return a.printJSON(view)
	}
	a.out("The sections a brief can have, in their usual order. Leave one out with brief.skip, for example:\n" +
		"  sully config set brief.skip newsletters,attachments\n" +
		"An option goes into the settings file under [brief.<section>]; `sully config edit` opens it.\n\n")
	for _, s := range view.Sections {
		state := s.Default
		switch {
		case !s.Available:
		case slices.Contains(view.Skipped, s.Name) && s.CanSkip:
			state = "left out (brief.skip)"
		}
		a.out("%s  (%s)\n    %s.\n", s.Name, state, strings.TrimSuffix(s.Shows, "."))
		for _, o := range s.Options {
			line := fmt.Sprintf("    %s.%s  %s", s.Name, o.Name, o.Type)
			if len(o.Allowed) > 0 {
				line += " (" + strings.Join(o.Allowed, ", ") + ")"
			}
			if o.Default != "" {
				line += ", usually " + o.Default
			}
			a.out("%s\n        %s.\n", line, strings.TrimSuffix(o.About, "."))
		}
	}
	if view.Problem != "" {
		a.out("\nThe brief's settings need a fix: %s\n", view.Problem)
	}
	return nil
}

// receiptsPerBrief is the most receipt-like mails one brief reads for amounts before it is written. A
// window with more (a first monthly brief, a busy week) leaves the rest to `sully extract`, and the
// Money section says how many.
const receiptsPerBrief = 60

// readReceipts reads a brief's window's receipts for amounts, and says what it did.
func readReceipts(ctx context.Context, a *app, x *review.Extractor, start, end time.Time) (brief.ReceiptRun, error) {
	calls := 0
	opts := review.ExtractOptions{Start: start, End: end, Limit: receiptsPerBrief, Progress: func(done, total int) {
		calls = done
		if done%10 == 0 || done == total {
			a.errf("receipts for the brief: looked at %d of %d\n", done, total)
		}
	}}
	rep, err := x.Run(ctx, opts)
	return brief.ReceiptRun{Read: rep.Read, Left: max(rep.Waiting-rep.Read, 0), Calls: calls}, err
}
