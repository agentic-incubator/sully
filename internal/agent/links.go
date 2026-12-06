package agent

import (
	"strings"

	"github.com/agentic-incubator/sully/internal/guard"
)

// The link rule, after willy's guard (MIT, same owner): a link may stay in an answer only if it was
// in a tool result or in a message the model read in this session. A model that was talked into
// inventing a link, or into changing one letter of a real one, loses it here, in plain Go, where no
// mail text can argue.
//
// What a link is, and how two ways of writing one compare, is decided in one place for the brief and
// for an answer: package guard.

const linkRemoved = "(link removed: it was not in your mail)"

// linkSet is the set of links seen in this session's tool results and read messages.
type linkSet map[string]bool

func (s linkSet) add(links ...string) {
	for _, l := range links {
		if l = strings.TrimSpace(l); l != "" {
			s[l] = true
		}
	}
}

// addFrom notes every link written in a piece of text.
func (s linkSet) addFrom(text string) { s.add(linkRE.FindAllString(text, -1)...) }

// keepKnownLinks removes every link from an answer that is not in the set. A Markdown link keeps its
// words and loses its address. It returns the answer and the links it removed.
func keepKnownLinks(text string, known linkSet) (string, []string) {
	allowed := make([]string, 0, len(known))
	for l := range known {
		allowed = append(allowed, l)
	}
	return guard.LinksMarked(text, allowed, linkRemoved)
}
