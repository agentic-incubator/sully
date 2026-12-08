package render

import (
	"reflect"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	md := "# Title\nsummary line\nsecond line\n\n## Needs you (2)\n- **Dana**: one\n  more about one\n  - nested\n* two\n\n" +
		"1. first\n2) second\n\n### Sub\ntext\n\n| A | B |\n|---|--:|\n| x | 1 |\nafter\n"
	got := Parse(md)
	want := []Block{
		{Kind: KindH1, Text: "Title"},
		{Kind: KindPara, Text: "summary line second line"},
		{Kind: KindH2, Text: "Needs you (2)"},
		{Kind: KindBullet, Text: "**Dana**: one", Detail: []string{"more about one"}},
		{Kind: KindBullet, Text: "nested", Level: 1},
		{Kind: KindBullet, Text: "two"},
		{Kind: KindNumber, Text: "first"},
		{Kind: KindNumber, Text: "second"},
		{Kind: KindH3, Text: "Sub"},
		{Kind: KindPara, Text: "text"},
		{Kind: KindTable, Header: []string{"A", "B"}, Align: []string{AlignNone, AlignRight}, Rows: [][]string{{"x", "1"}}},
		{Kind: KindPara, Text: "after"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got:\n%#v\nwant:\n%#v", got, want)
	}
	if got := Parse("  indented text that follows nothing\n"); len(got) != 1 || got[0].Kind != KindPara {
		t.Errorf("an indented line with no list above it is a paragraph: %#v", got)
	}
	if got := Parse("- item\n\n  not detail\n"); len(got) != 2 || len(got[0].Detail) != 0 {
		t.Errorf("an empty line ends the item: %#v", got)
	}
}

func TestInline(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"bold, italics, code", "**Dana** said *soon* and _later_ in `a<b>`", "<strong>Dana</strong> said <em>soon</em> and <em>later</em> in <code>a&lt;b&gt;</code>"},
		{"markup is escaped", `<script>alert("x")</script> & <img src=x onerror=y>`, "&lt;script&gt;alert(&#34;x&#34;)&lt;/script&gt; &amp; &lt;img src=x onerror=y&gt;"},
		{"a web link", "[open](https://example.com/a?b=1&c=2)", `<a href="https://example.com/a?b=1&amp;c=2">open</a>`},
		{"a link to a message in the mail program", "[open](message://%3Cid-1@example.org%3E) [open](mid:id-1@example.org)",
			`<a href="message://%3Cid-1@example.org%3E">open</a> <a href="mid:id-1@example.org">open</a>`},
		{"a mail to write", "[write](mailto:dana@example.org)", `<a href="mailto:dana@example.org">write</a>`},
		{"any other address is shown as its words", "[run](javascript:alert) [file](file:///etc/hosts) [app](sully://x) [data](data:text/html,x) [rel](brief.html#money) [x](//evil.example/a)",
			"run file app data rel x"},
		{"an address cannot break out of its link", `[x](https://example.com/"onmouseover="y) [z](https://example.com/'onmouseover='y)`,
			`x <a href="https://example.com/&#39;onmouseover=&#39;y">z</a>`},
		{"words of a link are escaped", "[<b>bold</b> **x**](https://example.com/)", `<a href="https://example.com/">&lt;b&gt;bold&lt;/b&gt; x</a>`},
		{"an address written out", "see https://example.com/venue, soon (https://example.com/b).",
			`see <a href="https://example.com/venue">https://example.com/venue</a>, soon (<a href="https://example.com/b">https://example.com/b</a>).`},
		{"a picture is never fetched", "![logo](https://example.com/logo.png)", "logo"},
		{"code is left alone", "`[a](https://example.com) **b**`", "<code>[a](https://example.com) **b**</code>"},
		{"stars that are not marks", "5 * 3 * 2 and snake_case_name and 2*3", "5 * 3 * 2 and snake_case_name and 2*3"},
		{"a planted placeholder", "\x000\x00 [a](https://example.com/)", `0 <a href="https://example.com/">a</a>`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Inline(tc.in); got != tc.want {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}

func TestSafeLink(t *testing.T) {
	for _, ok := range []string{"http://example.com", "https://example.com/a?b=c", "HTTPS://EXAMPLE.COM", "mailto:dana@example.org", "message://%3Cid@example.org%3E", "message:%3Cid@example.org%3E", "mid:id@example.org"} {
		if !SafeLink(ok) {
			t.Errorf("%q should be allowed", ok)
		}
	}
	for _, bad := range []string{"", "javascript:alert(1)", " javascript:alert(1)", "data:text/html,x", "file:///etc/hosts", "ftp://example.com", "//example.com", "#top", "brief.html", "vbscript:x", "https://example.com/a b", "https://", "tel:123", "x-apple-reminder://1", "java\tscript:x"} {
		if SafeLink(bad) {
			t.Errorf("%q should not be allowed", bad)
		}
	}
}

func TestPlainAndTitle(t *testing.T) {
	if got := Plain("**Dana** [open](https://example.com/) `code` *soon*"); got != "Dana open code soon" {
		t.Errorf("Plain = %q", got)
	}
	if got := Title("intro\n\n# Mail brief, **Saturday** 5 December\n\n# Second\n"); got != "Mail brief, Saturday 5 December" {
		t.Errorf("Title = %q", got)
	}
	if got := Title("no heading here"); got != "Mail brief" {
		t.Errorf("Title = %q", got)
	}
}

func TestMore(t *testing.T) {
	yes := map[string]int{"and 12 more": 12, "And 1 more.": 1, "... and 3 more": 3, "…and 40 more": 40, "*and 2 more*": 2, "[and 5 more](2026-12-05-0600.html#needs-you)": 5}
	for in, n := range yes {
		if got, ok := More(in); !ok || got != n {
			t.Errorf("More(%q) = %d, %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "and more", "and 0 more", "Dana and 2 more people", "and 2 more to come", "2 more", "and -1 more"} {
		if _, ok := More(in); ok {
			t.Errorf("More(%q) should be false", in)
		}
	}
	if n, ok := More("- " + MoreLine(7)); ok || n != 0 {
		t.Error("More takes the item's text, without its list mark")
	}
	if n, ok := More(MoreLine(7)); !ok || n != 7 {
		t.Errorf("More(MoreLine(7)) = %d, %v", n, ok)
	}
}

func TestHeadingCountAndAnchor(t *testing.T) {
	cases := []struct {
		in, name string
		count    int
		anchor   string
	}{
		{"Needs you (3)", "Needs you", 3, "needs-you"},
		{"Needs you", "Needs you", 0, "needs-you"},
		{"Heads-up (12)", "Heads-up", 12, "heads-up"},
		{"**Money** (2)", "Money", 2, "money"},
		{"Dates and deadlines", "Dates and deadlines", 0, "dates-and-deadlines"},
		{"By month (2025)", "By month", 2025, "by-month"},
		{"Où ça ? (1)", "Où ça ?", 1, "o-a"},
		{"(3)", "(3)", 0, "3"},
		{"!!!", "!!!", 0, "section"},
	}
	for _, tc := range cases {
		name, count := HeadingCount(tc.in)
		if name != tc.name || count != tc.count {
			t.Errorf("HeadingCount(%q) = %q, %d", tc.in, name, count)
		}
		if got := Anchor(tc.in); got != tc.anchor {
			t.Errorf("Anchor(%q) = %q, want %q", tc.in, got, tc.anchor)
		}
	}
}

func TestShort(t *testing.T) {
	md := "# T\n\n## Needs you (4)\n- one\n  detail of one\n- two\n- and 2 more\n- three\n  detail of three\n  - nested under three\n- four\n\n" +
		"## Money (3)\n\n- a\n- [and 2 more](brief.html#money)\n\n- b\n- c\nA paragraph.\n\n## Travel (1)\n- only\n\n*Filed: 4.*\n"
	want := "# T\n\n## Needs you (4)\n- one\n  detail of one\n- two\n- and 2 more\n\n" +
		"## Money (3)\n\n- a\n- [and 2 more](brief.html#money)\nA paragraph.\n\n## Travel (1)\n- only\n\n*Filed: 4.*\n"
	got := Short(md)
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	if again := Short(got); again != got {
		t.Errorf("Short twice changed the text:\n%s", again)
	}
	plain := "# T\n\n- one\n- two\n\ntext and 2 more\n"
	if got := Short(plain); got != plain {
		t.Errorf("a text without a fold must not change: %q", got)
	}
	// The cut text and the whole text give the same visible part of the page.
	if strings.Contains(HTMLBody(Short(md)), "three") || !strings.Contains(HTMLBody(md), "<li>three") {
		t.Error("Short and the page must agree on what is under the fold")
	}
}

// A table's rows past its first ones fold under "and 12 more" the same way a list's items do: Short cuts
// them, the page keeps them under the fold, and a list after the table is not part of the fold.
func TestTableFold(t *testing.T) {
	md := "## Money (4)\n\n| Who | Amount |\n|---|---:|\n| A | 1.00 USD |\n| B | 2.00 USD |\n\n- and 2 more\n\n" +
		"| Who | Amount |\n|---|---:|\n| C | 3.00 USD |\n| D | 4.00 USD |\n\n- a note after the table\n"
	want := "## Money (4)\n\n| Who | Amount |\n|---|---:|\n| A | 1.00 USD |\n| B | 2.00 USD |\n\n- and 2 more\n\n- a note after the table\n"
	if got := Short(md); got != want {
		t.Errorf("Short:\n%s\nwant:\n%s", got, want)
	}
	// On the page the folded rows stay in the same table, under one set of headings.
	page := HTMLBody(md)
	fold := strings.Index(page, `<tbody class="more"><tr><td colspan="2"><button type="button" aria-expanded="true">and 2 more</button></td></tr></tbody>`)
	if fold < 0 || strings.Count(page, "<thead>") != 1 || strings.Count(page, "<table") != 1 ||
		strings.Index(page, `<td class="c-who">D</td>`) < fold || strings.Index(page, `<td class="c-who">A</td>`) > fold ||
		!strings.Contains(page[strings.Index(page, "</table>"):], "a note after the table") {
		t.Errorf("the page should fold rows C and D, and only them, in one table:\n%s", page)
	}
	// A list folded away whole is still its "and 12 more" with the table under it.
	whole := HTMLBody("## Money (2)\n\n- and 2 more\n\n| Who | Amount |\n|---|---:|\n| C | 3.00 USD |\n| D | 4.00 USD |\n")
	if !strings.Contains(whole, `<li class="more"><details><summary>and 2 more</summary>`) {
		t.Errorf("a whole fold:\n%s", whole)
	}
}

func TestCallouts(t *testing.T) {
	md := "## Needs you (4)\n- one\n- two\n- and 2 more\n- three\n  - under three\n- four\n\n## Money (1)\n- a\n"
	want := "## Needs you (4)\n- one\n- two\n\n> [!note]- and 2 more\n> - three\n>   - under three\n> - four\n\n## Money (1)\n- a\n"
	if got := Callouts(md); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	if plain := "- one\n- two\n"; Callouts(plain) != plain {
		t.Error("a text without a fold must not change")
	}
}

func TestPageFoldButtons(t *testing.T) {
	page, err := Page("# T\n\n## One (1)\n- a\n\n## Two (1)\n- b\n")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<button type="button" data-open="1">Expand all</button>`, `<button type="button" data-open="">Collapse all</button>`,
		"addEventListener('beforeprint'"} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %s", want)
		}
	}
}

// An A to Z index in the contents list is marked letter by letter, so the page can set it four to a row.
func TestContentsLetters(t *testing.T) {
	page, err := Page("# T\n\n## Loudest (2)\n- a\n\n## #\n- 1x\n\n## A\n- a\n\n## Gone quiet (3)\n- b\n")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<li class="letter"><a href="#section">#</a></li>`, `<li class="letter"><a href="#a">A</a></li>`,
		`<li><a href="#loudest">Loudest</a> <span class="count">2</span></li>`} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %s", want)
		}
	}
}

// A mail address in the text breaks only before its "@", a "+" or a dot; one inside a link is left alone.
func TestInlineAddress(t *testing.T) {
	got := Inline("to store+12@t.shop.example and [write](mailto:dana@example.org), (texasaggiestheofficialshop@a.example)")
	want := `to <span class="addr">store<wbr>+12<wbr>@t<wbr>.shop<wbr>.example</span> and <a href="mailto:dana@example.org">write</a>, ` +
		`<span class="addr"><span class="long">(texasaggiestheofficialshop</span><wbr>@a<wbr>.example)</span>`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestContentsHints(t *testing.T) {
	md := "# T\n\n## Money (1)\n- a\n\n## Can’t unsubscribe\n- b\n\n## Other\n- c\n\n### Elsewhere (CAD, EUR)\n- d\n"
	page, err := Page(md, Hints(map[string]string{"Money": `Receipts & "refunds"`, "Can't unsubscribe": "Lists with no way out", "Elsewhere": "Other money"}))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`<a href="#money" title="Receipts &amp; &#34;refunds&#34;">Money</a>`,
		`title="Lists with no way out">Can’t unsubscribe</a>`,
		`<a href="#other">Other</a>`,
		`title="Other money">Elsewhere (CAD, EUR)</a>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the contents list lacks %s", want)
		}
	}
	if plain, _ := Page(md); strings.Contains(plain, "title=") {
		t.Error("a page without hints has hover lines")
	}
}
