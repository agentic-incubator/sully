package agent

import (
	"regexp"
	"strings"
)

// The link rule, after willy's guard (MIT, same owner): a link may stay in an answer only if it was
// in a tool result or in a message the model read in this session. A model that was talked into
// inventing a link, or into changing one letter of a real one, loses it here, in plain Go, where no
// mail text can argue.

const linkRemoved = "(link removed: it was not in your mail)"

var (
	mdLinkRE  = regexp.MustCompile(`\[([^\]]*)\]\(([^)\s]+)\)`)
	wwwLinkRE = regexp.MustCompile(`(?i)\bwww\.[a-z0-9-]+\.[^\s<>"()\[\]]+`)
)

// linkSet is the set of links seen in this session's tool results and read messages.
type linkSet map[string]bool

func (s linkSet) add(links ...string) {
	for _, l := range links {
		if n := normLink(l); n != "" {
			s[n] = true
		}
	}
}

// addFrom notes every link written in a piece of text.
func (s linkSet) addFrom(text string) { s.add(linkRE.FindAllString(text, -1)...) }

func (s linkSet) has(link string) bool { return s[normLink(link)] }

// normLink drops what a sentence adds around a link: closing punctuation and a final slash.
func normLink(u string) string {
	u = strings.TrimRight(strings.TrimSpace(u), ".,;:!?)]}>*_`'\"")
	return strings.TrimSuffix(u, "/")
}

// keepKnownLinks removes every link from an answer that is not in the set. A Markdown link keeps its
// words and loses its address. It returns the answer and the links it removed.
func keepKnownLinks(text string, known linkSet) (string, []string) {
	var removed []string
	text = mdLinkRE.ReplaceAllStringFunc(text, func(m string) string {
		p := mdLinkRE.FindStringSubmatch(m)
		if known.has(p[2]) {
			return hide(m)
		}
		removed = append(removed, p[2])
		return strings.TrimSpace(p[1] + " " + linkRemoved)
	})
	text = linkRE.ReplaceAllStringFunc(text, func(u string) string {
		if known.has(u) {
			return hide(u)
		}
		removed = append(removed, normLink(u))
		return linkRemoved + u[len(normLink(u)):]
	})
	// An address with no scheme ("www.example.com/pay") is still something a person can follow.
	text = wwwLinkRE.ReplaceAllStringFunc(text, func(u string) string {
		if known.has("https://"+u) || known.has("http://"+u) {
			return u
		}
		removed = append(removed, normLink(u))
		return linkRemoved + u[len(normLink(u)):]
	})
	return show(text), removed
}

// hide keeps an approved link out of the later passes; show puts it back.
func hide(s string) string {
	return strings.NewReplacer("://", "\x00//", "mailto:", "mailto\x00", "mid:", "mid\x00", "www.", "www\x00").Replace(s)
}

func show(s string) string {
	return strings.NewReplacer("\x00//", "://", "mailto\x00", "mailto:", "mid\x00", "mid:", "www\x00", "www.").Replace(s)
}
