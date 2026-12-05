package query

import (
	"slices"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
)

func loopSubjects(ls []Loop) []string {
	out := make([]string, len(ls))
	for i, l := range ls {
		out[i] = l.Subject
	}
	return out
}

func TestNeedsYou(t *testing.T) {
	mb := newMailbox(t)
	e := mb.engine(Options{})

	check := func(name string, opts LoopOptions, want ...string) []Loop {
		t.Helper()
		got, err := e.NeedsYou(ctx, opts)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		assertMetadataOnly(t, name, got)
		if !slices.Equal(loopSubjects(got), want) {
			t.Errorf("%s = %v, want %v", name, loopSubjects(got), want)
		}
		return got
	}

	// Newest first. Not the answered parking permit, the mail in the trash, the note to self, the thread
	// Dana answered, the mail she is only copied on, the 120 status mails her client marks answered, or
	// anything a list or a machine sent (the shop's noreply@ address carries no header saying so).
	loops := check("needs you", LoopOptions{}, "Lunch on Friday?", "Kitchen remodel quote", "Venue deposit", "Statement of work")
	lunch, kitchen, sow := loops[0], loops[1], loops[3]
	if lunch.Message.ID != mb.id("r1@tailspin.example") || lunch.MessageCount != 1 || lunch.DaysWaiting != 0 || lunch.VIP ||
		!lunch.Since.Equal(ago(30*time.Minute)) || len(lunch.With) != 1 || lunch.With[0] != (Address{Name: "Riley Chen", Email: riley.Email}) {
		t.Errorf("Lunch on Friday? = %+v", lunch)
	}
	if kitchen.Message.ID != mb.id("k5@northwind.example") || kitchen.MessageCount != 5 || kitchen.ThreadID == 0 ||
		kitchen.ThreadID != kitchen.Message.ThreadID || kitchen.Message.Subject != "Re: Kitchen remodel quote" || kitchen.Message.From.Email != priya.Email {
		t.Errorf("Kitchen remodel quote = %+v", kitchen)
	}
	if sow.Message.ID != mb.id("c3@acme.example") || sow.DaysWaiting != 38 || sow.MessageCount != 3 {
		t.Errorf("Statement of work = %+v", sow)
	}

	// VIPs first, by pattern, address or domain.
	for _, vip := range [][]string{{"*@acme.example"}, {"SAM@acme.example", ""}, {"acme.example"}, {"nobody@nowhere.example", " *@ACME.example "}} {
		got := check("with a VIP", LoopOptions{VIP: vip}, "Venue deposit", "Statement of work", "Lunch on Friday?", "Kitchen remodel quote")
		if !got[0].VIP || !got[1].VIP || got[2].VIP || got[3].VIP {
			t.Errorf("VIP %v: flags = %v %v %v %v", vip, got[0].VIP, got[1].VIP, got[2].VIP, got[3].VIP)
		}
	}
	check("the last week", LoopOptions{Since: ago(7 * day)}, "Lunch on Friday?", "Kitchen remodel quote", "Venue deposit")
	check("the last hour", LoopOptions{Since: ago(time.Hour)}, "Lunch on Friday?")
	check("nothing yet", LoopOptions{Since: fixedNow})
	check("copied too", LoopOptions{IncludeCC: true},
		"Lunch on Friday?", "Kitchen remodel quote", "Venue deposit", "Quarterly review agenda", "Statement of work")
	check("limit", LoopOptions{Limit: 2, VIP: []string{"riley@tailspin.example"}}, "Lunch on Friday?", "Kitchen remodel quote")

	// A shorter horizon on the engine does what Since does.
	short := mb.engine(Options{LoopHorizon: 7 * day})
	got, err := short.NeedsYou(ctx, LoopOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(loopSubjects(got), []string{"Lunch on Friday?", "Kitchen remodel quote", "Venue deposit"}) {
		t.Errorf("with a 7 day horizon = %v", loopSubjects(got))
	}
}

// An answer closes the loop wherever it lands: later in the same conversation, or citing the mail from
// another one.
func TestNeedsYouClosesWhenAnswered(t *testing.T) {
	mb := newMailbox(t)
	// Dana answers Riley, but the two computers' clocks disagree: her reply is stamped a minute before the
	// mail it answers, so Riley's mail is still the latest of the conversation.
	mb.put(msg{account: "g", folder: "[Gmail]/Sent Mail", id: "r2@example.com", from: dana, to: []bridge.Address{riley},
		subject: "Friday works (was: lunch)", at: ago(31 * time.Minute), seen: true, replyTo: "r1@tailspin.example"})
	// A draft answer to Priya is not an answer.
	mb.put(msg{account: "g", folder: "[Gmail]/Drafts", id: "k6@example.com", from: dana, to: []bridge.Address{priya},
		subject: "Re: Kitchen remodel quote", at: ago(time.Hour), seen: true, replyTo: "k5@northwind.example"})
	// Dana answers Sam in the same conversation.
	mb.put(msg{account: "o", folder: "Sent Items", id: "s2@contoso.example", from: danaWork, to: []bridge.Address{sam},
		subject: "Re: Venue deposit", at: ago(time.Hour), seen: true, replyTo: "s1@acme.example"})

	e := mb.engine(Options{})
	got, err := e.NeedsYou(ctx, LoopOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(loopSubjects(got), []string{"Kitchen remodel quote", "Statement of work"}) {
		t.Errorf("after answering Riley and Sam = %v, want the kitchen quote and the statement of work", loopSubjects(got))
	}
}

func TestWaitingOn(t *testing.T) {
	mb := newMailbox(t)
	e := mb.engine(Options{})

	check := func(after time.Duration, want ...string) []Loop {
		t.Helper()
		got, err := e.WaitingOn(ctx, after)
		if err != nil {
			t.Fatal(err)
		}
		assertMetadataOnly(t, "waiting on", got)
		if !slices.Equal(loopSubjects(got), want) {
			t.Errorf("waiting more than %s = %v, want %v", after, loopSubjects(got), want)
		}
		return got
	}

	// The longest wait first. Never the note to self or the draft.
	loops := check(3*day, "Q3 VAT return", "Signed lease attached")
	vat, lease := loops[0], loops[1]
	if vat.Message.ID != mb.id("v4@example.com") || vat.DaysWaiting != 17 || vat.MessageCount != 4 || vat.VIP ||
		len(vat.With) != 1 || vat.With[0] != (Address{Name: "Lee Wong", Email: lee.Email}) || vat.Message.From.Email != meGmail {
		t.Errorf("Q3 VAT return = %+v", vat)
	}
	if lease.Message.ID != mb.id("l1@example.com") || lease.DaysWaiting != 5 || lease.With[0].Email != landlord.Email ||
		len(lease.Message.Attachments) != 1 {
		t.Errorf("Signed lease attached = %+v", lease)
	}
	check(12*time.Hour, "Q3 VAT return", "Signed lease attached", "Paint colours")
	all := check(time.Hour, "Q3 VAT return", "Signed lease attached", "Paint colours", "Offsite planning")
	if offsite := all[3]; len(offsite.With) != 2 || offsite.With[0].Email != morgan.Email || offsite.With[1].Email != sam.Email || offsite.MessageCount != 3 {
		t.Errorf("Offsite planning = %+v", offsite)
	}
	check(0, "Q3 VAT return", "Signed lease attached", "Paint colours", "Offsite planning")
	check(-time.Hour, "Q3 VAT return", "Signed lease attached", "Paint colours", "Offsite planning")
	check(10*day, "Q3 VAT return")
	check(30 * day)

	// Past the horizon, silence is the answer.
	short := mb.engine(Options{LoopHorizon: 10 * day})
	got, err := short.WaitingOn(ctx, 3*day)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(loopSubjects(got), []string{"Signed lease attached"}) {
		t.Errorf("with a 10 day horizon = %v", loopSubjects(got))
	}
}

func TestStripReply(t *testing.T) {
	for in, want := range map[string]string{
		"Re: Kitchen remodel quote":      "Kitchen remodel quote",
		"RE: Fwd:  re: Paint colours":    "Paint colours",
		"FW: Offsite planning":           "Offsite planning",
		"Regarding the lease":            "Regarding the lease",
		"Re:":                            "",
		"":                               "",
		"  Lunch on Friday?  ":           "Lunch on Friday?",
		"Fwd:Re:Statement of work (Re:)": "Statement of work (Re:)",
	} {
		if got := stripReply(in); got != want {
			t.Errorf("stripReply(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestVIPMatcher(t *testing.T) {
	vip := vipMatcher([]string{"sam@acme.example", "*@northwind.example", "fabrikam.example", "ceo*@*.example", " "})
	for email, want := range map[string]bool{
		"sam@acme.example":            true,
		"SAM@ACME.example":            true,
		"morgan@acme.example":         false,
		"priya@northwind.example":     true,
		"priya@northwind.example.eu":  false,
		"lee@fabrikam.example":        true,
		"lee@mail.fabrikam.example":   true,
		"lee@notfabrikam.example":     false,
		"ceo-office@tailspin.example": true,
		"ceo@example":                 false,
		"":                            false,
	} {
		if got := vip(email); got != want {
			t.Errorf("vip(%q) = %v, want %v", email, got, want)
		}
	}
	if vipMatcher(nil)("sam@acme.example") {
		t.Error("an empty VIP list matches nobody")
	}
	for _, c := range []struct {
		pattern, s string
		want       bool
	}{
		{"*", "", true}, {"*", "anything", true}, {"a*", "abc", true}, {"*c", "abc", true}, {"a*c", "abc", true}, {"a*c", "ac", true},
		{"a*b*c", "a-b-c", true}, {"a*b*c", "acb", false}, {"abc", "abc", true}, {"abc", "abcd", false}, {"a*a", "a", false},
	} {
		if got := wildcardMatch(c.pattern, c.s); got != c.want {
			t.Errorf("wildcardMatch(%q, %q) = %v, want %v", c.pattern, c.s, got, c.want)
		}
	}
}
