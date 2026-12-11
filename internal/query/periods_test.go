package query

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/period"
)

// R-TIME-6: grouping by week and year uses the same zone and week start as a period.
func TestStatsByWeekAndYear(t *testing.T) {
	mb := newMailbox(t)
	for _, start := range []time.Weekday{time.Sunday, time.Monday, time.Saturday} {
		e := mb.engine(Options{Calendar: period.Calendar{WeekStart: start, WorkDays: period.MonToFri}})
		weeks, err := e.Stats(ctx, "week", Range{})
		if err != nil {
			t.Fatal(err)
		}
		total := 0
		for i, r := range weeks {
			total += r.Count
			first, err := time.ParseInLocation("2006-01-02", r.Key, time.UTC)
			if err != nil {
				t.Fatalf("a week's key should be its first day, got %q", r.Key)
			}
			if first.Weekday() != start {
				t.Errorf("week %s starts on a %s, want %s", r.Key, first.Weekday(), start)
			}
			if i > 0 && weeks[i-1].Key >= r.Key {
				t.Errorf("weeks out of order: %s before %s", weeks[i-1].Key, r.Key)
			}
		}
		if total != mb.total {
			t.Errorf("weeks starting %s add up to %d, the mailbox has %d", start, total, mb.total)
		}
	}

	years, err := mb.engine(Options{}).Stats(ctx, "year", Range{})
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, r := range years {
		total += r.Count
	}
	if total != mb.total || years[0].Key != "2024" || years[len(years)-1].Key != "2026" {
		t.Errorf("years = %+v (total %d, want %d)", years, total, mb.total)
	}
}

// The search tool takes a period, and it means what the same period means everywhere else.
func TestSearchToolTakesAPeriod(t *testing.T) {
	mb := newMailbox(t)
	e := mb.engine(Options{ResultLimit: 1000, Calendar: period.Default()})
	ids := func(args string) map[int64]bool {
		t.Helper()
		got, err := e.Call(ctx, "search", json.RawMessage(args))
		if err != nil {
			t.Fatalf("search %s: %v", args, err)
		}
		out := map[int64]bool{}
		for _, m := range got.([]MessageSummary) {
			out[m.ID] = true
		}
		return out
	}
	p, err := period.Parse("last week", fixedNow, period.Default())
	if err != nil {
		t.Fatal(err)
	}
	byWhen := ids(`{"filters": {"when": "last week"}}`)
	byDates := ids(`{"filters": {"since": "` + p.Start.Format(time.RFC3339) + `", "until": "` + p.End.Format(time.RFC3339) + `"}}`)
	if len(byWhen) == 0 || len(byWhen) != len(byDates) {
		t.Fatalf("when found %d messages, the same dates found %d", len(byWhen), len(byDates))
	}
	for id := range byDates {
		if !byWhen[id] {
			t.Errorf("message %d is in last week by dates but not by when", id)
		}
	}

	for args, want := range map[string]string{
		`{"filters": {"when": "lats week"}}`:                 "is not a period",
		`{"filters": {"when": "last week", "since": "7d"}}`:  "when or since",
		`{"filters": {"when": "this month", "until": "1d"}}`: "when or since",
	} {
		_, err := e.Call(ctx, "search", json.RawMessage(args))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("search %s: error %v, want one saying %q", args, err, want)
		}
	}
}

func TestStatsToolGroupsByWeekAndYear(t *testing.T) {
	e := newMailbox(t).engine(Options{})
	for _, by := range []string{"week", "year"} {
		if _, err := e.Call(ctx, "stats", json.RawMessage(`{"group_by": "`+by+`"}`)); err != nil {
			t.Errorf("stats by %s: %v", by, err)
		}
	}
	var schema map[string]any
	for _, spec := range e.Tools() {
		if spec.Name == "stats" {
			if err := json.Unmarshal(spec.InputSchema, &schema); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !strings.Contains(mustJSON(t, schema), `"week"`) || !strings.Contains(mustJSON(t, schema), `"year"`) {
		t.Error("the stats tool's schema should offer week and year")
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
