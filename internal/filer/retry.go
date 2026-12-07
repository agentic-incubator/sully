package filer

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/store"
)

// retry remembers a message whose move the client refused, so the watcher does not ask again on every
// check and fill the filing log with the same failure.
type retry struct {
	failures int
	after    time.Time
}

const (
	retryFirst = time.Minute
	retryMax   = time.Hour
)

func (f *Filer) retryingAt(messageID int64, now time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.retries[messageID]
	return ok && now.Before(r.after)
}

func (f *Filer) noteFailure(messageID int64, now time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.retries == nil {
		f.retries = map[int64]retry{}
	}
	r := f.retries[messageID]
	wait := retryFirst << min(r.failures, 10)
	if wait > retryMax {
		wait = retryMax
	}
	f.retries[messageID] = retry{failures: r.failures + 1, after: now.Add(wait)}
}

func (f *Filer) noteMoved(messageID int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.retries, messageID)
}

// ---- moves the mail app cannot make ----
//
// Some failures are not worth a second try. When the mail app says of one message that its rules
// refuse this move (bridge.ErrRefused), asking again gets the same answer. When it says the move ended
// as a copy (bridge.ErrCopiedNotMoved), asking again can do harm: every further try would leave
// another copy in the month folder. Such a message is asked for once and then left alone, for good.
//
// Nothing else is given up on. A plain bridge.ErrUnsupported for one message says the mail app could
// not do it here and now, not that it never can (a missing piece may be put right), so that message is
// asked for again after the usual wait, like any other failure.
//
// UNVERIFIED: that a second try leaves a second copy has not been seen with a real Thunderbird. The
// stand-in add-on keeps one copy however often it is asked, so no test here can show it. Asking once
// is the safe choice either way.
//
// "For good" has to outlive the watcher, which is started again at every login. So the memory is the
// filing log itself: the row of that one try carries a reason that starts with reasonNotAgain, and
// each Filer reads those rows back once before it decides anything.

// reasonNotAgain starts the filing-log reason of a move the mail app cannot make. recall finds the
// rows by it, so change the words only together with a way to still recognize the old ones.
const reasonNotAgain = "the mail app can't move this message, so sully will not ask again"

// cantMove reports whether the mail app said of this one message that it will never make the move:
// its rules refuse it, or the move ended as a copy.
func cantMove(err error) bool {
	return (errors.Is(err, bridge.ErrRefused) || errors.Is(err, bridge.ErrCopiedNotMoved)) && !stopsRun(err)
}

// notAgainReason words such a failure for the filing log and the person: the fixed opening, then
// what the mail app said happened ("the message was copied instead of moved, so it is now in both
// folders").
func notAgainReason(err error) string {
	return reasonNotAgain + ": " + cut(err.Error())
}

// recall reads back, once per Filer, which messages an earlier run found the mail app cannot move.
func (f *Filer) recall(ctx context.Context) error {
	f.mu.Lock()
	done := f.recalled
	f.mu.Unlock()
	if done {
		return nil
	}
	entries, err := f.Store.FilingLog(ctx, store.FilingFilter{})
	if err != nil {
		return fmt.Errorf("read sully's filing log: %w", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.given == nil {
		f.given = map[int64]bool{}
	}
	for _, e := range entries {
		if e.ConfirmedAt.IsZero() && strings.HasPrefix(e.Error, reasonNotAgain) {
			f.given[e.MessageID] = true
		}
	}
	f.recalled = true
	return nil
}

// givenUp reports whether the mail app cannot move this message, as found by this run or an earlier one.
func (f *Filer) givenUp(messageID int64) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.given[messageID]
}

func (f *Filer) noteCantMove(messageID int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.given == nil {
		f.given = map[int64]bool{}
	}
	f.given[messageID] = true
	delete(f.retries, messageID)
}

// ---- Gmail mail that is only labelled ----
//
// On Gmail through Apple Mail, a filing only adds the month label: the mail app reports the message
// "labelled "2026/12" but still in the Inbox", a bridge.ErrCopiedNotMoved, so the filing log keeps
// that try as one sully will not ask again. The archive pass (internal/archive) looks for exactly
// those entries.

// labelledOpening is how a cant-move reason starts.
const labelledOpening = reasonNotAgain + ": "

// CantMoveReason is the filing-log reason Run writes for a move the mail app cannot make.
func CantMoveReason(err error) string { return notAgainReason(err) }

// LabelledInInbox reports whether a filing log entry is a filing out of the Inbox that the mail app
// could only label: not confirmed, not undone, and its reason says it was labelled but is still in
// the Inbox.
func LabelledInInbox(e store.FilingEntry) bool {
	return e.ConfirmedAt.IsZero() && e.UndoneAt.IsZero() && strings.EqualFold(e.FromFolder, "INBOX") &&
		strings.HasPrefix(e.Error, labelledOpening) && strings.Contains(e.Error, "labelled \"") &&
		strings.Contains(e.Error, "but still in the Inbox")
}
