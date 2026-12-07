package store

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
)

// Body text never goes on disk (AGENTS.md). This fails as soon as someone adds a column that is named
// like one, in any table or in the search index.
func TestSchemaStoresNoBodyText(t *testing.T) {
	d := openTemp(t)
	banned := map[string]bool{"body": true, "bodies": true, "snippet": true, "content": true, "contents": true, "text": true,
		"preview": true, "html": true, "plain": true, "excerpt": true, "quote": true, "quoted": true}
	rows, err := d.Reader().Query(`SELECT name FROM sqlite_master WHERE type = 'table'`)
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, table := range tables {
		if strings.HasPrefix(table, "message_fts_") {
			continue // SQLite's own storage for the search index; its columns are checked through message_fts
		}
		cols, err := d.Reader().Query(`SELECT name FROM pragma_table_info(?)`, table)
		if err != nil {
			t.Fatal(err)
		}
		for cols.Next() {
			var col string
			if err := cols.Scan(&col); err != nil {
				t.Fatal(err)
			}
			checked++
			for _, word := range strings.Split(strings.ToLower(col), "_") {
				if banned[word] {
					t.Errorf("column %s.%s is named like body text; sully's index holds metadata only", table, col)
				}
			}
		}
		if err := cols.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if len(tables) < 15 || checked < 100 {
		t.Fatalf("only %d tables and %d columns were checked; the test is not seeing the schema", len(tables), checked)
	}
	// The search index must cover exactly the metadata columns the store fills.
	var fts []string
	cols, err := d.Reader().Query(`SELECT name FROM pragma_table_info('message_fts')`)
	if err != nil {
		t.Fatal(err)
	}
	for cols.Next() {
		var col string
		if err := cols.Scan(&col); err != nil {
			t.Fatal(err)
		}
		fts = append(fts, col)
	}
	_ = cols.Close()
	if got := strings.Join(fts, ","); got != "subject,from_name,from_email,recipients,attachment_names,list_id" {
		t.Errorf("search index columns = %s", got)
	}
}

// writeCalls is every write method of Writer, called with arguments that would succeed on a writable index.
func writeCalls(f fixture, messageID, logID, inboxID, purchaseID int64) map[string]func(d *DB) error {
	return map[string]func(d *DB) error{
		"UpsertAccount": func(d *DB) error {
			_, err := d.UpsertAccount(ctx, bridge.Account{Ref: "g", Client: bridge.ClientAppleMail, Provider: bridge.ProviderGmail, Email: me})
			return err
		},
		"SetAccountEnabled": func(d *DB) error { return d.SetAccountEnabled(ctx, f.gmail.ID, false) },
		"SetSyncCursor":     func(d *DB) error { return d.SetSyncCursor(ctx, f.gmail.ID, "9") },
		"UpsertFolder": func(d *DB) error {
			_, err := d.UpsertFolder(ctx, f.gmail.ID, bridge.Folder{Ref: "g:New", Path: "New"})
			return err
		},
		"MarkMe":  func(d *DB) error { return d.MarkMe(ctx, []string{"alias@example.com"}) },
		"SetMeta": func(d *DB) error { return d.SetMeta(ctx, MetaFilingSince, "2026-12-05T09:00:00Z") },
		"MarkLeftFolder": func(d *DB) error {
			_, err := d.MarkLeftFolder(ctx, f.gmail.ID, inboxID, nil)
			return err
		},
		"UpsertMessage": func(d *DB) error {
			_, _, err := d.UpsertMessage(ctx, f.gmail.ID, mail("ro@example.org", "a@example.org", "Read-only", 0), "", t0)
			return err
		},
		"UpsertMessages": func(d *DB) error {
			_, err := d.UpsertMessages(ctx, f.gmail.ID, []bridge.Message{mail("ro@example.org", "a@example.org", "Read-only", 0)}, []string{""}, t0)
			return err
		},
		"MessageMoved": func(d *DB) error { return d.MessageMoved(ctx, messageID, inboxID, "x") },
		"LogFiling": func(d *DB) error {
			_, err := d.LogFiling(ctx, messageID, "INBOX", "2026/12", t0)
			return err
		},
		"ConfirmFiling": func(d *DB) error { return d.ConfirmFiling(ctx, logID, t0) },
		"FailFiling":    func(d *DB) error { return d.FailFiling(ctx, logID, "no") },
		"MarkUndone":    func(d *DB) error { return d.MarkUndone(ctx, logID, t0) },
		"PutEmbedding":  func(d *DB) error { return d.PutEmbedding(ctx, messageID, "m", []int8{1}, 1, t0) },
		"PutEmbeddings": func(d *DB) error {
			_, err := d.PutEmbeddings(ctx, "m", []EmbeddingRow{{MessageID: messageID, Vector: []int8{1}, Norm: 1}}, t0)
			return err
		},
		"ResetEmbeddings": func(d *DB) error {
			_, err := d.ResetEmbeddings(ctx, "")
			return err
		},
		"RebuildSenderStats":   func(d *DB) error { return d.RebuildSenderStats(ctx) },
		"PutPurchases":         func(d *DB) error { return d.PutPurchases(ctx, messageID, nil, t0) },
		"SetPurchaseDuplicate": func(d *DB) error { return d.SetPurchaseDuplicate(ctx, purchaseID, 0) },
		"RecordBrief": func(d *DB) error {
			_, err := d.RecordBrief(ctx, BriefRecord{WindowStart: t0, WindowEnd: t0})
			return err
		},
		"Forget (sender)": func(d *DB) error {
			_, err := d.Forget(ctx, ForgetFilter{Sender: "a@example.org"})
			return err
		},
		"Forget (all)": func(d *DB) error {
			_, err := d.Forget(ctx, ForgetFilter{All: true})
			return err
		},
	}
}

func TestOpenReadOnlyRefusesEveryWrite(t *testing.T) {
	f := newFixture(t)
	messageID := f.put(t, mail("keep@example.org", "a@example.org", "Keep me", 0))
	logID, err := f.LogFiling(ctx, messageID, "INBOX", "2026/12", t0)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.PutPurchases(ctx, messageID, []Purchase{{OccurredAt: t0, Merchant: "Northwind Market", AmountMinor: 6400, Currency: "USD"}}, t0); err != nil {
		t.Fatal(err)
	}
	purchaseID := one[int64](t, f.DB, `SELECT id FROM purchase`)
	before := counts(t, f.DB)

	ro, err := OpenReadOnly(f.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ro.Close() }()
	ro.SetClock(func() time.Time { return t0 })
	// Reads work on a read-only index; the folder is looked up here so the write alone is under test.
	inbox, err := ro.FolderByPath(ctx, f.gmail.ID, "INBOX")
	if err != nil {
		t.Fatalf("FolderByPath on a read-only index: %v", err)
	}
	calls := writeCalls(f, messageID, logID, inbox.ID, purchaseID)
	for name, call := range calls {
		if err := call(ro); !errors.Is(err, ErrReadOnly) {
			t.Errorf("%s on a read-only index = %v, want ErrReadOnly", name, err)
		}
	}
	for table, n := range counts(t, f.DB) {
		if before[table] != n {
			t.Errorf("%s changed from %d to %d rows through a read-only index", table, before[table], n)
		}
	}
	if got := one[string](t, f.DB, `SELECT sync_cursor || '|' || enabled FROM account WHERE id = ?`, f.gmail.ID); got != "|1" {
		t.Errorf("account changed through a read-only index: %q", got)
	}

	// The reads of the write API still work on a read-only index.
	if as, err := ro.Accounts(ctx); err != nil || len(as) != 2 {
		t.Errorf("Accounts = %v, %v", as, err)
	}
	if cs, err := ro.Candidates(ctx, 0, nil, 0); err != nil || len(cs) != 0 {
		t.Errorf("Candidates = %v, %v; want none (a move is in flight)", cs, err)
	}
	if es, err := ro.FilingLog(ctx, FilingFilter{}); err != nil || len(es) != 1 {
		t.Errorf("FilingLog = %v, %v", es, err)
	}
	if js, err := ro.EmbedQueue(ctx, "m", 0); err != nil || len(js) != 1 {
		t.Errorf("EmbedQueue = %v, %v", js, err)
	}
	if _, err := ro.ThreadFolder(ctx, 1); err != nil {
		t.Errorf("ThreadFolder: %v", err)
	}

	// Every write method of the interface is covered above: a new one must be added to writeCalls.
	if v, err := ro.Meta(ctx, MetaFilingSince); err != nil || v != "" {
		t.Errorf("Meta = %q, %v", v, err)
	}
	reads := map[string]bool{"Accounts": true, "FolderByPath": true, "Meta": true, "Candidates": true, "ThreadFolder": true, "FilingLog": true, "EmbedQueue": true}
	for _, method := range writerMethods(t) {
		covered := reads[method]
		for name := range calls {
			if name == method || strings.HasPrefix(name, method+" ") {
				covered = true
			}
		}
		if !covered {
			t.Errorf("Writer.%s is not covered by the read-only test", method)
		}
	}
}

// writerMethods lists the method names of the Writer interface.
func writerMethods(t *testing.T) []string {
	t.Helper()
	typ := reflect.TypeOf((*Writer)(nil)).Elem()
	var out []string
	for i := range typ.NumMethod() {
		out = append(out, typ.Method(i).Name)
	}
	if len(out) < 20 {
		t.Fatalf("only %d Writer methods found", len(out))
	}
	return out
}

// The handle that searches, tools and briefs use must not be able to change the index, even with the
// tables full and even through SQL the write API would never run.
func TestReaderHandleCannotWrite(t *testing.T) {
	f := newFixture(t)
	fillForForget(t, f)
	before := counts(t, f.DB)
	for _, q := range []string{
		`DELETE FROM message`,
		`DELETE FROM message_fts`,
		`UPDATE message SET subject = 'changed'`,
		`UPDATE account SET enabled = 0`,
		`INSERT INTO address (email) VALUES ('new@example.org')`,
		`INSERT INTO filing_log (message_id, from_folder, to_folder, requested_at) VALUES (1, 'INBOX', '2026/12', 1)`,
		`INSERT INTO message_fts (rowid, subject) VALUES (999, 'planted')`,
		`INSERT INTO message_fts (message_fts) VALUES ('rebuild')`,
		`DROP TABLE purchase`,
		`CREATE TABLE planted (x)`,
		`CREATE TEMP TABLE planted (x)`,
		`PRAGMA user_version = 99`,
		`PRAGMA query_only = 0; DELETE FROM embedding`,
		`VACUUM`,
	} {
		_, err := f.Reader().Exec(q)
		if err == nil && !strings.HasPrefix(q, "PRAGMA user_version") && !strings.HasPrefix(q, "PRAGMA query_only") {
			t.Errorf("the read-only handle accepted %q", q)
		}
	}
	for table, n := range counts(t, f.DB) {
		if before[table] != n {
			t.Errorf("%s changed from %d to %d rows through the read-only handle", table, before[table], n)
		}
	}
	if v := one[int](t, f.DB, `PRAGMA user_version`); v != SchemaVersion {
		t.Errorf("user_version = %d after writes through the read-only handle, want %d", v, SchemaVersion)
	}
	if got := one[int](t, f.DB, `SELECT count(*) FROM message WHERE subject = 'changed'`); got != 0 {
		t.Error("a subject was changed through the read-only handle")
	}
}
