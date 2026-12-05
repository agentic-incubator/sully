package filer

import (
	"reflect"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/store"
)

// Mail the person moved back with `sully unfile` must stay where they put it: the watcher runs the
// filer again a few seconds later, and would otherwise file it straight back.
func TestMovedBackMailStaysPut(t *testing.T) {
	w := newWorld(t)
	question := w.add(gmailRef, "INBOX", mailSpec{id: "q@example.net", received: day(2026, 11, 28), thread: 3})
	reply := w.add(gmailRef, gmailSent, mailSpec{from: "dana@example.com", received: day(2026, 12, 1), inReplyTo: "q@example.net", thread: 3})
	work := w.add(outlookRef, "INBOX", mailSpec{received: day(2026, 12, 3)})
	home := map[int64]string{question: "INBOX", reply: gmailSent, work: "INBOX"}

	f := w.filer(nil)
	if rep := mustRun(t, f, Options{}); rep.Moved != 3 {
		t.Fatalf("filed %d, want 3", rep.Moved)
	}
	w.now = w.now.Add(time.Hour)
	if rep, err := f.Unfile(bg(), UnfileOptions{All: true}); err != nil || rep.Moved != 3 {
		t.Fatalf("unfile: %+v, %v", rep, err)
	}

	// The watcher's next looks, and a backfill too: nothing moves, and the plan says why.
	requests := len(w.client.Calls)
	for name, o := range map[string]Options{"a normal run": {}, "a backfill": {Backfill: true}, "a day later": {}} {
		if name == "a day later" {
			w.now = w.now.Add(24 * time.Hour)
		}
		rep := mustRun(t, f, o)
		if rep.Moved != 0 || rep.Failed != 0 || rep.Remaining != 0 || rep.Plan.Due != 0 || rep.Plan.MovedBack != 3 {
			t.Errorf("%s: %+v", name, rep)
		}
		if got := []int{rep.Plan.Accounts[0].MovedBack, rep.Plan.Accounts[1].MovedBack}; !reflect.DeepEqual(got, []int{2, 1}) {
			t.Errorf("%s: moved back per account = %v, want [2 1]", name, got)
		}
	}
	if len(w.client.Calls) != requests {
		t.Errorf("the mail client was asked for %d more things", len(w.client.Calls)-requests)
	}
	for id, path := range home {
		if got := w.where(id); got != path {
			t.Errorf("message %d is in %q, want it left in %q", id, got, path)
		}
		if n := len(w.store.entriesFor(id)); n != 1 {
			t.Errorf("message %d has %d log entries, want 1: nothing new was asked", id, n)
		}
	}

	// Other mail is filed as ever. A new reply to the question that was moved back goes to its own
	// month: the question is staying in the Inbox.
	fresh := w.add(gmailRef, "INBOX", mailSpec{received: w.now.Add(-time.Hour)})
	second := w.add(gmailRef, gmailSent, mailSpec{from: "dana@example.com", received: w.now.Add(-time.Hour), inReplyTo: "q@example.net", thread: 3})
	rep := mustRun(t, f, Options{})
	if rep.Moved != 2 || rep.Plan.MovedBack != 3 || w.where(fresh) != "2026/12" || w.where(second) != "2026/12" || w.where(question) != "INBOX" {
		t.Errorf("with new mail: %+v; fresh in %q, second reply in %q", rep, w.where(fresh), w.where(second))
	}

	// Refile is the deliberate way to file it again.
	plan := mustPlan(t, f, Options{Refile: true})
	if plan.Due != 3 || plan.MovedBack != 0 {
		t.Errorf("refile plan = %+v", plan)
	}
	rep = mustRun(t, f, Options{Refile: true})
	if rep.Moved != 3 || rep.Plan.MovedBack != 0 {
		t.Errorf("refile run = %+v", rep)
	}
	for id, want := range map[int64]string{question: "2026/11", reply: "2026/11", work: "2026/12"} {
		if got := w.where(id); got != want {
			t.Errorf("after refile message %d is in %q, want %q", id, got, want)
		}
		if n := len(w.store.entriesFor(id)); n != 2 {
			t.Errorf("message %d has %d log entries, want 2", id, n)
		}
	}
	// Moved back a second time, it is held back again.
	w.now = w.now.Add(time.Hour)
	if rep, err := f.Unfile(bg(), UnfileOptions{Folder: "2026/11"}); err != nil || rep.Moved != 2 {
		t.Fatalf("second unfile: %+v, %v", rep, err)
	}
	if rep := mustRun(t, f, Options{}); rep.Moved != 0 || rep.Plan.MovedBack != 2 {
		t.Errorf("after the second unfile: %+v", rep)
	}
}

func TestJudgeMovedBackAndBacklog(t *testing.T) {
	since := noon.Add(-time.Hour)
	undone := noon.Add(-10 * time.Minute)
	old, recent := noon.Add(-90*24*time.Hour), noon.Add(-30*time.Minute)
	keepBoss := config.Rule{From: config.Patterns{"boss@example.com"}, Action: config.ActionKeep}
	cases := []struct {
		name  string
		since time.Time
		mail  store.Candidate
		opts  Options
		want  verdict
	}{
		{"moved back: left alone", time.Time{}, store.Candidate{Received: recent, UndoneAt: undone}, Options{}, verdictMovedBack},
		{"moved back: left alone in a backfill", time.Time{}, store.Candidate{Received: recent, UndoneAt: undone}, Options{Backfill: true}, verdictMovedBack},
		{"moved back: filed again on request", time.Time{}, store.Candidate{Received: recent, UndoneAt: undone}, Options{Refile: true}, verdictFile},
		{"moved back and kept by a rule: the rule is the reason", time.Time{}, store.Candidate{From: "boss@example.com", Received: recent, UndoneAt: undone}, Options{}, verdictKept},
		{"moved back and kept by a rule: refile does not override the rule", time.Time{}, store.Candidate{From: "boss@example.com", Received: recent, UndoneAt: undone}, Options{Refile: true}, verdictKept},
		{"never moved back: filed", time.Time{}, store.Candidate{Received: recent}, Options{}, verdictFile},

		{"backlog: arrived before sully started", since, store.Candidate{Received: old}, Options{}, verdictBacklog},
		{"backlog: a second before sully started", since, store.Candidate{Received: since.Add(-time.Second)}, Options{}, verdictBacklog},
		{"not backlog: arrived the moment sully started", since, store.Candidate{Received: since}, Options{}, verdictFile},
		{"not backlog: arrived since", since, store.Candidate{Received: recent}, Options{}, verdictFile},
		{"backlog is filed by a backfill", since, store.Candidate{Received: old}, Options{Backfill: true}, verdictFile},
		{"no start time on record: no backlog", time.Time{}, store.Candidate{Received: old}, Options{}, verdictFile},
		{"backlog in Sent too", since, store.Candidate{FolderRole: bridge.RoleSent, Received: old}, Options{}, verdictBacklog},
		{"backlog kept by a rule: the rule is the reason", since, store.Candidate{From: "boss@example.com", Received: old}, Options{}, verdictKept},
		{"backlog that was moved back: moved back is the reason", since, store.Candidate{Received: old, UndoneAt: undone}, Options{}, verdictMovedBack},
		{"refile does not reach into the backlog", since, store.Candidate{Received: old, UndoneAt: undone}, Options{Refile: true}, verdictBacklog},
		{"refile and backfill together file it", since, store.Candidate{Received: old, UndoneAt: undone}, Options{Refile: true, Backfill: true}, verdictFile},
		{"mail with no date is undated, not backlog", since, store.Candidate{}, Options{}, verdictUndated},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.Default().File
			cfg.Rules = []config.Rule{keepBoss}
			f := &Filer{Config: cfg, Zone: time.UTC, Since: tc.since}
			c := tc.mail
			c.MessageID = 1
			if c.FolderRole == "" {
				c.FolderRole = bridge.RoleInbox
			}
			if c.From == "" {
				c.From = "a@example.net"
			}
			c.Seen, c.FirstSeenAt = true, since
			got := f.judge(c, noon, tc.opts)
			if got.verdict != tc.want {
				t.Errorf("verdict %d, want %d", got.verdict, tc.want)
			}
			// Only mail that is on its way to a month folder says which: a reply in Sent follows that.
			if wantFolder := tc.want == verdictFile; (got.folder != "") != wantFolder {
				t.Errorf("folder %q with verdict %d", got.folder, got.verdict)
			}
		})
	}
}

// The mail that was in the Inbox before sully started is not swept up by the watcher. The first sync
// stamps all of it as first seen "now", so without this the whole Inbox would be filed a minute later.
func TestBacklogWaitsForABackfill(t *testing.T) {
	w := newWorld(t)
	since := w.now.Add(-time.Hour) // the first sync, an hour ago: everything older was first seen then
	oldQuestion := w.add(gmailRef, "INBOX", mailSpec{id: "old@example.net", received: day(2026, 3, 9), firstSeen: since, thread: 8})
	oldReply := w.add(gmailRef, gmailSent, mailSpec{from: "dana@example.com", received: day(2026, 3, 10), firstSeen: since, inReplyTo: "old@example.net", thread: 8})
	lastBefore := w.add(gmailRef, "INBOX", mailSpec{received: since.Add(-time.Minute), firstSeen: since})
	oldWork := w.add(outlookRef, "INBOX", mailSpec{received: day(2025, 7, 1), firstSeen: since})
	atStart := w.add(outlookRef, "INBOX", mailSpec{received: since})
	fresh := w.add(gmailRef, "INBOX", mailSpec{received: since.Add(10 * time.Minute)})
	freshReply := w.add(gmailRef, gmailSent, mailSpec{from: "dana@example.com", received: since.Add(20 * time.Minute), inReplyTo: "old@example.net", thread: 8})
	backlog := map[int64]string{oldQuestion: "INBOX", oldReply: gmailSent, lastBefore: "INBOX", oldWork: "INBOX"}

	f := w.filer(nil)
	f.Since = since
	plan := mustPlan(t, f, Options{})
	if plan.Due != 3 || plan.Backlog != 4 || plan.Accounts[0].Backlog != 3 || plan.Accounts[1].Backlog != 1 {
		t.Errorf("plan = %+v", plan)
	}
	rep := mustRun(t, f, Options{})
	if rep.Moved != 3 || rep.Remaining != 0 || rep.Plan.Backlog != 4 {
		t.Errorf("run = %+v", rep)
	}
	// New mail is filed. The new reply answers a question that is staying in the Inbox, so it goes to
	// its own month.
	for id, want := range map[int64]string{atStart: "2026/12", fresh: "2026/12", freshReply: "2026/12"} {
		if got := w.where(id); got != want {
			t.Errorf("new message %d is in %q, want %q", id, got, want)
		}
	}
	// However long the watcher runs, the backlog stays.
	w.now = w.now.Add(48 * time.Hour)
	if rep := mustRun(t, f, Options{}); rep.Moved != 0 || rep.Plan.Backlog != 4 || rep.Plan.Due != 0 {
		t.Errorf("two days later: %+v", rep)
	}
	for id, path := range backlog {
		if got := w.where(id); got != path {
			t.Errorf("backlog message %d was moved to %q", id, got)
		}
		if n := len(w.store.entriesFor(id)); n != 0 {
			t.Errorf("backlog message %d has %d log entries", id, n)
		}
	}

	// The backfill's dry run shows the backlog by month, and the backfill files it.
	dry := mustPlan(t, f, Options{Backfill: true})
	wantGmail := []FolderCount{{Folder: "2026/03", Inbox: 1, Sent: 1}, {Folder: "2026/12", Inbox: 1}}
	if dry.Due != 4 || dry.Backlog != 0 || !reflect.DeepEqual(dry.Accounts[0].Folders, wantGmail) {
		t.Errorf("backfill plan = %+v", dry)
	}
	if rep := mustRun(t, f, Options{Backfill: true}); rep.Moved != 4 || rep.Plan.Backlog != 0 {
		t.Errorf("backfill = %+v", rep)
	}
	for id, want := range map[int64]string{oldQuestion: "2026/03", oldReply: "2026/03", lastBefore: "2026/12", oldWork: "2025/07"} {
		if got := w.where(id); got != want {
			t.Errorf("after the backfill message %d is in %q, want %q", id, got, want)
		}
	}
}
