package store

import "testing"

// Apple Mail does not report what a message is called after a move, so its bridge hands back an empty
// new ref. The ref on record must survive that, or the message could never be moved back.
func TestMessageMovedKeepsTheRefWhenTheClientGivesNone(t *testing.T) {
	f := newFixture(t)
	id := f.put(t, mail("keep-ref@example.org", "sam@northwind.example", "Hello", 0))
	month, err := f.FolderByPath(ctx, f.gmail.ID, "2026/12")
	if err != nil {
		t.Fatal(err)
	}
	inbox, err := f.FolderByPath(ctx, f.gmail.ID, "INBOX")
	if err != nil {
		t.Fatal(err)
	}
	where := func() string {
		t.Helper()
		return one[string](t, f.DB, `SELECT folder_id || '|' || client_ref FROM message WHERE id = ?`, id)
	}

	for _, step := range []struct {
		name     string
		folderID int64
		newRef   string
		want     string
	}{
		{"filed, no new ref given", month.ID, "", num(month.ID) + "|ref-keep-ref@example.org"},
		{"moved back, no new ref given", inbox.ID, "", num(inbox.ID) + "|ref-keep-ref@example.org"},
		{"filed, new ref given", month.ID, "4242", num(month.ID) + "|4242"},
		{"moved back, no new ref given again", inbox.ID, "", num(inbox.ID) + "|4242"},
	} {
		if err := f.MessageMoved(ctx, id, step.folderID, step.newRef); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		if got := where(); got != step.want {
			t.Errorf("%s: folder|ref = %q, want %q", step.name, got, step.want)
		}
	}

	// The filing log hands the kept ref to an undo.
	logID, err := f.LogFiling(ctx, id, "INBOX", "2026/12", t0)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.ConfirmFiling(ctx, logID, t0); err != nil {
		t.Fatal(err)
	}
	if err := f.MessageMoved(ctx, id, month.ID, ""); err != nil {
		t.Fatal(err)
	}
	entries, err := f.FilingLog(ctx, FilingFilter{OnlyActive: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].ClientRef != "4242" {
		t.Errorf("filing log entries = %+v, want one with the client ref 4242", entries)
	}
}
