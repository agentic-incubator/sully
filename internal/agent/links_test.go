package agent

import "testing"

// The links noted from tool results and read mail, and the links looked for in an answer, are found by
// the same rule (package guard). So a link that really was in the mail is never taken out of an answer
// for being written in a way only the checker knows.
func TestALinkThatWasNotedIsNeverTakenOut(t *testing.T) {
	mail := "Open message:%3Cinvoice-2291@acme.example%3E or message://%3Cinvoice-2291@acme.example%3E, " +
		"or mid:invoice-2291@acme.example. The form is at https://forms.example.org/deposit?ref=7&x=1, write to mailto:dana@example.com."
	known := linkSet{}
	known.addFrom(mail)
	got, removed := keepKnownLinks(mail, known)
	if got != mail || removed != nil {
		t.Errorf("removed %q from text whose every link was noted:\n%s", removed, got)
	}

	// The same text with nothing noted loses all five.
	got, removed = keepKnownLinks(mail, linkSet{})
	if len(removed) != 5 {
		t.Errorf("removed = %q, want all 5 links\n%s", removed, got)
	}
}
