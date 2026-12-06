package mailtext

import (
	"reflect"
	"strings"
	"testing"
)

type htmlCase struct {
	name, html, text string
	links            []string
}

// The table the Apple Mail bridge's own converter was held to. One row changed when the two converters
// became one: "broken tag at the end" used to show the raw markup of a tag that never ends; the
// stricter rule (Thunderbird's) is that nothing after such a tag is text.
var appleMailCases = []htmlCase{
	{"plain words", "Hello   world", "Hello world", nil},
	{"entities", "Tom &amp; Jerry &lt;3 &#233;", "Tom & Jerry <3 é", nil},
	{"a less-than sign that is not a tag", "1 < 2 and 3 > 2", "1 < 2 and 3 > 2", nil},
	{"line breaks", "a<br>b<br/>c", "a\nb\nc", nil},
	{"paragraphs", "<p>one</p><p>two</p>", "one\n\ntwo", nil},
	{"table cells", "<table><tr><td>Item</td><td>$5</td></tr><tr><td>Tax</td><td>$1</td></tr></table>", "Item $5\nTax $1", nil},
	{"link", `See <a href="https://example.org/a">our site</a>.`, "See our site (https://example.org/a).", []string{"https://example.org/a"}},
	{"link whose text is the address", `<a href="https://example.org/a">https://example.org/a</a>`, "https://example.org/a", []string{"https://example.org/a"}},
	{"mail link", `<a href="mailto:help@example.org">write to us</a>`, "write to us (mailto:help@example.org)", []string{"mailto:help@example.org"}},
	{"quoted > inside an attribute", `<a title="a > b" href="https://example.org/q">x</a>`, "x (https://example.org/q)", []string{"https://example.org/q"}},
	{"unquoted attribute", `<a href=https://example.org/u>x</a>`, "x (https://example.org/u)", []string{"https://example.org/u"}},
	{"script and style", "a<script>var x = '<p>no</p>';</script>b<style>.c{}</style>c", "abc", nil},
	{"unclosed script hides the rest", "a<script>never closed", "a", nil},
	{"comment", "a<!-- <b>no</b> -->b", "ab", nil},
	{"doctype", "<!DOCTYPE html><html><body>x</body></html>", "x", nil},
	{"address written out in the text", "Visit https://example.org/plain today", "Visit https://example.org/plain today", []string{"https://example.org/plain"}},
	{"broken tag at the end", "text <a href=\"https://example.org", "text", nil},
}

// The table the Thunderbird bridge's own converter was held to, unchanged.
var thunderbirdCases = []htmlCase{
	{"paragraphs", `<p>Hello Dana,</p><p>See you  on
			Friday.</p>`, "Hello Dana,\n\nSee you on Friday.", nil},
	{"line breaks", `one<br>two<br/>three<BR />four`, "one\ntwo\nthree\nfour", nil},
	{"entities", `Fish &amp; chips &lt;today&gt; for 5&nbsp;&euro; &#8211; &quot;cheap&quot;`, "Fish & chips <today> for 5 € – \"cheap\"", nil},
	{"scripts, styles and comments are dropped", `<style>p{color:red}</style>before<script>steal("<p>x</p>")</script><!-- hidden <b>note</b> -->after`, "beforeafter", nil},
	{"the head is dropped", `<html><head><title>Offer</title><meta charset="utf-8"></head><body>Body text</body></html>`, "Body text", nil},
	{"a link with its address", `<a href="https://acme.example/pay?id=1&amp;x=2">Pay now</a>`, "Pay now (https://acme.example/pay?id=1&x=2)", []string{"https://acme.example/pay?id=1&x=2"}},
	{"a link whose text is the address", `<a href="https://acme.example/">https://acme.example/</a>`, "https://acme.example/", []string{"https://acme.example/"}},
	{"a mail link", `Write to <a href='mailto:help@acme.example'>help@acme.example</a>.`, "Write to help@acme.example.", []string{"mailto:help@acme.example"}},
	{"links that are not addresses are left out", `<a href="javascript:alert(1)">a</a> <a href="#top">b</a> <a href="cid:img1">c</a> <a href="data:text/html,x">d</a> <a>e</a>`, "a b c d e", nil},
	{"an unquoted link, upper case", `<A HREF=https://acme.example/a>A</A>`, "A (https://acme.example/a)", []string{"https://acme.example/a"}},
	{"the same link twice", `<a href="https://acme.example/">one</a> <a href="https://acme.example/">two</a>`, "one (https://acme.example/) two (https://acme.example/)", []string{"https://acme.example/"}},
	{"a list", `<ul><li>One</li><li>Two</li></ul>`, "- One\n- Two", nil},
	{"a table", `<table><tr><td>Item</td><td>Price</td></tr><tr><td>Tea</td><td>3.00</td></tr></table>`, "Item Price\nTea 3.00", nil},
	{"headings", `<h1>News</h1><div>First</div><div>Second</div>`, "News\n\nFirst\nSecond", nil},
	{"no more than one empty line", `<p>a</p><p></p><br><br><br><p>b</p>`, "a\n\nb", nil},
	{"plain text passes through", `Just text`, "Just text", nil},
	{"an unfinished tag ends the text", `Hello <b`, "Hello", nil},
	{"an unfinished comment ends the text", `Hello <!-- never`, "Hello", nil},
	{"an unfinished script ends the text", `Hello <script>var x = 1;`, "Hello", nil},
	{"nothing", ``, "", nil},
}

// What one converter has to get right that neither table asked of its own.
var sharedCases = []htmlCase{
	{"a quoted > in a tag Thunderbird's scan would have ended early", `<a title="1 > 0" href="https://acme.example/x">go</a> on`, "go (https://acme.example/x) on", []string{"https://acme.example/x"}},
	{"an attribute whose quote never ends hides the rest", `Hello <a href="https://acme.example/x>there</a> more`, "Hello", nil},
	{"an unfinished doctype ends the text", `Hello <!DOCTYPE html`, "Hello", nil},
	{"a lone < at the end is text", `3 <`, "3 <", nil},
	{"a heart is text", `I </3 mail`, "I </3 mail", nil},
	{"svg is dropped", `a<svg><text>drawn</text></svg>b`, "ab", nil},
	{"an empty svg is taken at its word", `a<svg/>b`, "ab", nil},
	{"a self-closing script still hides its contents", `a<script/>steal()</script>b`, "ab", nil},
	{"a link that is never closed is still listed", `<a href="https://acme.example/open">Pay`, "Pay", []string{"https://acme.example/open"}},
	{"a link inside a link", `<a href="https://acme.example/1">one <a href="https://acme.example/2">two</a></a>`,
		"one two (https://acme.example/2) (https://acme.example/1)", []string{"https://acme.example/1", "https://acme.example/2"}},
	{"a scheme with nothing after it is no link", `<a href="https://">x</a> <a href="mailto:">y</a>`, "x y", nil},
	{"a mail address written out", `Write to mailto:help@acme.example.`, "Write to mailto:help@acme.example.", []string{"mailto:help@acme.example"}},
	{"definition lists", `<dl><dt>Total</dt><dd>3.00</dd></dl>`, "Total\n3.00", nil},
	{"spaces that take no room", "a\u200bb\ufeffc\u00a0d", "a b c d", nil},
	{"a closing tag with no opening one", `a</a></script></p>b`, "a\n\nb", nil},
}

func TestFromHTML(t *testing.T) {
	for _, set := range []struct {
		from  string
		cases []htmlCase
	}{{"Apple Mail", appleMailCases}, {"Thunderbird", thunderbirdCases}, {"shared", sharedCases}} {
		for _, tc := range set.cases {
			text, links := FromHTML(tc.html)
			if text != tc.text {
				t.Errorf("%s, %s: text = %q, want %q", set.from, tc.name, text, tc.text)
			}
			if !reflect.DeepEqual(links, tc.links) {
				t.Errorf("%s, %s: links = %v, want %v", set.from, tc.name, links, tc.links)
			}
		}
	}
}

func FuzzFromHTML(f *testing.F) {
	f.Add(`<p>Hello <a href="https://example.com">there</a></p>`)
	f.Add(`<script>x</script><!-- c --><br/>&amp;`)
	f.Add(`<a href=`)
	f.Add("<<<>>>&#;&#x;</a></a><li>")
	f.Add(`<a title="a > b" = href='https://example.com`)
	f.Add("<td>1 < 2</td><svg/><script/>")
	f.Fuzz(func(t *testing.T, src string) {
		text, links := FromHTML(src)
		if strings.Contains(text, "\n\n\n") {
			t.Errorf("more than one empty line in %q", text)
		}
		if text != strings.TrimSpace(text) && strings.TrimSpace(text) != "" {
			// White space the builder does not know (a control character) may stand at an end; a
			// line break or a space of its own making may not.
			if strings.HasPrefix(text, "\n") || strings.HasSuffix(text, "\n") || strings.HasPrefix(text, " ") || strings.HasSuffix(text, " ") {
				t.Errorf("a line break or a space at an end of %q", text)
			}
		}
		seen := map[string]bool{}
		for _, link := range links {
			lower := strings.ToLower(link)
			if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") && !strings.HasPrefix(lower, "mailto:") {
				t.Errorf("a link that is not a web or mail address: %q", link)
			}
			if seen[link] {
				t.Errorf("a link listed twice: %q", link)
			}
			seen[link] = true
		}
	})
}

func TestLinks(t *testing.T) {
	// Thunderbird's own case.
	got := Links("See https://acme.example/a?b=c. Or (http://northwind.example/x), or write to mailto:help@acme.example! Not a link: ftp.example.org")
	want := []string{"https://acme.example/a?b=c", "http://northwind.example/x", "mailto:help@acme.example"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Links = %v, want %v", got, want)
	}
	for text, want := range map[string][]string{
		"":                                 nil,
		"no address here":                  nil,
		"https://":                         nil, // a scheme with nothing after it
		"HTTPS://Acme.Example/A":           {"HTTPS://Acme.Example/A"},
		"*https://acme.example/bold*":      {"https://acme.example/bold"},
		"{https://acme.example/in-braces}": {"https://acme.example/in-braces"},
		"twice https://a.example https://a.example": {"https://a.example", "https://a.example"},
		"<https://acme.example/angle>":              {"https://acme.example/angle"},
		"a|https://acme.example/cell|b":             {"https://acme.example/cell"},
	} {
		if got := Links(text); !reflect.DeepEqual(got, want) {
			t.Errorf("Links(%q) = %v, want %v", text, got, want)
		}
	}
}

func TestUnique(t *testing.T) {
	if got := Unique([]string{"a", "", "b", "a"}); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Errorf("Unique = %v", got)
	}
	if got := Unique([]string{"", ""}); got != nil {
		t.Errorf("Unique of nothing = %v, want nil", got)
	}
}
