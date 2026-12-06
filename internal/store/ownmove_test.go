package store

import (
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
)

// moved is a fixture with one message that sully filed from the Inbox into 2026/12 at t0, the way the
// filer records it: the log entry, its confirmation, then the message's new folder and client ref.
type moved struct {
	fixture
	id, logID    int64
	inbox, month Folder
	clock        time.Time
}

func newMoved(t *testing.T) *moved {
	t.Helper()
	m := &moved{fixture: newFixture(t), clock: t0}
	m.SetClock(func() time.Time { return m.clock })
	m.inbox, _ = m.FolderByPath(ctx, m.gmail.ID, "INBOX")
	m.month, _ = m.FolderByPath(ctx, m.gmail.ID, "2026/12")
	m.id = m.put(t, mail("filed@example.org", "sam@northwind.example", "Filed by sully", -time.Hour))
	var err error
	if m.logID, err = m.LogFiling(ctx, m.id, "INBOX", "2026/12", t0); err != nil {
		t.Fatal(err)
	}
	if err := m.ConfirmFiling(ctx, m.logID, t0); err != nil {
		t.Fatal(err)
	}
	if err := m.MessageMoved(ctx, m.id, m.month.ID, "ref-in-month"); err != nil {
		t.Fatal(err)
	}
	return m
}

// listed records the message as a listing of the given folder shows it, at the given moment.
func (m *moved) listed(t *testing.T, folderRef, ref string, at time.Time, change func(*bridge.Message)) {
	t.Helper()
	msg := mail("filed@example.org", "sam@northwind.example", "Filed by sully", -time.Hour)
	msg.FolderRef, msg.Ref = folderRef, ref
	if change != nil {
		change(&msg)
	}
	id, created, err := m.UpsertMessage(ctx, m.gmail.ID, msg, "", at)
	if err != nil || created || id != m.id {
		t.Fatalf("UpsertMessage = %d, %v, %v; want the row that is there", id, created, err)
	}
}

func (m *moved) place(t *testing.T) string {
	t.Helper()
	return one[string](t, m.DB, `SELECT f.path || '|' || m.client_ref FROM message m JOIN folder f ON f.id = m.folder_id WHERE m.id = ?`, m.id)
}

func TestUpsertKeepsToAMoveSullyJustMade(t *testing.T) {
	m := newMoved(t)
	const inMonth, inInbox = "2026/12|ref-in-month", "INBOX|ref-filed@example.org"

	// The mail client's own index is behind: its Inbox listing still shows the message, read meanwhile.
	m.listed(t, inboxG, "ref-filed@example.org", t0.Add(time.Minute), func(msg *bridge.Message) { msg.Seen, msg.Flagged = true, true })
	if got := m.place(t); got != inMonth {
		t.Fatalf("a minute after the move a stale listing put the message in %q, want it left in %q", got, inMonth)
	}
	// Everything but the place is still brought up to date.
	if got := one[string](t, m.DB, `SELECT seen || '|' || flagged FROM message WHERE id = ?`, m.id); got != "1|1" {
		t.Errorf("seen|flagged = %s, want the listing's flags recorded", got)
	}
	// It is still filed as far as the filer is concerned, and no candidate.
	if cs, err := m.Candidates(ctx, m.gmail.ID, nil, 0); err != nil || len(cs) != 0 {
		t.Errorf("candidates = %v, %v; want none", hdrs(cs), err)
	}

	// Up to the last second of the grace.
	m.listed(t, inboxG, "ref-filed@example.org", t0.Add(OwnMoveGrace-time.Second), nil)
	if got := m.place(t); got != inMonth {
		t.Errorf("a second before the grace ends the message is in %q, want %q", got, inMonth)
	}
	// A listing that shows it somewhere else altogether is news, not lag: the person moved it on.
	m.listed(t, "g:Receipts", "ref-in-receipts", t0.Add(2*time.Minute), nil)
	if got := m.place(t); got != "Receipts|ref-in-receipts" {
		t.Errorf("a listing in a third folder left the message in %q", got)
	}
	// From there, the old folder is no longer "where sully took it from just now" as the index sees it.
	m.listed(t, inboxG, "ref-filed@example.org", t0.Add(3*time.Minute), nil)
	if got := m.place(t); got != inInbox {
		t.Errorf("after the person moved it on, a listing in the Inbox left it in %q", got)
	}
}

func TestUpsertBelievesTheClientAfterTheGrace(t *testing.T) {
	m := newMoved(t)
	// Ten minutes on the mail client still shows the message in the Inbox: the person put it back.
	m.listed(t, inboxG, "ref-filed@example.org", t0.Add(OwnMoveGrace), nil)
	if got := m.place(t); got != "INBOX|ref-filed@example.org" {
		t.Fatalf("after the grace the message is in %q, want the client believed", got)
	}
	// The filing still stands in the log, so the filer does not move it again.
	if cs, err := m.Candidates(ctx, m.gmail.ID, nil, 0); err != nil || len(cs) != 0 {
		t.Errorf("candidates = %v, %v; want none: sully does not file twice what the person moved back", hdrs(cs), err)
	}
}

// The same holds the other way round, after `sully unfile` moved the message back to the Inbox.
func TestUpsertKeepsToAnUndoSullyJustMade(t *testing.T) {
	m := newMoved(t)
	undone := t0.Add(48 * time.Hour)
	if err := m.MarkUndone(ctx, m.logID, undone); err != nil {
		t.Fatal(err)
	}
	if err := m.MessageMoved(ctx, m.id, m.inbox.ID, "ref-back-in-inbox"); err != nil {
		t.Fatal(err)
	}
	const inInbox = "INBOX|ref-back-in-inbox"

	// A stale listing of the month folder still shows it there.
	m.listed(t, monthG, "ref-in-month", undone.Add(time.Minute), nil)
	if got := m.place(t); got != inInbox {
		t.Fatalf("a minute after the undo a stale listing put the message in %q, want it left in %q", got, inInbox)
	}
	// The grace counts from the undo, not from the filing two days earlier.
	m.listed(t, monthG, "ref-in-month", undone.Add(OwnMoveGrace-time.Second), nil)
	if got := m.place(t); got != inInbox {
		t.Errorf("a second before the grace ends the message is in %q", got)
	}
	m.listed(t, monthG, "ref-in-month", undone.Add(OwnMoveGrace), nil)
	if got := m.place(t); got != "2026/12|ref-in-month" {
		t.Errorf("after the grace the message is in %q, want the client believed", got)
	}
}

// A move that was only asked for, or that failed, is no reason to doubt a listing; nor is a move of
// another message.
func TestUpsertBelievesTheClientAboutMailSullyDidNotMove(t *testing.T) {
	f := newFixture(t)
	month, _ := f.FolderByPath(ctx, f.gmail.ID, "2026/12")
	place := func(id int64) string {
		t.Helper()
		return one[string](t, f.DB, `SELECT f.path FROM message m JOIN folder f ON f.id = m.folder_id WHERE m.id = ?`, id)
	}
	for name, record := range map[string]func(id int64){
		"never moved by sully": func(int64) {},
		"a move that was asked for and not confirmed": func(id int64) {
			if _, err := f.LogFiling(ctx, id, "INBOX", "2026/12", t0); err != nil {
				t.Fatal(err)
			}
		},
		"a move that failed": func(id int64) {
			logID, err := f.LogFiling(ctx, id, "INBOX", "2026/12", t0)
			if err != nil {
				t.Fatal(err)
			}
			if err := f.FailFiling(ctx, logID, "the mail client was closed"); err != nil {
				t.Fatal(err)
			}
		},
	} {
		msg := mail(name+"@example.org", "sam@northwind.example", name, 0)
		id := f.put(t, msg)
		record(id)
		// The index has it in the month folder (the person dragged it there, and a sync saw it) ...
		if err := f.MessageMoved(ctx, id, month.ID, ""); err != nil {
			t.Fatal(err)
		}
		// ... and a minute later a listing shows it in the Inbox again.
		if _, _, err := f.UpsertMessage(ctx, f.gmail.ID, msg, "", t0.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		if got := place(id); got != "INBOX" {
			t.Errorf("%s: the message is in %q, want the listing believed", name, got)
		}
	}
}

func TestMarkLeftFolderKeepsMailSullyJustMovedThere(t *testing.T) {
	m := newMoved(t)
	// Another message sits in the month folder because the person put it there long ago.
	byHand := mail("by-hand@example.org", "sam@northwind.example", "Filed by hand", -time.Hour)
	byHand.FolderRef = monthG
	other := m.put(t, byHand)
	folder := func(id int64) string { t.Helper(); return folderOf(t, m.fixture, id) }

	// The month folder's listing is behind: it shows neither. Only the one sully did not just move
	// there is put aside.
	m.clock = t0.Add(time.Minute)
	if n, err := m.MarkLeftFolder(ctx, m.gmail.ID, m.month.ID, nil); err != nil || n != 1 {
		t.Fatalf("MarkLeftFolder a minute after the move = %d, %v; want 1 put aside", n, err)
	}
	if got := folder(m.id); got != "2026/12|year_month" {
		t.Errorf("the message sully just filed is in %q", got)
	}
	if got := folder(other); got != ElsewherePath+"|other" {
		t.Errorf("the message that really left is in %q", got)
	}
	m.clock = t0.Add(OwnMoveGrace - time.Second)
	if n, err := m.MarkLeftFolder(ctx, m.gmail.ID, m.month.ID, nil); err != nil || n != 0 {
		t.Errorf("MarkLeftFolder a second before the grace ends = %d, %v; want 0", n, err)
	}
	// After the grace a listing without it is believed.
	m.clock = t0.Add(OwnMoveGrace)
	if n, err := m.MarkLeftFolder(ctx, m.gmail.ID, m.month.ID, nil); err != nil || n != 1 {
		t.Errorf("MarkLeftFolder after the grace = %d, %v; want 1", n, err)
	}
	if got := folder(m.id); got != ElsewherePath+"|other" {
		t.Errorf("after the grace the message is in %q", got)
	}
}

func TestMarkLeftFolderKeepsMailSullyJustMovedBack(t *testing.T) {
	m := newMoved(t)
	undone := t0.Add(48 * time.Hour)
	if err := m.MarkUndone(ctx, m.logID, undone); err != nil {
		t.Fatal(err)
	}
	if err := m.MessageMoved(ctx, m.id, m.inbox.ID, ""); err != nil {
		t.Fatal(err)
	}
	// The Inbox listing does not show it yet.
	m.clock = undone.Add(time.Minute)
	if n, err := m.MarkLeftFolder(ctx, m.gmail.ID, m.inbox.ID, nil); err != nil || n != 0 {
		t.Fatalf("MarkLeftFolder a minute after the undo = %d, %v; want 0", n, err)
	}
	if got := folderOf(t, m.fixture, m.id); got != "INBOX|inbox" {
		t.Errorf("the message sully just moved back is in %q", got)
	}
	// It is a filing candidate again, and says it was moved back.
	cs, err := m.Candidates(ctx, m.gmail.ID, nil, 0)
	if err != nil || len(cs) != 1 || !cs[0].UndoneAt.Equal(undone) {
		t.Errorf("candidates = %+v, %v; want the message, undone at %s", cs, err, undone)
	}
	// After the grace a listing of the Inbox without it is believed.
	m.clock = undone.Add(OwnMoveGrace)
	if n, err := m.MarkLeftFolder(ctx, m.gmail.ID, m.inbox.ID, nil); err != nil || n != 1 {
		t.Errorf("MarkLeftFolder after the grace = %d, %v; want 1", n, err)
	}
}
