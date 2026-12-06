package store

import (
	"bytes"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
)

// fillForForget records mail from three senders with every kind of row hanging off it, and returns the
// ids by Message-ID.
func fillForForget(t *testing.T, f fixture) map[string]int64 {
	t.Helper()
	ids := map[string]int64{}
	add := func(m bridge.Message) {
		t.Helper()
		ids[m.MessageID] = f.put(t, m)
	}
	sam := mail("sam1@northwind.example", "sam@northwind.example", "Zebrafinch quarterly numbers", 0)
	sam.From.Name = "Sam Okafor"
	sam.Cc = []bridge.Address{{Name: "Lee Tran", Email: "lee@fabrikam.example"}}
	sam.Labels = []string{"Northwind"}
	sam.Attachments = []bridge.Attachment{{Filename: "zebrafinch-numbers.xlsx"}}
	add(sam)
	sam2 := mail("sam2@northwind.example", "sam@northwind.example", "Re: Zebrafinch quarterly numbers", time.Hour)
	sam2.InReplyTo = "re-sam@example.com"
	add(sam2)
	reply := mail("re-sam@example.com", me, "Re: Zebrafinch quarterly numbers", 30*time.Minute)
	reply.FolderRef, reply.InReplyTo = sentG, "sam1@northwind.example"
	reply.To = []bridge.Address{{Email: "sam@northwind.example"}}
	add(reply)
	ops := mail("ops1@northwind.example", "ops@northwind.example", "Wombat maintenance window", 0)
	ops.FolderRef = "g:Receipts"
	ops.Labels = []string{"Ops"}
	add(ops)
	lee := mail("lee1@fabrikam.example", "lee@fabrikam.example", "Quokka laptop quote", 0)
	add(lee)

	for hdr, id := range ids {
		if err := f.PutEmbedding(ctx, id, "nomic-embed-text", []int8{1, 2, 3}, 3.7, t0); err != nil {
			t.Fatal(hdr, err)
		}
		if err := f.PutPurchases(ctx, id, []Purchase{{OccurredAt: t0, Merchant: "Northwind", AmountMinor: 100, Currency: "USD", Description: "from " + hdr}}, t0); err != nil {
			t.Fatal(hdr, err)
		}
		logID, err := f.LogFiling(ctx, id, "INBOX", "2026/12", t0)
		if err != nil {
			t.Fatal(hdr, err)
		}
		if err := f.ConfirmFiling(ctx, logID, t0); err != nil {
			t.Fatal(hdr, err)
		}
	}
	if err := f.RebuildSenderStats(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := f.RecordBrief(ctx, BriefRecord{WindowStart: t0, WindowEnd: t0, Path: "/tmp/brief.md"}); err != nil {
		t.Fatal(err)
	}
	if err := f.SetSyncCursor(ctx, f.gmail.ID, "cursor-9"); err != nil {
		t.Fatal(err)
	}
	return ids
}

// counts returns how many rows each table holds.
func counts(t *testing.T, d *DB) map[string]int {
	t.Helper()
	out := map[string]int{}
	for _, table := range []string{"message", "message_recipient", "message_label", "label", "attachment", "message_reference",
		"embedding", "filing_log", "purchase", "message_fts", "thread", "address", "sender_stats", "brief", "folder", "account"} {
		out[table] = one[int](t, d, `SELECT count(*) FROM `+table)
	}
	return out
}

// noDanglingRows fails when a row points at a message that is gone.
func noDanglingRows(t *testing.T, d *DB) {
	t.Helper()
	for _, q := range []string{
		`SELECT count(*) FROM message_recipient WHERE message_id NOT IN (SELECT id FROM message)`,
		`SELECT count(*) FROM message_label WHERE message_id NOT IN (SELECT id FROM message)`,
		`SELECT count(*) FROM attachment WHERE message_id NOT IN (SELECT id FROM message)`,
		`SELECT count(*) FROM message_reference WHERE message_id NOT IN (SELECT id FROM message)`,
		`SELECT count(*) FROM embedding WHERE message_id NOT IN (SELECT id FROM message)`,
		`SELECT count(*) FROM filing_log WHERE message_id NOT IN (SELECT id FROM message)`,
		`SELECT count(*) FROM purchase WHERE message_id NOT IN (SELECT id FROM message)`,
		`SELECT count(*) FROM message_fts WHERE rowid NOT IN (SELECT id FROM message)`,
		`SELECT count(*) FROM thread WHERE id NOT IN (SELECT thread_id FROM message)`,
		`SELECT count(*) FROM thread t WHERE message_count <> (SELECT count(*) FROM message WHERE thread_id = t.id)`,
		`SELECT count(*) FROM label WHERE id NOT IN (SELECT label_id FROM message_label)`,
		`SELECT count(*) FROM sender_stats WHERE address_id NOT IN (SELECT from_address_id FROM message)`,
		`SELECT count(*) FROM address WHERE is_me = 0 AND id NOT IN (SELECT from_address_id FROM message) AND id NOT IN (SELECT address_id FROM message_recipient)`,
	} {
		if n := one[int](t, d, q); n != 0 {
			t.Errorf("%d rows left behind: %s", n, q)
		}
	}
}

func TestForgetBySender(t *testing.T) {
	f := newFixture(t)
	ids := fillForForget(t, f)
	n, err := f.Forget(ctx, ForgetFilter{Sender: " Sam@Northwind.example "})
	if err != nil || n != 2 {
		t.Fatalf("Forget = %d, %v; want 2 messages", n, err)
	}
	noDanglingRows(t, f.DB)
	if got := one[int](t, f.DB, `SELECT count(*) FROM message WHERE id IN (?, ?)`, ids["sam1@northwind.example"], ids["sam2@northwind.example"]); got != 0 {
		t.Error("the sender's messages are still there")
	}
	if got := one[int](t, f.DB, `SELECT count(*) FROM message_fts WHERE message_fts MATCH 'zebrafinch'`); got != 1 {
		t.Errorf("search still finds %d messages; only your own reply should be left", got)
	}
	// Your reply to them stays, so their address is still referenced, as a recipient.
	if got := one[int](t, f.DB, `SELECT count(*) FROM address WHERE email = 'sam@northwind.example'`); got != 1 {
		t.Error("an address still used by a kept message must stay")
	}
	// The thread they shared with you lives on with one message, recounted.
	if got := one[string](t, f.DB, `SELECT message_count || '|' || root_message_id FROM thread WHERE id = (SELECT thread_id FROM message WHERE id = ?)`, ids["re-sam@example.com"]); got != "1|re-sam@example.com" {
		t.Errorf("surviving thread = %q", got)
	}
	want := map[string]int{"message": 3, "embedding": 3, "purchase": 3, "filing_log": 3, "message_fts": 3, "brief": 1, "account": 2, "label": 1}
	got := counts(t, f.DB)
	for table, w := range want {
		if got[table] != w {
			t.Errorf("%s: %d rows, want %d", table, got[table], w)
		}
	}
	if c := one[string](t, f.DB, `SELECT sync_cursor FROM account WHERE id = ?`, f.gmail.ID); c != "cursor-9" {
		t.Errorf("forgetting a sender must not reset the sync cursor, got %q", c)
	}
}

func TestForgetByDomain(t *testing.T) {
	f := newFixture(t)
	fillForForget(t, f)
	n, err := f.Forget(ctx, ForgetFilter{Sender: "*@Northwind.example"})
	if err != nil || n != 3 {
		t.Fatalf("Forget = %d, %v; want 3 messages", n, err)
	}
	noDanglingRows(t, f.DB)
	if got := one[int](t, f.DB, `SELECT count(*) FROM address WHERE email = 'ops@northwind.example'`); got != 0 {
		t.Error("an address nothing points at any more must go")
	}
	if got := one[int](t, f.DB, `SELECT count(*) FROM address WHERE is_me = 1`); got != 2 {
		t.Errorf("your own addresses must stay, got %d", got)
	}
}

func TestForgetByFolder(t *testing.T) {
	f := newFixture(t)
	fillForForget(t, f)
	n, err := f.Forget(ctx, ForgetFilter{Folder: "Receipts"})
	if err != nil || n != 1 {
		t.Fatalf("Forget = %d, %v; want 1 message", n, err)
	}
	noDanglingRows(t, f.DB)
	if got := one[int](t, f.DB, `SELECT count(*) FROM message_fts WHERE message_fts MATCH 'wombat'`); got != 0 {
		t.Error("search still finds the forgotten message")
	}
	// Not a trace of it is left on disk either: subject, sender and label are gone from the file, the
	// search index and the write-ahead log.
	for _, path := range []string{f.Path(), f.Path() + "-wal"} {
		raw, err := os.ReadFile(path)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		for _, marker := range []string{"wombat", "maintenance", "ops1@", "ops@northwind"} {
			if bytes.Contains(bytes.ToLower(raw), []byte(marker)) {
				t.Errorf("%q can still be read in %s after forgetting the folder", marker, path)
			}
		}
	}
	if got := one[int](t, f.DB, `SELECT count(*) FROM label WHERE name = 'Ops'`); got != 0 {
		t.Error("a label no message carries any more must go")
	}
	if got := one[int](t, f.DB, `SELECT count(*) FROM folder WHERE path = 'Receipts'`); got != 1 {
		t.Error("forgetting a folder's mail must keep the folder itself")
	}
	if n, err := f.Forget(ctx, ForgetFilter{Folder: "No such folder"}); n != 0 || err != nil {
		t.Errorf("forgetting an unknown folder = %d, %v; want 0, nil", n, err)
	}
}

func TestForgetAll(t *testing.T) {
	f := newFixture(t)
	fillForForget(t, f)
	if err := f.SetAccountEnabled(ctx, f.outlook.ID, false); err != nil {
		t.Fatal(err)
	}
	readable := func(path, marker string) bool {
		t.Helper()
		raw, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			return false
		}
		if err != nil {
			t.Fatal(err)
		}
		return bytes.Contains(bytes.ToLower(raw), []byte(marker))
	}
	files := []string{f.Path(), f.Path() + "-wal"}
	markers := []string{"zebrafinch", "wombat", "quokka", "okafor", "northwind", "fabrikam", "cursor-9"}
	for _, marker := range markers {
		if !readable(files[0], marker) && !readable(files[1], marker) {
			t.Fatalf("test setup: %q is not on disk before forgetting, so the check below would prove nothing", marker)
		}
	}

	n, err := f.Forget(ctx, ForgetFilter{All: true})
	if err != nil || n != 5 {
		t.Fatalf("Forget = %d, %v; want 5 messages", n, err)
	}
	for table, got := range counts(t, f.DB) {
		want := 0
		switch table {
		case "account", "address": // the accounts, and the person's own two addresses
			want = 2
		}
		if got != want {
			t.Errorf("%s: %d rows left, want %d", table, got, want)
		}
	}
	accounts, err := f.Accounts(ctx)
	if err != nil || len(accounts) != 2 {
		t.Fatal(accounts, err)
	}
	if accounts[0].SyncCursor != "" || !accounts[0].Enabled || accounts[1].Enabled {
		t.Errorf("accounts after forgetting everything: %+v; want cursors reset and the on/off choices kept", accounts)
	}

	// Nothing readable may be left in the file or its write-ahead log: not a subject, a name, an
	// address, an attachment name, nor a word of the search index.
	for _, path := range files {
		for _, marker := range markers {
			if readable(path, marker) {
				t.Errorf("%q can still be read in %s after forgetting everything", marker, path)
			}
		}
	}

	// The index still works afterwards.
	mustFolder(t, f.DB, f.gmail.ID, bridge.Folder{Ref: inboxG, Path: "INBOX", Role: bridge.RoleInbox})
	id := f.put(t, mail("after@example.org", "pat@contoso.example", "Starting over", 0))
	if got := one[int64](t, f.DB, `SELECT rowid FROM message_fts WHERE message_fts MATCH 'starting'`); got != id {
		t.Errorf("search after forgetting everything found %d, want %d", got, id)
	}
}

func TestForgetNeedsExactlyOneChoice(t *testing.T) {
	f := newFixture(t)
	fillForForget(t, f)
	for name, filter := range map[string]ForgetFilter{
		"nothing":           {},
		"sender and folder": {Sender: "sam@northwind.example", Folder: "INBOX"},
		"sender and all":    {Sender: "sam@northwind.example", All: true},
		"not an address":    {Sender: "northwind"},
		"a bare wildcard":   {Sender: "*@"},
		"a partial pattern": {Sender: "s*@northwind.example"},
	} {
		if n, err := f.Forget(ctx, filter); err == nil || n != 0 {
			t.Errorf("%s: Forget = %d, %v; want an error", name, n, err)
		}
	}
	if got := one[int](t, f.DB, `SELECT count(*) FROM message`); got != 5 {
		t.Errorf("a refused forget deleted mail: %d messages left", got)
	}
}

// While something is still reading the index (a search in `sully watch`, say), the log file cannot be
// emptied. Forget must say so instead of reporting a clean result.
func TestForgetSaysWhenTheLogCouldNotBeCleared(t *testing.T) {
	if testing.Short() {
		t.Skip("waits out the checkpoint's five-second wait")
	}
	f := newFixture(t)
	fillForForget(t, f)
	rows, err := f.Reader().Query(`SELECT id FROM message`) // a read left open
	if err != nil {
		t.Fatal(err)
	}
	if !rows.Next() {
		t.Fatal("test setup: nothing to read")
	}
	n, err := f.Forget(ctx, ForgetFilter{Sender: "*@northwind.example"})
	_ = rows.Close()
	if !errors.Is(err, ErrLogNotCleared) || n != 3 {
		t.Fatalf("Forget with a reader open = %d, %v; want 3 messages gone and ErrLogNotCleared", n, err)
	}
	if got := one[int](t, f.DB, `SELECT count(*) FROM message`); got != 2 {
		t.Errorf("%d messages left, want 2: the mail must be forgotten even when the log is busy", got)
	}
	// Once the reader is done, forgetting again (nothing left to delete) empties the log.
	if n, err := f.Forget(ctx, ForgetFilter{Sender: "*@northwind.example"}); n != 0 || err != nil {
		t.Errorf("second Forget = %d, %v; want 0, nil", n, err)
	}
	// The checkpoint waited the shorter time; the writer has its own wait back.
	var wait int
	if err := f.rw.QueryRowContext(ctx, `PRAGMA busy_timeout`).Scan(&wait); err != nil {
		t.Fatal(err)
	}
	if wait != writerWaitMS {
		t.Errorf("after Forget the writer waits %d ms for a lock, want %d", wait, writerWaitMS)
	}
}
