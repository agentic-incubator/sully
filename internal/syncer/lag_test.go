package syncer

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/store"
	"github.com/agentic-incubator/sully/internal/store/storetest"
)

// laggingSource is a mail client whose own index is behind what the client just did. While lag is on,
// it lists the mail the way it was when the snapshot was taken, and reports nothing new by cursor.
// Accounts and folders are always current: a real client makes a folder at once and catches up on the
// messages in it a little later.
type laggingSource struct {
	bridge.Source
	lag bool
	old map[string][]bridge.Message // by account ref
}

// snapshot remembers how every account's mail is listed right now.
func (s *laggingSource) snapshot(t *testing.T, accounts ...string) {
	t.Helper()
	s.old = map[string][]bridge.Message{}
	for _, ref := range accounts {
		page, err := s.Source.Messages(ctx, bridge.ListQuery{AccountRef: ref, Limit: 10_000})
		if err != nil || !page.Done {
			t.Fatalf("snapshot of %s: done %v, %v", ref, page.Done, err)
		}
		s.old[ref] = page.Messages
	}
}

func (s *laggingSource) Messages(ctx context.Context, q bridge.ListQuery) (bridge.Page, error) {
	if !s.lag {
		return s.Source.Messages(ctx, q)
	}
	page := bridge.Page{Next: q.Cursor, Done: true}
	if q.Cursor != "" {
		return page, nil // nothing new since the cursor, as far as the lagging index knows
	}
	for _, m := range s.old[q.AccountRef] {
		if q.FolderRef == "" || m.FolderRef == q.FolderRef {
			page.Messages = append(page.Messages, m)
		}
	}
	return page, nil
}

// filed is a world in which sully has just moved one message, the way the filer does it: it asks the
// client for the folder and the move, and writes the log entry, its confirmation and the message's new
// place into the index.
type filed struct {
	world
	src        *laggingSource
	clock      time.Time
	id, logID  int64
	inbox, dec bridge.Folder
}

const filedID = "f1@example.org"

func (f *filed) now() time.Time { return f.clock }

func (f *filed) sync(t *testing.T, opts Options) Result {
	t.Helper()
	opts.Now = f.now
	res, err := Run(ctx, f.src, f.db, opts)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return res
}

func (f *filed) ref(t *testing.T) bridge.MessageRef {
	t.Helper()
	return bridge.MessageRef{AccountRef: "g", MessageID: filedID,
		Ref: one[string](t, f.db, `SELECT client_ref FROM message WHERE id = ?`, f.id)}
}

// move puts the message into a folder in the made-up client, as sully 0.1.1 once did, and returns
// the client's new ref for it.
func (f *filed) move(t *testing.T, to bridge.Folder) string {
	t.Helper()
	if !f.client.MoveByHand(filedID, to.Path) {
		t.Fatal("the made-up client does not have the message")
	}
	page, err := f.client.Messages(ctx, bridge.ListQuery{AccountRef: "g", FolderRef: to.Ref})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range page.Messages {
		if m.MessageID == filedID {
			return m.Ref
		}
	}
	t.Fatalf("the message is not in %s after the move", to.Path)
	return ""
}

// folderNamed returns the made-up client's folder at path in the Gmail account, making it if need be.
func (f *filed) folderNamed(t *testing.T, path string) bridge.Folder {
	t.Helper()
	f.client.Deliver("g", path, bridge.Message{MessageID: "folder-maker@example.org", Subject: "x"}, "")
	f.client.Remove("folder-maker@example.org")
	folders, err := f.client.Folders(ctx, "g")
	if err != nil {
		t.Fatal(err)
	}
	for _, fo := range folders {
		if fo.Path == path {
			return fo
		}
	}
	t.Fatalf("no folder %s", path)
	return bridge.Folder{}
}

func (f *filed) folderID(t *testing.T, path string) int64 {
	t.Helper()
	row, err := f.db.FolderByPath(ctx, account(t, f.db, gmailAddr).ID, path)
	if err != nil {
		t.Fatal(err)
	}
	return row.ID
}

func newFiled(t *testing.T) *filed {
	t.Helper()
	f := &filed{world: newWorld(t), clock: t0}
	f.src = &laggingSource{Source: f.client}
	f.db.SetClock(f.now)
	f.deliver("g", "INBOX", filedID, "billing@acme.example", "Your invoice", 1)
	f.deliver("g", "INBOX", "stays@example.org", "sam@northwind.example", "Lunch?", 2)
	f.sync(t, Options{Refresh: inboxAndSent})
	f.id = one[int64](t, f.db, `SELECT id FROM message WHERE message_id_hdr = ?`, filedID)

	// The client lists the mail as it is now; then sully files one message, an hour later.
	f.src.snapshot(t, "g", "o")
	f.clock = t0.Add(time.Hour)
	gmail := account(t, f.db, gmailAddr)
	var err error
	f.dec = f.folderNamed(t, "2026/12")
	if _, err := f.db.UpsertFolder(ctx, gmail.ID, f.dec); err != nil {
		t.Fatal(err)
	}
	folders, err := f.client.Folders(ctx, "g")
	if err != nil {
		t.Fatal(err)
	}
	for _, fo := range folders {
		if fo.Path == "INBOX" {
			f.inbox = fo
		}
	}
	f.logID = storetest.Filed(t, f.db, storetest.OldFiling{MessageID: f.id, From: "INBOX", To: "2026/12", Requested: f.clock, Confirmed: f.clock})
	newRef := f.move(t, f.dec)
	if err := f.db.MessageMoved(ctx, f.id, f.folderID(t, "2026/12"), newRef); err != nil {
		t.Fatal(err)
	}
	return f
}

var everyRole = []string{bridge.RoleInbox, bridge.RoleSent, bridge.RoleYearMonth}

// Right after sully files a message, the mail client's own index may still show it in the Inbox and not
// yet in the month folder. A sync that reads such a listing must not put the message back into the
// Inbox in sully's index, and must not put it aside as mail that left the month folder.
func TestSyncKeepsToAMoveSullyJustMade(t *testing.T) {
	f := newFiled(t)
	refAfterMove := f.ref(t).Ref
	f.src.lag = true
	// In the stale listing the person has read the message, just before it was filed.
	for i := range f.src.old["g"] {
		if f.src.old["g"][i].MessageID == filedID {
			f.src.old["g"][i].Seen = true
		}
	}

	f.clock = f.clock.Add(time.Minute)
	for name, opts := range map[string]Options{
		"by cursor":                           {},
		"reading everything again":            {Full: true},
		"listing the Inbox and Sent again":    {Refresh: inboxAndSent},
		"listing the month folders again too": {Refresh: everyRole, Full: true},
	} {
		res := f.sync(t, opts)
		if res.Left != 0 {
			t.Errorf("%s: %d messages were put aside, want none", name, res.Left)
		}
		if got := where(t, f.db, filedID); got != "2026/12|year_month" {
			t.Fatalf("%s: a minute after sully filed it the index has the message in %q", name, got)
		}
		if got := f.ref(t).Ref; got != refAfterMove {
			t.Errorf("%s: the message's client ref went back to %q, want the one the move gave (%q)", name, got, refAfterMove)
		}
	}
	// What the stale listing knew about the message besides its place was still recorded.
	if !one[bool](t, f.db, `SELECT seen FROM message WHERE id = ?`, f.id) {
		t.Error("the listing showed the message as read; that should have been recorded")
	}
	// The other message was never in doubt, and the filed one is not offered to the filer again.
	if got := candidates(t, f.db, gmailAddr); !slices.Equal(got, []string{"stays@example.org"}) {
		t.Errorf("candidates = %v, want only the message that was not filed", got)
	}
	if n := one[int](t, f.db, `SELECT count(*) FROM folder WHERE path = ?`, store.ElsewherePath); n != 0 {
		t.Error("nothing left any folder, yet the placeholder folder was made")
	}

	// The client catches up: its listing shows the message in the month folder. Nothing changes.
	f.src.lag = false
	if res := f.sync(t, Options{Refresh: everyRole, Full: true}); res.Left != 0 {
		t.Errorf("after the client caught up %d messages were put aside", res.Left)
	}
	if got := where(t, f.db, filedID); got != "2026/12|year_month" {
		t.Errorf("after the client caught up the message is in %q", got)
	}
}

// The grace is short. A client that still shows the message in the Inbox ten minutes on is believed:
// the person moved it back. sully records that and does not file it a second time.
func TestSyncBelievesTheClientOnceTheGraceIsOver(t *testing.T) {
	f := newFiled(t)
	f.src.lag = true
	f.clock = f.clock.Add(store.OwnMoveGrace)
	f.sync(t, Options{Refresh: inboxAndSent})
	if got := where(t, f.db, filedID); got != "INBOX|inbox" {
		t.Fatalf("ten minutes after the move the index has the message in %q, want the client believed", got)
	}
	if got := candidates(t, f.db, gmailAddr); !slices.Equal(got, []string{"stays@example.org"}) {
		t.Errorf("candidates = %v: what the person moved back must not be filed again", got)
	}
}

// The same lag after `sully unfile`: the month folder's listing still shows the message, and the
// Inbox's does not show it yet.
func TestSyncKeepsToAnUndoSullyJustMade(t *testing.T) {
	f := newFiled(t)
	// Days later everything has settled, and the client lists the message in the month folder.
	f.clock = f.clock.Add(72 * time.Hour)
	f.sync(t, Options{Refresh: everyRole})
	f.src.snapshot(t, "g", "o")

	// sully moves it back, as the unfiler does.
	storetest.Undo(t, f.db, f.logID, f.clock)
	newRef := f.move(t, f.inbox)
	if err := f.db.MessageMoved(ctx, f.id, f.folderID(t, "INBOX"), newRef); err != nil {
		t.Fatal(err)
	}
	undone := f.clock

	f.src.lag = true
	f.clock = undone.Add(time.Minute)
	for name, opts := range map[string]Options{
		"reading everything again":      {Full: true},
		"listing every folder again":    {Refresh: everyRole},
		"both, in pages of one message": {Refresh: everyRole, Full: true, PageSize: 1},
	} {
		res := f.sync(t, opts)
		if res.Left != 0 {
			t.Errorf("%s: %d messages were put aside, want none", name, res.Left)
		}
		if got := where(t, f.db, filedID); got != "INBOX|inbox" {
			t.Fatalf("%s: a minute after sully moved it back the index has the message in %q", name, got)
		}
	}
	// The index has it back in the Inbox, under its new ref, with the old filing marked moved back.
	if got := candidates(t, f.db, gmailAddr); !slices.Contains(got, filedID) {
		t.Errorf("Inbox and Sent = %v; want %s back in the Inbox", got, filedID)
	}
	if ref := one[string](t, f.db, `SELECT client_ref FROM message WHERE id = ?`, f.id); ref != newRef {
		t.Errorf("ref = %q, want %q", ref, newRef)
	}
	if at := one[int64](t, f.db, `SELECT undone_at FROM filing_log WHERE id = ?`, f.logID); at != undone.Unix() {
		t.Errorf("moved back at %d, want %d", at, undone.Unix())
	}
}
