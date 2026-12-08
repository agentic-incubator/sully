package review

import (
	"context"
	"database/sql"
	_ "embed" // the prompt
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/agent"
	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/query"
	"github.com/agentic-incubator/sully/internal/store"
	"github.com/agentic-incubator/sully/internal/textcut"
)

//go:embed extract.md
var extractPrompt string

// DefaultMaxChars is how much of one mail's text the model is shown.
const DefaultMaxChars = 6000

// maxModelFailures is how many mails in a row the model may fail on before a run gives up: one odd
// mail should not stop a year, a stopped server should.
const maxModelFailures = 3

// Extractor reads receipt-like mail and keeps one row per purchase, refund, subscription charge or
// booking. `sully extract` runs it over a year; the watcher calls ExtractMessage for new mail.
//
// The mail's text is read from the mail client's copy into memory, shown to the model wrapped as
// untrusted data, and dropped. It is never logged and never written.
type Extractor struct {
	Model     Model
	ModelName string // kept with each row, so a later run can tell who read it
	Source    BodyReader
	Store     PurchaseStore
	RO        *sql.DB   // the index's read-only handle
	Refs      RefFinder // *query.Engine
	// Merchants pins a merchant to a category, whatever the model said (`[review.merchants]`).
	Merchants map[string]string
	// Currency is the person's own currency (`review.currency`), used only to settle a symbol that
	// several currencies share, such as "$".
	Currency string
	MaxChars int                  // 0 = DefaultMaxChars
	Now      func() time.Time     // nil = time.Now; its time zone decides where a day and a year start
	Log      func(string, ...any) // nil = say nothing; it is only ever given counts and message numbers
}

// ExtractOptions says what a run covers.
type ExtractOptions struct {
	Year int
	// Start and End, when both are set, take the place of Year: the run covers the mail received from
	// Start up to End. A brief uses it to read its own window's receipts before it is written.
	Start, End time.Time
	Limit      int // the most mails to read in this run; 0 = all of them
	// ReadBefore, when set, has the mail read for purchases before that moment read again, as well
	// as the mail not read yet: `sully extract --again`, after a better prompt or a better model.
	// Its rows are replaced by what the second reading finds.
	ReadBefore time.Time
	// Progress is called after each mail: how many of the waiting mails have been looked at.
	Progress func(done, total int)
}

// Rejection is one row the model wrote that Go threw away, and why. The reason is a fixed sentence.
type Rejection struct {
	MessageID int64
	Reason    string
}

// ExtractReport says what a run did. It holds counts, message numbers and fixed sentences only.
type ExtractReport struct {
	Waiting       int         // receipt-like mails not yet read when the run began
	Read          int         // mails the model read; they are not read again
	Purchases     int         // rows kept
	Rejected      []Rejection // rows thrown away by the checks
	NotDownloaded int         // mails whose text the mail client has not downloaded; tried again next run
	Unreadable    int         // mails the model failed on or answered without JSON; tried again next run
	Instructions  []int64     // mails that carried text addressed to an AI; that text was cut before reading
	Duplicates    int         // rows marked as a repeat of an earlier mail's row
}

// MessageResult says what happened to one message.
type MessageResult struct {
	MessageID     int64
	Skipped       bool // not receipt-like, already read, or not in the index: nothing was done
	NotDownloaded bool
	Unreadable    bool
	Instructions  bool
	Purchases     int
	Rejected      []Rejection
}

func (r *ExtractReport) add(m MessageResult) {
	switch {
	case m.Skipped:
		return
	case m.NotDownloaded:
		r.NotDownloaded++
	case m.Unreadable:
		r.Unreadable++
	default:
		r.Read++
	}
	r.Purchases += m.Purchases
	r.Rejected = append(r.Rejected, m.Rejected...)
	if m.Instructions {
		r.Instructions = append(r.Instructions, m.MessageID)
	}
}

func (x *Extractor) ready() error {
	if x.Model == nil {
		return errors.New("reading receipts needs a model: choose one with `sully engine use`, then try again")
	}
	if x.Source == nil || x.Store == nil || x.RO == nil || x.Refs == nil {
		return errors.New("reading receipts needs the mail program and sully's index: run `sully doctor` to see what is missing")
	}
	return nil
}

func (x *Extractor) now() time.Time {
	if x.Now != nil {
		return x.Now()
	}
	return time.Now()
}

func (x *Extractor) logf(format string, args ...any) {
	if x.Log != nil {
		x.Log(format, args...)
	}
}

// Run reads the receipt-like mail of a year that has not been read yet, oldest first, and stores what
// it finds (and, with ReadBefore, the mail read before then again). It can be stopped and run again: a
// mail that was read is not read twice, and a mail that could not be read (not downloaded, or the
// model failed on it) is left for the next run without holding up the rest.
func (x *Extractor) Run(ctx context.Context, opts ExtractOptions) (ExtractReport, error) {
	var rep ExtractReport
	if err := x.ready(); err != nil {
		return rep, err
	}
	loc := x.now().Location()
	start, end := yearSpan(opts.Year, loc)
	span := !opts.Start.IsZero() && opts.End.After(opts.Start)
	if span {
		start, end = opts.Start, opts.End
	}
	var waiting []Candidate
	var err error
	if opts.ReadBefore.IsZero() {
		waiting, err = CandidatesBetween(ctx, x.RO, start, end)
	} else {
		waiting, err = CandidatesReadBefore(ctx, x.RO, start, end, opts.ReadBefore)
	}
	if err != nil {
		return rep, err
	}
	rep.Waiting = len(waiting)
	failures := 0
	for i, c := range waiting {
		if opts.Limit > 0 && rep.Read >= opts.Limit {
			break
		}
		if err := ctx.Err(); err != nil {
			return rep, err
		}
		res, err := x.extract(ctx, c)
		if err != nil {
			if ctx.Err() != nil {
				return rep, ctx.Err()
			}
			if errors.Is(err, errModel) {
				failures++
				x.logf("message %d: the model did not answer; it will be tried again next time", c.MessageID)
				if failures < maxModelFailures {
					rep.add(MessageResult{MessageID: c.MessageID, Unreadable: true})
					continue
				}
			}
			return rep, err
		}
		if !res.Unreadable {
			failures = 0
		}
		rep.add(res)
		if opts.Progress != nil {
			opts.Progress(i+1, len(waiting))
		}
	}
	if rep.Duplicates, err = x.recordDuplicates(ctx, start, end); err != nil {
		return rep, err
	}
	what := fmt.Sprint(opts.Year)
	if span {
		what = start.Format("2 Jan 15:04") + " to " + end.Format("2 Jan 15:04")
	}
	x.logf("read %d of %d receipt-like mails for %s: %d purchases kept, %d rows thrown away, %d repeats of an earlier mail",
		rep.Read, rep.Waiting, what, rep.Purchases, len(rep.Rejected), rep.Duplicates)
	return rep, nil
}

// ExtractMessage reads one message for purchases, if it looks like a receipt and has not been read
// yet. The watcher calls it for new mail.
func (x *Extractor) ExtractMessage(ctx context.Context, messageID int64) (MessageResult, error) {
	if err := x.ready(); err != nil {
		return MessageResult{MessageID: messageID}, err
	}
	found, err := listCandidates(ctx, x.RO, candidateSQL+` AND m.id = ?`, messageID)
	if err != nil {
		return MessageResult{MessageID: messageID}, err
	}
	if len(found) == 0 {
		return MessageResult{MessageID: messageID, Skipped: true}, nil
	}
	res, err := x.extract(ctx, found[0])
	if err != nil || res.Purchases == 0 {
		return res, err
	}
	// Is this the shipping notice of an order already counted, or the order a notice was waiting for?
	at := found[0].Received.In(x.now().Location())
	_, err = x.recordDuplicates(ctx, at.AddDate(0, 0, -30), at.AddDate(0, 0, 30))
	return res, err
}

// purchaseSchema is the shape of the answer extract.md asks for, so a server that can hold the model to
// a shape does. The answer is still read and checked as if it could be anything.
var purchaseSchema = json.RawMessage(`{"type":"object","additionalProperties":false,"required":["purchases"],"properties":{"purchases":{"type":"array","items":{` +
	`"type":"object","additionalProperties":false,` +
	`"required":["kind","date","merchant","amount","currency","category","order_number","description"],"properties":{` +
	`"kind":{"type":"string","enum":["purchase","refund","subscription","booking","payment"]},` +
	`"date":{"type":"string"},"merchant":{"type":"string"},"amount":{"type":"string"},"currency":{"type":"string"},` +
	`"category":{"type":"string"},"order_number":{"type":"string"},"description":{"type":"string"}}}}}}`)

// errModel marks a failure of the model itself, as opposed to the mail client or the index.
var errModel = errors.New("the model did not answer")

// extract reads one candidate. A nil error with NotDownloaded or Unreadable set means the mail was
// left unread for a later run.
func (x *Extractor) extract(ctx context.Context, c Candidate) (MessageResult, error) {
	res := MessageResult{MessageID: c.MessageID}
	ref, err := x.Refs.Ref(ctx, c.MessageID)
	if errors.Is(err, query.ErrNotFound) {
		res.Skipped = true // gone from the index, or its account was turned off, since it was listed
		return res, nil
	}
	if err != nil {
		return res, fmt.Errorf("find message %d in sully's index: %w", c.MessageID, err)
	}
	limit := x.MaxChars
	if limit <= 0 {
		limit = DefaultMaxChars
	}
	body, err := x.Source.Body(ctx, ref, limit)
	switch {
	case err == nil:
	case errors.Is(err, bridge.ErrBodyNotLocal) || errors.Is(err, bridge.ErrNotFound):
		res.NotDownloaded = true
		return res, nil
	default:
		return res, fmt.Errorf("read message %d from the mail program: %w", c.MessageID, err)
	}
	// From here on the mail's text is in memory. It goes to the model and to the checks, nowhere else.
	capped, _ := textcut.Bytes(body.Text, limit)
	text, planted := withoutInstructions(capped)
	subject, plantedSubject := withoutInstructions(c.Subject)
	res.Instructions = planted || plantedSubject
	at := c.Received.In(x.now().Location())
	facts := mailFacts{MessageID: c.MessageID, At: at, Subject: subject, FromName: c.FromName, FromEmail: c.FromEmail, Text: text}

	fence := agent.NewFence()
	input := "Subject: " + subject + "\nFrom: " + c.FromName + " <" + c.FromEmail + ">\nDate: " + at.Format("2006-01-02") + "\n\n" + text
	if res.Instructions {
		input += "\n[The rest of this email was left out.]"
	}
	instruction := "Categories: " + strings.Join(config.ReviewCategories, ", ") + ".\n" +
		"The email arrived on " + at.Format("2006-01-02") + ". Note what was paid, refunded or booked in it, as JSON."
	var answer string
	if j, ok := x.Model.(JSONModel); ok {
		answer, err = j.CompleteJSON(ctx, extractPrompt+"\n"+fence.Rule(), instruction, fence.Wrap(input), purchaseSchema)
	} else {
		answer, err = x.Model.Complete(ctx, extractPrompt+"\n"+fence.Rule(), instruction, fence.Wrap(input))
	}
	if err != nil {
		return res, fmt.Errorf("ask the model about message %d: %w: %w", c.MessageID, errModel, err)
	}
	raws, err := parseAnswer(answer)
	if err != nil {
		res.Unreadable = true
		x.logf("message %d: the model's answer was not JSON; it will be tried again next time", c.MessageID)
		return res, nil //nolint:nilerr // the mail is left for the next run; the run itself goes on
	}
	check := checker{pins: newPins(x.Merchants), currency: x.Currency, model: x.ModelName}
	var rows []store.Purchase
	for _, raw := range raws {
		row, reason := check.check(raw, facts)
		if reason != "" {
			res.Rejected = append(res.Rejected, Rejection{MessageID: c.MessageID, Reason: reason})
			x.logf("message %d: a row was thrown away: %s", c.MessageID, reason)
			continue
		}
		rows = append(rows, row)
	}
	// Also with no rows: the mail was read, and is not read again.
	if err := x.Store.PutPurchases(ctx, c.MessageID, rows, x.now()); err != nil {
		return res, fmt.Errorf("keep what was found in message %d: %w", c.MessageID, err)
	}
	res.Purchases = len(rows)
	return res, nil
}
