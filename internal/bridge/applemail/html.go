package applemail

import (
	"html"
	"strings"
)

// A small HTML-to-text converter for mail. It is not a browser: it drops scripts and styles, turns
// block tags into line breaks, keeps the address of every link next to its text, and decodes
// entities. The standard library has no HTML parser, and sully adds no dependency for this.

// Tags whose whole content is dropped.
var htmlSkip = map[string]bool{"script": true, "style": true, "title": true, "template": true, "noscript": true}

// Tags that start a new line.
var htmlBlock = map[string]bool{
	"p": true, "div": true, "tr": true, "table": true, "ul": true, "ol": true, "li": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true, "blockquote": true,
	"pre": true, "hr": true, "section": true, "article": true, "header": true, "footer": true,
}

// Tags that leave a blank line around them.
var htmlParagraph = map[string]bool{"p": true, "h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true, "blockquote": true}

// htmlToText converts an HTML message to readable text and lists its links.
func htmlToText(src string) (string, []string) {
	w := &textWriter{}
	var links []string
	type anchor struct {
		href  string
		start int
	}
	var open []anchor

	for i := 0; i < len(src); {
		if src[i] != '<' {
			j := strings.IndexByte(src[i:], '<')
			if j < 0 {
				j = len(src) - i
			}
			w.text(html.UnescapeString(src[i : i+j]))
			i += j
			continue
		}
		if strings.HasPrefix(src[i:], "<!--") {
			end := strings.Index(src[i+4:], "-->")
			if end < 0 {
				break
			}
			i += 4 + end + 3
			continue
		}
		tag, ok := parseTag(src, i)
		if !ok {
			w.text("<")
			i++
			continue
		}
		i = tag.end
		switch {
		case tag.name == "" || tag.name[0] == '!' || tag.name[0] == '?':
			// doctype and processing instructions: nothing to show
		case htmlSkip[tag.name]:
			if !tag.closing && !tag.selfClosing {
				i = skipPast(src, i, tag.name)
			}
		case tag.name == "a":
			if !tag.closing {
				open = append(open, anchor{href: cleanHref(tag.attrs["href"]), start: w.len()})
				continue
			}
			if len(open) == 0 {
				continue
			}
			a := open[len(open)-1]
			open = open[:len(open)-1]
			if a.href == "" {
				continue
			}
			links = append(links, a.href)
			if !strings.Contains(w.since(a.start), a.href) {
				w.text(" (" + a.href + ")")
			}
		case tag.name == "br":
			w.newline(1)
		case tag.name == "td" || tag.name == "th":
			w.text(" ")
		case htmlBlock[tag.name]:
			if htmlParagraph[tag.name] {
				w.newline(2)
			} else {
				w.newline(1)
			}
			if tag.name == "li" && !tag.closing {
				w.text("- ")
			}
		}
	}
	text := strings.TrimSpace(w.String())
	links = append(links, linksInText(text)...)
	return text, links
}

// cleanHref keeps web and mail links and drops everything else (javascript:, anchors, cid:).
func cleanHref(raw string) string {
	href := strings.TrimSpace(html.UnescapeString(raw))
	lower := strings.ToLower(href)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "mailto:") {
		return href
	}
	return ""
}

type htmlTag struct {
	name        string // lowercase
	closing     bool
	selfClosing bool
	attrs       map[string]string
	end         int // index just past the closing '>'
}

// parseTag reads the tag that starts at src[i] == '<'. It reports false when this is not a tag
// (a "<" in running text).
func parseTag(src string, i int) (htmlTag, bool) {
	var t htmlTag
	j := i + 1
	if j < len(src) && src[j] == '/' {
		t.closing = true
		j++
	}
	if j >= len(src) {
		return t, false
	}
	if c := src[j]; c == '!' || c == '?' {
		end := strings.IndexByte(src[j:], '>')
		if end < 0 {
			return t, false
		}
		t.name = string(c)
		t.end = j + end + 1
		return t, true
	}
	if !isASCIILetter(src[j]) {
		return t, false
	}
	start := j
	for j < len(src) && (isASCIILetter(src[j]) || src[j] >= '0' && src[j] <= '9' || src[j] == '-' || src[j] == ':') {
		j++
	}
	t.name = strings.ToLower(src[start:j])
	t.attrs = map[string]string{}
	for j < len(src) {
		for j < len(src) && isHTMLSpace(src[j]) {
			j++
		}
		if j >= len(src) {
			return t, false
		}
		if src[j] == '>' {
			t.end = j + 1
			return t, true
		}
		if src[j] == '/' {
			t.selfClosing = true
			j++
			continue
		}
		nameStart := j
		for j < len(src) && !isHTMLSpace(src[j]) && src[j] != '=' && src[j] != '>' && src[j] != '/' {
			j++
		}
		attr := strings.ToLower(src[nameStart:j])
		for j < len(src) && isHTMLSpace(src[j]) {
			j++
		}
		value := ""
		if j < len(src) && src[j] == '=' {
			j++
			for j < len(src) && isHTMLSpace(src[j]) {
				j++
			}
			if j < len(src) && (src[j] == '"' || src[j] == '\'') {
				quote := src[j]
				j++
				end := strings.IndexByte(src[j:], quote)
				if end < 0 {
					return t, false
				}
				value = src[j : j+end]
				j += end + 1
			} else {
				valueStart := j
				for j < len(src) && !isHTMLSpace(src[j]) && src[j] != '>' {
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
	return t, false
}

// skipPast returns the index just after the closing tag of name, or the end of the text.
func skipPast(src string, from int, name string) int {
	lower := strings.ToLower(src[from:])
	at := strings.Index(lower, "</"+name)
	if at < 0 {
		return len(src)
	}
	end := strings.IndexByte(src[from+at:], '>')
	if end < 0 {
		return len(src)
	}
	return from + at + end + 1
}

func isASCIILetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

func isHTMLSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' }

// textWriter builds the text, folding runs of white space into one space as a browser does.
type textWriter struct {
	buf          []byte
	pendingSpace bool
}

func (w *textWriter) len() int               { return len(w.buf) }
func (w *textWriter) String() string         { return string(w.buf) }
func (w *textWriter) since(start int) string { return string(w.buf[min(start, len(w.buf)):]) }

func (w *textWriter) atLineStart() bool {
	return len(w.buf) == 0 || w.buf[len(w.buf)-1] == '\n'
}

func (w *textWriter) text(s string) {
	for _, r := range s {
		switch r {
		case ' ', '\t', '\n', '\r', '\f', 0x00A0, 0x200B, 0xFEFF: // also no-break space, zero-width space, byte order mark
			w.pendingSpace = true
		default:
			if w.pendingSpace && !w.atLineStart() {
				w.buf = append(w.buf, ' ')
			}
			w.pendingSpace = false
			w.buf = append(w.buf, string(r)...)
		}
	}
}

// newline ends the current line, leaving at most count line breaks in a row.
func (w *textWriter) newline(count int) {
	w.pendingSpace = false
	if len(w.buf) == 0 {
		return
	}
	have := 0
	for i := len(w.buf) - 1; i >= 0 && w.buf[i] == '\n'; i-- {
		have++
	}
	for ; have < count; have++ {
		w.buf = append(w.buf, '\n')
	}
}
