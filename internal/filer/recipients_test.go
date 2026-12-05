package filer

import (
	"reflect"
	"testing"

	"github.com/agentic-incubator/sully/internal/config"
)

// A rule on recipients, as in the settings file:
//
//	[[file.rule]]
//	to = ["list@example.org"]
//	action = "keep"
func TestToRuleKeepsMailInTheInbox(t *testing.T) {
	w := newWorld(t)
	toList := w.add(gmailRef, "INBOX", mailSpec{from: "member@example.net", to: []string{"list@example.org"}, received: day(2026, 12, 1)})
	alsoToList := w.add(gmailRef, "INBOX", mailSpec{from: "member@example.net", to: []string{"dana@example.com", "list@example.org"}, received: day(2026, 12, 2)})
	direct := w.add(gmailRef, "INBOX", mailSpec{from: "member@example.net", to: []string{"dana@example.com"}, received: day(2026, 12, 3)})
	fromList := w.add(gmailRef, "INBOX", mailSpec{from: "list@example.org", to: []string{"dana@example.com"}, received: day(2026, 12, 4)})

	f := w.filer(func(c *config.File) {
		c.Rules = []config.Rule{{To: config.Patterns{"list@example.org"}, Action: config.ActionKeep}}
	})
	rep := mustRun(t, f, Options{})
	if rep.Moved != 2 || rep.Plan.KeptCount != 2 {
		t.Errorf("moved %d and kept %d, want 2 and 2", rep.Moved, rep.Plan.KeptCount)
	}
	if want := []RuleCount{{Rule: 1, Summary: "to list@example.org", Count: 2}}; !reflect.DeepEqual(rep.Plan.Accounts[0].Kept, want) {
		t.Errorf("kept = %+v, want %+v", rep.Plan.Accounts[0].Kept, want)
	}
	for id, want := range map[int64]string{toList: "INBOX", alsoToList: "INBOX", direct: "2026/12", fromList: "2026/12"} {
		if got := w.where(id); got != want {
			t.Errorf("message %d is in %q, want %q", id, got, want)
		}
	}
}
