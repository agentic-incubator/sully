package view

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

// blocks decodes settings text the way the settings file is read, and returns its [[view]] blocks.
func blocks(t *testing.T, text string) []map[string]any {
	t.Helper()
	var file struct {
		View []map[string]any `toml:"view"`
	}
	if _, err := toml.Decode(text, &file); err != nil {
		t.Fatalf("decode %q: %v", text, err)
	}
	return file.View
}

func load(t *testing.T, text string, curated ...string) *Set {
	t.Helper()
	return Load(Source{
		Own:     blocks(t, text),
		Curated: blocks(t, strings.Join(curated, "\n")),
		Lists:   map[string][]string{"vip": {"boss@example.com"}},
	})
}

// Every row of "When a view is wrong" in the view settings reference, word for word.
func TestEveryProblemIsSaidInPlainWords(t *testing.T) {
	curated := "[[view]]\nname = \"receipts\"\nkind = \"receipt\"\n"
	cases := []struct {
		settings string
		want     string
	}{
		{"[[view]]\nname = \"school\"\nform = [\"*@school.example.org\"]\n",
			`view "school": "form" is not a setting. Did you mean "from"?`},
		{"[[view]]\nname = \"school\"\nfrom = \"*@school.example.org\"\nwhen = \"lats week\"\n",
			`view "school": "lats week" is not a period. Try "last week" or "2026-12".`},
		{"[[view]]\nname = \"money\"\nkind = \"bills\"\n",
			`view "money": "bills" is not a kind of mail. The kinds are: personal, bulk, receipt, security, travel, delivery, subscription, invitation, newsletter, promotion.`},
		{"[[view]]\nname = \"school\"\nfrom = \"a@example.org\"\n[[view]]\nname = \"School\"\nfrom = \"b@example.org\"\n",
			`Two views are called "school". Rename one.`},
		{"[[view]]\nname = \"money\"\nuse = \"statments\"\n",
			`view "money": there is no view called "statments".`},
		{"[[view]]\nname = \"a\"\nuse = \"b\"\n[[view]]\nname = \"b\"\nuse = \"a\"\n",
			`view "a" uses "b", and "b" uses "a".`},
		{"[[view]]\nname = \"vips\"\nfrom = [\"@vipp\"]\n",
			`view "vips": there is no list called "vipp" in [lists].`},
		{"[[view]]\nname = \"all\"\n",
			`view "all": this would show every message. Add a condition or a period.`},
		{"[[view]]\nname = \"receipts\"\nkind = \"receipt\"\nwhen = \"last month\"\n",
			`"receipts" is a curated view. Pick another name, or add it to views.skip first.`},
	}
	for _, c := range cases {
		s := load(t, c.settings, curated)
		if !slices.Contains(s.Problems, c.want) {
			t.Errorf("settings:\n%s\nproblems = %q\nwant %q", c.settings, s.Problems, c.want)
		}
	}
}

func TestMoreProblems(t *testing.T) {
	cases := map[string]string{
		"[[view]]\nfrom = \"a@example.org\"\n":                                                                            `A view is missing: every [[view]] needs a name, like name = "school".`,
		"[[view]]\nname = \"x\"\nfrom = \"a@example.org\"\ngroup_by = \"colour\"\n":                                       `view "x": group_by must be one of year, month, week, day, sender, company, list, none.`,
		"[[view]]\nname = \"x\"\nunread = \"yes\"\n":                                                                      `view "x": unread must be true or false, without quotes.`,
		"[[view]]\nname = \"x\"\nfrom = \"a@example.org\"\nlimit = 0\n":                                                   `view "x": limit must be a whole number of messages, like 20.`,
		"[[view]]\nname = \"x\"\nattachment_kind = \"movie\"\n":                                                           `view "x": "movie" is not a kind of file. The kinds are: pdf, image, document, spreadsheet, presentation, archive, calendar, audio, video.`,
		"[[view]]\nname = \"x\"\nfrom = \"a@example.org\"\n[view.except]\nsubjct = \"*menu*\"\n":                          `view "x": "subjct" is not a setting of [view.except]. Did you mean "subject"?`,
		"[[view]]\nname = \"x\"\nfrom = \"a@example.org\"\n[[view.any]]\nwhen = \"today\"\n":                              `view "x": "when" belongs to the view itself, not to [[view.any]]. Move it above [[view.any]].`,
		"[[view]]\nname = \"a\"\nuse = \"b\"\n[[view]]\nname = \"b\"\nuse = \"c\"\n[[view]]\nname = \"c\"\nuse = \"a\"\n": `view "a" uses "b", "b" uses "c", and "c" uses "a".`,
		"[[view]]\nname = \"a\"\nuse = \"a\"\n":                                                                           `view "a" uses "a".`,
		"[[view]]\nname = \"a\"\nuse = \"b\"\n[[view]]\nname = \"b\"\nkind = \"bills\"\n":                                 `view "a" uses "b", which has a problem, so it is left out too.`,
	}
	for settings, want := range cases {
		s := load(t, settings)
		if !slices.Contains(s.Problems, want) {
			t.Errorf("settings:\n%s\nproblems = %q\nwant %q", settings, s.Problems, want)
		}
	}
	// A circle is said once, not once for each view in it.
	s := load(t, "[[view]]\nname = \"b\"\nuse = \"a\"\n[[view]]\nname = \"a\"\nuse = \"b\"\n")
	if len(s.Problems) != 1 || s.Problems[0] != `view "a" uses "b", and "b" uses "a".` {
		t.Errorf("problems = %q", s.Problems)
	}
	if len(s.All()) != 0 {
		t.Errorf("views in a circle should be left out, got %v", s.Names())
	}
	// views.skip naming something that is not curated.
	s = Load(Source{Skip: []string{"recipts"}})
	if !slices.Contains(s.Problems, `views.skip names "recipts", which is not one of sully's curated views. `+"`sully view list`"+` shows them.`) {
		t.Errorf("problems = %q", s.Problems)
	}
}

// R-VIEW-6: a broken view is left out; the rest still work.
func TestABrokenViewDoesNotStopTheOthers(t *testing.T) {
	s := load(t, "[[view]]\nname = \"bad\"\nkind = \"bills\"\n[[view]]\nname = \"good\"\nfrom = \"@vip\"\n")
	if _, ok := s.Get("bad"); ok {
		t.Error("the broken view is still in the set")
	}
	r, err := s.Resolve("good")
	if err != nil {
		t.Fatal(err)
	}
	if !r.Match.Match(Facts{From: "boss@example.com"}) {
		t.Error("the good view does not work")
	}
}

// The curated set may be hidden one view at a time, and a person may then reuse the name.
func TestSkipAndReuseACuratedName(t *testing.T) {
	curated := blocks(t, "[[view]]\nname = \"receipts\"\nkind = \"receipt\"\n[[view]]\nname = \"travel\"\nkind = \"travel\"\n")
	s := Load(Source{Curated: curated, Skip: []string{"Receipts"},
		Own: blocks(t, "[[view]]\nname = \"receipts\"\nfrom = \"*@shop.example\"\n")})
	if len(s.Problems) != 0 {
		t.Fatalf("problems: %q", s.Problems)
	}
	v, ok := s.Get("receipts")
	if !ok || v.Curated {
		t.Errorf("receipts = %+v, want the person's own view", v)
	}
	if v, ok := s.Get("travel"); !ok || !v.Curated {
		t.Errorf("travel = %+v, want the curated view", v)
	}
}

// R-VIEW-10 and N10: every view block in the settings reference loads with no problem.
func TestTheReferenceExamplesLoad(t *testing.T) {
	doc, err := os.ReadFile("../../maintainers/product/views.md")
	if err != nil {
		t.Fatal(err)
	}
	fence := regexp.MustCompile("(?s)```toml\n(.*?)```")
	byName := map[string]map[string]any{}
	var order []string
	lists := map[string][]string{}
	for _, m := range fence.FindAllStringSubmatch(string(doc), -1) {
		var file struct {
			View  []map[string]any    `toml:"view"`
			Lists map[string][]string `toml:"lists"`
		}
		if _, err := toml.Decode(m[1], &file); err != nil {
			t.Fatalf("a block in views.md does not read as TOML: %v\n%s", err, m[1])
		}
		for name, entries := range file.Lists {
			lists[name] = append(lists[name], entries...)
		}
		for _, v := range file.View {
			name := v["name"].(string)
			if _, ok := byName[name]; !ok {
				order = append(order, name)
			}
			byName[name] = v // a later example of the same name replaces the earlier
		}
	}
	own := make([]map[string]any, 0, len(order))
	for _, name := range order {
		own = append(own, byName[name])
	}
	if len(own) < 40 {
		t.Fatalf("found only %d examples in views.md", len(own))
	}
	s := Load(Source{Own: own, Lists: lists})
	if len(s.Problems) > 0 {
		t.Errorf("the examples in views.md have problems:\n%s", strings.Join(s.Problems, "\n"))
	}
	for _, name := range order {
		if _, err := s.Resolve(name); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestConditionsCombine(t *testing.T) {
	s := load(t, `
[[view]]
name = "school"
from = ["*@school.example.org", "@vip"]
subject = ["*trip*", "*concert*"]

[view.except]
subject = ["*lunch menu*"]

[[view]]
name = "house move"
when = "2026-02-01..2026-06-30"

[[view.any]]
company = ["movers.example"]

[[view.any]]
subject = ["*lease*"]
`)
	if len(s.Problems) > 0 {
		t.Fatal(s.Problems)
	}
	school, _ := s.Resolve("school")
	for _, c := range []struct {
		f    Facts
		want bool
	}{
		{Facts{From: "office@school.example.org", Subject: "Winter concert"}, true},
		{Facts{From: "boss@example.com", Subject: "School trip forms"}, true},             // a list counts as from
		{Facts{From: "office@school.example.org", Subject: "Parents evening"}, false},     // both keys must hold
		{Facts{From: "office@school.example.org", Subject: "Trip lunch menu"}, false},     // except is taken away last
		{Facts{From: "office@school.example.org", Subject: "Concert", Sent: true}, false}, // received only, unless said
		{Facts{From: "someone@elsewhere.example", Subject: "Concert at school"}, false},
	} {
		if got := school.Match.Match(c.f); got != c.want {
			t.Errorf("school.Match(%+v) = %v, want %v", c.f, got, c.want)
		}
	}
	move, _ := s.Resolve("house move")
	for _, c := range []struct {
		f    Facts
		want bool
	}{
		{Facts{From: "crew@movers.example", FromDomain: "movers.example"}, true},
		{Facts{From: "crew@north.movers.example", FromDomain: "north.movers.example"}, true}, // a company covers its subdomains
		{Facts{From: "agent@lettings.example", FromDomain: "lettings.example", Subject: "Your lease"}, true},
		{Facts{From: "agent@lettings.example", FromDomain: "lettings.example", Subject: "Hello"}, false},
		{Facts{From: "x@notmovers.example", FromDomain: "notmovers.example"}, false},
	} {
		if got := move.Match.Match(c.f); got != c.want {
			t.Errorf("house move.Match(%+v) = %v, want %v", c.f, got, c.want)
		}
	}
	if move.When != "2026-02-01..2026-06-30" {
		t.Errorf("when = %q", move.When)
	}
}

// R-VIEW-4: a view builds on another. Its own keys narrow; its when and group_by replace.
func TestUse(t *testing.T) {
	s := load(t, `
[[view]]
name = "receipts"
kind = "receipt"
when = "this month"
group_by = "company"

[[view]]
name = "statements"
attachment_kind = "pdf"
attachment_name = ["*statement*"]

[[view]]
name = "receipts last month"
use = "receipts"
when = "last month"

[[view]]
name = "shop receipts"
use = "receipts"
company = ["shop.example"]

[[view]]
name = "money"
use = ["receipts", "statements"]
group_by = "month"

[[view]]
name = "with priya"
from = ["priya@example.com"]
direction = "both"

[[view]]
name = "priya with files"
use = "with priya"
has_attachment = true
`)
	if len(s.Problems) > 0 {
		t.Fatal(s.Problems)
	}
	last, _ := s.Resolve("receipts last month")
	if last.When != "last month" || last.GroupBy != "company" {
		t.Errorf("receipts last month: when %q, group_by %q", last.When, last.GroupBy)
	}
	receipt := Facts{From: "billing@shop.example", FromDomain: "shop.example", Kinds: []string{KindReceipt}}
	if !last.Match.Match(receipt) {
		t.Error("receipts last month should take a receipt")
	}
	shop, _ := s.Resolve("shop receipts")
	if !shop.Match.Match(receipt) || shop.Match.Match(Facts{FromDomain: "other.example", Kinds: []string{KindReceipt}}) {
		t.Error("shop receipts should narrow receipts to the shop")
	}
	money, _ := s.Resolve("money")
	statement := Facts{From: "bank@bank.example", Files: []File{{Name: "December statement.pdf", Kind: "pdf"}}}
	if !money.Match.Match(receipt) || !money.Match.Match(statement) || money.Match.Match(Facts{From: "a@b.example"}) {
		t.Error("money should take mail in either view it uses, and nothing else")
	}
	if money.When != "" || money.GroupBy != "month" {
		t.Errorf("a view that uses two views takes none of their settings: when %q", money.When)
	}
	priya, _ := s.Resolve("priya with files")
	sent := Facts{From: "dana@example.com", Sent: true, Files: []File{{Name: "a.pdf", Kind: "pdf"}}}
	if !priya.Match.Match(Facts{From: "priya@example.com", Files: []File{{Name: "a.pdf", Kind: "pdf"}}}) {
		t.Error("priya with files should take Priya's mail with a file")
	}
	if priya.Match.Match(sent) {
		t.Error("sent mail is not from priya, so it is not in the view")
	}
}

func TestEveryCondition(t *testing.T) {
	yes, no := true, false
	base := Facts{
		From: "lee@news.fabrikam.example", FromDomain: "news.fabrikam.example", To: []string{"dana+shop@example.com"},
		Subject: "Your order has shipped", ListID: "Fabrikam News <news.fabrikam.example>", Labels: []string{"Shopping"},
		Account: "dana@example.com", Provider: "gmail", FolderPath: "[Gmail]/All Mail", FolderRole: "all",
		Unread: true, Flagged: false, Answered: false, Files: []File{{Name: "label.pdf", Kind: "pdf"}},
		Kinds: []string{KindBulk, KindDelivery}, Open: "", Sender: []string{"new"},
	}
	cases := []struct {
		c    Conditions
		want bool
	}{
		{Conditions{From: []string{"*@*.fabrikam.example"}}, true},
		{Conditions{From: []string{"fabrikam.example"}}, true}, // a bare domain is anyone there
		{Conditions{From: []string{"lee@fabrikam.example"}}, false},
		{Conditions{To: []string{"dana+shop@example.com"}}, true},
		{Conditions{To: []string{"dana@example.com"}}, false},
		{Conditions{Company: []string{"fabrikam.example"}}, true},
		{Conditions{Company: []string{"brikam.example"}}, false},
		{Conditions{Subject: []string{"*SHIPPED*"}}, true},
		{Conditions{ListID: []string{"news.fabrikam.example"}}, true},
		{Conditions{ListID: []string{"*fabrikam*"}}, true},
		{Conditions{Label: []string{"shopping"}}, true},
		{Conditions{Account: []string{"gmail"}}, true},
		{Conditions{Account: []string{"outlook"}}, false},
		{Conditions{Account: []string{"dana@example.com"}}, true},
		{Conditions{Folder: []string{"archive"}}, true},
		{Conditions{Folder: []string{"inbox"}}, false},
		{Conditions{Folder: []string{"[Gmail]/*"}}, true},
		{Conditions{Kind: []string{KindReceipt, KindDelivery}}, true},
		{Conditions{Kind: []string{KindPersonal}}, false},
		{Conditions{Unread: &yes}, true},
		{Conditions{Flagged: &yes}, false},
		{Conditions{Answered: &no}, true},
		{Conditions{HasAttachment: &yes}, true},
		{Conditions{HasAttachment: &no}, false},
		{Conditions{AttachmentKind: []string{"image"}}, false},
		{Conditions{AttachmentKind: []string{"pdf"}}, true},
		{Conditions{AttachmentName: []string{"*label*"}}, true},
		{Conditions{Open: "waiting"}, false},
		{Conditions{Sender: "new"}, true},
		{Conditions{Sender: "answered"}, false},
		{Conditions{Direction: "sent"}, false},
		{Conditions{Direction: "both"}, true},
	}
	for _, c := range cases {
		if got := (cond{c.c}).match(base); got != c.want {
			t.Errorf("%+v matched = %v, want %v", c.c, got, c.want)
		}
	}
}

func TestNeeds(t *testing.T) {
	s := load(t, "[[view]]\nname = \"a\"\nfrom = \"x@example.com\"\n[[view]]\nname = \"b\"\nuse = \"a\"\n[view.except]\nlabel = \"Spam-ish\"\n[[view]]\nname = \"c\"\nopen = \"waiting\"\n")
	a, _ := s.Resolve("a")
	b, _ := s.Resolve("b")
	c, _ := s.Resolve("c")
	if a.Match.Needs() != (Needs{}) || b.Match.Needs() != (Needs{Labels: true}) || c.Match.Needs() != (Needs{Open: true}) {
		t.Errorf("needs: a %+v, b %+v, c %+v", a.Match.Needs(), b.Match.Needs(), c.Match.Needs())
	}
}

func TestOneOff(t *testing.T) {
	s := load(t, "")
	r, err := s.ResolveOneOff(View{Conditions: Conditions{From: []string{"@vip"}}})
	if err != nil {
		t.Fatal(err)
	}
	if !r.Match.Match(Facts{From: "boss@example.com"}) {
		t.Error("a one-off view should read lists too")
	}
	if _, err := s.ResolveOneOff(View{}); err == nil {
		t.Error("a one-off view with nothing in it should be refused")
	}
	if len(s.All()) != 0 {
		t.Error("a one-off view must not be kept")
	}
}

// Shipped lists, such as dev, and a person's own list of the same name add up.
func TestAListOfYourOwnAddsToAShippedOne(t *testing.T) {
	s := Load(Source{
		ShippedLists: map[string][]string{"dev": {"github.example"}},
		Lists:        map[string][]string{"dev": {"ci.internal.example"}},
		Own:          blocks(t, "[[view]]\nname = \"dev\"\ncompany = \"@dev\"\n"),
	})
	r, err := s.Resolve("dev")
	if err != nil {
		t.Fatal(err)
	}
	for domain, want := range map[string]bool{"github.example": true, "build.ci.internal.example": true, "other.example": false} {
		if got := r.Match.Match(Facts{From: "x@" + domain, FromDomain: domain}); got != want {
			t.Errorf("%s: %v, want %v", domain, got, want)
		}
	}
}

func TestDistance(t *testing.T) {
	for a, b := range map[string]string{"form": "from", "subjct": "subject", "gruop_by": "group_by"} {
		if near := nearest(a, Keys()); near != b {
			t.Errorf("nearest(%q) = %q, want %q", a, near, b)
		}
	}
	if near := nearest("colour", Keys()); near != "" {
		t.Errorf("nearest(colour) = %q, want nothing", near)
	}
}

// R-CUR-4: a view printed by `sully view show` reads back as the same view.
func TestFormatReadsBack(t *testing.T) {
	text := `
[[view]]
name = "dev: builds"
about = "Build results"
use = "developer notifications"
group_by = "list"
limit = 30
brief = true
unread = true

[view.except]
subject = ["*marketing*"]

[[view.any]]
to = ["ci_activity@noreply.code.example"]

[[view.any]]
subject = ["*run failed*", "*deployed*"]
`
	want, problems := Parse(blocks(t, text)[0])
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	out := Format(want)
	if !strings.HasPrefix(out, "[[view]]\nname ") {
		t.Errorf("name should come first:\n%s", out)
	}
	got, problems := Parse(blocks(t, out)[0])
	if len(problems) > 0 {
		t.Fatalf("%v\n%s", problems, out)
	}
	if Format(got) != out {
		t.Errorf("formatted twice differs:\n%s\n---\n%s", out, Format(got))
	}
	if got.Name != want.Name || got.When != want.When || len(got.Any) != 2 || got.Except == nil || !got.Brief || got.Limit != 30 || *got.Unread != true {
		t.Errorf("read back %+v", got)
	}
	// A block with a typing mistake keeps it, so nothing the person wrote is lost on save.
	raw := blocks(t, "[[view]]\nname = \"x\"\nform = \"a@example.com\"\n")[0]
	kept, err := FormatRaw(raw)
	if err != nil || !strings.Contains(kept, `form = "a@example.com"`) {
		t.Errorf("FormatRaw = %q, %v", kept, err)
	}
}
