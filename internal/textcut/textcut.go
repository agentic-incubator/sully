// Package textcut cuts text to a length without ever splitting a character.
//
// Mail text is cut in many places before it goes anywhere: what a bridge hands over, what a model is
// shown, what is embedded, what a log line may hold. Every one of them cuts here, so that no cut can
// leave half a character behind. The package imports nothing of sully's.
package textcut

import "unicode/utf8"

// Runes cuts s to at most limit characters and reports whether it had to. A limit of 0 or less means
// no limit.
func Runes(s string, limit int) (string, bool) {
	if limit <= 0 || len(s) <= limit { // no text has more characters than bytes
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

// Bytes cuts s to at most limit bytes, moving the cut back to the start of a character when it would
// fall inside one, and reports whether it had to. A limit of 0 or less means no limit.
func Bytes(s string, limit int) (string, bool) {
	if limit <= 0 || len(s) <= limit {
		return s, false
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit], true
}
