package main

import (
	"context"
	"errors"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/review"
)

// The watcher reads new receipts for the annual review, so that the review of a year is ready when
// the year is over. It does so last in a check, after filing and after preparing mail for search, a
// few mails at a time, and only when the engine may be shown the text of mail. Mail that was already
// there at sully's first look is `sully extract`'s job.

// watchReceiptRound is how many receipts one check reads at most. Each one is a question to the
// engine, which can take a while, and the next check (and its filing) waits for this one to end.
var watchReceiptRound = 5

// How long reading receipts is left alone after it failed: the first pause, and the longest one. A
// mail that could not be read on its own (not downloaded yet, or an answer sully could not use) is
// left alone for receiptRetry.
const (
	receiptFirstPause   = 5 * time.Minute
	receiptLongestPause = time.Hour
	receiptRetry        = time.Hour
)

// receiptPace remembers how reading receipts went, for the life of the watcher.
type receiptPace struct {
	pause time.Duration       // how long reading is left alone after its last failure; 0 while it works
	after time.Time           // reading is not tried before this
	later map[int64]time.Time // mails that could not be read, and when each is tried again
}

func (p *receiptPace) due(now time.Time) bool { return !now.Before(p.after) }

// failed notes a failure and reports whether it is the first one in a row, the one to tell.
func (p *receiptPace) failed(now time.Time) (first bool) {
	first = p.pause == 0
	if first {
		p.pause = receiptFirstPause
	} else {
		p.pause = min(2*p.pause, receiptLongestPause)
	}
	p.after = now.Add(p.pause)
	return first
}

// worked notes a round that went well and reports whether that is news.
func (p *receiptPace) worked() (again bool) {
	again = p.pause > 0
	p.pause, p.after = 0, time.Time{}
	return again
}

// wait leaves one mail alone for a while.
func (p *receiptPace) wait(id int64, now time.Time) {
	if p.later == nil {
		p.later = map[int64]time.Time{}
	}
	p.later[id] = now.Add(receiptRetry)
}

func (p *receiptPace) waiting(id int64, now time.Time) bool {
	until, ok := p.later[id]
	if ok && !now.Before(until) {
		delete(p.later, id)
		return false
	}
	return ok
}

// readReceipts reads a round of new receipt-like mail for purchases. It never fails the check: a
// problem is told once, in sully's own words, and reading is tried less often until it works again.
// With no engine chosen, or one that may not be shown mail, it does nothing and says nothing.
func (w *watcher) readReceipts(ctx context.Context) {
	cfg, now := w.cfg, w.a.now()
	if w.filer == nil || w.filer.Since.IsZero() {
		return // the line between old mail and new is not drawn yet
	}
	since := w.filer.Since
	if !cfg.Engine.MayReadBodies() || !engineChosen(cfg.Engine) || !w.receipts.due(now) {
		return
	}
	model, err := w.a.writingModel(cfg)
	if err != nil {
		return // `sully doctor` and `sully extract` say what the engine lacks
	}
	l, err := w.a.lookup()
	if err != nil {
		return
	}
	local := now.In(w.a.zone)
	years := []int{local.Year()}
	if local.YearDay() <= 7 {
		years = []int{local.Year() - 1, local.Year()} // mail from the last days of a year, seen in the new one
	}
	var waiting []review.Candidate
	for _, year := range years {
		found, err := review.Candidates(ctx, w.db.Reader(), year, w.a.zone)
		if err != nil {
			return
		}
		for _, c := range found {
			if !c.Received.Before(since) && !w.receipts.waiting(c.MessageID, now) {
				waiting = append(waiting, c)
			}
		}
	}
	if len(waiting) == 0 {
		return
	}
	x := review.NewExtractor(reviewDeps(w.a, cfg, l, w.db, w.mail, model))
	read, kept, left := 0, 0, len(waiting)
	var problem string
	for _, c := range waiting[:min(len(waiting), watchReceiptRound)] {
		res, err := x.ExtractMessage(ctx, c.MessageID)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			problem = receiptProblem(err)
			break
		}
		kept += res.Purchases
		switch {
		case res.NotDownloaded, res.Unreadable:
			w.receipts.wait(c.MessageID, now)
		case !res.Skipped:
			read++
		}
		left--
	}
	if read > 0 {
		line := sprintf("read %s for the review of the year: %s kept", count(read, "new receipt"), count(kept, "purchase"))
		if left > 0 {
			line += sprintf("; %s (`sully extract` reads many at once)", countAre(left, "more receipt")+" waiting")
		}
		w.logf("%s", line)
	}
	switch {
	case problem != "":
		if w.receipts.failed(now) {
			w.logf("could not read new receipts: %s. Mail is still checked and filed as usual; sully will try this part again later", problem)
		}
	case w.receipts.worked():
		w.logf("sully can read new receipts again")
	}
}

// receiptProblem says why a receipt could not be read, in sully's own words: the line goes to the
// watcher's log, which never holds anything from a mail or from a model server.
func receiptProblem(err error) string {
	var failed *engineFailure
	switch {
	case errors.As(err, &failed):
		return failed.Error()
	case errors.Is(err, bridge.ErrClientNotRunning):
		return "your mail app is not open"
	case errors.Is(err, bridge.ErrPermission):
		return "a permission is missing (`sully doctor` says which)"
	}
	return "a mail could not be read from your mail app, or what was found could not be kept (`sully doctor` checks both)"
}
