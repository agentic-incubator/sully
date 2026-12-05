package filer

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/config"
)

// failingMoves is a mail client that makes folders but refuses every move request as a whole.
type failingMoves struct {
	bridge.Organizer
	err      error
	requests int
}

func (m *failingMoves) Move(context.Context, []bridge.MessageRef, bridge.Folder) ([]bridge.MoveResult, error) {
	m.requests++
	return nil, m.err
}

func addFive(w *world) []int64 {
	var ids []int64
	for i := 0; i < 5; i++ {
		ids = append(ids, w.add(outlookRef, "INBOX", mailSpec{received: day(2026, 12, 1).Add(time.Duration(i) * time.Hour)}))
	}
	return ids
}

// A request the client refuses as a whole is a failure of every message in it: each is counted,
// listed and logged, not silently dropped from the report.
func TestWholeRequestFailureIsCounted(t *testing.T) {
	w := newWorld(t)
	ids := addFive(w)
	client := &failingMoves{Organizer: w.client, err: errBoom}
	f := w.filer(func(c *config.File) { c.Batch = 2 })
	f.Client = client

	rep, err := f.Run(bg(), Options{})
	if !errors.Is(err, errBoom) {
		t.Fatalf("err = %v, want it to wrap the client's error", err)
	}
	if client.requests != 1 {
		t.Errorf("%d move requests, want 1: the run stops at a request that fails as a whole", client.requests)
	}
	if rep.Moved != 0 || rep.Failed != 2 || rep.Remaining != 3 || rep.ClientDown || rep.NeedsPermission || rep.Paused {
		t.Errorf("report = %+v", rep)
	}
	const reason = "the mail app could not move it: made-up failure"
	want := []Failure{
		{AccountID: 2, MessageID: ids[0], FromFolder: "INBOX", ToFolder: "2026/12", Reason: reason},
		{AccountID: 2, MessageID: ids[1], FromFolder: "INBOX", ToFolder: "2026/12", Reason: reason},
	}
	if len(rep.Failures) != 2 || rep.Failures[0] != want[0] || rep.Failures[1] != want[1] {
		t.Errorf("failures = %+v, want %+v", rep.Failures, want)
	}
	for _, id := range ids[:2] {
		if e := w.store.entriesFor(id); len(e) != 1 || e[0].Error != reason || !e[0].ConfirmedAt.IsZero() {
			t.Errorf("log for message %d = %+v", id, e)
		}
	}
	for _, id := range ids {
		if w.where(id) != "INBOX" || w.store.msg(id).FolderPath != "INBOX" {
			t.Errorf("message %d moved though the request failed", id)
		}
	}

	// The watcher looks again 15 seconds later: sully does not ask for the same two at once.
	w.now = w.now.Add(15 * time.Second)
	rep, err = f.Run(bg(), Options{})
	if !errors.Is(err, errBoom) || rep.Plan.Retrying != 2 || rep.Failed != 2 || rep.Failures[0].MessageID != ids[2] {
		t.Errorf("15 seconds later: %+v, %v", rep, err)
	}
	if n := len(w.store.entriesFor(ids[0])); n != 1 {
		t.Errorf("the first message was logged %d times, want 1", n)
	}
	// The trouble clears: everything is filed.
	f.Client = w.client
	w.now = w.now.Add(time.Hour)
	if rep := mustRun(t, f, Options{}); rep.Moved != 5 || rep.Failed != 0 {
		t.Errorf("after the trouble cleared: %+v", rep)
	}
}

// A missing permission is not the messages' fault. Like a closed mail client it stops the run, counts
// nothing as failed, and says what is needed.
func TestMissingPermissionStopsTheRun(t *testing.T) {
	denied := fmt.Errorf("automation: %w", bridge.ErrPermission)

	t.Run("a whole request is refused", func(t *testing.T) {
		w := newWorld(t)
		ids := addFive(w)
		client := &failingMoves{Organizer: w.client, err: denied}
		f := w.filer(func(c *config.File) { c.Batch = 2 })
		f.Client = client

		rep, err := f.Run(bg(), Options{})
		if !errors.Is(err, bridge.ErrPermission) || !strings.Contains(err.Error(), "sully doctor") {
			t.Fatalf("err = %v, want the permission error and what to do", err)
		}
		if !rep.NeedsPermission || rep.ClientDown || rep.Moved != 0 || rep.Failed != 0 || len(rep.Failures) != 0 || rep.Remaining != 5 {
			t.Errorf("report = %+v", rep)
		}
		if client.requests != 1 {
			t.Errorf("%d move requests, want 1", client.requests)
		}
		// The two rows logged for the request say why; nothing is left hanging.
		if len(w.store.log) != 2 {
			t.Fatalf("%d log entries, want 2", len(w.store.log))
		}
		for _, e := range w.store.log {
			if !e.ConfirmedAt.IsZero() || !strings.Contains(e.Error, "sully doctor") {
				t.Errorf("log entry = %+v", e)
			}
		}
		// Once the permission is given the same mail is filed at once, with no wait.
		f.Client = w.client
		rep = mustRun(t, f, Options{})
		if rep.Moved != 5 || rep.Plan.Retrying != 0 || rep.NeedsPermission {
			t.Errorf("after the permission was given: %+v", rep)
		}
		for _, id := range ids {
			if w.where(id) != "2026/12" {
				t.Errorf("message %d is in %q", id, w.where(id))
			}
		}
	})

	t.Run("the client refuses part-way through a request", func(t *testing.T) {
		w := newWorld(t)
		a := w.add(gmailRef, "INBOX", mailSpec{id: "a@example.net", received: day(2026, 12, 1)})
		b := w.add(gmailRef, "INBOX", mailSpec{id: "b@example.net", received: day(2026, 12, 2)})
		w.add(outlookRef, "INBOX", mailSpec{received: day(2026, 12, 3)})
		w.client.FailMove["b@example.net"] = denied
		f := w.filer(nil)

		rep, err := f.Run(bg(), Options{})
		if !errors.Is(err, bridge.ErrPermission) || !rep.NeedsPermission {
			t.Fatalf("err = %v, report = %+v", err, rep)
		}
		// What the client did move is recorded; the refused one is not a failure; the other account waits.
		if rep.Moved != 1 || rep.Failed != 0 || len(rep.Failures) != 0 || rep.Remaining != 2 || w.where(a) != "2026/12" || w.where(b) != "INBOX" {
			t.Errorf("report = %+v; a in %q, b in %q", rep, w.where(a), w.where(b))
		}
		delete(w.client.FailMove, "b@example.net")
		if rep := mustRun(t, f, Options{}); rep.Moved != 2 || rep.Plan.Retrying != 0 {
			t.Errorf("after the permission was given: %+v", rep)
		}
	})

	t.Run("moving mail back", func(t *testing.T) {
		w := newWorld(t)
		id := w.add(gmailRef, "INBOX", mailSpec{id: "a@example.net", received: day(2026, 12, 1)})
		f := w.filer(nil)
		mustRun(t, f, Options{})
		w.client.FailMove["a@example.net"] = denied
		rep, err := f.Unfile(bg(), UnfileOptions{All: true})
		if !errors.Is(err, bridge.ErrPermission) || !rep.NeedsPermission || rep.Failed != 0 || rep.Moved != 0 || rep.Remaining != 1 {
			t.Errorf("err = %v, report = %+v", err, rep)
		}
		if e := w.store.entriesFor(id); !e[0].UndoneAt.IsZero() {
			t.Errorf("the log says the mail was moved back: %+v", e[0])
		}
	})
}
