package store

import (
	"bytes"
	"os"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
)

// onDisk says whether the text can be read in the index file or its write-ahead log, in any case.
func onDisk(t *testing.T, d *DB, text string) bool {
	t.Helper()
	for _, path := range []string{d.Path(), d.Path() + "-wal"} {
		raw, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(bytes.ToLower(raw), []byte(text)) {
			return true
		}
	}
	return false
}

// undoneAt returns UndoneAt of the candidate with the given Message-ID in the account, and whether it
// is a candidate at all.
func undoneAt(t *testing.T, d *DB, accountID int64, header string) (time.Time, bool) {
	t.Helper()
	cs, err := d.Candidates(ctx, accountID, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cs {
		if c.MessageHdr == header {
			return c.UndoneAt, true
		}
	}
	return time.Time{}, false
}

func marks(t *testing.T, d *DB) int {
	t.Helper()
	return one[int](t, d, `SELECT count(*) FROM held_back`)
}

// `sully unfile` moved a message back to the Inbox, then `sully forget` deleted what sully knew about
// its sender. When a sync reads the mail anew, the filer must still be told it was moved back.
func TestMailSullyMovedBackIsStillHeldBackAfterForget(t *testing.T) {
	m := newMoved(t)
	if err := m.MarkUndone(ctx, m.logID, t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := m.MessageMoved(ctx, m.id, m.inbox.ID, "ref-back"); err != nil {
		t.Fatal(err)
	}
	m.put(t, mail("plain@example.org", "sam@northwind.example", "Never filed", -2*time.Hour))
	// Mail without a Message-ID, moved back as well: it cannot be recognised again, so it gets no mark.
	nameless := mail("", "sam@northwind.example", "No id on this one", -3*time.Hour)
	nameless.Ref = "ref-nameless"
	namelessID := m.put(t, nameless)
	logID, err := m.LogFiling(ctx, namelessID, "INBOX", "2026/12", t0)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.ConfirmFiling(ctx, logID, t0); err != nil {
		t.Fatal(err)
	}
	if err := m.MarkUndone(ctx, logID, t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got, ok := undoneAt(t, m.DB, m.gmail.ID, "filed@example.org"); !ok || !got.Equal(t0.Add(time.Hour)) {
		t.Fatalf("before forgetting: moved back at %v (candidate: %v), want an hour after t0", got, ok)
	}
	if marks(t, m.DB) != 0 || one[int](t, m.DB, `SELECT count(*) FROM meta WHERE key = ?`, metaHeldBackKey) != 0 {
		t.Fatal("a mark or its key exists before anything was forgotten")
	}
	for _, text := range []string{"filed@example.org", "filed by sully"} {
		if !onDisk(t, m.DB, text) {
			t.Fatalf("test setup: %q is not on disk before forgetting, so the check below would prove nothing", text)
		}
	}

	if n, err := m.Forget(ctx, ForgetFilter{Sender: "sam@northwind.example"}); err != nil || n != 3 {
		t.Fatalf("Forget = %d, %v; want 3 messages", n, err)
	}
	if got := one[int](t, m.DB, `SELECT count(*) FROM filing_log`); got != 0 {
		t.Errorf("%d filing log rows left", got)
	}
	// One mark, for the one message that was moved back and has a Message-ID. It is a 32-byte hash and
	// the table has no other column.
	if got := marks(t, m.DB); got != 1 {
		t.Fatalf("%d marks, want 1", got)
	}
	if got := one[int](t, m.DB, `SELECT length(mark) FROM held_back`); got != 32 {
		t.Errorf("the mark is %d bytes long, want 32", got)
	}
	if got := one[string](t, m.DB, `SELECT group_concat(name) FROM pragma_table_info('held_back')`); got != "mark" {
		t.Errorf("held_back has the columns %q, want only the mark", got)
	}
	// Nothing of the forgotten mail can be read any more: not its Message-ID, subject or sender.
	for _, text := range []string{"filed@example.org", "filed by sully", "northwind", "plain@example.org", "ref-nameless"} {
		if onDisk(t, m.DB, text) {
			t.Errorf("%q can still be read in the index after forgetting", text)
		}
	}

	// A sync reads the mail anew, and for good measure the same Message-ID turns up in the other account.
	m.put(t, mail("filed@example.org", "sam@northwind.example", "Filed by sully", -time.Hour))
	m.put(t, mail("plain@example.org", "sam@northwind.example", "Never filed", -2*time.Hour))
	m.put(t, nameless)
	other := mail("filed@example.org", "sam@northwind.example", "Filed by sully", -time.Hour)
	other.AccountRef, other.FolderRef = "o", inboxO
	m.putIn(t, m.outlook.ID, other)

	if got, ok := undoneAt(t, m.DB, m.gmail.ID, "filed@example.org"); !ok || !got.Equal(t0) {
		t.Errorf("read anew: moved back at %v (candidate: %v); want it marked as moved back, as of when it was read anew", got, ok)
	}
	if got, ok := undoneAt(t, m.DB, m.gmail.ID, "plain@example.org"); !ok || !got.IsZero() {
		t.Errorf("mail that was never moved back: UndoneAt %v (candidate: %v), want zero", got, ok)
	}
	if got, ok := undoneAt(t, m.DB, m.gmail.ID, ""); !ok || !got.IsZero() {
		t.Errorf("mail without a Message-ID: UndoneAt %v (candidate: %v), want zero", got, ok)
	}
	if got, ok := undoneAt(t, m.DB, m.outlook.ID, "filed@example.org"); !ok || !got.IsZero() {
		t.Errorf("the same Message-ID in another account: UndoneAt %v (candidate: %v), want zero", got, ok)
	}

	// Forgetting it once more keeps the one mark.
	if _, err := m.Forget(ctx, ForgetFilter{Sender: "*@northwind.example"}); err != nil {
		t.Fatal(err)
	}
	if got := marks(t, m.DB); got != 1 {
		t.Fatalf("%d marks after forgetting again, want 1", got)
	}
	mustFolder(t, m.DB, m.gmail.ID, bridge.Folder{Ref: inboxG, Path: "INBOX", Role: bridge.RoleInbox})
	m.put(t, mail("filed@example.org", "sam@northwind.example", "Filed by sully", -time.Hour))
	if got, ok := undoneAt(t, m.DB, m.gmail.ID, "filed@example.org"); !ok || got.IsZero() {
		t.Errorf("after forgetting again and reading anew: UndoneAt %v (candidate: %v), want it set", got, ok)
	}

	// A key nobody can read any more makes the marks useless, not an error: the mail counts as new.
	if err := m.SetMeta(ctx, metaHeldBackKey, "not a key"); err != nil {
		t.Fatal(err)
	}
	if got, ok := undoneAt(t, m.DB, m.gmail.ID, "filed@example.org"); !ok || !got.IsZero() {
		t.Errorf("with an unreadable key: UndoneAt %v (candidate: %v), want zero", got, ok)
	}
}

// Sully filed a message and the person dragged it back to the Inbox by hand. The filing that stands in
// the log keeps the filer away; after a forget the mark has to.
func TestMailMovedBackByHandIsStillHeldBackAfterForget(t *testing.T) {
	m := newMoved(t)
	m.listed(t, inboxG, "ref-filed@example.org", t0.Add(OwnMoveGrace), nil)
	if _, ok := undoneAt(t, m.DB, m.gmail.ID, "filed@example.org"); ok {
		t.Fatal("test setup: the message is a candidate although its filing stands")
	}
	if n, err := m.Forget(ctx, ForgetFilter{Folder: "INBOX"}); err != nil || n != 1 {
		t.Fatalf("Forget = %d, %v; want 1 message", n, err)
	}
	if got := marks(t, m.DB); got != 1 {
		t.Fatalf("%d marks, want 1", got)
	}
	m.put(t, mail("filed@example.org", "sam@northwind.example", "Filed by sully", -time.Hour))
	if got, ok := undoneAt(t, m.DB, m.gmail.ID, "filed@example.org"); !ok || got.IsZero() {
		t.Errorf("read anew: UndoneAt %v (candidate: %v); want it marked as moved back", got, ok)
	}
}

// Forgetting everything leaves nothing that came from mail: no marks, and no key to make them with. Mail
// the person had moved back then counts as new mail again, which `sully forget --all` says before it runs.
func TestForgetEverythingLeavesNoMarks(t *testing.T) {
	m := newMoved(t)
	if err := m.MarkUndone(ctx, m.logID, t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := m.MessageMoved(ctx, m.id, m.inbox.ID, "ref-back"); err != nil {
		t.Fatal(err)
	}
	// A mark from an earlier, narrower forget goes as well.
	if _, err := m.Forget(ctx, ForgetFilter{Sender: "*@northwind.example"}); err != nil {
		t.Fatal(err)
	}
	if got := marks(t, m.DB); got != 1 {
		t.Fatalf("test setup: %d marks after forgetting one sender, want 1", got)
	}
	if _, err := m.Forget(ctx, ForgetFilter{All: true}); err != nil {
		t.Fatal(err)
	}
	if got := marks(t, m.DB); got != 0 {
		t.Errorf("%d marks after forgetting everything, want none", got)
	}
	if key, err := m.Meta(ctx, metaHeldBackKey); err != nil || key != "" {
		t.Errorf("the key for the marks is still there after forgetting everything (%v)", err)
	}
	if onDisk(t, m.DB, "filed@example.org") || onDisk(t, m.DB, "northwind") {
		t.Error("the forgotten mail can still be read in the index")
	}
	mustFolder(t, m.DB, m.gmail.ID, bridge.Folder{Ref: inboxG, Path: "INBOX", Role: bridge.RoleInbox})
	m.put(t, mail("filed@example.org", "sam@northwind.example", "Filed by sully", -time.Hour))
	if got, ok := undoneAt(t, m.DB, m.gmail.ID, "filed@example.org"); !ok || !got.IsZero() {
		t.Errorf("read anew: UndoneAt %v (candidate: %v); want it to count as new mail", got, ok)
	}
}

// Mail that sully filed and that stayed where sully put it leaves no mark behind.
func TestForgetLeavesNoMarkForMailThatStayedFiled(t *testing.T) {
	m := newMoved(t)
	m.put(t, mail("plain@example.org", "sam@northwind.example", "Never filed", -2*time.Hour))
	if n, err := m.Forget(ctx, ForgetFilter{Sender: "sam@northwind.example"}); err != nil || n != 2 {
		t.Fatalf("Forget = %d, %v; want 2 messages", n, err)
	}
	if got := marks(t, m.DB); got != 0 {
		t.Errorf("%d marks, want none", got)
	}
	if got := one[int](t, m.DB, `SELECT count(*) FROM meta WHERE key = ?`, metaHeldBackKey); got != 0 {
		t.Error("a key was made although there is nothing to mark")
	}
}
