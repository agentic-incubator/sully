package engine

import (
	"regexp"
	"strings"
)

var (
	thinkRE     = regexp.MustCompile(`(?s)<think>.*?</think>`)
	thinkTailRE = regexp.MustCompile(`(?s)^.*?</think>`)
)

// StripThinking removes the reasoning some models write before their answer (<think> ... </think>)
// and the spaces around what is left. Reasoning sent in its own field is never read at all.
func StripThinking(s string) string {
	s = thinkRE.ReplaceAllString(s, "")
	// Some servers cut the opening tag and leave only the closing one.
	if strings.Contains(s, "</think>") && !strings.Contains(s, "<think>") {
		s = thinkTailRE.ReplaceAllString(s, "")
	}
	return strings.TrimSpace(s)
}
