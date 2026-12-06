package review

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/agentic-incubator/sully/internal/query"
)

// The two entry points: Extract reads a year's receipts into purchase rows, Run writes the review
// from the rows that are there. `sully extract` and the watcher use the first, `sully review` the
// second. Run never reads a mail's text and never calls Extract: it tells in its header how many
// receipt-like mails are still unread.

// Queries is what a review needs from the read API: where the mail client keeps a message, and counts
// of mail. *query.Engine satisfies it.
type Queries interface {
	RefFinder
	MailReader
}

var _ Queries = (*query.Engine)(nil)

// Deps is everything this package needs from the rest of sully. Run needs RO, and uses Query and
// Model when they are there. Extract needs Model, Source, Store, RO and Query.
type Deps struct {
	// Model reads receipts (Extract) and writes a review's remarks (Run). It gets no tools.
	// engine.Engine satisfies it. nil: Run writes the review without it; Extract refuses.
	Model Model
	// ModelName is kept with each purchase row, so that a later run can tell who read it.
	ModelName string
	// Source reads a mail's text from the mail client's own copy, into memory only. Any bridge.Source.
	Source BodyReader
	// Store is the index's write side (*store.DB). The writes are PutPurchases and SetPurchaseDuplicate.
	Store PurchaseStore
	// RO is the index's read-only handle (store.DB.Reader()).
	RO *sql.DB
	// Query is the read API (*query.Engine). Without it Run writes the money sections only.
	Query Queries
	// Merchants pins a merchant to a category (`[review.merchants]`).
	Merchants map[string]string
	// Currency is the person's own currency (`review.currency`): its totals come first, and a "$" on a
	// receipt that names no currency is read as it when it is a dollar.
	Currency string
	// MaxChars is how much of one mail's text the model is shown. 0 = DefaultMaxChars.
	MaxChars int
	// Now is the clock; its time zone decides where a day, a month and a year start. nil = time.Now.
	Now func() time.Time
	// Log receives progress lines for a log file. It is only ever given counts, message numbers and
	// fixed sentences, never mail text. nil = say nothing.
	Log func(format string, args ...any)
}

// Options says which review to write.
type Options struct {
	Year int
	// CSV, when set, also receives every purchase row of the year as a spreadsheet (see WriteCSV).
	CSV io.Writer
	// NoModel writes the review in Go alone, even when Deps has a model.
	NoModel bool
	// Skip names the sections to leave out (`review.skip`, see Catalog).
	Skip []string
}

// Result is a written review.
type Result struct {
	Markdown string
	Report   Report
	// Totals are the numbers behind the review, for `--json` and for other layouts.
	Totals Totals
}

// Run writes the review of a year from the purchase rows in the index.
func Run(ctx context.Context, d Deps, o Options) (Result, error) {
	var res Result
	recipe, err := NewRecipe(o.Skip)
	if err != nil {
		return res, err
	}
	now := time.Now
	if d.Now != nil {
		now = d.Now
	}
	if err := checkYear(o.Year, now()); err != nil {
		return res, err
	}
	if d.RO == nil {
		return res, errNoIndex
	}
	var mail MailReader
	if d.Query != nil {
		mail = d.Query
	}
	res.Totals, err = Compute(ctx, d.RO, o.Year, ComputeOptions{Mail: mail, Now: now, Currency: d.Currency, Merchants: d.Merchants})
	if err != nil {
		return res, err
	}
	model := d.Model
	if o.NoModel {
		model = nil
	}
	res.Markdown, res.Report, err = Write(ctx, model, res.Totals, recipe)
	if err != nil {
		return res, err
	}
	if d.Log != nil {
		d.Log("review %d: %d receipts, %d sections, %d amounts removed", o.Year, res.Totals.Receipts, len(res.Report.Sections), len(res.Report.Removed))
	}
	if o.CSV == nil {
		return res, nil
	}
	rows, err := Rows(ctx, d.RO, o.Year, now().Location())
	if err != nil {
		return res, err
	}
	pinned := newPins(d.Merchants)
	for i := range rows {
		rows[i].Category = pinned.category(rows[i].Merchant, rows[i].Category)
	}
	return res, WriteCSV(o.CSV, o.Year, rows)
}

// Extract reads the receipt-like mail of a year that has not been read yet and stores one row per
// purchase. It can be stopped and run again (see Extractor.Run).
func Extract(ctx context.Context, d Deps, o ExtractOptions) (ExtractReport, error) {
	now := time.Now
	if d.Now != nil {
		now = d.Now
	}
	if err := checkYear(o.Year, now()); err != nil {
		return ExtractReport{}, err
	}
	return NewExtractor(d).Run(ctx, o)
}

// NewExtractor returns the Extractor behind Extract, for callers that read one mail at a time: the
// watcher keeps one and calls its ExtractMessage as mail arrives.
func NewExtractor(d Deps) *Extractor {
	x := &Extractor{Model: d.Model, ModelName: d.ModelName, Source: d.Source, Store: d.Store, RO: d.RO,
		Merchants: d.Merchants, Currency: d.Currency, MaxChars: d.MaxChars, Now: d.Now, Log: d.Log}
	if d.Query != nil {
		x.Refs = d.Query
	}
	return x
}

// firstYear is the earliest year a review is written for: before it there was no mail to speak of.
const firstYear = 1990

func checkYear(year int, now time.Time) error {
	switch {
	case year == 0:
		return errors.New("say which year: `--year 2025`")
	case year < firstYear || year > now.Year():
		return fmt.Errorf("%d is not a year sully can review: choose one from %d to %d", year, firstYear, now.Year())
	}
	return nil
}
