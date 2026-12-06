package guard

import (
	"reflect"
	"testing"
)

// LinksMarked is the same rule as Links, with a notice where a link was. `sully ask` goes by it, so an
// answer and a brief agree on what a link is.
func TestLinksMarked(t *testing.T) {
	const notice = "(link removed: it was not in your mail)"
	allowed := []string{"https://example.com/venue/", "mailto:dana@example.com", "mid:invoice-2291@acme.example"}
	cases := []struct {
		name, in, want string
		removed        []string
	}{
		{"a known link stays, with what the sentence adds around it",
			"See https://example.com/venue. Write to mailto:dana@example.com, or open mid:invoice-2291@acme.example!",
			"See https://example.com/venue. Write to mailto:dana@example.com, or open mid:invoice-2291@acme.example!", nil},
		{"a known Markdown link stays whole", "[the venue](https://example.com/venue)", "[the venue](https://example.com/venue)", nil},
		{"an invented Markdown link keeps its words and says so",
			"Pay [here](https://pay.example.net/now).", "Pay here " + notice + ".", []string{"https://pay.example.net/now"}},
		{"an invented address written out", "Pay at https://pay.example.net/now.", "Pay at " + notice + ".", []string{"https://pay.example.net/now"}},
		{"no scheme", "See www.pay.example.net/now", "See " + notice, []string{"www.pay.example.net/now"}},
		{"a lookalike", "[the venue](https://example.com.evil.example/venue)", "the venue " + notice, []string{"https://example.com.evil.example/venue"}},
		{"a picture is never kept, known address or not",
			"![the venue](https://example.com/venue)", "the venue " + notice, []string{"https://example.com/venue"}},
		{"a link that opens a message in the mail app", "open message:%3Cmade-up@example.com%3E now",
			"open " + notice + " now", []string{"message:%3Cmade-up@example.com%3E"}},
		{"a scheme of one letter, and a very long one",
			"x://made.up/one and averyveryveryverylongschemename-of-more-than-thirty-letters://made.up/two",
			notice + " and " + notice, []string{"x://made.up/one", "averyveryveryverylongschemename-of-more-than-thirty-letters://made.up/two"}},
		{"an address in angle brackets with a title", `[pay](<https://pay.example.net/now> "the venue")`, "pay " + notice, []string{"https://pay.example.net/now"}},
		{"nothing to remove", "No links here: 3 messages, 2 unread.", "No links here: 3 messages, 2 unread.", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, removed := LinksMarked(tc.in, allowed, notice)
			if got != tc.want {
				t.Errorf("text = %q\nwant   %q", got, tc.want)
			}
			if !reflect.DeepEqual(removed, tc.removed) {
				t.Errorf("removed = %q, want %q", removed, tc.removed)
			}
			// Links removes the very same addresses: one rule, two ways of saying so.
			if _, plain := Links(tc.in, allowed); !reflect.DeepEqual(plain, tc.removed) {
				t.Errorf("Links removed %q, LinksMarked %q", plain, tc.removed)
			}
		})
	}
}
