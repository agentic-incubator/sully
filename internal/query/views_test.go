package query

import (
	"encoding/json"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/agentic-incubator/sully/internal/period"
	"github.com/agentic-incubator/sully/internal/view"
)

// views reads [[view]] blocks written as in the settings file.
func views(t *testing.T, text string) *view.Set {
	t.Helper()
	var file struct {
		View []map[string]any `toml:"view"`
	}
	if _, err := toml.Decode(text, &file); err != nil {
		t.Fatal(err)
	}
	s := view.Load(view.Source{Own: file.View, Lists: map[string][]string{"clients": {"*@acme.example", "priya@northwind.example"}}})
	if len(s.Problems) > 0 {
		t.Fatal(s.Problems)
	}
	return s
}

func run(t *testing.T, e *Engine, s *view.Set, name string, o ViewOptions) ViewResult {
	t.Helper()
	r, err := s.Resolve(name)
	if err != nil {
		t.Fatal(err)
	}
	res, err := e.RunView(ctx, r, o)
	if err != nil {
		t.Fatalf("view %s: %v", name, err)
	}
	assertMetadataOnly(t, "view "+name, res)
	return res
}

func idsOfView(res ViewResult) []int64 {
	var out []int64
	for _, g := range res.Groups {
		for _, m := range g.Messages {
			out = append(out, m.ID)
		}
	}
	slices.Sort(out)
	return out
}

func idsOf(messages []MessageSummary) []int64 {
	out := make([]int64, 0, len(messages))
	for _, m := range messages {
		out = append(out, m.ID)
	}
	slices.Sort(out)
	return out
}

// R-VIEW-2 and N12: a view gives the same messages as the same conditions run through search.
func TestAViewAgreesWithSearch(t *testing.T) {
	mb := newMailbox(t)
	e := mb.engine(Options{ResultLimit: 1000})
	s := views(t, `
[[view]]
name = "acme in the inbox"
from = "*@acme.example"
folder = "inbox"

[[view]]
name = "inbox last week"
folder = "inbox"
when = "last week"

[[view]]
name = "unread in the inbox this month"
folder = "inbox"
unread = true
when = "this month"

[[view]]
name = "files in the inbox"
folder = "inbox"
has_attachment = true
`)
	last, _ := period.Parse("last week", fixedNow, period.Default())
	month, _ := period.Parse("this month", fixedNow, period.Default())
	yes := true
	cases := map[string]Filters{
		"acme in the inbox":              {From: "*@acme.example", Folder: "inbox"},
		"inbox last week":                {Folder: "inbox", Since: last.Start, Until: last.End},
		"unread in the inbox this month": {Folder: "inbox", Unread: &yes, Since: month.Start, Until: month.End},
		"files in the inbox":             {Folder: "inbox", HasAttachment: &yes},
	}
	for name, filters := range cases {
		res := run(t, e, s, name, ViewOptions{Limit: 1000})
		found, err := e.Search(ctx, SearchRequest{Filters: filters, Limit: 1000})
		if err != nil {
			t.Fatal(err)
		}
		// Search also lists the person's own mail; a view leaves it out unless it says direction.
		found = slices.DeleteFunc(found, func(m MessageSummary) bool { return m.From.Email == meGmail || m.From.Email == meWork })
		got, want := idsOfView(res), idsOf(found)
		if len(want) == 0 {
			t.Errorf("%s: the comparison finds nothing, so it proves nothing", name)
		}
		if !slices.Equal(got, want) || res.Count != len(want) {
			t.Errorf("%s: view gives %d messages %v, search %d %v", name, res.Count, got, len(want), want)
		}
	}
}

// The kinds a view asks for are the ones the brief recognises, by the same rules.
func TestKindsAreTheBriefsKinds(t *testing.T) {
	mb := newMailbox(t)
	e := mb.engine(Options{ResultLimit: 1000, WindowLimit: 5000})
	start, end := fixedNow.Add(-400*day), fixedNow.Add(day)
	w, err := e.Window(ctx, start, end)
	if err != nil {
		t.Fatal(err)
	}
	s := views(t, `
[[view]]
name = "r"
kind = "receipt"
[[view]]
name = "s"
kind = "security"
[[view]]
name = "t"
kind = "travel"
[[view]]
name = "d"
kind = "delivery"
[[view]]
name = "p"
kind = "personal"
[[view]]
name = "b"
kind = "bulk"
`)
	when := start.Format("2006-01-02") + ".." + fixedNow.Format("2006-01-02")
	for name, list := range map[string]MessageList{"r": w.Receipts, "s": w.Security, "t": w.Travel, "d": w.Deliveries, "p": w.Personal, "b": w.Bulk} {
		res := run(t, e, s, name, ViewOptions{When: when, Limit: 1000})
		if res.Count != list.Count || !slices.Equal(idsOfView(res), idsOf(list.Messages)) {
			t.Errorf("kind %s: the view has %d messages, the brief's window %d", name, res.Count, list.Count)
		}
		if list.Count == 0 {
			t.Errorf("kind %s: the made-up mailbox has none, so this proves nothing", name)
		}
	}
}

// R-VIEW-7: a view reads no message text and asks no model.
func TestAViewReadsNoTextAndCallsNoModel(t *testing.T) {
	mb := newMailbox(t)
	embedder := &topicEmbedder{}
	e := mb.engine(Options{Embedder: embedder, ResultLimit: 1000})
	s := views(t, `
[[view]]
name = "everything this year"
when = "this year"
group_by = "month"

[[view]]
name = "kinds"
kind = ["receipt", "subscription", "invitation", "personal"]
open = "needs-you"
sender = "answered"
to = ["@clients"]
label = "*"
has_attachment = true
`)
	for _, name := range []string{"everything this year", "kinds"} {
		run(t, e, s, name, ViewOptions{})
	}
	if embedder.calls != 0 {
		t.Errorf("showing a view asked the embedding model %d times", embedder.calls)
	}
}

func TestGroupsSortAndLimit(t *testing.T) {
	mb := newMailbox(t)
	e := mb.engine(Options{Calendar: period.Calendar{WeekStart: time.Sunday, WorkDays: period.MonToFri}})
	s := views(t, `
[[view]]
name = "this year by week"
when = "this year"
group_by = "week"
limit = 2

[[view]]
name = "by sender"
when = "last 30d"
group_by = "sender"

[[view]]
name = "by company"
when = "last 30d"
group_by = "company"
`)
	res := run(t, e, s, "this year by week", ViewOptions{})
	if res.Period == nil || res.Period.Label != "2026" || res.GroupBy != "week" || len(res.Groups) < 3 {
		t.Fatalf("result = %+v", res)
	}
	total := 0
	for i, g := range res.Groups {
		total += g.Count
		first, err := time.Parse("2006-01-02", g.Key)
		if err != nil || first.Weekday() != time.Sunday || !strings.HasPrefix(g.Label, "week of ") {
			t.Errorf("group %q %q is not a week starting on Sunday", g.Key, g.Label)
		}
		if i > 0 && res.Groups[i-1].Key <= g.Key {
			t.Errorf("newest first: %s came before %s", res.Groups[i-1].Key, g.Key)
		}
		if len(g.Messages) > 2 || g.More != g.Count-len(g.Messages) {
			t.Errorf("group %s shows %d of %d with %d more", g.Key, len(g.Messages), g.Count, g.More)
		}
	}
	if total != res.Count {
		t.Errorf("groups add up to %d, count is %d", total, res.Count)
	}
	oldest := run(t, e, s, "this year by week", ViewOptions{Sort: "oldest", Limit: 1000})
	if oldest.Groups[0].Key > oldest.Groups[len(oldest.Groups)-1].Key {
		t.Error("oldest first should put the first week first")
	}
	m := oldest.Groups[0].Messages
	if !sort.SliceIsSorted(m, func(i, j int) bool { return m[i].Date.Before(m[j].Date) }) {
		t.Error("oldest first should sort messages oldest first")
	}

	senders := run(t, e, s, "by sender", ViewOptions{Limit: 1000})
	for i := 1; i < len(senders.Groups); i++ {
		if senders.Groups[i-1].Count < senders.Groups[i].Count {
			t.Errorf("senders should come largest first: %d before %d", senders.Groups[i-1].Count, senders.Groups[i].Count)
		}
	}
	for _, g := range senders.Groups {
		for _, msg := range g.Messages {
			if msg.From.Email != g.Key {
				t.Errorf("group %s holds mail from %s", g.Key, msg.From.Email)
			}
		}
	}
	companies := run(t, e, s, "by company", ViewOptions{Limit: 1000})
	for _, g := range companies.Groups {
		if g.Key == "" || strings.Contains(g.Key, "@") {
			t.Errorf("a company group is named %q", g.Key)
		}
	}
	// Another period and grouping, just this once.
	once := run(t, e, s, "by sender", ViewOptions{When: "today", GroupBy: "none"})
	if once.Period.Label != "today" || len(once.Groups) != 1 || once.Groups[0].Label != "all" {
		t.Errorf("a one-time change = %+v", once)
	}
	if _, err := e.RunView(ctx, mustResolve(t, s, "by sender"), ViewOptions{GroupBy: "colour"}); err == nil {
		t.Error("an unknown grouping should be refused")
	}
	if _, err := e.RunView(ctx, mustResolve(t, s, "by sender"), ViewOptions{When: "lats week"}); err == nil || !strings.Contains(err.Error(), "is not a period") {
		t.Errorf("a period sully cannot read: %v", err)
	}
}

func mustResolve(t *testing.T, s *view.Set, name string) view.Resolved {
	t.Helper()
	r, err := s.Resolve(name)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// Trash, junk and drafts are never in a view; sent mail is only there when the view asks.
func TestWhatAViewNeverShows(t *testing.T) {
	mb := newMailbox(t)
	e := mb.engine(Options{})
	s := views(t, `
[[view]]
name = "everything"
when = "2000-01-01..2100-01-01"
direction = "both"

[[view]]
name = "sent"
direction = "sent"
`)
	r, err := s.ResolveOneOff(view.View{Conditions: view.Conditions{Direction: "both"}, When: "last 100w"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := e.RunView(ctx, r, ViewOptions{Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range res.Groups {
		for _, m := range g.Messages {
			if strings.Contains(m.Folder, "Trash") || strings.Contains(m.Folder, "Drafts") {
				t.Errorf("message %d in %s is in a view", m.ID, m.Folder)
			}
		}
	}
	sent := run(t, e, s, "sent", ViewOptions{Limit: 1000})
	if sent.Count == 0 {
		t.Fatal("the made-up mailbox has sent mail; the sent view found none")
	}
	for _, m := range sent.Groups[0].Messages {
		if m.From.Email != meGmail && m.From.Email != meWork {
			t.Errorf("the sent view holds mail from %s", m.From.Email)
		}
	}
	_ = s
}

// R-AGENT-4: list_views and run_view give an agent what `sully view` gives a person.
func TestTheViewTools(t *testing.T) {
	mb := newMailbox(t)
	s := views(t, `
[[view]]
name = "acme"
about = "Everything from Acme"
from = "*@acme.example"
`)
	e := mb.engine(Options{Views: s, ResultLimit: 5})
	got, err := e.Call(ctx, "list_views", json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if list := got.(ViewList); len(list.Views) != 1 || list.Views[0] != (ViewListEntry{Name: "acme", About: "Everything from Acme"}) {
		t.Errorf("list_views = %+v", list)
	}

	// By name, and as a one-off with the same condition: the same mail as RunView.
	want := run(t, e, s, "acme", ViewOptions{Limit: 5})
	for _, args := range []string{`{"name": "acme"}`, `{"from": "*@acme.example"}`, `{"from": ["*@acme.example"], "limit": 500}`} {
		got, err := e.Call(ctx, "run_view", json.RawMessage(args))
		if err != nil {
			t.Fatalf("run_view %s: %v", args, err)
		}
		res := got.(ViewResult)
		if !slices.Equal(idsOfView(res), idsOfView(want)) || res.Count != want.Count {
			t.Errorf("run_view %s gives %v, the view %v", args, idsOfView(res), idsOfView(want))
		}
		for _, g := range res.Groups {
			if len(g.Messages) > 5 {
				t.Errorf("run_view %s shows %d messages in a group, over the tools' limit of 5", args, len(g.Messages))
			}
		}
	}
	for args, says := range map[string]string{
		`{}`: "give a view's name",
		`{"name": "acme", "from": "x@y.example"}`:         "not both",
		`{"name": "acmee"}`:                               `There is no view called "acmee"`,
		`{"from": "*@acme.example", "when": "lats week"}`: `"lats week" is not a period`,
		`{"kind": "bills"}`:                               `"bills" is not a kind of mail`,
		`{"from": 7}`:                                     "one pattern in quotes",
	} {
		if _, err := e.Call(ctx, "run_view", json.RawMessage(args)); err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("run_view %s: %v, want it to say %q", args, err, says)
		}
	}
}

// A view in the brief covers the brief's span exactly (R-VIEW-8): from its start, included, up to its
// end, not included, whatever the view's own when says. Its mail comes in one list, newest first.
func TestAViewOverTheBriefsSpan(t *testing.T) {
	mb := newMailbox(t)
	e := mb.engine(Options{})
	s := views(t, "[[view]]\nname = \"all mail\"\nwhen = \"last 30d\"\ngroup_by = \"sender\"\n")
	since, until := ago(day), ago(2*time.Hour)
	res := run(t, e, s, "all mail", ViewOptions{Span: Range{Since: since, Until: until}, GroupBy: view.GroupNone})
	window, err := e.Window(ctx, since, until)
	if err != nil {
		t.Fatal(err)
	}
	want := idsOf(slices.Concat(window.Personal.Messages, window.Bulk.Messages, window.Sent.Messages))
	if got := idsOfView(res); !slices.Equal(got, want) || res.Count != window.Total || res.Count == 0 {
		t.Errorf("the view over the span has %d: %v; the window has %d: %v", res.Count, got, window.Total, want)
	}
	if len(res.Groups) != 1 || res.Period == nil || !res.Period.Start.Equal(since) || !res.Period.End.Equal(until) {
		t.Errorf("groups = %d, period = %+v; want one list over the span", len(res.Groups), res.Period)
	}
}
