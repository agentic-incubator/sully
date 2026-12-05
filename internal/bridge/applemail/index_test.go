package applemail

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/applemail/applemailtest"
)

var ctx = context.Background()

func TestNewOnAComputerThatIsNotAMac(t *testing.T) {
	old := goos
	goos = "linux"
	t.Cleanup(func() { goos = old })

	t.Run("no overrides", func(t *testing.T) {
		for _, key := range []string{EnvMailDir, EnvAccountsDB, EnvOsascript} {
			t.Setenv(key, "")
		}
		_, err := New(Options{})
		if !errors.Is(err, bridge.ErrUnsupported) {
			t.Fatalf("err = %v, want one wrapping bridge.ErrUnsupported", err)
		}
		if !strings.Contains(err.Error(), "Thunderbird") {
			t.Errorf("the message should say what to use instead: %v", err)
		}
	})
	t.Run("with overrides it works", func(t *testing.T) {
		md := applemailtest.NewMailDir(t, applemailtest.VariantMacOS26)
		b, err := New(Options{MailDir: md.Dir, AccountsDB: md.AccountsDB, Runner: &stateRunner{state: md.FakeMail()}})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = b.Close() }()
		if b.launch != nil {
			t.Error("a bridge on Linux must have no way to open Mail")
		}
		if _, err := b.Accounts(ctx); err != nil {
			t.Errorf("Accounts: %v", err)
		}
	})
	t.Run("environment overrides count", func(t *testing.T) {
		md := applemailtest.NewMailDir(t, applemailtest.VariantMacOS26)
		t.Setenv(EnvMailDir, md.Dir)
		t.Setenv(EnvAccountsDB, md.AccountsDB)
		b, err := New(Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = b.Close() }()
		if b.mailDir != md.Dir || b.accountsDB != md.AccountsDB {
			t.Errorf("environment not used: %q %q", b.mailDir, b.accountsDB)
		}
	})
}

func TestNewDefaults(t *testing.T) {
	old := goos
	goos = "darwin"
	t.Cleanup(func() { goos = old })
	for _, key := range []string{EnvMailDir, EnvAccountsDB, EnvOsascript} {
		t.Setenv(key, "")
	}
	// New must not touch any file: the home folder here does not exist.
	b, err := New(Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(b.mailDir, filepath.Join("Library", "Mail")) || !strings.HasSuffix(b.accountsDB, filepath.Join("Library", "Accounts", "Accounts4.sqlite")) {
		t.Errorf("defaults: %q %q", b.mailDir, b.accountsDB)
	}
	if b.osascript != "osascript" || b.moveChunk != 25 || b.scriptTimeout != 2*time.Minute {
		t.Errorf("defaults: osascript %q, chunk %d, timeout %s", b.osascript, b.moveChunk, b.scriptTimeout)
	}
	if b.launch == nil {
		t.Error("on a Mac with nothing overridden, the bridge should be able to open Mail")
	}

	// Any override of how scripts run removes the default "open Mail": a test can never start the real Mail.
	for name, o := range map[string]Options{
		"runner":    {Runner: &stateRunner{}},
		"osascript": {Osascript: "/nowhere/fakeosascript"},
	} {
		b, err := New(o)
		if err != nil {
			t.Fatal(err)
		}
		if b.launch != nil {
			t.Errorf("%s overridden: the bridge must not be able to open the real Mail", name)
		}
	}
	t.Setenv(EnvOsascript, "/nowhere/fakeosascript")
	if b, _ := New(Options{}); b.launch != nil {
		t.Error("SULLY_OSASCRIPT set: the bridge must not be able to open the real Mail")
	}
}

func TestFindVersionDir(t *testing.T) {
	md := applemailtest.NewMailDir(t, applemailtest.VariantMacOS26)
	// The helper leaves an empty V9. A V11 with no index must be skipped too.
	if err := os.MkdirAll(filepath.Join(md.Dir, "V11", "MailData"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(md.Dir, "V2x"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	dir, name, err := findVersionDir(md.Dir)
	if err != nil || name != "V10" || dir != md.VersionDir {
		t.Fatalf("got %q %q %v, want V10", dir, name, err)
	}

	// A newer folder that does hold an index wins.
	data, err := os.ReadFile(md.IndexPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(md.Dir, "V12", "MailData"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(md.Dir, "V12", "MailData", "Envelope Index"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, name, err := findVersionDir(md.Dir); err != nil || name != "V12" {
		t.Fatalf("got %q %v, want V12", name, err)
	}

	_, _, err = findVersionDir(filepath.Join(md.Dir, "missing"))
	if !errors.Is(err, bridge.ErrNotFound) {
		t.Errorf("missing folder: err = %v, want bridge.ErrNotFound", err)
	}
	empty := t.TempDir()
	if _, _, err := findVersionDir(empty); !errors.Is(err, bridge.ErrNotFound) {
		t.Errorf("empty folder: err = %v, want bridge.ErrNotFound", err)
	}
}

func TestSchemaVariants(t *testing.T) {
	for _, tc := range []struct {
		variant      string
		wantHeaderID bool
	}{
		{applemailtest.VariantMacOS15, false},
		{applemailtest.VariantMacOS26, true},
	} {
		t.Run(tc.variant, func(t *testing.T) {
			var downloaded, notDownloaded int64
			f := newFixture(t, tc.variant, func(md *applemailtest.MailDir) {
				downloaded = md.AddMessage(applemailtest.Message{Labels: []string{"INBOX"}, MessageID: "first@mail.example.org", Subject: "Venue deposit"})
				notDownloaded = md.AddMessage(applemailtest.Message{Labels: []string{"INBOX"}, MessageID: "second@mail.example.org", Subject: "Quarterly review", NoFile: true})
			})
			ix, err := f.b.index(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if got := ix.schema.variant(); got != tc.variant || ix.schema.hasMessageIDHeader() != tc.wantHeaderID {
				t.Errorf("layout recognised as %q, Message-ID column %v", got, ix.schema.hasMessageIDHeader())
			}

			page, err := f.b.Messages(ctx, bridge.ListQuery{AccountRef: applemailtest.GmailAccount})
			if err != nil {
				t.Fatal(err)
			}
			got := map[string]string{}
			for _, m := range page.Messages {
				got[m.Ref] = m.MessageID
			}
			// A downloaded message always has its Message-ID: from the index on macOS 26, from its
			// file on macOS 15.
			if id := got[itoa(downloaded)]; id != "first@mail.example.org" {
				t.Errorf("downloaded message: Message-ID %q", id)
			}
			// A message that is not downloaded has one only when the index holds it.
			want := ""
			if tc.wantHeaderID {
				want = "second@mail.example.org"
			}
			if id := got[itoa(notDownloaded)]; id != want {
				t.Errorf("message without a file: Message-ID %q, want %q", id, want)
			}
		})
	}
}

func TestMessageIDHeaderCanBeEmpty(t *testing.T) {
	// On macOS 26 the column exists but Mail fills it in lazily: an empty one falls back to the file.
	var id int64
	f := newFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) {
		id = md.AddMessage(applemailtest.Message{Labels: []string{"INBOX"}, MessageID: "lazy@mail.example.org", NoMessageID: true})
	})
	page, err := f.b.Messages(ctx, bridge.ListQuery{AccountRef: applemailtest.GmailAccount})
	if err != nil || len(page.Messages) != 1 {
		t.Fatalf("%v %d", err, len(page.Messages))
	}
	if page.Messages[0].Ref != itoa(id) || page.Messages[0].MessageID != "lazy@mail.example.org" {
		t.Errorf("got %+v", page.Messages[0])
	}
}

func TestUnknownSchemaIsAClearError(t *testing.T) {
	// The layout is changed after the fixture is built, as a macOS update would change it.
	f := newFixture(t, applemailtest.VariantMacOS26, nil)
	f.md.Exec(`ALTER TABLE messages RENAME COLUMN sender TO sender_address`)
	f.md.Exec(`ALTER TABLE mailboxes RENAME TO folders`)
	_, err := f.b.Messages(ctx, bridge.ListQuery{AccountRef: applemailtest.GmailAccount})
	var schemaErr *SchemaError
	if !errors.As(err, &schemaErr) || !errors.Is(err, bridge.ErrUnsupported) {
		t.Fatalf("err = %v, want a SchemaError wrapping bridge.ErrUnsupported", err)
	}
	if want := []string{"mailboxes", "messages.sender"}; !reflect.DeepEqual(schemaErr.Missing, want) {
		t.Errorf("Missing = %v, want %v", schemaErr.Missing, want)
	}
	for _, part := range []string{"messages.sender", "mailboxes", "sully doctor"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("the message should name %q: %v", part, err)
		}
	}
	// Every read fails the same way; nothing half-works.
	if _, err := f.b.Accounts(ctx); !errors.Is(err, bridge.ErrUnsupported) {
		t.Errorf("Accounts: %v", err)
	}
	if _, err := f.b.Folders(ctx, applemailtest.GmailAccount); !errors.Is(err, bridge.ErrUnsupported) {
		t.Errorf("Folders: %v", err)
	}
}

func TestOptionalTablesMayBeAbsent(t *testing.T) {
	// A Mac with no Gmail account has no labels table; an old index may lack others.
	f := newFixture(t, applemailtest.VariantMacOS15, func(md *applemailtest.MailDir) {
		md.AddMessage(applemailtest.Message{Account: applemailtest.OutlookAccount, Mailbox: "Inbox", Subject: "Invoice 2291", To: []string{applemailtest.OutlookAddress}, Attachments: []string{"invoice.pdf"}})
		md.Exec(`DROP TABLE labels`)
		md.Exec(`DROP TABLE attachments`)
		md.Exec(`DROP TABLE recipients`)
		md.Exec(`ALTER TABLE messages DROP COLUMN conversation_id`)
		md.Exec(`ALTER TABLE messages DROP COLUMN subject_prefix`)
	})
	page, err := f.b.Messages(ctx, bridge.ListQuery{AccountRef: applemailtest.OutlookAccount})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Messages) != 1 || page.Messages[0].Subject != "Invoice 2291" {
		t.Fatalf("got %+v", page.Messages)
	}
	if m := page.Messages[0]; len(m.To) != 0 || len(m.Attachments) != 0 || m.ProviderThreadID != "" {
		t.Errorf("absent tables should leave fields empty: %+v", m)
	}
}

// TestIndexIsNeverWritten is the "never write to the mail client's files" rule: after every kind of
// read, Mail's index and the accounts file are byte for byte what they were, and a write through the
// bridge's own handle is refused.
func TestIndexIsNeverWritten(t *testing.T) {
	f := newFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) {
		for i := 0; i < 5; i++ {
			md.AddMessage(applemailtest.Message{Labels: []string{"INBOX"}, Subject: "Newsletter", To: []string{applemailtest.GmailAddress}, Attachments: []string{"a.pdf"}})
		}
	})
	check := unchanged(t, f.md.IndexPath, f.md.AccountsDB)

	accounts, err := f.b.Accounts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range accounts {
		if _, err := f.b.Folders(ctx, a.Ref); err != nil {
			t.Fatal(err)
		}
		page, err := f.b.Messages(ctx, bridge.ListQuery{AccountRef: a.Ref})
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Messages) == 0 && a.Ref == applemailtest.GmailAccount {
			t.Fatal("no messages were read")
		}
	}

	// A write through the handle must fail.
	ix, err := f.b.index(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`UPDATE messages SET read = 1`,
		`DELETE FROM messages`,
		`INSERT INTO mailboxes (url) VALUES ('imap://x/y')`,
		`CREATE TABLE sully_was_here (x)`,
	} {
		if _, err := ix.db.ExecContext(ctx, stmt); err == nil {
			t.Errorf("a write through the read-only handle succeeded: %s", stmt)
		}
	}
	if err := f.b.Close(); err != nil {
		t.Fatal(err)
	}

	check()
}

func TestReadOnlyDSN(t *testing.T) {
	dsn := readOnlyDSN("/Users/someone/Library/Mail/V10/MailData/Envelope Index")
	for _, want := range []string{"file:/Users/someone/Library/Mail/V10/MailData/Envelope%20Index?", "mode=ro", "busy_timeout", "query_only"} {
		if !strings.Contains(dsn, want) {
			t.Errorf("DSN %q lacks %q", dsn, want)
		}
	}
	if strings.Contains(dsn, "immutable") {
		t.Errorf("DSN %q must not use immutable: it would skip Mail's write-ahead log and return stale rows", dsn)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
