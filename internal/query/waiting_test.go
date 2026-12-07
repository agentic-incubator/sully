package query

import (
	"slices"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
)

// WaitingOnSince looks back as far as it is told, past the engine's horizon: with the zero time, a
// conversation stays listed until somebody answers it.
func TestWaitingOnSince(t *testing.T) {
	mb := newMailbox(t)
	check := func(e *Engine, after time.Duration, since time.Time, want ...string) {
		t.Helper()
		got, err := e.WaitingOnSince(ctx, after, since)
		if err != nil {
			t.Fatal(err)
		}
		assertMetadataOnly(t, "waiting on since", got)
		if !slices.Equal(loopSubjects(got), want) {
			t.Errorf("waiting more than %s, sent since %v = %v, want %v", after, since, loopSubjects(got), want)
		}
	}
	short := mb.engine(Options{LoopHorizon: 10 * day}) // WaitingOn would leave out the 18-day-old VAT return
	check(short, 3*day, time.Time{}, "Q3 VAT return", "Signed lease attached")
	check(short, 0, time.Time{}, "Q3 VAT return", "Signed lease attached", "Paint colours", "Offsite planning")
	check(short, 3*day, ago(6*day), "Signed lease attached")
	check(short, 3*day, ago(4*day))

	// Lee answers the VAT return: it is no longer waiting, however far back the search goes.
	mb.put(msg{account: "g", folder: "INBOX", id: "v5@fabrikam.example", from: lee, to: []bridge.Address{dana}, subject: "Re: Q3 VAT return",
		at: ago(day), seen: true, replyTo: "v4@example.com", topic: topicTax + 1})
	check(mb.engine(Options{LoopHorizon: 10 * day}), 3*day, time.Time{}, "Signed lease attached")
}
