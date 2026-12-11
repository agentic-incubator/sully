package view

import "strings"

// Match reports whether text fits a pattern. A * stands for any run of characters, upper and lower
// case are the same, and everything else is taken literally: "[Gmail]/Sent Mail" and "[list] *" mean
// just what they say. Views and filing rules share it, so a pattern means one thing everywhere.
func Match(pattern, text string) bool {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(pattern)), "*")
	text = strings.ToLower(strings.TrimSpace(text))
	if len(parts) == 1 {
		return text == parts[0]
	}
	first, last := parts[0], parts[len(parts)-1]
	if !strings.HasPrefix(text, first) {
		return false
	}
	text = text[len(first):]
	if len(text) < len(last) || !strings.HasSuffix(text, last) {
		return false
	}
	text = text[:len(text)-len(last)]
	for _, part := range parts[1 : len(parts)-1] {
		i := strings.Index(text, part)
		if i < 0 {
			return false
		}
		text = text[i+len(part):]
	}
	return true
}

// MatchAny reports whether any value fits any pattern.
func MatchAny(patterns []string, values ...string) bool {
	for _, p := range patterns {
		for _, v := range values {
			if Match(p, v) {
				return true
			}
		}
	}
	return false
}
