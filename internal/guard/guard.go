// Package guard is sully's last check on anything a model wrote from mail: a brief, an annual review.
//
// Mail is written by strangers, and some of it tries to give the model instructions. The first line of
// defence is that the brief writer has no tools, so a planted instruction can't make it do anything but
// write. What is left is a misleading text. guard checks that text in plain Go, where no mail can talk
// its way past it:
//
//   - Links: every link must be one that really was in the window's mail, or one sully built itself.
//     Anything else (a link the model was talked into inventing, or a lookalike with one letter
//     changed) is removed. The words of a link stay.
//   - Heads-up: mail that looked like instructions to an AI is listed in a section Go writes, so the
//     reader knows someone tried, whatever the model wrote. A Heads-up section the model wrote is dropped.
//   - Amounts (for the annual review): every amount of money must be one the caller computed.
//
// Adapted from willy's guard package (MIT, same owner).
package guard

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// HeadsUpHeading is the heading of the section guard writes.
const HeadsUpHeading = "Heads-up"

// Facts is what really was in the window's mail.
type Facts struct {
	// Links is every address the text may link to: links found in message bodies, List-Unsubscribe
	// links, and the links sully built to open a message in the mail client or the browser.
	Links []string
	// Flagged lists the messages that looked like instructions to an AI.
	Flagged []Flag
}

// Flag is one message that looked like instructions to an AI.
type Flag struct {
	Sender  string // who it is from: a name, an address, or both
	Subject string
}

// Report says what Apply changed.
type Report struct {
	LinksRemoved int      // how many links were taken out
	Removed      []string // their addresses, for the log; never shown in the text
	Flagged      int      // how many messages are listed under Heads-up
}

// Apply checks a written text against the facts: it removes every link that was not in the mail, drops
// any Heads-up section the model wrote, and writes its own when there is something to report. The
// Heads-up section goes last, before a closing line in italics if the text ends with one.
func Apply(md string, facts Facts) (string, Report) {
	var r Report
	md = dropSection(md, HeadsUpHeading)
	md, r.Removed = Links(md, facts.Links)
	r.LinksRemoved = len(r.Removed)
	r.Flagged = len(facts.Flagged)

	section := headsUp(facts.Flagged, r.LinksRemoved)
	if section == "" {
		return md, r
	}
	// A sender or a subject could carry a link of its own into the section.
	section, _ = Links(section, facts.Links)
	body, footer := splitFooter(md)
	out := strings.TrimRight(body, "\n") + "\n\n" + section
	if footer != "" {
		out += "\n" + footer
	}
	return out, r
}

var (
	// [words](address) and ![words](address).
	mdLinkRE = regexp.MustCompile(`!?\[([^\]]*)\]\(\s*<?([^)\s>]+)>?(?:\s+"[^"]*")?\s*\)`)
	// An address written out: anything with "://", and the three schemes without slashes that open
	// something on a computer.
	bareRE = regexp.MustCompile(`(?i)\b(?:[a-z][a-z0-9+.-]*://|mailto:|mid:|message:)[^\s<>"()\[\]]+`)
	// "www.example.com/pay" has no scheme and is still something a person can follow.
	wwwRE = regexp.MustCompile(`(?i)\bwww\.[a-z0-9-]+\.[^\s<>"()\[\]]+`)
)

const linkRemoved = "(link removed)"

// Links removes every link that is not in allowed. A Markdown link keeps its words and loses its
// address; an address written out is replaced by "(link removed)". It returns the text and the
// addresses it removed.
func Links(md string, allowed []string) (string, []string) {
	return links(md, allowed, linkRemoved, false)
}

// LinksMarked is Links for a text with no Heads-up section to say that links were taken out: notice
// stands where each removed address stood, also after the words of a Markdown link. `sully ask` uses
// it for an answer, so the brief and the answer go by one rule for what a link is and which may stay.
func LinksMarked(md string, allowed []string, notice string) (string, []string) {
	return links(md, allowed, notice, true)
}

// LinksIn lists every address written out in a text, as Links and LinksMarked find them: anything
// with "://", and "mailto:", "mid:" and "message:" addresses. A caller that collects the allowed
// links from text uses it, so that what is collected and what is checked are found the same way.
func LinksIn(text string) []string { return bareRE.FindAllString(text, -1) }

// links is the one link rule. notice takes the place of an address written out; with marked it also
// follows the words of a Markdown link that lost its address.
func links(md string, allowed []string, notice string, marked bool) (string, []string) {
	ok := map[string]bool{}
	for _, l := range allowed {
		if n := norm(l); n != "" {
			ok[n] = true
		}
	}
	var removed []string
	md = mdLinkRE.ReplaceAllStringFunc(md, func(m string) string {
		p := mdLinkRE.FindStringSubmatch(m)
		if ok[norm(p[2])] && !strings.HasPrefix(m, "!") {
			return hide(m)
		}
		removed = append(removed, p[2])
		if marked && !ok[norm(p[2])] {
			return strings.TrimSpace(p[1] + " " + notice)
		}
		return p[1] // also a picture of a known address: it goes, and nothing untrue is said about it
	})
	md = bareRE.ReplaceAllStringFunc(md, func(u string) string {
		if ok[norm(u)] {
			return hide(u)
		}
		removed = append(removed, norm(u))
		return notice + u[len(norm(u)):]
	})
	md = wwwRE.ReplaceAllStringFunc(md, func(u string) string {
		if ok[norm("https://"+u)] || ok[norm("http://"+u)] {
			return u
		}
		removed = append(removed, norm(u))
		return notice + u[len(norm(u)):]
	})
	return show(md), removed
}

// hide keeps an approved link out of the later passes; show puts it back.
func hide(s string) string {
	return strings.NewReplacer("://", "\x00//", "mailto:", "mailto\x00", "mid:", "mid\x00", "message:", "message\x00", "www.", "www\x00",
		"MAILTO:", "MAILTO\x00", "MID:", "MID\x00", "MESSAGE:", "MESSAGE\x00", "WWW.", "WWW\x00").Replace(s)
}

func show(s string) string {
	return strings.NewReplacer("\x00//", "://", "mailto\x00", "mailto:", "mid\x00", "mid:", "message\x00", "message:", "www\x00", "www.",
		"MAILTO\x00", "MAILTO:", "MID\x00", "MID:", "MESSAGE\x00", "MESSAGE:", "WWW\x00", "WWW.").Replace(s)
}

// norm drops what a sentence adds around a link: closing punctuation and a final slash.
func norm(u string) string {
	u = strings.TrimRight(strings.TrimSpace(u), ".,;:!?)]}>*_`'\"")
	return strings.TrimSuffix(u, "/")
}

var headingRE = regexp.MustCompile(`^(#{1,6})\s+(.*)$`)

// dropSection removes a section by its heading, whatever count or marks follow the name, up to the
// next heading of the same or a higher level. A closing line in italics after it is kept.
func dropSection(md, heading string) string {
	lines := strings.Split(md, "\n")
	var out []string
	level := 0 // > 0 while inside the section being dropped
	dropped := false
	for _, line := range lines {
		if m := headingRE.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
			if level > 0 && len(m[1]) <= level {
				level = 0
			}
			if level == 0 && sameHeading(m[2], heading) {
				level, dropped = len(m[1]), true
				continue
			}
		}
		if level > 0 {
			if isFooterLine(line) {
				out = append(out, "", line)
			}
			continue
		}
		out = append(out, line)
	}
	if !dropped {
		return md
	}
	// Close the gap the section left: never more than one empty line in a row.
	tidy := out[:0]
	for i, line := range out {
		if strings.TrimSpace(line) == "" && i > 0 && strings.TrimSpace(out[i-1]) == "" {
			continue
		}
		tidy = append(tidy, line)
	}
	text := strings.TrimRight(strings.Join(tidy, "\n"), "\n")
	if strings.HasSuffix(md, "\n") {
		text += "\n"
	}
	return text
}

var countRE = regexp.MustCompile(`\s*\(\d+\)\s*$`)

func sameHeading(written, want string) bool {
	w := strings.NewReplacer("*", "", "_", "", "`", "", ":", "").Replace(written)
	w = countRE.ReplaceAllString(strings.TrimSpace(w), "")
	fold := func(s string) string { return strings.ToLower(strings.NewReplacer("-", "", " ", "").Replace(s)) }
	return fold(w) == fold(want)
}

// isFooterLine reports whether a line is a closing remark in italics: "*Filed: 131 into 2026/12.*".
func isFooterLine(line string) bool {
	t := strings.TrimSpace(line)
	if len(t) < 3 {
		return false
	}
	for _, mark := range []string{"*", "_"} {
		if strings.HasPrefix(t, mark) && strings.HasSuffix(t, mark) && !strings.HasPrefix(t, mark+mark) && !strings.HasSuffix(t, mark+mark) &&
			!strings.HasPrefix(t, mark+" ") {
			return true
		}
	}
	return false
}

// splitFooter cuts a text into its body and the closing lines in italics it ends with, if any.
func splitFooter(md string) (body, footer string) {
	lines := strings.Split(strings.TrimRight(md, "\n"), "\n")
	end := len(lines)
	for end > 0 && (isFooterLine(lines[end-1]) || strings.TrimSpace(lines[end-1]) == "") {
		end--
	}
	rest := strings.TrimSpace(strings.Join(lines[end:], "\n"))
	if rest == "" {
		return md, ""
	}
	return strings.Join(lines[:end], "\n"), rest + "\n"
}

// maxListed is how many flagged messages the Heads-up section names before it folds the rest.
const maxListed = 10

// headsUp writes the Heads-up section, or "" when there is nothing to report. One line per message:
// who sent it and its subject. The mail's own words go no further than that. The line about links
// covers both reasons a link is not among Facts.Links: the model made it up, or the caller left out
// the links of a message that looked like instructions (package brief does).
func headsUp(flags []Flag, linksRemoved int) string {
	if len(flags) == 0 && linksRemoved == 0 {
		return ""
	}
	var lines []string
	for i, f := range flags {
		if i == maxListed {
			lines = append(lines, fmt.Sprintf("- and %d more", len(flags)-maxListed))
			break
		}
		sender, subject := clean(f.Sender, 80), clean(f.Subject, 100)
		if sender == "" {
			sender = "An unnamed sender"
		}
		if subject == "" {
			subject = "(no subject)"
		}
		lines = append(lines, fmt.Sprintf("- **%s**: \"%s\" looked like instructions to an AI and was summarized only.", sender, subject))
	}
	switch {
	case linksRemoved == 1:
		lines = append(lines, "- 1 link was removed from this text: it was not in your mail, or it came from a message listed here.")
	case linksRemoved > 1:
		lines = append(lines, fmt.Sprintf("- %d links were removed from this text: they were not in your mail, or they came from a message listed here.", linksRemoved))
	}
	count := len(flags)
	if linksRemoved > 0 {
		count++
	}
	return fmt.Sprintf("## %s (%d)\n\n%s\n", HeadsUpHeading, count, strings.Join(lines, "\n"))
}

// clean makes a sender or a subject safe to show: one line, no Markdown, not too long.
func clean(s string, limit int) string {
	s = strings.Join(strings.Fields(strings.ToValidUTF8(s, "")), " ")
	s = strings.NewReplacer("*", "", "[", "(", "]", ")", "`", "", "#", "", "|", "/", "<", "", ">", "", "\"", "'").Replace(s)
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > limit {
		r := []rune(s)
		s = strings.TrimSpace(string(r[:limit])) + "..."
	}
	return s
}
