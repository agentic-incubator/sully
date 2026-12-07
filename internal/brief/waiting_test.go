package brief

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/query"
	"github.com/agentic-incubator/sully/internal/recipe"
)

// waitingIn runs a week of daily briefs, one after the other, and says which of the person's
// unanswered mails each one listed under Waiting on. answered says from which day on a mail has an
// answer, so the index no longer gives it.
func waitingIn(t *testing.T, after string, answered map[int64]int) [][]int64 {
	t.Helper()
	r := testRecipe(t, func(b *config.Brief) { b.Sections = config.Sections{"waiting-on": {"after": after}} })
	day := 24 * time.Hour
	first := testEnd.Add(-7 * day)
	sent := func(id int64, when time.Time) query.Loop {
		m := msg(id, 0, meWork, query.Address{Name: "Casey", Email: meWork}, "Made-up question", false)
		m.Date, m.To = when.UTC(), []query.Address{sam}
		return query.Loop{ThreadID: m.ThreadID, Subject: m.Subject, Message: m, With: m.To, Since: m.Date, MessageCount: 1}
	}
	// Made up: one mail sent a month before the week, one the day before it, one on its third day.
	all := []query.Loop{sent(80, first.Add(-30*day)), sent(81, first.Add(-day+time.Hour)), sent(82, first.Add(2*day+time.Hour))}
	var listed [][]int64
	for n := range 7 {
		w := Window{Start: first.Add(time.Duration(n) * day), End: first.Add(time.Duration(n+1) * day)}
		idx, mail := testMail()
		idx.clock, idx.needs, idx.waiting = w.End, nil, nil
		for _, l := range all {
			if since, ok := answered[l.Message.ID]; (!ok || n < since) && l.Since.Before(w.End) {
				idx.waiting = append(idx.waiting, l)
			}
		}
		b, err := Collect(context.Background(), Sources{Recipe: r, Index: idx, Mail: mail}, w)
		if err != nil {
			t.Fatal(err)
		}
		var ids []int64
		bl, _ := blockOf(b, recipe.WaitingOn)
		for _, e := range bl.entries {
			ids = append(ids, e.msg.sum.ID)
		}
		listed = append(listed, ids)
	}
	return listed
}

// With a wait of three days, each unanswered mail is listed once: in the brief whose day holds the
// moment its wait runs out. The mail from a month ago ran out before the week, and is never listed.
func TestWaitingOnListsEachMailOnce(t *testing.T) {
	got := waitingIn(t, "3d", nil)
	want := [][]int64{nil, nil, {81}, nil, nil, {82}, nil}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("listed day by day = %v, want %v", got, want)
	}
	// A longer wait moves the day.
	if got, want := waitingIn(t, "5d", nil), [][]int64{nil, nil, nil, nil, {81}, nil, nil}; !reflect.DeepEqual(got, want) {
		t.Errorf("with a five-day wait = %v, want %v", got, want)
	}
}

// With "until answered", every brief lists every unanswered mail, however old, until it has an answer.
func TestWaitingOnUntilAnswered(t *testing.T) {
	got := waitingIn(t, "until answered", map[int64]int{80: 4})
	want := [][]int64{{80, 81}, {80, 81}, {80, 81, 82}, {80, 81, 82}, {81, 82}, {81, 82}, {81, 82}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("listed day by day = %v, want %v", got, want)
	}
}
