package filer

import (
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/config"
)

// A backfill meets all the old mail at once, moments after sully first saw it. Its delays count from
// when each message arrived, so "starred mail waits 7 days" still protects this week's mail while
// last year's mail is filed at once. Keep rules and keep_unread hold as in any run.
func TestBackfillCountsDelaysFromArrival(t *testing.T) {
	w := newWorld(t)
	week := config.Duration(7 * 24 * time.Hour)
	change := func(c *config.File) {
		c.KeepUnread = true
		c.Rules = []config.Rule{
			{From: config.Patterns{"boss@example.com"}, Action: config.ActionKeep},
			{Flagged: ptr(true), Delay: &week},
		}
	}
	firstSync := w.now // sully has only just seen any of it
	ago := func(d time.Duration) time.Time { return w.now.Add(-d) }
	const days = 24 * time.Hour
	old := w.add(gmailRef, "INBOX", mailSpec{received: ago(90 * days), firstSeen: firstSync})
	oldStarred := w.add(gmailRef, "INBOX", mailSpec{flagged: true, received: ago(30 * days), firstSeen: firstSync})
	newStarred := w.add(gmailRef, "INBOX", mailSpec{flagged: true, received: ago(3 * days), firstSeen: firstSync})
	justIn := w.add(gmailRef, "INBOX", mailSpec{received: ago(20 * time.Second), firstSeen: firstSync})
	fromBoss := w.add(gmailRef, "INBOX", mailSpec{from: "boss@example.com", received: ago(90 * days), firstSeen: firstSync})
	unread := w.add(gmailRef, "INBOX", mailSpec{unread: true, received: ago(90 * days), firstSeen: firstSync})
	month := func(id int64) string { return FolderFor("{yyyy}/{mm}", w.store.msg(id).Received.UTC()) }

	f := w.filer(change)
	f.Since = firstSync
	plan := mustPlan(t, f, Options{Backfill: true})
	if plan.Due != 2 || plan.NotDue != 2 || plan.KeptCount != 1 || plan.Unread != 1 || plan.Backlog != 0 {
		t.Errorf("backfill plan = %+v", plan)
	}
	rep := mustRun(t, f, Options{Backfill: true})
	if rep.Moved != 2 || rep.Remaining != 0 {
		t.Errorf("backfill = %+v", rep)
	}
	for id, want := range map[int64]string{
		old: month(old), oldStarred: month(oldStarred), // long past any delay
		newStarred: "INBOX", // starred three days ago: its week is not over
		justIn:     "INBOX", // arrived seconds ago: its minute is not over
		fromBoss:   "INBOX", // a keep rule holds in a backfill
		unread:     "INBOX", // and so does keep_unread
	} {
		if got := w.where(id); got != want {
			t.Errorf("message %d is in %q, want %q", id, got, want)
		}
	}

	// Five days on, a second backfill takes what has become due, and still not what is kept.
	w.now = w.now.Add(5 * days)
	rep = mustRun(t, f, Options{Backfill: true})
	if rep.Moved != 2 || w.where(newStarred) != month(newStarred) || w.where(justIn) != month(justIn) {
		t.Errorf("five days later: %+v; starred in %q, recent in %q", rep, w.where(newStarred), w.where(justIn))
	}
	if w.where(fromBoss) != "INBOX" || w.where(unread) != "INBOX" {
		t.Errorf("kept mail moved: boss in %q, unread in %q", w.where(fromBoss), w.where(unread))
	}
}
