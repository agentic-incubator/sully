package store

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
)

// Everything below is made up: Dana Reyes, Acme, Northwind and friends do not exist.

var (
	ctx = context.Background()
	t0  = time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
)

const (
	me     = "dana@example.com"
	meWork = "dana.reyes@contoso.example"
	inboxG = "g:INBOX"
	sentG  = "g:Sent"
	inboxO = "o:Inbox"
	monthG = "g:2026/12"
)

// fixture is an index with a Gmail and an Outlook account, each with a few folders.
type fixture struct {
	*DB
	gmail, outlook Account
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	d := openTemp(t)
	d.SetClock(func() time.Time { return t0 }) // tests must not depend on the day they run
	f := fixture{DB: d}
	f.gmail = mustAccount(t, d, bridge.Account{Ref: "g", Client: bridge.ClientAppleMail, Provider: bridge.ProviderGmail, Email: me, Name: "Dana Reyes"})
	f.outlook = mustAccount(t, d, bridge.Account{Ref: "o", Client: bridge.ClientAppleMail, Provider: bridge.ProviderOutlook, Email: meWork, Name: "Dana (work)"})
	for _, fo := range []bridge.Folder{
		{AccountRef: "g", Ref: inboxG, Path: "INBOX", Role: bridge.RoleInbox},
		{AccountRef: "g", Ref: sentG, Path: "[Gmail]/Sent Mail", Role: bridge.RoleSent},
		{AccountRef: "g", Ref: monthG, Path: "2026/12", Role: bridge.RoleYearMonth},
		{AccountRef: "g", Ref: "g:Receipts", Path: "Receipts", Role: bridge.RoleOther},
	} {
		mustFolder(t, d, f.gmail.ID, fo)
	}
	for _, fo := range []bridge.Folder{
		{AccountRef: "o", Ref: inboxO, Path: "Inbox", Role: bridge.RoleInbox},
		{AccountRef: "o", Ref: "o:Sent", Path: "Sent Items", Role: bridge.RoleSent},
	} {
		mustFolder(t, d, f.outlook.ID, fo)
	}
	return f
}

func mustAccount(t *testing.T, d *DB, a bridge.Account) Account {
	t.Helper()
	out, err := d.UpsertAccount(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func mustFolder(t *testing.T, d *DB, accountID int64, f bridge.Folder) Folder {
	t.Helper()
	out, err := d.UpsertFolder(ctx, accountID, f)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// mail builds a message from a sender to Dana in the Gmail Inbox, received `after` t0.
func mail(id, from, subject string, after time.Duration) bridge.Message {
	return bridge.Message{
		AccountRef: "g", FolderRef: inboxG, Ref: "ref-" + id, MessageID: id,
		Date: t0.Add(after), Received: t0.Add(after), Subject: subject,
		From: bridge.Address{Email: from}, To: []bridge.Address{{Name: "Dana Reyes", Email: me}},
	}
}

// put records a message in the Gmail account and returns its id.
func (f fixture) put(t *testing.T, m bridge.Message) int64 {
	t.Helper()
	return f.putIn(t, f.gmail.ID, m)
}

func (f fixture) putIn(t *testing.T, accountID int64, m bridge.Message) int64 {
	t.Helper()
	id, _, err := f.UpsertMessage(ctx, accountID, m, "message://%3C"+m.MessageID+"%3E", t0)
	if err != nil {
		t.Fatalf("UpsertMessage(%s): %v", m.MessageID, err)
	}
	return id
}

// one runs a single-value query on the read-only handle.
func one[T any](t *testing.T, d *DB, query string, args ...any) T {
	t.Helper()
	var v T
	if err := d.Reader().QueryRow(query, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return v
}

// exec runs a statement on the writer, for setting up states the write API does not offer.
func exec(t *testing.T, d *DB, query string, args ...any) {
	t.Helper()
	if _, err := d.rw.Exec(query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

func num(n int64) string { return strconv.FormatInt(n, 10) }
