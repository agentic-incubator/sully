package thunderbird

import (
	"context"
	"fmt"
	"html"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/thunderbird/wire"
)

// Body reads one message's text from Thunderbird, cut to maxChars (0 = no limit). The text is
// held in memory only. Plain text is used when the message has it; otherwise its HTML is turned
// into text. Links holds every web and mail address found in either.
//
// UNVERIFIED: whether Thunderbird can hand over the body of a message it has not downloaded
// (it then answers ErrBodyNotLocal here) depends on the account's offline settings.
func (b *Bridge) Body(ctx context.Context, ref bridge.MessageRef, maxChars int) (bridge.Body, error) {
	account, path, ok := parseFolderRef(ref.FolderRef)
	id := ref.Ref
	if id == "" {
		id = cleanID(ref.MessageID)
	}
	if !ok || id == "" || (ref.AccountRef != "" && ref.AccountRef != account) {
		return bridge.Body{}, fmt.Errorf("%w: sully does not know where this message is in Thunderbird", bridge.ErrNotFound)
	}
	var res wire.BodyResult
	if err := b.call(ctx, wire.OpBody, wire.BodyArgs{Account: account, Path: path, ID: id}, &res); err != nil {
		return bridge.Body{}, err
	}
	fromHTML, links := htmlToText(res.HTML)
	text := strings.ReplaceAll(res.Plain, "\r\n", "\n")
	if strings.TrimSpace(text) == "" {
		text = fromHTML
	}
	text = strings.TrimRightFunc(text, unicode.IsSpace)
	links = uniqueStrings(append(linksInText(res.Plain), links...))
	text, cut := cutRunes(text, maxChars)
	return bridge.Body{Text: text, Links: links, Truncated: cut || res.Truncated}, nil
}

// cutRunes cuts s to at most limit characters (0 = no limit) and reports whether it had to.
func cutRunes(s string, limit int) (string, bool) {
	if limit <= 0 || utf8.RuneCountInString(s) <= limit {
		return s, false
	}
	n := 0
	for i := range s {
		if n == limit {
			return s[:i], true
		}
		n++
	}
	return s, false
}

func uniqueStrings(list []string) []string {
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

var textLink = regexp.MustCompile(`(?i)\b(?:https?://|mailto:)[^\s<>"'` + "`" + `]+`)

// linksInText finds the web and mail addresses written out in plain text.
func linksInText(s string) []string {
	var out []string
	for _, hit := range textLink.FindAllString(s, -1) {
		out = append(out, strings.TrimRight(hit, ".,;:!?)]}"))
	}
	return out
}

// Elements whose contents are never shown to a reader.
var htmlHidden = map[string]bool{"script": true, "style": true, "title": true, "head": true, "template": true, "noscript": true, "svg": true}

// Elements that start on a new line, and those that also leave an empty line.
var (
	htmlLine  = map[string]bool{"br": true, "div": true, "tr": true, "li": true, "ul": true, "ol": true, "table": true, "hr": true, "dt": true, "dd": true, "pre": true, "section": true, "article": true, "header": true, "footer": true}
	htmlSpace = map[string]bool{"p": true, "h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true, "blockquote": true}
)

// htmlToText turns an HTML mail into readable text and collects its links. It is deliberately
// simple: it does not run or load anything, it only reads. Scripts, styles and comments are
// dropped; paragraphs and list items start on their own lines; a link whose text is not its
// address is followed by the address in brackets.
func htmlToText(src string) (string, []string) {
	var (
		out      textBuilder
		links    []string
		href     string
		linkFrom int
	)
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
				break
			}
			i += 4 + end + 3
			continue
		}
		gt := strings.IndexByte(src[i:], '>')
		if gt < 0 {
			break // a tag that never ends: nothing after it is text
		}
		tag := src[i+1 : i+gt]
		i += gt + 1
		closing := strings.HasPrefix(tag, "/")
		name := tagName(strings.TrimPrefix(tag, "/"))
		switch {
		case name == "":
			// "<" that is not a tag (a doctype, a processing instruction, "a < b"): dropped
		case !closing && htmlHidden[name]:
			end := strings.Index(strings.ToLower(src[i:]), "</"+name)
			if end < 0 {
				return out.String(), uniqueStrings(links)
			}
			i += end
		case name == "a" && !closing:
			href = cleanHref(attribute(tag, "href"))
			linkFrom = out.len()
			if href != "" {
				links = append(links, href)
			}
		case name == "a" && closing:
			if href != "" && !strings.Contains(out.since(linkFrom), strings.TrimPrefix(href, "mailto:")) {
				out.text(" (" + href + ")")
			}
			href = ""
		case htmlSpace[name]:
			out.newlines(2)
		case htmlLine[name]:
			out.newlines(1)
			if name == "li" && !closing {
				out.text("- ")
			}
		case name == "td" || name == "th":
			if closing {
				out.text(" ")
			}
		}
	}
	return out.String(), uniqueStrings(links)
}

// tagName returns the lowercase element name at the start of a tag's inside, or "".
func tagName(tag string) string {
	end := 0
	for end < len(tag) && (tag[end] >= 'a' && tag[end] <= 'z' || tag[end] >= 'A' && tag[end] <= 'Z' || end > 0 && tag[end] >= '0' && tag[end] <= '9') {
		end++
	}
	return strings.ToLower(tag[:end])
}

var attributePattern = regexp.MustCompile(`(?is)\s([a-z][a-z0-9-]*)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+))`)

// attribute returns the value of one attribute of a tag, or "".
func attribute(tag, name string) string {
	for _, m := range attributePattern.FindAllStringSubmatch(tag, -1) {
		if strings.EqualFold(m[1], name) {
			return html.UnescapeString(m[2] + m[3] + m[4])
		}
	}
	return ""
}

// cleanHref keeps web and mail addresses and drops everything else (javascript:, data:, cid:,
// and links within the page).
func cleanHref(raw string) string {
	href := strings.TrimSpace(raw)
	lower := strings.ToLower(href)
	for _, scheme := range []string{"http://", "https://", "mailto:"} {
		if strings.HasPrefix(lower, scheme) && len(href) > len(scheme) {
			return href
		}
	}
	return ""
}

// textBuilder collects text, squeezing runs of white space and keeping at most one empty line.
type textBuilder struct {
	buf     []byte
	pending int  // line breaks owed before the next text
	space   bool // a space is owed before the next text
}

func (w *textBuilder) len() int { return len(w.buf) }

func (w *textBuilder) since(start int) string { return string(w.buf[min(start, len(w.buf)):]) }

func (w *textBuilder) String() string { return string(w.buf) }

func (w *textBuilder) newlines(n int) {
	w.pending = max(w.pending, n)
	w.space = false
}

func (w *textBuilder) text(s string) {
	for _, r := range s {
		if unicode.IsSpace(r) || r == 0xA0 {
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
