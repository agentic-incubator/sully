package textcut

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// The cases of every cut helper this package replaced: the Apple Mail and Thunderbird bridges, the
// agent's reader and the embedding indexer.
func TestRunes(t *testing.T) {
	umlauts := strings.Repeat("ü", 5)
	cases := []struct {
		in    string
		limit int
		want  string
		cut   bool
	}{
		{"hello", 0, "hello", false},
		{"hello", -1, "hello", false},
		{"hello", 5, "hello", false},
		{"hello", 6, "hello", false},
		{"hello", 4, "hell", true},
		{"héllo", 2, "hé", true},
		{"héllo", 5, "héllo", false}, // six bytes, five characters
		{"日本語のメール", 3, "日本語", true},
		{"日本語", 3, "日本語", false},
		{"👋🏽 hi", 1, "👋", true},
		{umlauts, 3, umlauts[:6], true},
		{"", 3, "", false},
	}
	for _, c := range cases {
		got, cut := Runes(c.in, c.limit)
		if got != c.want || cut != c.cut || !utf8.ValidString(got) {
			t.Errorf("Runes(%q, %d) = %q, %v; want %q, %v", c.in, c.limit, got, cut, c.want, c.cut)
		}
	}
}

func TestBytes(t *testing.T) {
	cases := []struct {
		in    string
		limit int
		want  string
		cut   bool
	}{
		{"hello", 10, "hello", false},
		{"hello", 5, "hello", false},
		{"hello", 3, "hel", true},
		{"hello", 0, "hello", false},
		{"hello", -4, "hello", false},
		{"héllo", 2, "h", true}, // é is two bytes: never split it
		{"héllo", 3, "hé", true},
		{"日本語", 4, "日", true},
		{"日本語", 2, "", true},
		{"👋 hi", 3, "", true},
		{"", 5, "", false},
	}
	for _, c := range cases {
		got, cut := Bytes(c.in, c.limit)
		if got != c.want || cut != c.cut || !utf8.ValidString(got) {
			t.Errorf("Bytes(%q, %d) = %q, %v; want %q, %v", c.in, c.limit, got, cut, c.want, c.cut)
		}
	}
}

func FuzzCuts(f *testing.F) {
	f.Add("héllo 日本語 👋🏽", 4)
	f.Add("", 0)
	f.Add("plain", -1)
	f.Fuzz(func(t *testing.T, s string, limit int) {
		if !utf8.ValidString(s) {
			t.Skip()
		}
		byRunes, cutR := Runes(s, limit)
		byBytes, cutB := Bytes(s, limit)
		if !utf8.ValidString(byRunes) || !utf8.ValidString(byBytes) {
			t.Fatalf("a cut split a character: %q %q", byRunes, byBytes)
		}
		if !strings.HasPrefix(s, byRunes) || !strings.HasPrefix(s, byBytes) {
			t.Fatalf("a cut is not the start of the text")
		}
		if limit > 0 && (utf8.RuneCountInString(byRunes) > limit || len(byBytes) > limit) {
			t.Fatalf("a cut is longer than %d", limit)
		}
		if cutR != (byRunes != s) || cutB != (byBytes != s) {
			t.Fatalf("a cut was reported wrongly")
		}
	})
}
