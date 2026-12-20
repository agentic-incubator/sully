package brief

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/deliver"
	"github.com/agentic-incubator/sully/internal/guard"
	"github.com/agentic-incubator/sully/internal/recipe"
	"github.com/agentic-incubator/sully/internal/render"
	"github.com/agentic-incubator/sully/internal/store"
	"github.com/agentic-incubator/sully/internal/view"
)

// Records is where sully notes that a brief was written. *store.DB implements it.
type Records interface {
	RecordBrief(ctx context.Context, b store.BriefRecord) (int64, error)
}

// Deps is everything Run needs from the rest of sully. Each part can be a fake in a test.
type Deps struct {
	// Config is the settings: the recipe and the schedule ([brief]), where briefs go, and the engine's
	// name and context size.
	Config config.Config
	// Index is sully's read API. *query.Engine implements it.
	Index Index
	// Mail reads message text from the mail program's own copy. Every bridge.Source implements it. With
	// nil no text is read, and the brief is written from senders and subjects alone.
	Mail Bodies
	// Model writes. Every engine.Engine implements it. It is asked for plain text and offered no tools.
	Model Model
	// Records notes the brief once it is delivered. With nil nothing is noted.
	Records Records
	// LastBrief says where the last brief's window ended: the WindowEnd of the newest row RecordBrief
	// wrote, not the time it was written. The zero time means there was none. With nil, every run is a
	// first run.
	LastBrief func(ctx context.Context) (time.Time, error)
	// LastScheduled says where the window of the last brief the timer wrote ended: the WindowEnd of the
	// newest row RecordBrief wrote with Scheduled set (store.DB.LastScheduledBrief reads it). It is
	// asked only when Options.Scheduled is set, and then it decides whether a brief is due, so that a
	// brief written by hand never stands for the timer's and never moves the day of a weekly one.
	// LastBrief still says where the window starts, so no mail is covered twice.
	//
	// The zero time means no brief is noted as the timer's yet: a new index, or one from before sully
	// noted who asked. Then the count runs from LastBrief, as it always did, until the timer's first
	// brief is noted. Optional: with nil, LastBrief decides both.
	LastScheduled func(ctx context.Context) (time.Time, error)
	// Views are the person's views (sully's curated ones and their own): those with brief = true
	// become sections, and sections with a view end with the command that opens it. With nil, sully's
	// curated views alone.
	Views *view.Set
	// Purchases returns the amounts already worked out for a window's receipts. Optional.
	Purchases func(ctx context.Context, start, end time.Time) ([]store.Purchase, error)
	// ReadReceipts reads the window's receipt-like mail that has not been read for amounts yet, before
	// the brief is written, so that the Money section has them. It is called only when Money is on and
	// the brief is neither a preview nor a dry run (which notes nothing). Optional.
	ReadReceipts func(ctx context.Context, start, end time.Time) (ReceiptRun, error)
	// Clock tells the time, to measure how long a brief took. With nil it is time.Now.
	Clock func() time.Time
	// Deliver sends the finished brief out. With nil it is deliver.All.
	Deliver func(ctx context.Context, c config.Config, b deliver.Brief) []deliver.Result
	// Logf gets a line for each thing that went wrong without stopping the brief. It is never given
	// message text. Optional.
	Logf func(format string, args ...any)
}

// Options say which brief to write.
type Options struct {
	// Now is the moment the brief is written, in the zone whose clock the person reads. The zero value
	// means this moment, in the computer's zone.
	Now time.Time
	// Since makes the brief cover the mail from then until Now. The zero value means: from where the
	// last brief ended, or one interval (brief.every) when there was none.
	Since time.Time
	// DryRun writes the brief to brief.output_dir only, as Markdown and as a page when the settings ask
	// for one, and notes nothing: the next brief covers the same mail again.
	DryRun bool
	// Scheduled is set by the timer. Run then writes a brief only when one is due (see Due) and there
	// is something to say; otherwise it returns a Result with Skipped set, and no error. A brief
	// written this way is noted as the timer's (store.BriefRecord.Scheduled).
	Scheduled bool
	// Preview writes the brief from the made-up sample mailbox that ships with sully and never from
	// real mail: the index, the mail program and the amounts are all left alone, and the Inbox line
	// follows the shape of inbox.bulk on the sample's made-up accounts (previewInbox).
	// A preview covers the sample's one day, goes to brief.output_dir only, under a name that starts
	// with "preview-", and is not noted. Since and Scheduled mean nothing to it.
	Preview bool
	// Rhythm names the extra rhythm this brief belongs to (config.RhythmWeekly, config.RhythmMonthly), or
	// "" for the main brief. A rhythm's brief covers Since to Until (Until: Now when zero), which the
	// caller worked out (WeeklyDue, MonthlyDue): Run neither asks whether it is due nor where the last
	// main brief ended. It is noted under its rhythm, so it never moves where the main brief starts, and
	// its file name ends in the rhythm.
	Rhythm string
	// Label names a monthly brief's month, "2026-11", for its file name.
	Label string
	// Until ends a rhythm's window; see Rhythm.
	Until time.Time
}

// ReceiptRun is what reading receipts before a brief did.
type ReceiptRun struct {
	Read  int // mails read for amounts
	Left  int // receipt-like mails of the window still not read: past the limit, not downloaded, or failed
	Calls int // calls to the model
}

// Result is what Run did.
type Result struct {
	// Skipped is set when a scheduled run wrote nothing. Reason says why.
	Skipped bool
	// Reason says in plain words why a scheduled brief was, or was not, written.
	Reason string
	// Preview is set when the brief was written from the sample mailbox.
	Preview bool
	// Window is the span of time the brief covers.
	Window Window
	Title  string
	// Markdown is the brief in short: a long list ends at its "and 12 more" line. --print writes it.
	Markdown string
	// Full is the brief with every item, as the files keep it and the page shows it under its folds.
	Full string
	// HTML is the page.
	HTML string
	// Total is how many messages were received and sent in the window: the number the brief's summary
	// line gives. Messages is how many of them were shown to the model one by one; Read is how many of
	// those had their text read, and Cut how many of those texts were cut at the limit. The rest of the
	// window's mail (most bulk mail, the person's own sent mail) is in the counts only.
	Total, Messages, Read, Cut int
	// Candidates counts, for each section the model writes, the messages it was handed for that section.
	Candidates map[string]int
	// Stats says how much was sent to the model: the calls, their size, the message text. Counts only.
	Stats Stats
	// Receipts says what reading the window's receipts before the brief did.
	Receipts ReceiptRun
	// Took is how long the brief took to write, from the start of Run to the finished page.
	Took time.Duration
	// Guard says what was taken out of the model's text and how many messages are under Heads-up.
	Guard guard.Report
	// Deliveries says where the brief went, and for each place it did not reach, why.
	Deliveries []deliver.Result
	// Path is the first place the brief was written to: a file, or a page's address.
	Path string
	// RecordID is the brief's row in the index; 0 when it was not noted.
	RecordID int64
}

// Failed lists the deliveries that did not work. A brief that reached at least one place is a brief
// that was written: Run returns no error for it, and the caller says what is in this list.
func (r Result) Failed() []deliver.Result {
	var out []deliver.Result
	for _, d := range r.Deliveries {
		if d.Err != nil {
			out = append(out, d)
		}
	}
	return out
}

// Run writes one brief, start to end:
//
//	recipe.FromConfig -> Collect -> Writer.Write -> guard.Apply -> render.Page -> deliver -> RecordBrief
//
// The brief is noted (Records.RecordBrief) only after it reached at least one of the places in
// brief.deliver. When it reached none, Run returns an error and notes nothing, so that the next run
// covers the same mail again. A dry run and a preview are never noted.
//
// Message text is read into memory, shown to the model inside a fence, and dropped. What is written to
// a file or sent anywhere is the finished brief and nothing else.
func Run(ctx context.Context, d Deps, o Options) (Result, error) {
	now := o.Now
	if now.IsZero() {
		now = time.Now()
	}
	clock := d.Clock
	if clock == nil {
		clock = time.Now
	}
	began := clock()
	cfg := d.Config
	r, err := recipe.FromConfig(cfg.Brief)
	if err != nil {
		return Result{}, fmt.Errorf("the brief's settings need a fix before a brief can be written: %w", err)
	}
	if o.Rhythm != "" {
		r = r.ForRhythm(o.Rhythm)
	}
	res := Result{Preview: o.Preview}
	inbox := cfg.Inbox

	switch {
	case o.Preview:
		inbox = previewInbox(cfg)
		sample, err := newSample(now, inbox)
		if err != nil {
			return res, err
		}
		// Every source of data is the sample. Nothing of the person's is read, and nothing is noted.
		d.Index, d.Mail, d.Purchases = sample, sample, sample.purchases
		d.LastBrief, d.LastScheduled, d.Records = nil, nil, nil
		res.Window = Window{Start: now.Add(-sampleSpan), End: now}
	case o.Rhythm != "":
		end := o.Until
		if end.IsZero() || end.After(now) {
			end = now
		}
		if o.Since.IsZero() || !o.Since.Before(end) {
			return res, fmt.Errorf("the %s brief has no span of time to cover", o.Rhythm)
		}
		res.Window = Window{Start: o.Since, End: end}
	default:
		var last time.Time
		if d.LastBrief != nil && (o.Scheduled || o.Since.IsZero()) {
			if last, err = d.LastBrief(ctx); err != nil {
				return res, fmt.Errorf("sully could not read when the last brief was written: %w", err)
			}
		}
		if o.Scheduled {
			timers := last
			if d.LastScheduled != nil {
				if timers, err = d.LastScheduled(ctx); err != nil {
					return res, fmt.Errorf("sully could not read when the last scheduled brief was written: %w", err)
				}
			}
			if timers.IsZero() {
				timers = last // no brief is noted as the timer's yet: count from the last one of any kind
			}
			due, reason := Due(now, timers, cfg.Brief)
			res.Reason = reason
			if !due {
				res.Skipped = true
				return res, nil
			}
		}
		if !o.Since.IsZero() {
			if !o.Since.Before(now) {
				return res, fmt.Errorf("a brief covers mail up to now: %s is not in the past", o.Since.Format("Mon 2 Jan 2006 15:04"))
			}
			res.Window = Window{Start: o.Since, End: now}
		} else {
			res.Window.Start, res.Window.End = WindowFor(now, last, cfg.Brief)
		}
	}

	writer := Writer{Model: d.Model, Recipe: r, Budget: cfg.Engine.ContextTokens, Now: now, Logf: d.Logf}
	// How much message text is read depends on how much the model can take in (engine.context_tokens).
	limits := writer.Limits(r)
	if d.ReadReceipts != nil && !o.Preview && !o.DryRun && r.Has(recipe.Money) {
		// The amounts are read first, so that the Money section lists them with the mail they came from.
		// A failure leaves the brief without the amounts not read yet; it is still written.
		rr, err := d.ReadReceipts(ctx, res.Window.Start, res.Window.End)
		if err != nil {
			if ctx.Err() != nil {
				return res, ctx.Err()
			}
			if d.Logf != nil {
				d.Logf("brief: the receipts could not all be read for amounts: %v", err)
			}
		}
		res.Receipts = rr
	}
	src := Sources{Recipe: r, Index: d.Index, Mail: d.Mail, Purchases: d.Purchases, Logf: d.Logf, Limits: limits,
		ReceiptsLeft: res.Receipts.Left, Inbox: inbox, Views: d.Views, ViewStandIns: o.Preview}
	if o.Rhythm == config.RhythmWeekly && !o.Preview && d.LastBrief != nil {
		// What the last main brief already told is marked in this one's Needs you.
		if last, err := d.LastBrief(ctx); err == nil && last.After(res.Window.Start) {
			src.Earlier = last
		}
	}
	bundle, err := Collect(ctx, src, res.Window)
	if err != nil {
		return res, fmt.Errorf("the mail for the brief could not be gathered: %w", err)
	}
	res.Messages, res.Read = bundle.Messages()
	res.Candidates = bundle.Candidates()
	res.Total, res.Cut = bundle.Data.Total, bundle.Cut()
	var md string
	switch {
	case o.Rhythm == config.RhythmMonthly && !o.Preview && bundle.Empty():
		// A calendar month with no mail still gets its page, written without the model, so that it is
		// noted as done: the month is not checked again at every start, and a month asked for once
		// (rhythms.monthly.month) clears.
		md = EmptyMonth(res.Window.Start.In(now.Location()))
		res.Reason = "no mail came in or went out that month, so the page says so; the model was not asked"
	case o.Scheduled && !o.Preview && bundle.Empty():
		res.Skipped = true
		res.Reason = fmt.Sprintf("no mail came in or went out since %s, so there is nothing to write", res.Window.Start.In(now.Location()).Format("Mon 2 Jan 15:04"))
		return res, nil
	default:
		var stats Stats
		md, stats, err = writer.WriteStats(ctx, bundle)
		res.Stats = stats
		if err != nil {
			return res, err
		}
		md, res.Guard = guard.Apply(md, bundle.Facts())
	}
	res.Took = clock().Sub(began)
	md = strings.TrimRight(md, "\n") + "\n\n" + runDetails(res, cfg.Engine, res.Stats.Calls > 0) + "\n"
	if o.Preview {
		md = withNotice(md, previewNotice)
	}
	page, err := render.Page(md, render.Hints(recipe.Hints()))
	if err != nil {
		return res, fmt.Errorf("the brief's page could not be made: %w", err)
	}
	res.Title, res.Full, res.Markdown, res.HTML = render.Title(md), md, render.Short(md), page

	// The files keep every item; the length budget and --print go by the short form.
	out := deliver.Brief{Title: res.Title, Markdown: md, HTML: page, Date: now}
	switch {
	case o.Preview:
		out.File = "preview-" + deliver.Name(now)
	case o.Rhythm != "":
		out.File = RhythmFile(o.Rhythm, o.Label, now)
	}
	if o.DryRun || o.Preview {
		cfg.Brief.Deliver = filesOnly(cfg.Brief.Deliver)
	}
	send := d.Deliver
	if send == nil {
		send = deliver.All
	}
	res.Deliveries = send(ctx, cfg, out)
	if len(res.Deliveries) == 0 {
		return res, errors.New("the brief was written but has nowhere to go: brief.deliver is empty; set it to markdown, html, obsidian or notion")
	}
	var failed []string
	for _, del := range res.Deliveries {
		switch {
		case del.Err != nil:
			failed = append(failed, fmt.Sprintf("%s: %v", del.Format, del.Err))
			if d.Logf != nil {
				d.Logf("brief: not delivered as %s: %v", del.Format, del.Err)
			}
		case res.Path == "":
			res.Path = del.Where
		}
	}
	if len(failed) == len(res.Deliveries) {
		return res, fmt.Errorf("the brief was written but could not be delivered (%s); nothing was noted, so the next brief covers the same mail", strings.Join(failed, "; "))
	}

	if o.DryRun || o.Preview || d.Records == nil {
		return res, nil
	}
	id, err := d.Records.RecordBrief(ctx, store.BriefRecord{
		Recipe: r.JSON(), WindowStart: res.Window.Start.UTC(), WindowEnd: res.Window.End.UTC(),
		Engine: cfg.Engine.Preset, Model: cfg.Engine.Model, Path: res.Path, Scheduled: o.Scheduled, CreatedAt: now.UTC(),
		Rhythm: o.Rhythm,
	})
	if err != nil {
		return res, fmt.Errorf("the brief is at %s, but sully could not note that it was written, so the next brief may cover the same mail again: %w", res.Path, err)
	}
	res.RecordID = id
	return res, nil
}

// runDetails is the line at the bottom of every brief: how long it took, which model wrote it, how
// much went in and came out, and how much mail it was written from. Counts only.
func runDetails(res Result, e config.Engine, asked bool) string {
	var parts []string
	took := "Written in " + duration(res.Took)
	if asked {
		model := e.Model
		if model == "" {
			model = e.Preset
		}
		if model != "" {
			took += " by " + model
			if e.Preset != "" && e.Preset != model {
				took += " (" + e.Preset + ")"
			}
		}
	} else {
		took += ", without the model"
	}
	parts = append(parts, took)
	if asked {
		parts = append(parts, fmt.Sprintf("%s, about %s tokens in and %s out", countOf(res.Stats.Calls, "call", "calls"),
			thousands(res.Stats.PromptTokens()), thousands(res.Stats.AnswerTokens())))
	}
	if res.Total > 0 {
		line := fmt.Sprintf("%s shown to the model, %d with their text", countOf(res.Messages, "message", "messages"), res.Read)
		if res.Cut > 0 {
			line += fmt.Sprintf(" (%d cut short)", res.Cut)
		}
		parts = append(parts, line)
	}
	if rr := res.Receipts; rr.Read > 0 || rr.Left > 0 {
		parts = append(parts, fmt.Sprintf("receipts: %d read for amounts, %d left", rr.Read, rr.Left))
	}
	return "*" + strings.Join(parts, "; ") + ".*"
}

// duration writes a length of time the way a person says it: "48 s", "3 min 12 s", "1 h 4 min".
func duration(d time.Duration) string {
	s := int(d.Round(time.Second) / time.Second)
	switch {
	case s < 60:
		return fmt.Sprintf("%d s", s)
	case s < 3600:
		return fmt.Sprintf("%d min %d s", s/60, s%60)
	}
	return fmt.Sprintf("%d h %d min", s/3600, (s%3600)/60)
}

func thousands(n int) string {
	t := fmt.Sprint(n)
	for i := len(t) - 3; i > 0; i -= 3 {
		t = t[:i] + "," + t[i:]
	}
	return t
}

// EmptyMonth is the monthly brief of a calendar month in which no mail came in or went out.
func EmptyMonth(start time.Time) string {
	month := start.Format("January 2006")
	return "# Mail brief, " + month + "\n\nNo mail came in or went out in " + month + ", so there is nothing to tell.\n"
}

// RhythmFile is the file name of a rhythm's brief, without its extension: "2026-12-14-weekly",
// "2026-11-monthly".
func RhythmFile(rhythm, label string, now time.Time) string {
	if label == "" {
		label = now.Format("2006-01-02")
	}
	return label + "-" + rhythm
}

// Preview writes a brief from the made-up sample mailbox: Run with Options.Preview set.
func Preview(ctx context.Context, d Deps, o Options) (Result, error) {
	o.Preview = true
	return Run(ctx, d, o)
}

// filesOnly keeps the formats that are files in brief.output_dir. With neither asked for, Markdown it is.
func filesOnly(formats []string) []string {
	var out []string
	for _, f := range formats {
		if f == config.FormatMarkdown || f == config.FormatHTML {
			out = append(out, f)
		}
	}
	if len(out) == 0 {
		out = []string{config.FormatMarkdown}
	}
	return out
}
