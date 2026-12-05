package filer

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/config"
)

func TestUnfileRoundTrip(t *testing.T) {
	w := newWorld(t)
	home := map[int64]string{}
	add := func(ref, path string, spec mailSpec) int64 {
		id := w.add(ref, path, spec)
		home[id] = path
		return id
	}
	question := add(gmailRef, "INBOX", mailSpec{id: "q@example.net", received: day(2026, 11, 28), thread: 3})
	add(gmailRef, "INBOX", mailSpec{received: day(2026, 12, 2)})
	reply := add(gmailRef, gmailSent, mailSpec{from: "dana@example.com", received: day(2026, 12, 1), inReplyTo: "q@example.net", thread: 3})
	add(outlookRef, "INBOX", mailSpec{received: day(2026, 12, 3)})
	add(outlookRef, "Sent", mailSpec{from: "dana@example.org", received: day(2026, 12, 3)})

	f := w.filer(nil)
	if rep := mustRun(t, f, Options{}); rep.Moved != 5 {
		t.Fatalf("filed %d, want 5", rep.Moved)
	}
	if w.where(question) != "2026/11" || w.where(reply) != "2026/11" {
		t.Fatalf("question in %q, reply in %q", w.where(question), w.where(reply))
	}

	w.now = w.now.Add(time.Hour)
	var events []Event
	f.Progress = func(e Event) { events = append(events, e) }
	rep, err := f.Unfile(bg(), UnfileOptions{All: true})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Moved != 5 || rep.Failed != 0 || rep.Remaining != 0 {
		t.Errorf("report = %+v", rep)
	}
	wantMoves := []MoveCount{
		{AccountID: 1, Email: "dana@example.com", From: "2026/11", To: "INBOX", Count: 1},
		{AccountID: 1, Email: "dana@example.com", From: "2026/11", To: gmailSent, Count: 1},
		{AccountID: 1, Email: "dana@example.com", From: "2026/12", To: "INBOX", Count: 1},
		{AccountID: 2, Email: "dana@example.org", From: "2026/12", To: "INBOX", Count: 1},
		{AccountID: 2, Email: "dana@example.org", From: "2026/12", To: "Sent", Count: 1},
	}
	if !reflect.DeepEqual(rep.Moves, wantMoves) {
		t.Errorf("moves = %+v", rep.Moves)
	}
	if len(events) != 5 || events[4].Moved != 5 || events[4].Total != 5 {
		t.Errorf("progress = %+v", events)
	}
	for id, path := range home {
		// Back where it came from in the client: the Inbox, or Sent for mail that was sent.
		if got := w.where(id); got != path {
			t.Errorf("message %d is in %q, want it back in %q", id, got, path)
		}
		// And the index agrees, with the folder's own role.
		m := w.store.msg(id)
		wantRole := bridge.RoleInbox
		if path != "INBOX" {
			wantRole = bridge.RoleSent
		}
		if m.FolderPath != path || m.FolderRole != wantRole {
			t.Errorf("index has message %d in %s (%s), want %s (%s)", id, m.FolderPath, m.FolderRole, path, wantRole)
		}
		entries := w.store.entriesFor(id)
		if len(entries) != 1 || entries[0].ConfirmedAt.IsZero() || !entries[0].UndoneAt.Equal(w.now) {
			t.Errorf("log for message %d = %+v", id, entries)
		}
	}
	// The Inbox is still the Inbox in the index: moving mail back never re-labels it.
	for _, folder := range w.store.folders {
		if folder.Path == "INBOX" && folder.Role != bridge.RoleInbox {
			t.Errorf("the index now calls INBOX a %s folder", folder.Role)
		}
	}
	for _, write := range w.store.writes {
		if strings.HasPrefix(write, "folder INBOX") || strings.HasPrefix(write, "folder Sent") || strings.HasPrefix(write, "folder "+gmailSent) {
			t.Errorf("unfile rewrote a folder the index already knows: %q", write)
		}
	}
	// Nothing is left to move back.
	again, err := f.Unfile(bg(), UnfileOptions{All: true})
	if err != nil || again.Moved != 0 {
		t.Errorf("a second unfile moved %d, %v", again.Moved, err)
	}
}

func TestUnfileScopes(t *testing.T) {
	setup := func(t *testing.T) (*world, *Filer, map[string]int64) {
		w := newWorld(t)
		ids := map[string]int64{
			"gmail nov":   w.add(gmailRef, "INBOX", mailSpec{received: day(2026, 11, 10)}),
			"gmail dec":   w.add(gmailRef, "INBOX", mailSpec{received: day(2026, 12, 1)}),
			"outlook dec": w.add(outlookRef, "INBOX", mailSpec{received: day(2026, 12, 1)}),
		}
		f := w.filer(nil)
		mustRun(t, f, Options{})
		// A day later one more message arrives and is filed.
		w.now = w.now.Add(24 * time.Hour)
		ids["gmail late"] = w.add(gmailRef, "INBOX", mailSpec{received: w.now.Add(-time.Hour)})
		mustRun(t, f, Options{})
		return w, f, ids
	}
	cases := []struct {
		name string
		opts func(w *world) UnfileOptions
		back []string // which messages return to the Inbox
	}{
		{"everything", func(*world) UnfileOptions { return UnfileOptions{All: true} }, []string{"gmail nov", "gmail dec", "outlook dec", "gmail late"}},
		{"one folder", func(*world) UnfileOptions { return UnfileOptions{Folder: "2026/11"} }, []string{"gmail nov"}},
		{"one folder in every account", func(*world) UnfileOptions { return UnfileOptions{Folder: "2026/12"} }, []string{"gmail dec", "outlook dec", "gmail late"}},
		{"filed since this morning", func(w *world) UnfileOptions { return UnfileOptions{Since: w.now.Add(-6 * time.Hour)} }, []string{"gmail late"}},
		{"one folder since this morning", func(w *world) UnfileOptions {
			return UnfileOptions{Folder: "2026/11", Since: w.now.Add(-6 * time.Hour)}
		}, nil},
		{"one account", func(*world) UnfileOptions { return UnfileOptions{All: true, AccountID: 2} }, []string{"outlook dec"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, f, ids := setup(t)
			rep, err := f.Unfile(bg(), tc.opts(w))
			if err != nil {
				t.Fatal(err)
			}
			if rep.Moved != len(tc.back) {
				t.Errorf("moved back %d, want %d", rep.Moved, len(tc.back))
			}
			wantBack := map[string]bool{}
			for _, name := range tc.back {
				wantBack[name] = true
			}
			for name, id := range ids {
				inInbox := w.where(id) == "INBOX"
				if inInbox != wantBack[name] {
					t.Errorf("%s is in %q", name, w.where(id))
				}
			}
		})
	}
	t.Run("no scope is refused", func(t *testing.T) {
		w, f, _ := setup(t)
		before := len(w.client.Calls)
		if _, err := f.Unfile(bg(), UnfileOptions{}); !errors.Is(err, ErrNeedsScope) {
			t.Errorf("err = %v, want ErrNeedsScope", err)
		}
		if _, err := f.Unfile(bg(), UnfileOptions{AccountID: 1}); !errors.Is(err, ErrNeedsScope) {
			t.Errorf("an account alone is not a scope: err = %v", err)
		}
		if len(w.client.Calls) != before {
			t.Error("a refused unfile must ask the client for nothing")
		}
	})
}

func TestUnfileBatchesAndPauses(t *testing.T) {
	w := newWorld(t)
	for i := 0; i < 5; i++ {
		w.add(outlookRef, "INBOX", mailSpec{received: day(2026, 12, 1).Add(time.Duration(i) * time.Hour)})
	}
	client := &counting{inner: w.client}
	f := w.filer(func(c *config.File) { c.Batch = 2 })
	f.Client = client
	mustRun(t, f, Options{})
	client.moves, client.sources = nil, nil

	ctx, cancel := context.WithCancel(bg())
	client.beforeMove = func(n int) {
		if n == 2 {
			cancel()
		}
	}
	rep, err := f.Unfile(ctx, UnfileOptions{All: true})
	if !errors.Is(err, context.Canceled) || !rep.Paused {
		t.Fatalf("err = %v, report = %+v", err, rep)
	}
	// The batch that was under way when the stop came is finished and recorded; the last one waits.
	if rep.Moved != 4 || rep.Remaining != 1 {
		t.Errorf("paused report = %+v", rep)
	}
	undone := 0
	for _, e := range w.store.log {
		if !e.UndoneAt.IsZero() {
			undone++
		}
	}
	if undone != 4 {
		t.Errorf("%d log entries marked as moved back, want 4: a move the client made must be recorded", undone)
	}
	client.beforeMove = nil
	rest, err := f.Unfile(bg(), UnfileOptions{All: true})
	if err != nil || rest.Moved != 1 {
		t.Errorf("resumed: %+v, %v", rest, err)
	}
	if want := []int{2, 2, 1}; !reflect.DeepEqual(client.moves, want) {
		t.Errorf("move requests carried %v, want %v", client.moves, want)
	}
	for _, source := range client.sources {
		if source != outlookRef+":2026/12" {
			t.Errorf("a request took from %q, want the month folder", source)
		}
	}
	for _, m := range w.store.msgs {
		if w.where(m.MessageID) != "INBOX" {
			t.Errorf("message %d is in %q", m.MessageID, w.where(m.MessageID))
		}
	}
}

func TestUnfileWhenClientIsDown(t *testing.T) {
	w := newWorld(t)
	id := w.add(gmailRef, "INBOX", mailSpec{received: day(2026, 12, 1)})
	f := w.filer(nil)
	mustRun(t, f, Options{})
	w.client.Down = true
	rep, err := f.Unfile(bg(), UnfileOptions{All: true})
	if !errors.Is(err, bridge.ErrClientNotRunning) || !rep.ClientDown || rep.Moved != 0 || rep.Failed != 0 || rep.Remaining != 1 {
		t.Errorf("err = %v, report = %+v", err, rep)
	}
	if e := w.store.entriesFor(id); !e[0].UndoneAt.IsZero() || e[0].Error != "" {
		t.Errorf("the log entry must be untouched: %+v", e[0])
	}
	w.client.Down = false
	if rep, err := f.Unfile(bg(), UnfileOptions{All: true}); err != nil || rep.Moved != 1 || w.where(id) != "INBOX" {
		t.Errorf("after reopening: %+v, %v", rep, err)
	}
}

func TestUnfileMessageMovedByHand(t *testing.T) {
	w := newWorld(t)
	gone := w.add(gmailRef, "INBOX", mailSpec{id: "gone@example.net", received: day(2026, 12, 1)})
	kept := w.add(gmailRef, "INBOX", mailSpec{received: day(2026, 12, 2)})
	f := w.filer(nil)
	mustRun(t, f, Options{})
	w.client.FailMove["gone@example.net"] = bridge.ErrNotFound // the person deleted it since

	rep, err := f.Unfile(bg(), UnfileOptions{All: true})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Moved != 1 || rep.Failed != 1 || w.where(kept) != "INBOX" {
		t.Errorf("report = %+v", rep)
	}
	want := Failure{AccountID: 1, MessageID: gone, FromFolder: "2026/12", ToFolder: "INBOX", Reason: "the mail app could not find this message; it may have been moved or deleted"}
	if len(rep.Failures) != 1 || rep.Failures[0] != want {
		t.Errorf("failures = %+v", rep.Failures)
	}
	// Its log entry still says filed: that is the truth as far as sully knows.
	if e := w.store.entriesFor(gone); len(e) != 1 || !e[0].UndoneAt.IsZero() || e[0].Error != "" || e[0].ConfirmedAt.IsZero() {
		t.Errorf("log = %+v", e)
	}
}
