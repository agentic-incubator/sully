package filer

import (
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/store"
)

// noon is "now" in the tests: Saturday 5 December 2026, 12:00 UTC.
var noon = time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

func TestMatch(t *testing.T) {
	cases := []struct {
		pattern, text string
		want          bool
	}{
		{"boss@example.com", "boss@example.com", true},
		{"boss@example.com", "Boss@Example.com", true},
		{"boss@example.com", "notboss@example.com", false},
		{"boss@example.com", "boss@example.com.evil.example", false},
		{"*@school.example.org", "teacher@school.example.org", true},
		{"*@school.example.org", "teacher@SCHOOL.example.org", true},
		{"*@school.example.org", "teacher@school.example.org.evil.example", false},
		{"*@school.example.org", "teacher@other.example.org", false},
		{"*@*.example.org", "a@lists.example.org", true},
		{"*@*.example.org", "a@example.org", false},
		{"billing@*", "billing@acme.example", true},
		{"*invoice*", "Your Invoice 2291 is ready", true},
		{"*invoice*", "Receipt", false},
		{"*", "anything at all", true},
		{"*", "", true},
		{"a*a", "a", false},
		{"a*a", "aa", true},
		{"a*b*c", "a-b-c", true},
		{"a*b*c", "a-c-b", false},
		// Brackets and question marks are plain characters, not wildcards.
		{"[Gmail]/Sent Mail", "[Gmail]/Sent Mail", true},
		{"[Gmail]/Sent Mail", "G/Sent Mail", false},
		{"[list] *", "[list] weekly digest", true},
		{"[list] *", "l weekly digest", false},
		{"why?", "why?", true},
		{"why?", "whyx", false},
		{" Receipts ", "receipts", true},
	}
	for _, tc := range cases {
		if got := Match(tc.pattern, tc.text); got != tc.want {
			t.Errorf("Match(%q, %q) = %v, want %v", tc.pattern, tc.text, got, tc.want)
		}
	}
}

func TestFolderFor(t *testing.T) {
	tokyo := time.FixedZone("UTC+9", 9*3600)
	pacific := time.FixedZone("UTC-8", -8*3600)
	newYearsEve := time.Date(2026, 12, 31, 23, 30, 0, 0, time.UTC)
	cases := []struct {
		name, pattern string
		at            time.Time
		want          string
	}{
		{"default", "{yyyy}/{mm}", time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC), "2026/12"},
		{"single-digit month is padded", "{yyyy}/{mm}", time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC), "2026/03"},
		{"month number and short name", "{yyyy}/{mm} {Mon}", time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC), "2026/12 Dec"},
		{"long month name", "{yyyy}/{Month}", time.Date(2026, 9, 5, 9, 0, 0, 0, time.UTC), "2026/September"},
		{"under a parent folder", "Filed/{yyyy}/{mm}", time.Date(2025, 1, 31, 9, 0, 0, 0, time.UTC), "Filed/2025/01"},
		{"flat", "{yyyy}-{mm}", time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC), "2026-12"},
		{"new year's eve in UTC", "{yyyy}/{mm}", newYearsEve, "2026/12"},
		{"same moment, already next year in Tokyo", "{yyyy}/{mm}", newYearsEve.In(tokyo), "2027/01"},
		{"same moment, still December on the US west coast", "{yyyy}/{mm}", newYearsEve.In(pacific), "2026/12"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := FolderFor(tc.pattern, tc.at); got != tc.want {
				t.Errorf("FolderFor(%q, %v) = %q, want %q", tc.pattern, tc.at, got, tc.want)
			}
		})
	}
}

func TestJudge(t *testing.T) {
	week := config.Duration(7 * 24 * time.Hour)
	keepBoss := config.Rule{From: config.Patterns{"boss@example.com", "*@school.example.org"}, Action: config.ActionKeep}
	starredWaits := config.Rule{Flagged: ptr(true), Delay: &week}
	inbox, sent := bridge.RoleInbox, bridge.RoleSent
	ago := func(d time.Duration) time.Time { return noon.Add(-d) }

	cases := []struct {
		name     string
		change   func(c *config.File)
		mail     store.Candidate
		backfill bool
		want     verdict
		wantRule int // position of the rule that matched, -1 for none
	}{
		{"default delay: 30 seconds old waits", nil,
			store.Candidate{FolderRole: inbox, From: "a@example.net", Seen: true, FirstSeenAt: ago(30 * time.Second)}, false, verdictWaiting, -1},
		{"default delay: exactly a minute old is due", nil,
			store.Candidate{FolderRole: inbox, From: "a@example.net", Seen: true, FirstSeenAt: ago(time.Minute)}, false, verdictFile, -1},
		{"the delay counts from when sully first saw it, not from arrival", nil,
			store.Candidate{FolderRole: inbox, From: "a@example.net", Received: ago(5 * time.Hour), FirstSeenAt: ago(10 * time.Second)}, false, verdictWaiting, -1},
		{"delay 0 files at once", func(c *config.File) { c.Delay = 0 },
			store.Candidate{FolderRole: inbox, From: "a@example.net", FirstSeenAt: noon}, false, verdictFile, -1},
		{"delay 24h keeps yesterday evening's mail", func(c *config.File) { c.Delay = config.Duration(24 * time.Hour) },
			store.Candidate{FolderRole: inbox, From: "a@example.net", FirstSeenAt: ago(23 * time.Hour)}, false, verdictWaiting, -1},

		{"keep rule, exact sender", func(c *config.File) { c.Rules = []config.Rule{keepBoss} },
			store.Candidate{FolderRole: inbox, From: "boss@example.com", FirstSeenAt: ago(time.Hour)}, false, verdictKept, 0},
		{"keep rule, sender by domain glob", func(c *config.File) { c.Rules = []config.Rule{keepBoss} },
			store.Candidate{FolderRole: inbox, From: "teacher@school.example.org", FirstSeenAt: ago(time.Hour)}, false, verdictKept, 0},
		{"keep rule does not catch a look-alike domain", func(c *config.File) { c.Rules = []config.Rule{keepBoss} },
			store.Candidate{FolderRole: inbox, From: "teacher@school.example.org.evil.example", FirstSeenAt: ago(time.Hour)}, false, verdictFile, -1},
		{"keep rule holds even in a backfill", func(c *config.File) { c.Rules = []config.Rule{keepBoss} },
			store.Candidate{FolderRole: inbox, From: "boss@example.com", FirstSeenAt: ago(time.Hour)}, true, verdictKept, 0},

		{"per-rule delay: starred mail waits a week", func(c *config.File) { c.Rules = []config.Rule{starredWaits} },
			store.Candidate{FolderRole: inbox, From: "a@example.net", Flagged: true, FirstSeenAt: ago(6 * 24 * time.Hour)}, false, verdictWaiting, 0},
		{"per-rule delay: starred mail is due after the week", func(c *config.File) { c.Rules = []config.Rule{starredWaits} },
			store.Candidate{FolderRole: inbox, From: "a@example.net", Flagged: true, FirstSeenAt: ago(7 * 24 * time.Hour)}, false, verdictFile, 0},
		{"per-rule delay does not touch mail that is not starred", func(c *config.File) { c.Rules = []config.Rule{starredWaits} },
			store.Candidate{FolderRole: inbox, From: "a@example.net", FirstSeenAt: ago(time.Hour)}, false, verdictFile, -1},
		{"per-rule delay of 0 files at once despite a long default", func(c *config.File) {
			c.Delay = config.Duration(24 * time.Hour)
			c.Rules = []config.Rule{{Label: config.Patterns{"Receipts"}, Delay: ptr(config.Duration(0))}}
		}, store.Candidate{FolderRole: inbox, From: "a@example.net", Labels: []string{"Family", "receipts"}, FirstSeenAt: noon}, false, verdictFile, 0},

		{"rule order: keep first wins over a later delay", func(c *config.File) { c.Rules = []config.Rule{keepBoss, starredWaits} },
			store.Candidate{FolderRole: inbox, From: "boss@example.com", Flagged: true, FirstSeenAt: ago(30 * 24 * time.Hour)}, false, verdictKept, 0},
		{"rule order: delay first wins over a later keep", func(c *config.File) { c.Rules = []config.Rule{starredWaits, keepBoss} },
			store.Candidate{FolderRole: inbox, From: "boss@example.com", Flagged: true, FirstSeenAt: ago(30 * 24 * time.Hour)}, false, verdictFile, 0},
		{"rule order: a plain rule in front exempts mail from a later keep", func(c *config.File) {
			c.Rules = []config.Rule{{Subject: config.Patterns{"*newsletter*"}}, keepBoss}
		}, store.Candidate{FolderRole: inbox, From: "boss@example.com", Subject: "Staff Newsletter", FirstSeenAt: ago(time.Hour)}, false, verdictFile, 0},

		{"every condition of a rule must hold", func(c *config.File) {
			c.Rules = []config.Rule{{From: config.Patterns{"*@acme.example"}, Subject: config.Patterns{"*invoice*"}, Action: config.ActionKeep}}
		}, store.Candidate{FolderRole: inbox, From: "billing@acme.example", Subject: "Welcome", FirstSeenAt: ago(time.Hour)}, false, verdictFile, -1},
		{"subject with brackets is matched literally", func(c *config.File) {
			c.Rules = []config.Rule{{Subject: config.Patterns{"[list] *"}, Action: config.ActionKeep}}
		}, store.Candidate{FolderRole: inbox, From: "a@example.net", Subject: "[list] Weekly digest", FirstSeenAt: ago(time.Hour)}, false, verdictKept, 0},
		{"label rule", func(c *config.File) {
			c.Rules = []config.Rule{{Label: config.Patterns{"Clients/*"}, Action: config.ActionKeep}}
		}, store.Candidate{FolderRole: inbox, From: "a@example.net", Labels: []string{"Important", "Clients/Acme"}, FirstSeenAt: ago(time.Hour)}, false, verdictKept, 0},
		{"list rule matches the id inside the angle brackets", func(c *config.File) {
			c.Rules = []config.Rule{{ListID: config.Patterns{"*.lists.example.org"}, Action: config.ActionKeep}}
		}, store.Candidate{FolderRole: inbox, From: "a@example.net", ListID: "Garden Club <garden.lists.example.org>", FirstSeenAt: ago(time.Hour)}, false, verdictKept, 0},
		{"list rule ignores mail without a list id", func(c *config.File) {
			c.Rules = []config.Rule{{ListID: config.Patterns{"*"}, Action: config.ActionKeep}}
		}, store.Candidate{FolderRole: inbox, From: "a@example.net", FirstSeenAt: ago(time.Hour)}, false, verdictFile, -1},
		{"unread rule keeps unread mail", func(c *config.File) {
			c.Rules = []config.Rule{{Unread: ptr(true), Action: config.ActionKeep}}
		}, store.Candidate{FolderRole: inbox, From: "a@example.net", Seen: false, FirstSeenAt: ago(time.Hour)}, false, verdictKept, 0},
		{"unread rule lets read mail go", func(c *config.File) {
			c.Rules = []config.Rule{{Unread: ptr(true), Action: config.ActionKeep}}
		}, store.Candidate{FolderRole: inbox, From: "a@example.net", Seen: true, FirstSeenAt: ago(time.Hour)}, false, verdictFile, -1},
		{"flagged = false means not starred", func(c *config.File) {
			c.Rules = []config.Rule{{Flagged: ptr(false), Action: config.ActionKeep}}
		}, store.Candidate{FolderRole: inbox, From: "a@example.net", Flagged: true, FirstSeenAt: ago(time.Hour)}, false, verdictFile, -1},
		{"to rule: one matching recipient is enough", func(c *config.File) {
			c.Rules = []config.Rule{{To: config.Patterns{"list@example.org"}, Action: config.ActionKeep}}
		}, store.Candidate{FolderRole: inbox, From: "a@example.net", To: []string{"dana@example.com", "list@example.org"}, FirstSeenAt: ago(time.Hour)}, false, verdictKept, 0},
		{"to rule: a pattern over recipients", func(c *config.File) {
			c.Rules = []config.Rule{{To: config.Patterns{"*@lists.example.org"}, Action: config.ActionKeep}}
		}, store.Candidate{FolderRole: inbox, From: "a@example.net", To: []string{"garden@lists.example.org"}, FirstSeenAt: ago(time.Hour)}, false, verdictKept, 0},
		{"to rule: no recipient matches", func(c *config.File) {
			c.Rules = []config.Rule{{To: config.Patterns{"list@example.org"}, Action: config.ActionKeep}}
		}, store.Candidate{FolderRole: inbox, From: "list@example.org", To: []string{"dana@example.com"}, FirstSeenAt: ago(time.Hour)}, false, verdictFile, -1},
		{"to rule: mail with no recipients on record is not matched, even by *", func(c *config.File) {
			c.Rules = []config.Rule{{To: config.Patterns{"*"}, Action: config.ActionKeep}}
		}, store.Candidate{FolderRole: inbox, From: "a@example.net", FirstSeenAt: ago(time.Hour)}, false, verdictFile, -1},

		{"keep_unread: unread Inbox mail waits to be read", func(c *config.File) { c.KeepUnread = true },
			store.Candidate{FolderRole: inbox, From: "a@example.net", Seen: false, FirstSeenAt: ago(48 * time.Hour)}, false, verdictUnread, -1},
		{"keep_unread: read mail is filed", func(c *config.File) { c.KeepUnread = true },
			store.Candidate{FolderRole: inbox, From: "a@example.net", Seen: true, FirstSeenAt: ago(48 * time.Hour)}, false, verdictFile, -1},
		{"keep_unread: read mail still waits for its delay", func(c *config.File) { c.KeepUnread = true },
			store.Candidate{FolderRole: inbox, From: "a@example.net", Seen: true, FirstSeenAt: ago(time.Second)}, false, verdictWaiting, -1},
		{"keep_unread holds in a backfill too", func(c *config.File) { c.KeepUnread = true },
			store.Candidate{FolderRole: inbox, From: "a@example.net", Seen: false, FirstSeenAt: ago(48 * time.Hour)}, true, verdictUnread, -1},
		{"keep_unread is about the Inbox, not Sent", func(c *config.File) { c.KeepUnread = true },
			store.Candidate{FolderRole: sent, From: "dana@example.com", Seen: false, FirstSeenAt: ago(48 * time.Hour)}, false, verdictFile, -1},
		{"keep_unread off: unread mail is filed like any other", nil,
			store.Candidate{FolderRole: inbox, From: "a@example.net", Seen: false, FirstSeenAt: ago(time.Hour)}, false, verdictFile, -1},

		{"backfill: old mail is due though sully only just saw it", nil,
			store.Candidate{FolderRole: inbox, From: "a@example.net", Received: ago(90 * 24 * time.Hour), FirstSeenAt: noon}, true, verdictFile, -1},
		{"without backfill the same mail waits its minute", nil,
			store.Candidate{FolderRole: inbox, From: "a@example.net", Received: ago(90 * 24 * time.Hour), FirstSeenAt: noon}, false, verdictWaiting, -1},
		{"backfill: a rule's own delay counts from arrival, so mail starred three days ago waits", func(c *config.File) { c.Rules = []config.Rule{starredWaits} },
			store.Candidate{FolderRole: inbox, From: "a@example.net", Flagged: true, Received: ago(3 * 24 * time.Hour), FirstSeenAt: noon}, true, verdictWaiting, 0},
		{"backfill: mail starred eight days ago is due though sully only just saw it", func(c *config.File) { c.Rules = []config.Rule{starredWaits} },
			store.Candidate{FolderRole: inbox, From: "a@example.net", Flagged: true, Received: ago(8 * 24 * time.Hour), FirstSeenAt: noon}, true, verdictFile, 0},
		{"without backfill the same starred mail waits its week", func(c *config.File) { c.Rules = []config.Rule{starredWaits} },
			store.Candidate{FolderRole: inbox, From: "a@example.net", Flagged: true, Received: ago(3 * 24 * time.Hour), FirstSeenAt: noon}, false, verdictWaiting, 0},
		{"backfill: mail that arrived this second still waits out the delay", func(c *config.File) { c.Delay = config.Duration(24 * time.Hour) },
			store.Candidate{FolderRole: inbox, From: "a@example.net", Received: noon, FirstSeenAt: noon}, true, verdictWaiting, -1},
		{"backfill: the delay counts from arrival, not from when sully first saw it", nil,
			store.Candidate{FolderRole: inbox, From: "a@example.net", Received: ago(2 * time.Minute), FirstSeenAt: ago(10 * time.Second)}, true, verdictFile, -1},
		{"backfill: mail that arrived 30 seconds ago waits its minute", nil,
			store.Candidate{FolderRole: inbox, From: "a@example.net", Received: ago(30 * time.Second), FirstSeenAt: ago(30 * time.Second)}, true, verdictWaiting, -1},

		{"mail with no date is left alone", nil,
			store.Candidate{FolderRole: inbox, From: "a@example.net", Received: time.Time{}, FirstSeenAt: ago(time.Hour)}, false, verdictUndated, -1},
		{"mail dated at the epoch is left alone", nil,
			store.Candidate{FolderRole: inbox, From: "a@example.net", Received: time.Unix(0, 0), FirstSeenAt: ago(time.Hour)}, false, verdictUndated, -1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.Default().File
			if tc.change != nil {
				tc.change(&cfg)
			}
			f := &Filer{Config: cfg, Zone: time.UTC}
			if err := f.Config.Validate(); err != nil {
				t.Fatalf("the test's settings are not valid: %v", err)
			}
			c := tc.mail
			c.MessageID = 1
			if c.Received.IsZero() && tc.want != verdictUndated {
				c.Received = c.FirstSeenAt
			}
			got := f.judge(c, noon, Options{Backfill: tc.backfill})
			if got.verdict != tc.want || got.rule != tc.wantRule {
				t.Errorf("verdict %d by rule %d, want verdict %d by rule %d", got.verdict, got.rule, tc.want, tc.wantRule)
			}
			wantFolder := ""
			if tc.want != verdictKept && tc.want != verdictUndated {
				wantFolder = FolderFor("{yyyy}/{mm}", c.Received.UTC())
			}
			if got.folder != wantFolder {
				t.Errorf("folder %q, want %q", got.folder, wantFolder)
			}
		})
	}
}

func ptr[T any](v T) *T { return &v }
