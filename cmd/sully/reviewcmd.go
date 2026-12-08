package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/atomicfile"
	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/deliver"
	"github.com/agentic-incubator/sully/internal/render"
	"github.com/agentic-incubator/sully/internal/review"
	"github.com/agentic-incubator/sully/internal/store"
)

var extractCommand = command{
	name: "extract",
	usage: []usageLine{
		{"extract --year Y [--again] [--limit N] [--json]", "read a year's receipts, so the review can add them up"},
	},
	notes: "Receipts, orders, invoices, bookings and refunds are spotted by their sender, their subject and the\n" +
		"names of attached PDFs. The engine reads each one from your mail app's copy, into memory only, and\n" +
		"fills in one row per purchase: date, merchant, amount, currency and category. sully checks every row\n" +
		"(an amount has to be in the mail) and keeps the rows in its index. The text of the mail is never\n" +
		"kept, and no card number is.\n\n" +
		"`sully watch` does this for new mail as it arrives. `sully extract` fills in a year that came before\n" +
		"sully, or catches up. It can be stopped with Ctrl-C and run again: a mail that was read is not read\n" +
		"twice, and one that could not be read is tried again next time.\n\n" +
		"  --year Y    the year to read, for example 2025\n" +
		"  --again     read the mail that was read before again too, after a newer sully or a better\n" +
		"              engine; what it finds takes the place of what was found before. Stopped part way,\n" +
		"              it says the command that goes on where it stopped (with --again-before)\n" +
		"  --limit N   read at most N mails in this run\n\n" +
		"This reads the text of mail. So it needs an engine on this computer, or an engine that is not on\n" +
		"this computer with `engine.tools` turned on (`sully config set engine.tools true`).\n\n" +
		"`sully review --year Y` then writes the year from the rows. `sully forget` removes them.\n",
	run: runExtract,
}

var reviewCommand = command{
	name: "review",
	usage: []usageLine{
		{"review --year Y [--csv FILE] [--no-model] [--dry-run] [--open] [--json]", "write the year in your mail: money first, then the rest"},
	},
	notes: "The review of a year leads with money: what you spent each month, on what, where, and what came\n" +
		"back. Then subscriptions, travel, deliveries, people, work, the health of the inbox, receipts that\n" +
		"may matter at tax time, and what is coming next year. Every number is added up by sully from the\n" +
		"purchase rows in its index; the engine only writes a few words around them, and any amount in its\n" +
		"words that sully did not add up is taken out. No mail is read for a review.\n\n" +
		"It is written as a Markdown file and as a page, review-<year>.md and review-<year>.html, into\n" +
		"brief.output_dir. Only purchases that sent an email can be counted, and only receipts that were read:\n" +
		"the review says how many receipt-like mails are still unread, and `sully extract --year Y` reads them.\n\n" +
		"  --year Y     the year, for example 2025\n" +
		"  --out DIR    write the two files into this folder instead\n" +
		"  --csv FILE   also write every purchase row as a spreadsheet, for you or an accountant\n" +
		"  --no-model   let sully write the few words itself; the numbers are the same\n" +
		"  --dry-run    write nothing: say how much there is to review and where the files would go\n" +
		"  --open       open the page when it is written\n\n" +
		"Leave sections out with review.skip, name your currency with review.currency, and pin a merchant to\n" +
		"a category under [review.merchants] (`sully config edit`).\n\n" +
		"The engine's words are only asked for when the engine may be shown your mail: an engine on this\n" +
		"computer, or any other with `engine.tools` on. Otherwise sully writes them itself.\n",
	run: runReview,
}

// errEngineMayNotRead is what `sully extract` says when the engine may not be shown message text.
var errEngineMayNotRead = errors.New("reading receipts means showing the engine the text of your mail, and your engine is not on this computer, so nothing was read.\n" +
	"  What to do: choose an engine on this computer (`sully engine use ollama <model>`), or allow this one to read\n" +
	"  message text with `sully config set engine.tools true`")

// reviewDeps is what the review package needs from the rest of sully, for reading receipts and for
// writing the review. src and db may be nil for a review, which reads no mail and writes no row.
func reviewDeps(a *app, cfg config.Config, l *lookup, db *store.DB, src review.BodyReader, model review.Model) review.Deps {
	d := review.Deps{
		Model: model, ModelName: modelName(cfg.Engine), Source: src, RO: l.db.Reader(), Query: l.q,
		Merchants: cfg.Review.Merchants, Currency: homeCurrency(cfg.Review.Currency),
		Now: func() time.Time { return a.now().In(a.zone) },
	}
	if db != nil {
		d.Store = db
	}
	return d
}

// modelName is kept with each purchase row, so that a later run can tell who read it.
func modelName(e config.Engine) string {
	if e.Model != "" {
		return e.Model
	}
	return e.Preset
}

// extractView is `sully extract --json`.
type extractView struct {
	Year int `json:"year"`
	// AgainBefore, for --again, is the moment mail read before was read again: the value of
	// --again-before that goes on where a run stopped. "" without --again.
	AgainBefore string `json:"again_before,omitempty"`
	// Waiting is how many receipt-like mails had not been read when the run began; StillWaiting how
	// many are left now.
	Waiting      int `json:"waiting"`
	Read         int `json:"read"`
	StillWaiting int `json:"still_waiting"`
	Purchases    int `json:"purchases"` // rows kept
	// Rejected are the rows the engine wrote that sully's checks threw away, and why (fixed sentences).
	Rejected      []rejectionView `json:"rejected"`
	Duplicates    int             `json:"duplicates"`     // rows marked as a repeat of an earlier mail's row
	NotDownloaded int             `json:"not_downloaded"` // tried again next time
	Unreadable    int             `json:"unreadable"`     // the engine failed on them; tried again next time
	// Instructions are the messages that carried text addressed to an AI; it was cut before reading.
	Instructions []int64 `json:"instructions"`
	Stopped      bool    `json:"stopped"` // stopped before the end; running it again goes on
	Problem      string  `json:"problem"` // why it stopped, or ""
}

type rejectionView struct {
	MessageID int64  `json:"message_id"`
	Reason    string `json:"reason"`
}

func runExtract(ctx context.Context, a *app, args []string) error {
	fs := a.flags()
	year := fs.Int("year", 0, "")
	limit := fs.Int("limit", 0, "")
	again := fs.Bool("again", false, "")
	againBefore := fs.String("again-before", "", "")
	asJSON := fs.Bool("json", false, "")
	if err := noWords(a.parse(fs, args)); err != nil {
		return err
	}
	switch {
	case *year == 0:
		return usagef("say which year: `sully extract --year %d`", a.now().In(a.zone).Year()-1)
	case *limit < 0:
		return usagef("--limit takes a number of mails, like 50")
	}
	var before time.Time
	switch {
	case *againBefore != "":
		t, err := time.ParseInLocation(againLayout, *againBefore, a.zone)
		if err != nil {
			return usagef("--again-before takes the moment a run printed, like %s", a.now().In(a.zone).Format(againLayout))
		}
		before = t
	case *again:
		before = a.now().In(a.zone).Truncate(time.Second)
	}
	view, runErr, err := extractYear(ctx, a, *year, *limit, before)
	if err != nil {
		return err
	}
	if *asJSON {
		if err := a.printJSON(view); err != nil {
			return err
		}
	} else {
		printExtract(a, view)
	}
	if runErr != nil {
		a.errf("Stopped: %s. What was read so far is kept; `%s` goes on.\n", view.Problem, goOn(view))
		return errReported
	}
	return nil
}

// extractYear reads the receipt-like mail of a year not read yet, and says what it did. err is a
// problem before any mail was read; runErr one that stopped the reading part way, which view.Problem
// puts in sully's words.
// againLayout is how --again-before is written: a moment in the computer's time zone.
const againLayout = "2006-01-02T15:04:05"

// goOn is the command that goes on with a run of `sully extract`.
func goOn(v extractView) string {
	cmd := fmt.Sprintf("sully extract --year %d", v.Year)
	if v.AgainBefore != "" {
		cmd += " --again-before " + v.AgainBefore
	}
	return cmd
}

// extractYear reads the receipt-like mail of a year not read yet, and, when again is set, the mail
// read before that moment too.
func extractYear(ctx context.Context, a *app, year, limit int, again time.Time) (view extractView, runErr, err error) {
	cfg, err := a.config()
	if err != nil {
		return view, nil, err
	}
	// Nothing is opened, and no mail is read, for an engine that may not be shown message text.
	if !cfg.Engine.MayReadBodies() {
		return view, nil, errEngineMayNotRead
	}
	model, err := a.writingModel(cfg)
	if err != nil {
		return view, nil, err
	}
	db, err := a.existingIndex()
	if err != nil {
		return view, nil, err
	}
	l, err := a.lookup()
	if err != nil {
		return view, nil, err
	}
	mail, err := a.bridge()
	if err != nil {
		return view, nil, err
	}
	opts := review.ExtractOptions{Year: year, Limit: limit, Progress: func(done, total int) {
		if done%10 == 0 || done == total {
			a.errf("looked at %d of %s\n", done, count(total, "receipt-like mail"))
		}
	}}
	opts.ReadBefore = again
	rep, runErr := review.Extract(ctx, reviewDeps(a, cfg, l, db, mail, model), opts)
	view = extractView{
		Year: year, Waiting: rep.Waiting, Read: rep.Read, StillWaiting: max(rep.Waiting-rep.Read, 0), Purchases: rep.Purchases,
		Rejected: []rejectionView{}, Duplicates: rep.Duplicates, NotDownloaded: rep.NotDownloaded, Unreadable: rep.Unreadable,
		Instructions: append([]int64{}, rep.Instructions...),
	}
	if !again.IsZero() {
		view.AgainBefore = again.In(a.zone).Format(againLayout)
	}
	for _, r := range rep.Rejected {
		view.Rejected = append(view.Rejected, rejectionView{MessageID: r.MessageID, Reason: r.Reason})
	}
	if runErr != nil {
		view.Stopped, view.Problem = true, extractProblem(ctx, runErr)
	}
	return view, runErr, nil
}

// extractProblem says why a run stopped, in sully's own words. A check of the settings (the year) is
// sully's own sentence already; a failure of the engine was put into sully's words by the writer.
func extractProblem(ctx context.Context, err error) string {
	var failed *engineFailure
	switch {
	case ctx.Err() != nil:
		return "you stopped it"
	case errors.As(err, &failed):
		return failed.Error()
	}
	return err.Error()
}

func printExtract(a *app, v extractView) {
	if v.Waiting == 0 && !v.Stopped {
		a.out("Nothing to read: no receipt-like mail from %d is waiting. `sully review --year %d` writes the review.\n", v.Year, v.Year)
		return
	}
	a.out("Read %d of %s from %d: %s kept.\n", v.Read, count(v.Waiting, "receipt-like mail"), v.Year, count(v.Purchases, "purchase"))
	if n := len(v.Rejected); n > 0 {
		reasons := map[string]int{}
		var order []string
		for _, r := range v.Rejected {
			if reasons[r.Reason] == 0 {
				order = append(order, r.Reason)
			}
			reasons[r.Reason]++
		}
		a.out("  %s the engine wrote did not pass sully's checks and %s thrown away:\n", count(n, "row"), map[bool]string{true: "was", false: "were"}[n == 1])
		for _, reason := range order {
			a.out("    %d: %s\n", reasons[reason], reason)
		}
	}
	if v.Duplicates > 0 {
		a.out("  %s the same purchase as an earlier mail (an order and its shipping notice), and counted once.\n", countAre(v.Duplicates, "row"))
	}
	if v.NotDownloaded > 0 {
		a.out("  %s not downloaded by your mail app yet; sully tries again next time.\n", countAre(v.NotDownloaded, "mail"))
	}
	if v.Unreadable > 0 {
		a.out("  %s could not be read by the engine; sully tries again next time.\n", count(v.Unreadable, "mail"))
	}
	if n := len(v.Instructions); n > 0 {
		a.out("  %s carried text addressed to an AI. That text was cut before the engine read the mail.\n", count(n, "mail"))
	}
	if v.StillWaiting > 0 {
		a.out("%s still waiting: `%s` goes on.\n", countAre(v.StillWaiting, "mail"), goOn(v))
	}
	a.out("`sully review --year %d` writes the review from what is read so far.\n", v.Year)
}

// reviewView is `sully review --json`. It holds numbers and file names, never anything from a mail.
type reviewView struct {
	Year    int  `json:"year"`
	DryRun  bool `json:"dry_run"`
	Written bool `json:"written"`
	// The files: where they are, or with --dry-run where they would be.
	MarkdownFile string `json:"markdown_file"`
	HTMLFile     string `json:"html_file"`
	CSVFile      string `json:"csv_file"` // "" without --csv
	// Receipts are the purchase rows that count; Repeats the rows left out because an earlier mail had
	// reported the same purchase; ReceiptsUnread the receipt-like mails nobody has read yet.
	Receipts       int `json:"receipts"`
	Repeats        int `json:"repeats"`
	Merchants      int `json:"merchants"`
	ReceiptsUnread int `json:"receipts_unread"`
	// Months is how many months of the year have begun: 12, or fewer for the year that is running.
	Months        int         `json:"months"`
	Running       bool        `json:"running"`  // the year is not over yet
	Money         []moneyView `json:"money"`    // one per currency, yours first
	Sections      []string    `json:"sections"` // the sections written, in order
	EmptySections []string    `json:"empty_sections"`
	// ModelUsed says whether words the engine wrote are in the review; ModelNote why not, or "".
	ModelUsed      bool   `json:"model_used"`
	ModelNote      string `json:"model_note"`
	AmountsRemoved int    `json:"amounts_removed"` // amounts in the engine's words that sully had not added up
	Opened         bool   `json:"opened"`
}

// moneyView is one currency's totals. The amounts are in the currency's smallest unit (cents) and, as
// text, the way the review prints them.
type moneyView struct {
	Currency      string `json:"currency"`
	SpentMinor    int64  `json:"spent_minor"`
	RefundedMinor int64  `json:"refunded_minor"`
	NetMinor      int64  `json:"net_minor"`
	Spent         string `json:"spent"`
	Refunded      string `json:"refunded"`
	Net           string `json:"net"`
	Purchases     int    `json:"purchases"`
	Refunds       int    `json:"refunds"`
}

func runReview(ctx context.Context, a *app, args []string) error {
	fs := a.flags()
	year := fs.Int("year", 0, "")
	csvFile := fs.String("csv", "", "")
	out := fs.String("out", "", "")
	noModel := fs.Bool("no-model", false, "")
	dryRun := fs.Bool("dry-run", false, "")
	open := fs.Bool("open", false, "")
	asJSON := fs.Bool("json", false, "")
	if err := noWords(a.parse(fs, args)); err != nil {
		return err
	}
	if *year == 0 {
		return usagef("say which year: `sully review --year %d`", a.now().In(a.zone).Year()-1)
	}
	view, err := reviewYear(ctx, a, reviewFlags{year: *year, csvFile: *csvFile, out: *out, noModel: *noModel, dryRun: *dryRun, open: *open})
	if err != nil {
		return err
	}
	if *asJSON {
		return a.printJSON(view)
	}
	printReview(a, view)
	return nil
}

// reviewFlags is what the person asked of `sully review`.
type reviewFlags struct {
	year                  int
	csvFile, out          string
	noModel, dryRun, open bool
}

// reviewYear writes the review of a year and says what it did.
func reviewYear(ctx context.Context, a *app, f reviewFlags) (reviewView, error) {
	cfg, err := a.config()
	if err != nil {
		return reviewView{}, err
	}
	if f.out != "" {
		cfg.Brief.OutputDir = f.out
	}
	cfg.Brief.Deliver = []string{config.FormatMarkdown, config.FormatHTML} // a review is always these two files
	dir := config.Expand(strings.TrimSpace(cfg.Brief.OutputDir))
	name := fmt.Sprintf("review-%d", f.year)
	view := reviewView{
		Year: f.year, DryRun: f.dryRun, MarkdownFile: filepath.Join(dir, name+".md"), HTMLFile: filepath.Join(dir, name+".html"),
		Money: []moneyView{}, Sections: []string{}, EmptySections: []string{},
	}
	if f.csvFile != "" {
		view.CSVFile = absolute(config.Expand(f.csvFile))
	}

	// The engine writes a few words around the numbers. It is asked only when it may be shown mail:
	// the numbers and names it gets were read out of receipts. Without it sully writes the words.
	var model review.Model
	note := ""
	switch {
	case f.noModel, f.dryRun:
	case !cfg.Engine.MayReadBodies():
		note = "Your engine is not on this computer and engine.tools is off, so sully wrote the review's few words itself. The numbers are the same."
	default:
		if w, err := a.writingModel(cfg); err != nil {
			note = "sully wrote the review's few words itself, because the engine can't be used: " + oneSentence(err)
		} else {
			model = w
		}
	}

	l, err := a.lookup() // a review only reads sully's index
	if err != nil {
		return reviewView{}, err
	}
	var sheet strings.Builder
	opts := review.Options{Year: f.year, NoModel: model == nil, Skip: cfg.Review.Skip}
	if view.CSVFile != "" && !f.dryRun {
		opts.CSV = &sheet
	}
	res, err := review.Run(ctx, reviewDeps(a, cfg, l, nil, nil, model), opts)
	if err != nil {
		return reviewView{}, reviewProblem(err)
	}
	fillReview(&view, res, note)
	view.Running = res.Totals.End.After(a.now())

	if !f.dryRun {
		page, err := render.Page(res.Markdown, render.Hints(review.Hints()))
		if err != nil {
			return view, fmt.Errorf("the review's page could not be made: %w", err)
		}
		doc := deliver.Brief{Title: render.Title(res.Markdown), Markdown: res.Markdown, HTML: page, Date: a.now().In(a.zone), File: name}
		for _, format := range cfg.Brief.Deliver {
			if _, err := deliver.One(ctx, cfg, format, doc); err != nil {
				return view, fmt.Errorf("the review could not be written: %w. Choose another folder with --out DIR", err)
			}
		}
		if view.CSVFile != "" {
			if err := atomicfile.Write(view.CSVFile, []byte(sheet.String()), 0o600); err != nil {
				return view, fmt.Errorf("the review was written, but the spreadsheet was not: %w", err)
			}
		}
		view.Written = true
		if f.open {
			program, err := opener(runtime.GOOS)
			if err != nil {
				return view, fmt.Errorf("the review is at %s, but sully can't open files on this kind of computer", view.HTMLFile)
			}
			if err := launch(ctx, program, view.HTMLFile); err != nil {
				return view, fmt.Errorf("the review is at %s, but it could not be opened: %w", view.HTMLFile, err)
			}
			view.Opened = true
		}
	}
	return view, nil
}

// reviewProblem keeps a failure in sully's own words (see writer).
func reviewProblem(err error) error {
	var failed *engineFailure
	if errors.As(err, &failed) {
		return failed
	}
	return err
}

// oneSentence is an error as the end of a sentence: its first line, without a full stop.
func oneSentence(err error) string {
	text, _, _ := strings.Cut(err.Error(), "\n")
	return strings.TrimSuffix(strings.TrimSpace(text), ".") + "."
}

func fillReview(v *reviewView, res review.Result, note string) {
	t := res.Totals
	v.Receipts, v.Repeats, v.Merchants, v.ReceiptsUnread, v.Months = t.Receipts, t.Repeats, t.Merchants, t.Waiting, t.Months
	for _, m := range t.Money {
		v.Money = append(v.Money, moneyView{
			Currency: m.Currency, SpentMinor: m.Spent, RefundedMinor: m.Refunded, NetMinor: m.Net,
			Spent: review.FormatMoney(m.Spent, m.Currency), Refunded: review.FormatMoney(m.Refunded, m.Currency), Net: review.FormatMoney(m.Net, m.Currency),
			Purchases: m.Purchases, Refunds: m.RefundCount,
		})
	}
	v.Sections = append(v.Sections, res.Report.Sections...)
	v.EmptySections = append(v.EmptySections, res.Report.Empty...)
	v.ModelUsed, v.ModelNote, v.AmountsRemoved = res.Report.ModelUsed, res.Report.ModelNote, len(res.Report.Removed)
	if v.ModelNote == "" {
		v.ModelNote = note
	}
}

func printReview(a *app, v reviewView) {
	what := fmt.Sprintf("%s from %s", count(v.Receipts, "receipt"), count(v.Merchants, "merchant"))
	if v.Receipts == 0 {
		what = "no receipts, because none were read yet"
	}
	if v.DryRun {
		a.out("The review of %d would add up %s. Nothing was written.\n", v.Year, what)
		a.out("  it would go to  %s\n                  %s\n", v.MarkdownFile, v.HTMLFile)
		if v.CSVFile != "" {
			a.out("  and the spreadsheet to  %s\n", v.CSVFile)
		}
	} else {
		a.out("Wrote the review of %d: %s.\n", v.Year, what)
		t := newTable(a.stdout)
		t.row("  markdown", v.MarkdownFile)
		t.row("  html", v.HTMLFile)
		if v.CSVFile != "" {
			t.row("  spreadsheet", v.CSVFile)
		}
		t.flush()
	}
	for _, m := range v.Money {
		line := fmt.Sprintf("%s spent", m.Spent)
		if m.RefundedMinor != 0 {
			line += fmt.Sprintf(", %s came back, %s net", m.Refunded, m.Net)
		}
		if m.Currency != "" {
			line += " (" + m.Currency + ")"
		}
		a.out("%s.\n", line)
	}
	if v.Running && v.Months > 0 {
		a.out("%d is not over yet: this covers January to %s.\n", v.Year, time.Month(v.Months))
	}
	if v.ReceiptsUnread > 0 {
		a.out("%s like a receipt and %s not been read yet, so the totals are not complete: `sully extract --year %d` reads them.\n",
			map[bool]string{true: "1 mail looks", false: fmt.Sprintf("%d mails look", v.ReceiptsUnread)}[v.ReceiptsUnread == 1],
			map[bool]string{true: "has", false: "have"}[v.ReceiptsUnread == 1], v.Year)
	}
	if v.AmountsRemoved > 0 {
		a.out("sully took %s out of the engine's words: sully had not added %s up.\n", count(v.AmountsRemoved, "amount"), itOrThem(v.AmountsRemoved))
	}
	if v.ModelNote != "" {
		a.out("%s\n", v.ModelNote)
	}
	if v.Opened {
		a.out("Opened the page.\n")
	}
}
