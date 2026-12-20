package recipe

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/config"
)

func brief(change func(b *config.Brief)) config.Brief {
	b := config.Default().Brief
	if change != nil {
		change(&b)
	}
	return b
}

func names(r Recipe) []string {
	out := make([]string, len(r.Sections))
	for i, s := range r.Sections {
		out[i] = s.Name
	}
	return out
}

// The catalog is the design's table: these names, in this order, with these options.
func TestCatalogMatchesDesign(t *testing.T) {
	want := []struct {
		name, heading, def string
		options            []string
	}{
		{"at-a-glance", "At a glance", "on", nil},
		{"needs-you", "Needs you", "on", []string{"vip", "include_cc"}},
		{"deadlines", "Dates and deadlines", "on", []string{"horizon"}},
		{"calendar", "Calendar", "on", nil},
		{"waiting-on", "Waiting on", "on", []string{"after"}},
		{"money", "Money", "on", []string{"min_amount", "totals"}},
		{"subscriptions", "Subscriptions", "on", []string{"renewals_within"}},
		{"threads", "Threads that moved", "on", []string{"max"}},
		{"people", "New people", "on", []string{"domains"}},
		{"travel", "Travel", "on", nil},
		{"deliveries", "Deliveries", "on", nil},
		{"attachments", "Attachments", "on", []string{"types"}},
		{"newsletters", "Newsletters", "on, as headlines", []string{"mode"}},
		{"code", "Code", "on", nil},
		{"security", "Security", "on", nil},
		{"unsubscribe", "Unsubscribe", "on", nil},
		{"no-unsubscribe", "Can't unsubscribe", "on", nil},
		{"suggested-replies", "Suggested replies", "coming later", []string{"tone"}},
		{"heads-up", "Heads-up", "always on", nil},
	}
	got := Sections()
	if len(got) != len(want) {
		t.Fatalf("the catalog has %d sections, want %d", len(got), len(want))
	}
	for i, w := range want {
		g := got[i]
		var opts []string
		for _, o := range g.Options {
			opts = append(opts, o.Name)
			if o.Type == "" || o.About == "" {
				t.Errorf("%s.%s needs a type and a description", g.Name, o.Name)
			}
		}
		if g.Name != w.name || g.Heading != w.heading || g.Default != w.def || !reflect.DeepEqual(opts, w.options) {
			t.Errorf("section %d = %s %q %q %v, want %s %q %q %v", i, g.Name, g.Heading, g.Default, opts, w.name, w.heading, w.def, w.options)
		}
		if g.Shows == "" {
			t.Errorf("%s does not say what it shows", g.Name)
		}
		if g.CanSkip == (g.Name == HeadsUp) {
			t.Errorf("%s: can_skip = %v", g.Name, g.CanSkip)
		}
		if g.Available == (g.Name == SuggestedReplies) {
			t.Errorf("%s: available = %v", g.Name, g.Available)
		}
	}
	if !reflect.DeepEqual(Names()[:3], []string{"at-a-glance", "needs-you", "deadlines"}) {
		t.Errorf("Names() = %v", Names())
	}

	// The catalog is plain data with json tags, for `sully brief sections --json`.
	raw, err := json.Marshal(got[1])
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"name":"needs-you"`, `"heading":"Needs you"`, `"shows":`, `"options":[{"name":"vip","type":"list"`, `"default":"on"`, `"can_skip":true`, `"written_by":"model"`} {
		if !strings.Contains(string(raw), key) {
			t.Errorf("the JSON of a section should hold %s:\n%s", key, raw)
		}
	}
	// A caller that changes what Sections returned does not change the catalog.
	got[12].Options[0].Allowed[0] = "changed"
	if Sections()[12].Options[0].Allowed[0] != ModeHeadlines {
		t.Error("Sections() must return a copy")
	}
}

// A fresh install turns every section on, in the built-in order, at the standard length.
func TestDefaultRecipe(t *testing.T) {
	r, err := FromConfig(brief(nil))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"at-a-glance", "needs-you", "deadlines", "calendar", "waiting-on", "money", "subscriptions", "threads", "people",
		"travel", "deliveries", "attachments", "newsletters", "code", "security", "unsubscribe", "no-unsubscribe", "heads-up"}
	if !reflect.DeepEqual(names(r), want) {
		t.Errorf("sections = %v\nwant       %v", names(r), want)
	}
	if r.Length != "standard" || r.Lines != 60 {
		t.Errorf("length = %s, %d lines; want standard, 60 (about one and a half screens of 40 lines)", r.Length, r.Lines)
	}
	if r.Has(SuggestedReplies) {
		t.Error("suggested-replies has not shipped and must not be in a recipe")
	}
	needs, _ := r.Section(NeedsYou)
	if needs.Show != 5 || needs.Write != 10 || needs.WrittenBy != ByModel || needs.Bool("include_cc") || len(needs.List("vip")) != 0 {
		t.Errorf("needs-you = %+v", needs)
	}
	for name, want := range map[string]time.Duration{Deadlines: 14 * 24 * time.Hour, WaitingOn: 3 * 24 * time.Hour, Subscriptions: 14 * 24 * time.Hour} {
		s, _ := r.Section(name)
		key := map[string]string{Deadlines: "horizon", WaitingOn: "after", Subscriptions: "renewals_within"}[name]
		if got := s.Duration(key); got != want {
			t.Errorf("%s.%s = %s, want %s", name, key, got, want)
		}
	}
	money, _ := r.Section(Money)
	if !money.Bool("totals") || money.Number("min_amount") != 0 || money.WrittenBy != BySully || money.Show != 5 {
		t.Errorf("money = %+v", money)
	}
	// The lists sully writes line by line fold like the model's.
	for _, name := range []string{Money, Attachments, Newsletters, Code, Unsubscribe} {
		if s, _ := r.Section(name); s.WrittenBy != BySully || s.Show != 5 || s.Write != 10 {
			t.Errorf("%s = %+v", name, s)
		}
	}
	news, _ := r.Section(Newsletters)
	if news.Text("mode") != ModeHeadlines {
		t.Errorf("newsletters = %+v", news)
	}
	for _, name := range []string{HeadsUp} {
		if s, _ := r.Section(name); s.WrittenBy != BySully || s.Limited() {
			t.Errorf("%s must be written by sully: %+v", name, s)
		}
	}
	var model []string
	for _, s := range r.ModelSections() {
		model = append(model, s.Name)
	}
	if len(model) != 10 || model[0] != AtAGlance || model[9] != Security {
		t.Errorf("the model writes %v", model)
	}
}

func TestLength(t *testing.T) {
	for length, want := range map[string][3]int{"short": {30, 3, 6}, "standard": {60, 5, 10}, "detailed": {120, 10, 20}} {
		r, err := FromConfig(brief(func(b *config.Brief) { b.Length = length }))
		if err != nil {
			t.Fatal(err)
		}
		s, _ := r.Section(Threads)
		if got := [3]int{r.Lines, s.Show, s.Write}; got != want {
			t.Errorf("%s: lines, show, write = %v, want %v", length, got, want)
		}
		// A view the person put in the brief folds like the lists sully writes.
		if got := [2]int{r.ViewShow, r.ViewWrite}; got != [2]int{want[1], want[2]} {
			t.Errorf("%s: a view section shows %d and keeps %d, want %d and %d", length, got[0], got[1], want[1], want[2])
		}
	}
	if _, err := FromConfig(brief(func(b *config.Brief) { b.Length = "epic" })); err == nil || !strings.Contains(err.Error(), "brief.length") {
		t.Errorf("an unknown length must be refused, got %v", err)
	}
}

// A weekly or monthly brief shows as many items as the daily one before its folds, and lets the model
// write more under them. Sections sully writes, and the person's own max, are left as they are.
func TestForRhythm(t *testing.T) {
	r, err := FromConfig(brief(nil))
	if err != nil {
		t.Fatal(err)
	}
	for rhythm, times := range map[string]int{config.RhythmWeekly: 2, config.RhythmMonthly: 3, config.RhythmYearly: 1} {
		got := r.ForRhythm(rhythm)
		for i, s := range got.Sections {
			was := r.Sections[i]
			want := was.Write
			if s.WrittenBy == ByModel {
				want = was.Write * times
			}
			wantLines := r.Lines
			if times > 1 {
				wantLines = 0
			}
			if s.Show != was.Show || s.Write != want || got.Lines != wantLines {
				t.Errorf("%s %s: show %d write %d, want show %d write %d", rhythm, s.Name, s.Show, s.Write, was.Show, want)
			}
		}
	}
	if s, _ := r.Section(Threads); s.Write != 10 {
		t.Errorf("ForRhythm changed the daily recipe: threads write %d", s.Write)
	}
	mine, err := FromConfig(brief(func(b *config.Brief) { b.Sections = config.Sections{Threads: {"max": int64(4)}} }))
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := mine.ForRhythm(config.RhythmMonthly).Section(Threads); s.Write != 4 {
		t.Errorf("the person's own max must hold in a monthly brief: write %d", s.Write)
	}
}

func TestSkipAndOrder(t *testing.T) {
	cases := []struct {
		name  string
		skip  []string
		order []string
		want  []string
		err   string
	}{
		{name: "skip leaves sections out",
			skip: []string{"travel", "deliveries", "attachments", "security", "people", "subscriptions", "money", "waiting-on"},
			want: []string{"at-a-glance", "needs-you", "deadlines", "calendar", "threads", "newsletters", "code", "unsubscribe", "no-unsubscribe", "heads-up"}},
		{name: "listed sections come first, the rest keep their order",
			order: []string{"money", "needs-you"},
			want: []string{"at-a-glance", "money", "needs-you", "deadlines", "calendar", "waiting-on", "subscriptions", "threads", "people",
				"travel", "deliveries", "attachments", "newsletters", "code", "security", "unsubscribe", "no-unsubscribe", "heads-up"}},
		{name: "at-a-glance and heads-up keep their places",
			order: []string{"security", "at-a-glance", "heads-up"},
			skip:  []string{"needs-you", "deadlines", "calendar", "waiting-on", "money", "subscriptions", "threads", "people", "travel", "deliveries", "attachments", "code", "unsubscribe", "no-unsubscribe"},
			want:  []string{"at-a-glance", "security", "newsletters", "heads-up"}},
		{name: "a skipped section may still be in the order",
			order: []string{"travel", "money"}, skip: []string{"travel", "at-a-glance"},
			want: []string{"money", "needs-you", "deadlines", "calendar", "waiting-on", "subscriptions", "threads", "people",
				"deliveries", "attachments", "newsletters", "code", "security", "unsubscribe", "no-unsubscribe", "heads-up"}},
		{name: "skipping the one that has not shipped is harmless",
			skip: []string{"suggested-replies", "travel"},
			want: []string{"at-a-glance", "needs-you", "deadlines", "calendar", "waiting-on", "money", "subscriptions", "threads", "people",
				"deliveries", "attachments", "newsletters", "code", "security", "unsubscribe", "no-unsubscribe", "heads-up"}},
		{name: "unknown name in skip", skip: []string{"pets"}, err: `brief.skip has "pets"`},
		{name: "heads-up in skip", skip: []string{"heads-up"}, err: "brief.skip can't include heads-up"},
		{name: "twice in skip", skip: []string{"money", "money"}, err: `brief.skip lists "money" twice`},
		{name: "unknown name in order", order: []string{"money", "weather"}, err: `brief.order has "weather"`},
		{name: "twice in order", order: []string{"money", "travel", "money"}, err: `brief.order lists "money" twice`},
		{name: "not shipped in order", order: []string{"suggested-replies"}, err: "coming later"},
		{name: "heads-up in the middle", order: []string{"heads-up", "money"}, err: "always comes last"},
		// The settings file drops "filed" as it loads (package config); `sully config set` can still
		// hand it over, and then it is refused in plain words.
		{name: "filed in skip", skip: []string{"filed"}, err: "Filed left the brief in 0.2.0"},
		{name: "filed in order", order: []string{"filed"}, err: "Filed left the brief in 0.2.0"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, err := FromConfig(brief(func(b *config.Brief) { b.Skip, b.Order = tc.skip, tc.order }))
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("error = %v, want it to mention %q", err, tc.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(names(r), tc.want) {
				t.Errorf("sections = %v\nwant       %v", names(r), tc.want)
			}
		})
	}
}

func TestOptions(t *testing.T) {
	type sec = config.Section
	cases := []struct {
		name     string
		sections config.Sections
		err      string
		check    func(t *testing.T, r Recipe)
	}{
		{name: "the design's recipe", sections: config.Sections{
			"needs-you":     sec{"vip": []string{"*@acme.example", "partner@example.com"}},
			"subscriptions": sec{"renewals_within": "14d"},
			"newsletters":   sec{"mode": "headlines"},
		}, check: func(t *testing.T, r Recipe) {
			s, _ := r.Section(NeedsYou)
			if !reflect.DeepEqual(s.List("vip"), []string{"*@acme.example", "partner@example.com"}) {
				t.Errorf("vip = %v", s.List("vip"))
			}
		}},
		{name: "every kind of value", sections: config.Sections{
			"needs-you":   sec{"vip": "boss@example.com", "include_cc": true},
			"deadlines":   sec{"horizon": "30d"},
			"waiting-on":  sec{"after": int64(0)},
			"money":       sec{"min_amount": int64(5), "totals": false},
			"threads":     sec{"max": int64(30)},
			"people":      sec{"domains": []any{"acme.example"}},
			"attachments": sec{"types": []string{"PDF", "image"}},
		}, check: func(t *testing.T, r Recipe) {
			needs, _ := r.Section(NeedsYou)
			deadlines, _ := r.Section(Deadlines)
			waiting, _ := r.Section(WaitingOn)
			money, _ := r.Section(Money)
			threads, _ := r.Section(Threads)
			people, _ := r.Section(People)
			files, _ := r.Section(Attachments)
			if !reflect.DeepEqual(needs.List("vip"), []string{"boss@example.com"}) || !needs.Bool("include_cc") {
				t.Errorf("needs-you = %+v", needs.Options)
			}
			if deadlines.Duration("horizon") != 30*24*time.Hour || waiting.Duration("after") != 0 || waiting.Text("after") != "0" {
				t.Errorf("durations: %v, %v", deadlines.Options, waiting.Options)
			}
			if money.Number("min_amount") != 5 || money.Bool("totals") {
				t.Errorf("money = %+v", money.Options)
			}
			if threads.Int("max") != 30 || threads.Show != 30 || threads.Write != 30 {
				t.Errorf("threads = %+v", threads)
			}
			if !reflect.DeepEqual(people.List("domains"), []string{"acme.example"}) || !reflect.DeepEqual(files.List("types"), []string{"pdf", "image"}) {
				t.Errorf("lists: %v, %v", people.Options, files.Options)
			}
		}},
		{name: "a small max is the limit everywhere", sections: config.Sections{"threads": sec{"max": int64(2)}},
			check: func(t *testing.T, r Recipe) {
				if s, _ := r.Section(Threads); s.Show != 2 || s.Write != 2 {
					t.Errorf("threads = %+v", s)
				}
			}},
		{name: "newsletters as a count is written by sully", sections: config.Sections{"newsletters": sec{"mode": "count"}},
			check: func(t *testing.T, r Recipe) {
				if s, ok := r.Section(Newsletters); !ok || s.WrittenBy != BySully {
					t.Errorf("newsletters = %+v, %v", s, ok)
				}
			}},
		{name: "newsletters off leaves the section out", sections: config.Sections{"newsletters": sec{"mode": "off"}},
			check: func(t *testing.T, r Recipe) {
				if r.Has(Newsletters) {
					t.Error("newsletters should be left out")
				}
			}},
		{name: "unknown section", sections: config.Sections{"pets": sec{"photos": true}}, err: `"pets" is not a section of the brief`},
		{name: "unknown option", sections: config.Sections{"money": sec{"limit": int64(3)}}, err: `brief.money has no option "limit": its options are min_amount, totals`},
		{name: "option on a section without any", sections: config.Sections{"travel": sec{"max": int64(3)}}, err: "this section has no options"},
		{name: "list given a number", sections: config.Sections{"needs-you": sec{"vip": int64(3)}}, err: "brief.needs-you.vip must be a list"},
		{name: "list with an empty entry", sections: config.Sections{"needs-you": sec{"vip": []string{" "}}}, err: "empty entry"},
		{name: "bool given text", sections: config.Sections{"needs-you": sec{"include_cc": "yes"}}, err: "brief.needs-you.include_cc must be true or false"},
		{name: "duration given a number", sections: config.Sections{"deadlines": sec{"horizon": int64(14)}}, err: "brief.deadlines.horizon must be a length of time"},
		{name: "duration that is not one", sections: config.Sections{"waiting-on": sec{"after": "later"}}, err: "brief.waiting-on.after"},
		{name: "negative amount", sections: config.Sections{"money": sec{"min_amount": -1.5}}, err: "brief.money.min_amount must be a number, 0 or more"},
		{name: "amount given text", sections: config.Sections{"money": sec{"min_amount": "five"}}, err: "brief.money.min_amount must be a number"},
		{name: "max that is not whole", sections: config.Sections{"threads": sec{"max": 2.5}}, err: "brief.threads.max must be a whole number"},
		{name: "mode that does not exist", sections: config.Sections{"newsletters": sec{"mode": "loud"}}, err: `brief.newsletters.mode must be one of headlines, count, off, got "loud"`},
		{name: "attachment kind that does not exist", sections: config.Sections{"attachments": sec{"types": []string{"pdf", "hologram"}}}, err: `"hologram", which is not one of pdf, image`},
		{name: "turning on what has not shipped", sections: config.Sections{"suggested-replies": sec{"tone": "warm"}}, err: "coming later and can't be turned on"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, err := FromConfig(brief(func(b *config.Brief) { b.Sections = tc.sections }))
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("error = %v, want it to mention %q", err, tc.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			tc.check(t, r)
		})
	}
}

// The recipe is saved with each brief. It is settings only, one line, and reads the same every time.
func TestJSON(t *testing.T) {
	r, err := FromConfig(brief(func(b *config.Brief) {
		b.Skip = []string{"travel"}
		b.Sections = config.Sections{"needs-you": config.Section{"vip": []string{"*@acme.example"}}}
	}))
	if err != nil {
		t.Fatal(err)
	}
	text := r.JSON()
	if text != r.JSON() || strings.Contains(text, "\n") {
		t.Errorf("JSON() must be one stable line:\n%s", text)
	}
	var back Recipe
	if err := json.Unmarshal([]byte(text), &back); err != nil {
		t.Fatalf("JSON() is not JSON: %v\n%s", err, text)
	}
	if back.Length != "standard" || back.Has(Travel) || !back.Has(HeadsUp) || len(back.Sections) != len(r.Sections) {
		t.Errorf("the recipe did not survive: %s", text)
	}
	for _, want := range []string{`"name":"needs-you"`, `"vip":["*@acme.example"]`, `"length":"standard"`, `"lines":60`} {
		if !strings.Contains(text, want) {
			t.Errorf("JSON() should hold %s:\n%s", want, text)
		}
	}
}

func TestHeadings(t *testing.T) {
	if got := Heading("Needs you", 3); got != "Needs you (3)" {
		t.Errorf("Heading = %q", got)
	}
	if got := Heading("Needs you", 0); got != "Needs you" {
		t.Errorf("Heading with nothing to count = %q", got)
	}
	for in, want := range map[string]string{
		"Needs you":               "Needs you",
		"Needs you (3)":           "Needs you",
		"**Needs you (12):**":     "Needs you",
		" Dates and deadlines : ": "Dates and deadlines",
		"Threads  that moved(4)":  "Threads that moved",
		"Money (USD)":             "Money (USD)",
	} {
		if got := BareHeading(in); got != want {
			t.Errorf("BareHeading(%q) = %q, want %q", in, got, want)
		}
	}
	r, _ := FromConfig(brief(func(b *config.Brief) { b.Skip = []string{"money"} }))
	if s, ok := r.ByHeading("## needs YOU (2)"[3:]); !ok || s.Name != NeedsYou {
		t.Errorf("ByHeading = %+v, %v", s, ok)
	}
	if _, ok := r.ByHeading("Money"); ok {
		t.Error("a skipped section has no heading in the recipe")
	}
	if _, ok := r.ByHeading("Summary"); ok {
		t.Error("an invented heading belongs to no section")
	}
}

func TestOnly(t *testing.T) {
	r, _ := FromConfig(brief(nil))
	part := r.Only(Security, NeedsYou, "pets")
	if !reflect.DeepEqual(names(part), []string{"needs-you", "security"}) || part.Lines != r.Lines {
		t.Errorf("Only = %v", names(part))
	}
}
