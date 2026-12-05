package applemail

import (
	"bytes"
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Limits while reading a message's text into memory.
const (
	maxPartBytes = 8 << 20 // decoded bytes kept from one text part
	maxMIMEDepth = 12      // nested multiparts
)

// textPart is the readable text found in a message or in one part of it.
type textPart struct {
	text  string
	html  bool // the text was converted from HTML
	links []string
	found bool
}

// extractText pulls the readable text and every link out of a mail message.
// It reports found=false when the message has no text part (for example a partly downloaded one).
func extractText(raw []byte) textPart {
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return textPart{}
	}
	p := walkPart(textproto.MIMEHeader(msg.Header), msg.Body, 0)
	p.text = tidyText(p.text)
	p.links = uniqueStrings(p.links)
	if strings.TrimSpace(p.text) == "" {
		p.found = false
	}
	return p
}

func walkPart(h textproto.MIMEHeader, body io.Reader, depth int) textPart {
	if depth > maxMIMEDepth {
		return textPart{}
	}
	mediaType, params, err := mime.ParseMediaType(h.Get("Content-Type"))
	if err != nil || mediaType == "" {
		mediaType, params = "text/plain", map[string]string{}
	}
	mediaType = strings.ToLower(mediaType)

	if strings.HasPrefix(mediaType, "multipart/") {
		boundary := params["boundary"]
		if boundary == "" {
			return textPart{}
		}
		var parts []textPart
		mr := multipart.NewReader(body, boundary)
		for {
			// NextRawPart leaves the transfer encoding alone, so every part is decoded the same way below.
			part, err := mr.NextRawPart()
			if err != nil {
				break
			}
			parts = append(parts, walkPart(part.Header, part, depth+1))
		}
		if mediaType == "multipart/alternative" {
			return pickAlternative(parts)
		}
		return joinParts(parts)
	}

	if isAttachment(h, params) {
		return textPart{}
	}
	switch mediaType {
	case "text/plain":
		text := decodeCharset(decodeTransfer(body, h.Get("Content-Transfer-Encoding")), params["charset"])
		return textPart{text: text, links: linksInText(text), found: true}
	case "text/html":
		source := decodeCharset(decodeTransfer(body, h.Get("Content-Transfer-Encoding")), params["charset"])
		text, links := htmlToText(source)
		return textPart{text: text, html: true, links: links, found: true}
	}
	return textPart{}
}

// isAttachment reports whether a part is a file rather than the message's own text.
func isAttachment(h textproto.MIMEHeader, typeParams map[string]string) bool {
	disposition, params, err := mime.ParseMediaType(h.Get("Content-Disposition"))
	if err == nil {
		if strings.EqualFold(disposition, "attachment") || params["filename"] != "" {
			return true
		}
	}
	return typeParams["name"] != ""
}

// pickAlternative chooses among versions of the same content: plain text when there is some,
// otherwise the HTML version. Links are kept from every version.
func pickAlternative(parts []textPart) textPart {
	var chosen textPart
	var links []string
	for _, p := range parts {
		links = append(links, p.links...)
	}
	for _, wantHTML := range []bool{false, true} {
		for _, p := range parts {
			if p.found && p.html == wantHTML && strings.TrimSpace(p.text) != "" {
				chosen = p
				chosen.links = links
				return chosen
			}
		}
	}
	return textPart{links: links}
}

// joinParts puts the text parts of a mixed message one after another.
func joinParts(parts []textPart) textPart {
	out := textPart{html: true}
	var texts []string
	for _, p := range parts {
		out.links = append(out.links, p.links...)
		if !p.found || strings.TrimSpace(p.text) == "" {
			continue
		}
		out.found = true
		if !p.html {
			out.html = false
		}
		texts = append(texts, strings.TrimSpace(p.text))
	}
	out.text = strings.Join(texts, "\n\n")
	return out
}

// decodeTransfer undoes quoted-printable or base64. On damaged input it keeps what decoded.
func decodeTransfer(body io.Reader, encoding string) []byte {
	var r io.Reader
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "quoted-printable":
		r = quotedprintable.NewReader(body)
	case "base64":
		r = base64.NewDecoder(base64.StdEncoding, body)
	default:
		r = body
	}
	data, _ := io.ReadAll(io.LimitReader(r, maxPartBytes))
	return data
}

var urlPattern = regexp.MustCompile(`https?://[^\s<>"'\x60\\^{}|]+`)

// linksInText finds the web links in plain text.
func linksInText(text string) []string {
	var out []string
	for _, u := range urlPattern.FindAllString(text, -1) {
		u = strings.TrimRight(u, ".,;:!?)]*")
		if len(u) > len("https://") {
			out = append(out, u)
		}
	}
	return out
}

func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

var (
	trailingSpace = regexp.MustCompile(`[ \t]+\n`)
	manyNewlines  = regexp.MustCompile(`\n{3,}`)
)

// tidyText normalises line endings and squeezes runs of blank lines.
func tidyText(s string) string {
	s = strings.ToValidUTF8(s, string(utf8.RuneError))
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = trailingSpace.ReplaceAllString(s, "\n")
	s = manyNewlines.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(s)
}

// truncateRunes cuts text to at most max characters, never in the middle of one. max <= 0 means no limit.
func truncateRunes(s string, limit int) (string, bool) {
	if limit <= 0 {
		return s, false
	}
	count := 0
	for i := range s {
		if count == limit {
			return s[:i], true
		}
		count++
	}
	return s, false
}
