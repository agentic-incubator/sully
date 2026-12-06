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
		{"a picture of a known address goes, and the notice does not say it was not in the mail",
			"![the venue](https://example.com/venue)", "the venue", []string{"https://example.com/venue"}},
		{"a picture of an invented address", "![pay](https://pay.example.net/qr.png)", "pay " + notice, []string{"https://pay.example.net/qr.png"}},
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

// What LinksIn collects from a text, the rule lets stay in a text: every kind of address the checker
// knows is one the collector finds.
func TestLinksInFindsWhatLinksChecks(t *testing.T) {
	mail := "See https://example.com/venue?a=1&b=2, write to mailto:dana@example.com, open mid:invoice-2291@acme.example " +
		"or message:%3Cinvoice-2291@acme.example%3E or message://%3Cinvoice-2291@acme.example%3E, or x-made-up://thing/1."
	found := LinksIn(mail)
	if len(found) != 6 {
		t.Fatalf("LinksIn found %q, want 6 addresses", found)
	}
	for _, check := range []func(string, []string) (string, []string){
		Links,
		func(md string, allowed []string) (string, []string) { return LinksMarked(md, allowed, "(gone)") },
	} {
		if got, removed := check(mail, found); got != mail || removed != nil {
			t.Errorf("with every address collected, the rule still removed %q:\n%s", removed, got)
		}
		if _, removed := check(mail, nil); len(removed) != 6 {
			t.Errorf("with nothing collected, the rule removed %q, want all 6", removed)
		}
	}
}
