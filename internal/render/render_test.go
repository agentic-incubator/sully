package render

import (
	"encoding/base64"
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Everything in testdata is made up: names, addresses, subjects, links and amounts.

var update = flag.Bool("update", false, "rewrite the golden files")

func read(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	// The two fonts stand in the golden page as their names: a page's look is checked, not their bytes.
	got = strings.NewReplacer(base64.StdEncoding.EncodeToString(titanOne), "TITAN-ONE", base64.StdEncoding.EncodeToString(nunito), "NUNITO").Replace(got)
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	if want := read(t, name); got != want {
		t.Errorf("%s is out of date (run go test ./internal/render -update and read the diff)\ngot:\n%s", name, got)
	}
}

func pageOf(t *testing.T, name string) string {
	t.Helper()
	out, err := Page(read(t, name))
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestGoldenBrief(t *testing.T) {
	golden(t, "brief.golden.html", pageOf(t, "brief.md"))
}

func TestGoldenReview(t *testing.T) {
	golden(t, "review.golden.html", pageOf(t, "review.md"))
}

var anchorRE = regexp.MustCompile(`(?s)<a [^>]*>.*?</a>`)

// The page must be one file that asks for nothing: no outside styles, scripts, fonts or pictures.
func TestPageAsksForNothingOutside(t *testing.T) {
	hostile := "# T\n\n## One (1)\n\n- ![logo](https://tracker.example/pixel.png) and <img src=\"https://tracker.example/p.png\"> and " +
		"<script src=\"https://evil.example/x.js\"></script> <link href=\"https://evil.example/x.css\" rel=stylesheet> " +
		"<style>@import 'https://evil.example/y.css'; a { background: url(https://evil.example/z.png) }</style>\n"
	for name, out := range map[string]string{
		"brief":   pageOf(t, "brief.md"),
		"review":  pageOf(t, "review.md"),
		"hostile": mustPage(t, hostile),
	} {
		// A link to follow is the one place an address may stand; in the hostile text the addresses are
		// only shown, escaped, as the words they are.
		rest := anchorRE.ReplaceAllString(out, "")
		if name != "hostile" {
			for _, bad := range []string{"http://", "https://"} {
				if strings.Contains(rest, bad) {
					t.Errorf("%s: %q outside a link", name, bad)
				}
			}
		}
		// Ours: one <style>, one <script>, both inline.
		if strings.Count(out, "<style") != 1 || strings.Count(out, "<script") != 1 {
			t.Errorf("%s: expected exactly one inline style and one inline script", name)
		}
		lower := strings.ToLower(out)
		for _, bad := range []string{"<script src", "<link", "<img", "<iframe", "<object", "<embed", "<video", "<audio", "<form", "srcset", "<base"} {
			if strings.Contains(lower, bad) {
				t.Errorf("%s: the page contains %q", name, bad)
			}
		}
		// What the mail said can only be in the page as escaped words, so these may appear only there.
		css := lower[strings.Index(lower, "<style"):strings.Index(lower, "</style>")]
		// sully's two fonts are the one thing the styles load, and they come inside the page as data.
		if n := strings.Count(css, "url(data:font/woff2;base64,"); n != 2 {
			t.Errorf("%s: %d fonts inside the page, want 2", name, n)
		}
		css = strings.ReplaceAll(css, "url(data:font/woff2;base64,", "")
		for _, bad := range []string{"@import", "url(", "http", "expression("} {
			if strings.Contains(css, bad) {
				t.Errorf("%s: the styles contain %q", name, bad)
			}
		}
		js := lower[strings.LastIndex(lower, "<script"):strings.LastIndex(lower, "</script>")]
		for _, bad := range []string{"http", "fetch", "xmlhttp", "import", "src", "eval"} {
			if strings.Contains(js, bad) {
				t.Errorf("%s: the script contains %q", name, bad)
			}
		}
		if !strings.Contains(out, `http-equiv="Content-Security-Policy" content="default-src 'none';`) {
			t.Errorf("%s: the page must forbid outside requests itself", name)
		}
	}
	out := mustPage(t, hostile)
	if !strings.Contains(out, "&lt;script src=") || !strings.Contains(out, "&lt;img src=") || !strings.Contains(out, "&lt;style&gt;") {
		t.Errorf("markup in the text must be shown as words:\n%s", out)
	}
}

func mustPage(t *testing.T, md string) string {
	t.Helper()
	out, err := Page(md)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSectionsFoldAndAreListed(t *testing.T) {
	out := pageOf(t, "brief.md")
	for _, want := range []string{
		`<section id="needs-you" style="--band: var(--crimson)">` + "\n<details open>\n" + `<summary><h2>Needs you <span class="count">4</span></h2></summary>`,
		`<li><a href="#needs-you">Needs you</a> <span class="count">4</span></li>`,
		`<li><a href="#newsletters">Newsletters</a></li>`,
		`<li><a href="#heads-up">Heads-up</a> <span class="count">1</span></li>`,
		`<nav class="toc" aria-label="Contents">`,
		`<div class="page with-toc">`,
		`<p class="closing"><em>Filed: 131 into 2026/12. Kept in Inbox by rules: 12.</em></p>`,
		`<span class="detail">Asked twice; the venue holds the date until Monday noon.</span>`,
		`<a href="https://streamco.example.com/unsubscribe?u=42&amp;list=news">unsubscribe</a>`,
		`<a href="message://%3Cvenue-1@example.org%3E">open</a>`,
		"prefers-color-scheme: dark", "@media print", "position: sticky",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	if n := strings.Count(out, "<section "); n != 7 || strings.Count(out, "</section>") != n {
		t.Errorf("%d sections opened, %d closed, want 7", n, strings.Count(out, "</section>"))
	}
	if strings.Count(out, "<details") != strings.Count(out, "</details>") {
		t.Error("a fold was opened and not closed")
	}
	// The closing line stands outside the last section's fold.
	if strings.Index(out, `<p class="closing">`) < strings.LastIndex(out, "</section>") {
		t.Error("the closing line is inside a section")
	}
	review := pageOf(t, "review.md")
	for _, want := range []string{
		`<li class="sub"><a href="#by-month">By month</a></li>`,
		`<h3 id="by-category">By category</h3>`,
	} {
		if !strings.Contains(review, want) {
			t.Errorf("the review page lacks %q", want)
		}
	}
	// A page with one section or none has no contents list.
	if single := mustPage(t, "# T\n\n## Only\n\n- x\n"); strings.Contains(single, `<nav class="toc"`) || strings.Contains(single, `class="page with-toc"`) {
		t.Error("a single section needs no contents list")
	}
	// Two headings with the same name get two ids.
	if twice := mustPage(t, "## Money\n\n- a\n\n## Money\n\n- b\n"); !strings.Contains(twice, `<section id="money" `) || !strings.Contains(twice, `<section id="money-2" `) {
		t.Errorf("same-named sections must get their own ids:\n%s", twice)
	}
}

func TestLongListFolds(t *testing.T) {
	cases := []struct{ name, md, want string }{
		{"the items after the line are under a fold",
			"- one\n- two\n- and 2 more\n- three\n- four\n",
			"<ul>\n<li>one</li>\n<li>two</li>\n" +
				`<li class="more"><details><summary>and 2 more</summary>` + "\n<ul>\n<li>three</li>\n<li>four</li>\n</ul>\n</details></li>\n</ul>\n"},
		{"a line with nothing after it is only a line",
			"- one\n- and 12 more\n",
			"<ul>\n<li>one</li>\n" + `<li class="more">and 12 more</li>` + "\n</ul>\n"},
		{"a list that starts with the line",
			"- and 1 more\n- one\n",
			"<ul>\n" + `<li class="more"><details><summary>and 1 more</summary>` + "\n<ul>\n<li>one</li>\n</ul>\n</details></li>\n</ul>\n"},
		{"nested items and detail stay with their item",
			"- one\n  - inner\n- and 1 more\n- two\n  detail\n  - deep\n",
			"<ul>\n<li>one<ul>\n<li>inner</li>\n</ul>\n</li>\n" +
				`<li class="more"><details><summary>and 1 more</summary>` + "\n<ul>\n" +
				`<li>two<span class="detail">detail</span><ul>` + "\n<li>deep</li>\n</ul>\n</li>\n</ul>\n</details></li>\n</ul>\n"},
		{"a numbered list",
			"1. one\n2. and 1 more\n3. two\n",
			"<ol>\n<li>one</li>\n" + `<li class="more"><details><summary>and 1 more</summary>` + "\n<ol>\n<li>two</li>\n</ol>\n</details></li>\n</ol>\n"},
		{"only the first line folds",
			"- one\n- and 2 more\n- two\n- and 1 more\n- three\n",
			"<ul>\n<li>one</li>\n" + `<li class="more"><details><summary>and 2 more</summary>` + "\n<ul>\n<li>two</li>\n" +
				`<li class="more">and 1 more</li>` + "\n<li>three</li>\n</ul>\n</details></li>\n</ul>\n"},
		{"words that only look like the line",
			"- Dana and 2 more people wrote\n- two\n",
			"<ul>\n<li>Dana and 2 more people wrote</li>\n<li>two</li>\n</ul>\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := HTMLBody(tc.md); got != tc.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, tc.want)
			}
		})
	}
}

func TestTables(t *testing.T) {
	t.Run("alignment markers, numbers and bars", func(t *testing.T) {
		got := HTMLBody("| Month | Spent | | Note | Share | Mixed |\n|:--|--:|---|:-:|---|---|\n" +
			"| Jan | $1,842.10 | ██████████ | a | 26% | 12 |\n| Feb | $964.55 | █████ | b | <1% | n/a |\n| Mar | | | c | 9 % | 3 |\n")
		want := `<div class="table"><table>` + "\n" +
			`<thead><tr><th>Month</th><th class="num">Spent</th><th class="bar"></th><th class="mid">Note</th><th class="num">Share</th><th>Mixed</th></tr></thead>` + "\n<tbody>\n" +
			`<tr><td>Jan</td><td class="num">$1,842.10</td><td class="bar"><span class="bar" style="width:100%"></span></td><td class="mid">a</td><td class="num">26%</td><td>12</td></tr>` + "\n" +
			`<tr><td>Feb</td><td class="num">$964.55</td><td class="bar"><span class="bar" style="width:50%"></span></td><td class="mid">b</td><td class="num">&lt;1%</td><td>n/a</td></tr>` + "\n" +
			`<tr><td>Mar</td><td class="num"></td><td class="bar"></td><td class="mid">c</td><td class="num">9 %</td><td>3</td></tr>` + "\n" +
			"</tbody>\n</table></div>\n"
		if got != want {
			t.Errorf("got:\n%s\nwant:\n%s", got, want)
		}
	})
	t.Run("a left marker keeps numbers on the left", func(t *testing.T) {
		got := HTMLBody("| Order | Count |\n|:--|:--|\n| 1001 | 3 |\n")
		if strings.Contains(got, `class="num"`) {
			t.Errorf("an explicit left alignment must be honoured:\n%s", got)
		}
	})
	t.Run("blocks next to words are not a bar", func(t *testing.T) {
		got := HTMLBody("| A | B |\n|---|---|\n| x | ███ |\n| y | ██ big |\n")
		if strings.Contains(got, `class="bar"`) || !strings.Contains(got, "<td>███</td>") {
			t.Errorf("a column with other text in it is not a column of bars:\n%s", got)
		}
	})
	t.Run("the smallest bar still shows", func(t *testing.T) {
		got := HTMLBody("| B |\n|---|\n| " + strings.Repeat("█", 400) + " |\n| █ |\n")
		if !strings.Contains(got, `style="width:1%"`) || !strings.Contains(got, `style="width:100%"`) {
			t.Errorf("got:\n%s", got)
		}
	})
	t.Run("ragged rows and cell text", func(t *testing.T) {
		got := HTMLBody("Name | Note\n---|---\nDana | **bold** <b>x</b> a \\| b | extra\nSam\n\nafter\n")
		for _, want := range []string{
			"<th>Name</th><th>Note</th><th></th>",
			"<td>Dana</td><td><strong>bold</strong> &lt;b&gt;x&lt;/b&gt; a | b</td><td>extra</td>",
			"<p>Sam</p>", "<p>after</p>",
		} {
			if !strings.Contains(got, want) {
				t.Errorf("lacks %q:\n%s", want, got)
			}
		}
	})
	t.Run("a line with a bar and no separator is a paragraph", func(t *testing.T) {
		if got := HTMLBody("a | b\nc | d\n"); got != "<p>a | b c | d</p>\n" {
			t.Errorf("got %q", got)
		}
	})
	// The review's sample: the month table has a bar column, numbers on the right.
	review := pageOf(t, "review.md")
	for _, want := range []string{
		`<td>Jul</td><td class="num">$3,402.75</td><td class="bar"><span class="bar" style="width:100%"></span></td>`,
		`<td>Feb</td><td class="num">$964.55</td><td class="bar"><span class="bar" style="width:30%"></span></td>`,
		`<td class="num">up $1,910</td><td class="num">14</td>`,
		`<td class="num">EUR 11,99</td><td class="num">EUR 9,99</td><td class="mid">yes</td>`,
	} {
		if !strings.Contains(review, want) {
			t.Errorf("the review page lacks %q", want)
		}
	}
}

func TestNumeric(t *testing.T) {
	yes := []string{"12", "1,842.10", "$1,842.10", "-$5.00", "($5.00)", "€12,50", "12,50 €", "1 234,50 EUR", "USD 12", "26%", "<1%", "9 %", "+4", "−3", "**$20.00**", "1.2M", "~40", "C$5"}
	no := []string{"", "n/a", "up $1,910", "12 Dec", "Jan", "2026/12", "v1.2", "12 orders", "$", "-", "10:30", "3 of 4"}
	for _, s := range yes {
		if !numeric(s) {
			t.Errorf("%q is a number", s)
		}
	}
	for _, s := range no {
		if numeric(s) {
			t.Errorf("%q is not a number", s)
		}
	}
}
