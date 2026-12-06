// Package mailtext turns the HTML of a mail into text a person or a model can read, and finds the
// links in a mail's text. Both bridges use it, so a message reads the same whichever mail client it
// came through.
//
// It is not a browser. It runs nothing and loads nothing; it only reads. Scripts, styles, the head and
// comments are dropped. Paragraphs and list items start on lines of their own. A link whose words are
// not its address is followed by the address in brackets. Only web and mail addresses count as links.
// The standard library has no HTML parser, and sully adds no dependency for this.
//
// Where the two bridges' own converters disagreed, the stricter reading was kept: a tag that never
// ends hides what follows it, as it does in a browser, rather than showing raw markup.
package mailtext

import (
	"html"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Elements whose contents are never shown to a reader.
var hidden = map[string]bool{"script": true, "style": true, "title": true, "head": true, "template": true, "noscript": true, "svg": true}

// Elements that start on a new line, and those that also leave an empty line.
var (
	lineBreak = map[string]bool{
		"br": true, "div": true, "tr": true, "table": true, "ul": true, "ol": true, "li": true, "hr": true, "dt": true, "dd": true,
		"pre": true, "section": true, "article": true, "header": true, "footer": true,
	}
	paragraph = map[string]bool{"p": true, "h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true, "blockquote": true}
)

// FromHTML turns an HTML mail into readable text and lists its links: the address of every <a>, then
// every address written out in the text, each once, in the order found. The text has no line break at
// either end and never more than one empty line in a row.
func FromHTML(src string) (text string, links []string) {
	var out builder
	type anchor struct {
		href  string
		start int
	}
	var open []anchor

scan:
	for i := 0; i < len(src); {
		lt := strings.IndexByte(src[i:], '<')
		if lt < 0 {
			out.text(html.UnescapeString(src[i:]))
			break
		}
		out.text(html.UnescapeString(src[i : i+lt]))
		i += lt
		if strings.HasPrefix(src[i:], "<!--") {
			end := strings.Index(src[i+4:], "-->")
			if end < 0 {
				break // a comment that never ends: nothing after it is text
			}
			i += 4 + end + 3
			continue
		}
		t, kind := parseTag(src, i)
		switch kind {
		case notATag: // "1 < 2"
			out.text("<")
			i++
			continue
		case unfinished: // a tag that never ends: nothing after it is text
			break scan
		}
		i = t.end
		switch {
		case t.name == "!" || t.name == "?":
			// a doctype or a processing instruction: nothing to show
		case hidden[t.name]:
			// <script/> does not close a script in HTML, so only <svg/> is taken at its word.
			emptySVG := t.selfClosing && t.name == "svg"
			if !t.closing && !emptySVG {
				i = skipPast(src, i, t.name)
			}
		case t.name == "a" && !t.closing:
			a := anchor{href: cleanHref(t.attrs["href"]), start: out.len()}
			if a.href != "" {
				links = append(links, a.href)
			}
			open = append(open, a)
		case t.name == "a":
			if len(open) == 0 {
				continue
			}
			a := open[len(open)-1]
			open = open[:len(open)-1]
			// The address is added unless the link's own words already show it.
			if a.href != "" && !strings.Contains(out.since(a.start), strings.TrimPrefix(a.href, "mailto:")) {
				out.text(" (" + a.href + ")")
			}
		case paragraph[t.name]:
			out.newlines(2)
		case lineBreak[t.name]:
			out.newlines(1)
			if t.name == "li" && !t.closing {
				out.text("- ")
			}
		case t.name == "td" || t.name == "th":
			if t.closing {
				out.text(" ")
			}
		}
	}
	text = out.String()
	return text, Unique(append(links, Links(text)...))
}

// textLink finds a web or mail address written out in text. It ends at white space, a quote, a bracket
// or one of the marks no address holds unescaped.
var textLink = regexp.MustCompile(`(?i)\b(?:https?://|mailto:)[^\s<>"'\x60\\^{}|]+`)

// Links finds the web and mail addresses written out in plain text, in order. Punctuation that ends a
// sentence or closes a bracket is not part of an address. An address may be listed more than once: see
// Unique.
func Links(text string) []string {
	var out []string
	for _, hit := range textLink.FindAllString(text, -1) {
		if link := cleanHref(strings.TrimRight(hit, ".,;:!?)]}*")); link != "" {
			out = append(out, link)
		}
	}
	return out
}

// Unique drops the empty and the repeated entries of a list, keeping the first of each in its place.
// A list with nothing left is nil.
func Unique(list []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range list {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// cleanHref keeps web and mail addresses and drops everything else (javascript:, data:, cid:, links
// within the page, and a scheme with nothing after it).
func cleanHref(raw string) string {
	href := strings.TrimSpace(html.UnescapeString(raw))
	lower := strings.ToLower(href)
	for _, scheme := range []string{"http://", "https://", "mailto:"} {
		if strings.HasPrefix(lower, scheme) && len(href) > len(scheme) {
			return href
		}
	}
	return ""
}

type tag struct {
	name        string // lowercase; "!" for a doctype, "?" for a processing instruction
	closing     bool
	selfClosing bool
	attrs       map[string]string
	end         int // index just past the closing '>'
}

// What parseTag found at a "<".
const (
	isTag      = iota
	notATag    // a "<" in running text: "1 < 2"
	unfinished // the start of a tag whose ">" never comes
)

// parseTag reads the tag that starts at src[i] == '<'. A ">" inside a quoted attribute value does not
// end the tag.
func parseTag(src string, i int) (tag, int) {
	var t tag
	j := i + 1
	if j < len(src) && src[j] == '/' {
		t.closing = true
		j++
	}
	if j >= len(src) {
		return t, notATag
	}
	if c := src[j]; c == '!' || c == '?' {
		end := strings.IndexByte(src[j:], '>')
		if end < 0 {
			return t, unfinished
		}
		t.name = string(c)
		t.end = j + end + 1
		return t, isTag
	}
	if !isLetter(src[j]) {
		return t, notATag
	}
	start := j
	for j < len(src) && (isLetter(src[j]) || src[j] >= '0' && src[j] <= '9' || src[j] == '-' || src[j] == ':') {
		j++
	}
	t.name = strings.ToLower(src[start:j])
	t.attrs = map[string]string{}
	for j < len(src) {
		for j < len(src) && isSpace(src[j]) {
			j++
		}
		if j >= len(src) {
			break
		}
		if src[j] == '>' {
			t.end = j + 1
			return t, isTag
		}
		if src[j] == '/' {
			t.selfClosing = true
			j++
			continue
		}
		nameStart := j
		for j < len(src) && !isSpace(src[j]) && src[j] != '=' && src[j] != '>' && src[j] != '/' {
			j++
		}
		attr := strings.ToLower(src[nameStart:j])
		for j < len(src) && isSpace(src[j]) {
			j++
		}
		value := ""
		if j < len(src) && src[j] == '=' {
			j++
			for j < len(src) && isSpace(src[j]) {
				j++
			}
			if j < len(src) && (src[j] == '"' || src[j] == '\'') {
				quote := src[j]
				j++
				end := strings.IndexByte(src[j:], quote)
				if end < 0 {
					break
				}
				value = src[j : j+end]
				j += end + 1
			} else {
				valueStart := j
				for j < len(src) && !isSpace(src[j]) && src[j] != '>' {
					j++
				}
				value = src[valueStart:j]
			}
		}
		if attr != "" {
			if _, dup := t.attrs[attr]; !dup {
				t.attrs[attr] = value
			}
		}
	}
	return t, unfinished
}

// skipPast returns the index just after the closing tag of name, or the end of the text.
func skipPast(src string, from int, name string) int {
	at := strings.Index(strings.ToLower(src[from:]), "</"+name)
	if at < 0 {
		return len(src)
	}
	end := strings.IndexByte(src[from+at:], '>')
	if end < 0 {
		return len(src)
	}
	return from + at + end + 1
}

func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' }

// builder collects text, squeezing runs of white space into one space and keeping at most one empty
// line. Line breaks and spaces are owed until text follows, so none is left at either end.
type builder struct {
	buf     []byte
	pending int  // line breaks owed before the next text
	space   bool // a space is owed before the next text
}

func (w *builder) len() int { return len(w.buf) }

func (w *builder) since(start int) string { return string(w.buf[min(start, len(w.buf)):]) }

func (w *builder) String() string { return string(w.buf) }

func (w *builder) newlines(n int) {
	w.pending = max(w.pending, n)
	w.space = false
}

func (w *builder) text(s string) {
	for _, r := range s {
		// Also the marks that take no room: a zero-width space and a byte order mark.
		if unicode.IsSpace(r) || r == 0x00A0 || r == 0x200B || r == 0xFEFF {
			w.space = true
			continue
		}
		if len(w.buf) > 0 {
			switch {
			case w.pending > 0:
				w.buf = append(w.buf, strings.Repeat("\n", min(w.pending, 2))...)
			case w.space:
				w.buf = append(w.buf, ' ')
			}
		}
		w.pending, w.space = 0, false
		w.buf = utf8.AppendRune(w.buf, r)
	}
}
