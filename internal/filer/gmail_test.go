package filer

import (
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge/fake"
)

// On a real Mac, Apple Mail's scripting cannot move Gmail mail: every move only adds the destination
// label and leaves the message in the Inbox too. These tests hold the filer to reporting that
// honestly: never counted as moved, never recorded as filed or as moved back.

func TestGmailFilingThatOnlyLabelsIsNotAMove(t *testing.T) {
	w := newWorld(t)
	w.client.Habits = map[string]string{gmailRef: fake.HabitKeepsSource}
	id := w.add(gmailRef, "INBOX", mailSpec{received: day(2026, 12, 1)})
	f := w.filer(nil)

	rep := mustRun(t, f, Options{})
	if rep.Moved != 0 || rep.Failed != 1 || len(rep.Failures) != 1 {
		t.Fatalf("report = %+v, want nothing moved and one failure", rep)
	}
	reason := rep.Failures[0].Reason
	if !strings.Contains(reason, `labelled "2026/12" but still in the Inbox`) || !strings.HasPrefix(reason, reasonNotAgain) {
		t.Errorf("the reason should say it was only labelled, and that sully will not ask again: %q", reason)
	}
	if w.store.filed(id) {
		t.Error("the message was recorded as filed")
	}
	if w.where(id) != "INBOX" || w.store.msg(id).FolderPath != "INBOX" {
		t.Errorf("the message is in %q (client) and %q (index), want the Inbox in both", w.where(id), w.store.msg(id).FolderPath)
	}

	// Next time it is held back without asking the mail app again.
	calls := w.client.MoveCalls
	w.now = w.now.Add(2 * time.Hour)
	rep = mustRun(t, f, Options{})
	if w.client.MoveCalls != calls || rep.Plan.CantMove != 1 {
		t.Errorf("asked again: %d more move requests, plan %+v", w.client.MoveCalls-calls, rep.Plan)
	}
}

func TestGmailUnfileThatOnlyLabelsKeepsTheLogEntry(t *testing.T) {
	w := newWorld(t)
	id := w.add(gmailRef, "INBOX", mailSpec{received: day(2026, 12, 1)})
	f := w.filer(nil)
	if rep := mustRun(t, f, Options{}); rep.Moved != 1 || !w.store.filed(id) {
		t.Fatalf("filing (as before the real Mac's habits were known): %+v", rep)
	}

	// Moving it back on Gmail only adds the Inbox label: the mail stays filed, and sully says so.
	w.client.Habits = map[string]string{gmailRef: fake.HabitKeepsSource}
	rep, err := f.Unfile(bg(), UnfileOptions{All: true})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Moved != 0 || rep.Failed != 1 || !strings.Contains(rep.Failures[0].Reason, `labelled "INBOX" but still in "2026/12"`) {
		t.Errorf("unfile report = %+v", rep)
	}
	if !w.store.filed(id) {
		t.Error("the filing log entry was marked as undone, but the message did not move back")
	}
	if w.where(id) != "2026/12" {
		t.Errorf("the message is in %q", w.where(id))
	}
}
