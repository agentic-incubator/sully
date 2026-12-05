package store

import (
	"errors"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
)

func TestUpsertAccountTurnsOnOnlyGmailAndOutlook(t *testing.T) {
	d := openTemp(t)
	for _, tc := range []struct {
		provider string
		want     bool
	}{
		{bridge.ProviderGmail, true},
		{bridge.ProviderOutlook, true},
		{bridge.ProviderOther, false},
		{"", false},
	} {
		a := mustAccount(t, d, bridge.Account{Ref: "ref-" + tc.provider, Client: bridge.ClientThunderbird, Provider: tc.provider, Email: "Someone@Example.org"})
		if a.Enabled != tc.want {
			t.Errorf("provider %q: enabled = %v, want %v", tc.provider, a.Enabled, tc.want)
		}
		if a.Email != "someone@example.org" {
			t.Errorf("email = %q, want it lowercase", a.Email)
		}
	}
	if _, err := d.UpsertAccount(ctx, bridge.Account{Provider: bridge.ProviderGmail, Email: me}); err == nil {
		t.Error("an account without a client and ref must be refused")
	}
}

func TestUpsertAccountKeepsChoiceAndCursor(t *testing.T) {
	d := openTemp(t)
	in := bridge.Account{Ref: "g", Client: bridge.ClientAppleMail, Provider: bridge.ProviderGmail, Email: me, Name: "Dana Reyes"}
	a := mustAccount(t, d, in)
	if err := d.SetAccountEnabled(ctx, a.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := d.SetSyncCursor(ctx, a.ID, "42"); err != nil {
		t.Fatal(err)
	}
	in.Name = "" // the client shows no name this time
	again := mustAccount(t, d, in)
	if again.ID != a.ID || again.Enabled || again.SyncCursor != "42" || again.Name != "Dana Reyes" {
		t.Errorf("second upsert changed the account: %+v", again)
	}
	all, err := d.Accounts(ctx)
	if err != nil || len(all) != 1 {
		t.Fatalf("Accounts = %v, %v; want one account", all, err)
	}
	if got := one[int](t, d, `SELECT is_me FROM address WHERE email = ?`, me); got != 1 {
		t.Error("the account's own address must be marked as me")
	}
	for name, err := range map[string]error{
		"SetAccountEnabled": d.SetAccountEnabled(ctx, 999, true),
		"SetSyncCursor":     d.SetSyncCursor(ctx, 999, "x"),
	} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s on an unknown account = %v, want ErrNotFound", name, err)
		}
	}
}

func TestMarkMe(t *testing.T) {
	d := openTemp(t)
	if err := d.MarkMe(ctx, []string{" Dana@Example.com ", "", "not-an-address"}); err != nil {
		t.Fatal(err)
	}
	if n := one[int](t, d, `SELECT count(*) FROM address`); n != 1 {
		t.Fatalf("want 1 address, got %d", n)
	}
	if got := one[string](t, d, `SELECT email || '|' || domain || '|' || is_me FROM address`); got != "dana@example.com|example.com|1" {
		t.Errorf("address = %q", got)
	}
}

func TestUpsertFolder(t *testing.T) {
	d := openTemp(t)
	a := mustAccount(t, d, bridge.Account{Ref: "g", Client: bridge.ClientAppleMail, Provider: bridge.ProviderGmail, Email: me})
	inbox := mustFolder(t, d, a.ID, bridge.Folder{Ref: "r1", Path: "INBOX", Role: bridge.RoleInbox})
	if inbox.Role != bridge.RoleInbox || inbox.ClientRef != "r1" || inbox.AccountID != a.ID {
		t.Fatalf("folder = %+v", inbox)
	}

	// The same path with a new ref updates the row.
	if got := mustFolder(t, d, a.ID, bridge.Folder{Ref: "r1b", Path: "INBOX", Role: bridge.RoleInbox}); got.ID != inbox.ID || got.ClientRef != "r1b" {
		t.Errorf("same path: %+v, want the same row with the new ref", got)
	}
	// The same ref with a new path is a rename: the row, and so its messages, stay.
	clients := mustFolder(t, d, a.ID, bridge.Folder{Ref: "r2", Path: "Clients", Role: ""})
	renamed := mustFolder(t, d, a.ID, bridge.Folder{Ref: "r2", Path: "Customers", Role: bridge.RoleOther})
	if renamed.ID != clients.ID || renamed.Path != "Customers" || renamed.Role != bridge.RoleOther {
		t.Errorf("rename: %+v", renamed)
	}
	// A month folder stays one when the client lists it as an ordinary folder.
	month := mustFolder(t, d, a.ID, bridge.Folder{Ref: "r3", Path: "2026/12", Role: bridge.RoleYearMonth})
	if got := mustFolder(t, d, a.ID, bridge.Folder{Ref: "r3", Path: "2026/12", Role: bridge.RoleOther}); got.ID != month.ID || got.Role != bridge.RoleYearMonth {
		t.Errorf("month folder: %+v, want it to stay year_month", got)
	}

	got, err := d.FolderByPath(ctx, a.ID, "Customers")
	if err != nil || got.ID != clients.ID {
		t.Errorf("FolderByPath = %+v, %v", got, err)
	}
	if _, err := d.FolderByPath(ctx, a.ID, "Clients"); !errors.Is(err, ErrNotFound) {
		t.Errorf("FolderByPath of a missing folder = %v, want ErrNotFound", err)
	}
	if b := got.Bridge("g"); b.Ref != "r2" || b.Path != "Customers" || b.AccountRef != "g" {
		t.Errorf("Bridge() = %+v", b)
	}
}

func TestTimesAreUnixSecondsWithZeroForNone(t *testing.T) {
	if unix(time.Time{}) != 0 {
		t.Error("the zero time must be stored as 0")
	}
	if !fromUnix(0).IsZero() {
		t.Error("0 must read back as the zero time")
	}
	at := time.Date(2026, 12, 5, 9, 30, 0, 0, time.FixedZone("PST", -8*3600))
	if got := fromUnix(unix(at)); !got.Equal(at) || got.Location() != time.UTC {
		t.Errorf("round trip = %v, want %v in UTC", got, at)
	}
}
