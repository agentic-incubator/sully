package filer

import (
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/config"
)

func TestMonthBoundaryUsesTheComputersTimeZone(t *testing.T) {
	// A mail that arrives at 23:30 UTC on 31 December belongs to the month the person saw it in.
	arrived := time.Date(2026, 12, 31, 23, 30, 0, 0, time.UTC)
	zones := []struct {
		zone *time.Location
		want string
	}{
		{time.UTC, "2026/12"},
		{time.FixedZone("UTC+9", 9*3600), "2027/01"},
		{time.FixedZone("UTC-8", -8*3600), "2026/12"},
		{time.FixedZone("UTC+1", 3600), "2027/01"},
	}
	for _, z := range zones {
		w := newWorld(t)
		w.now = arrived.Add(time.Hour)
		w.add(gmailRef, "INBOX", mailSpec{received: arrived})
		f := w.filer(nil)
		f.Zone = z.zone
		if got := mustPlan(t, f, Options{}).Accounts[0].Folders; len(got) != 1 || got[0].Folder != z.want {
			t.Errorf("in %s the mail is planned for %+v, want %q", z.zone, got, z.want)
		}
	}
	// And the other way round: early on 1 January UTC is still December further west.
	w := newWorld(t)
	early := time.Date(2027, 1, 1, 2, 0, 0, 0, time.UTC)
	w.now = early.Add(time.Hour)
	w.add(outlookRef, "INBOX", mailSpec{received: early})
	f := w.filer(nil)
	f.Zone = time.FixedZone("UTC-5", -5*3600)
	if got := mustPlan(t, f, Options{}).Accounts[1].Folders; len(got) != 1 || got[0].Folder != "2026/12" {
		t.Errorf("planned for %+v, want 2026/12", got)
	}
}

func TestRuleSummary(t *testing.T) {
	week := config.Duration(7 * 24 * time.Hour)
	cases := []struct {
		rule config.Rule
		want string
	}{
		{config.Rule{From: config.Patterns{"boss@example.com", "*@school.example.org"}, Action: config.ActionKeep}, "from boss@example.com, *@school.example.org"},
		{config.Rule{Flagged: ptr(true), Delay: &week}, "starred"},
		{config.Rule{Label: config.Patterns{"Receipts"}, Unread: ptr(false)}, "label Receipts; read"},
		{config.Rule{ListID: config.Patterns{"garden.lists.example.org"}, Subject: config.Patterns{"*digest*"}, Flagged: ptr(false), Unread: ptr(true)},
			"list garden.lists.example.org; subject *digest*; not starred; unread"},
	}
	for _, tc := range cases {
		if got := RuleSummary(tc.rule); got != tc.want {
			t.Errorf("RuleSummary = %q, want %q", got, tc.want)
		}
	}
}
