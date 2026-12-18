package syncer

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/fake"
	"github.com/agentic-incubator/sully/internal/store"
	"github.com/agentic-incubator/sully/internal/store/storetest"
)

// failingWriter is an index that can't change whether an account is on.
type failingWriter struct{ store.Writer }

func (failingWriter) SetAccountEnabled(context.Context, int64, bool) error {
	return errors.New("made-up failure")
}

// uses is the settings file's choice of accounts: every account when the list is empty, else the ones
// listed. It behaves like config.Accounts.Uses.
func uses(list ...string) func(string) bool {
	return func(email string) bool {
		if len(list) == 0 {
			return true
		}
		for _, u := range list {
			if strings.EqualFold(strings.TrimSpace(u), strings.TrimSpace(email)) {
				return true
			}
		}
		return false
	}
}

func TestApply(t *testing.T) {
	const workGmail = "dana.work@example.com"
	enabled := func(t *testing.T, w world) string {
		t.Helper()
		return one[string](t, w.db, `SELECT group_concat(n, ' ') FROM (SELECT email || ':' || enabled AS n FROM account ORDER BY id)`)
	}
	all := func(g, o, x, n int) string {
		return fmt.Sprintf("%s:%d %s:%d %s:%d %s:%d", gmailAddr, g, outlookAddr, o, otherAddr, x, workGmail, n)
	}
	// A Gmail, an Outlook and an other-provider account, plus a Gmail account found a moment ago.
	setup := func(t *testing.T) world {
		t.Helper()
		w := newWorld(t)
		w.client.AddAccount("n", bridge.ProviderGmail, workGmail)
		if _, err := Discover(ctx, w.client, w.db); err != nil {
			t.Fatal(err)
		}
		if got := enabled(t, w); got != all(1, 1, 0, 1) {
			t.Fatalf("after Discover: %s", got)
		}
		return w
	}

	t.Run("an account the settings leave out is turned off", func(t *testing.T) {
		w := setup(t)
		w.deliver("n", "INBOX", "n1@example.org", "a@example.org", "Not chosen", 1)
		w.deliver("g", "INBOX", "g1@example.org", "a@example.org", "Chosen", 2)
		if err := Apply(ctx, w.db, uses(gmailAddr, outlookAddr)); err != nil {
			t.Fatal(err)
		}
		if got := enabled(t, w); got != all(1, 1, 0, 0) {
			t.Errorf("accounts = %s", got)
		}
		// Its mail is then neither synced nor offered for filing.
		if got, want := w.run(t, Options{}), (Result{Accounts: 2, Folders: 4, Seen: 1, New: 1}); got != want {
			t.Errorf("run = %+v, want %+v", got, want)
		}
		if n := one[int](t, w.db, `SELECT count(*) FROM message WHERE subject = 'Not chosen'`); n != 0 {
			t.Error("mail of an account the settings leave out was recorded")
		}
	})
	t.Run("an empty list means every Gmail and Outlook account, and no other", func(t *testing.T) {
		w := setup(t)
		if err := w.db.SetAccountEnabled(ctx, account(t, w.db, outlookAddr).ID, false); err != nil {
			t.Fatal(err)
		}
		if err := Apply(ctx, w.db, uses()); err != nil {
			t.Fatal(err)
		}
		if got := enabled(t, w); got != all(1, 1, 0, 1) {
			t.Errorf("accounts = %s; the other-provider account must stay off", got)
		}
	})
	t.Run("an account of another provider is never turned on, but can be turned off", func(t *testing.T) {
		w := setup(t)
		if err := Apply(ctx, w.db, uses(otherAddr)); err != nil {
			t.Fatal(err)
		}
		if got := enabled(t, w); got != all(0, 0, 0, 0) {
			t.Errorf("naming it in the settings: %s", got)
		}
		// The person turned it on themselves: a list that includes it leaves it on, one without it turns it off.
		if err := w.db.SetAccountEnabled(ctx, account(t, w.db, otherAddr).ID, true); err != nil {
			t.Fatal(err)
		}
		if err := Apply(ctx, w.db, uses(otherAddr, gmailAddr)); err != nil {
			t.Fatal(err)
		}
		if got := enabled(t, w); got != all(1, 0, 1, 0) {
			t.Errorf("turned on by hand and listed: %s", got)
		}
		if err := Apply(ctx, w.db, uses(gmailAddr)); err != nil {
			t.Fatal(err)
		}
		if got := enabled(t, w); got != all(1, 0, 0, 0) {
			t.Errorf("turned on by hand but left out: %s", got)
		}
	})
	t.Run("the list is matched whatever the capitals", func(t *testing.T) {
		w := setup(t)
		if err := Apply(ctx, w.db, uses(" Dana@Example.COM ")); err != nil {
			t.Fatal(err)
		}
		if got := enabled(t, w); got != all(1, 0, 0, 0) {
			t.Errorf("accounts = %s", got)
		}
	})
	t.Run("no choice changes nothing", func(t *testing.T) {
		w := setup(t)
		if err := Apply(ctx, w.db, nil); err != nil {
			t.Fatal(err)
		}
		if got := enabled(t, w); got != all(1, 1, 0, 1) {
			t.Errorf("accounts = %s", got)
		}
	})
	t.Run("every mail client's accounts", func(t *testing.T) {
		w := setup(t)
		thunderbird := fake.New(bridge.ClientThunderbird)
		thunderbird.AddAccount("tb", bridge.ProviderOutlook, "dana@northwind.example")
		if _, err := Discover(ctx, thunderbird, w.db); err != nil {
			t.Fatal(err)
		}
		if err := Apply(ctx, w.db, uses(gmailAddr)); err != nil {
			t.Fatal(err)
		}
		if n := one[int](t, w.db, `SELECT count(*) FROM account WHERE enabled = 1`); n != 1 {
			t.Errorf("%d accounts on, want only the one listed", n)
		}
	})
	t.Run("an index that can't be changed says which account", func(t *testing.T) {
		db := storetest.OpenTemp(t)
		client := fake.New("")
		client.AddAccount("g", bridge.ProviderGmail, gmailAddr)
		if _, err := Discover(ctx, client, db); err != nil {
			t.Fatal(err)
		}
		if err := Apply(ctx, failingWriter{db}, uses("nobody@example.org")); err == nil || !strings.Contains(err.Error(), gmailAddr) {
			t.Errorf("err = %v, want one that names the account", err)
		}
	})
}

// TestDiscoverForLeavesOutUnchosenAccounts pins that an account the settings leave out is never
// opened: on a new index its folders are not listed, so not even their names reach sully's index.
func TestDiscoverForLeavesOutUnchosenAccounts(t *testing.T) {
	// A new index: nothing has been discovered yet.
	w := world{client: fake.New(bridge.ClientAppleMail), db: storetest.OpenTemp(t)}
	w.client.AddAccount("g", bridge.ProviderGmail, gmailAddr)
	w.client.AddAccount("o", bridge.ProviderOutlook, outlookAddr)
	w.client.AddAccount("x", bridge.ProviderOther, otherAddr)
	accounts, err := DiscoverFor(ctx, w.client, w.db, uses(gmailAddr))
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range accounts {
		if want := a.Email == gmailAddr; a.Enabled != want {
			t.Errorf("%s enabled = %v, want %v", a.Email, a.Enabled, want)
		}
	}
	if n := one[int](t, w.db, `SELECT count(*) FROM folder f JOIN account a ON f.account_id = a.id WHERE a.email <> ?`, gmailAddr); n != 0 {
		t.Errorf("%d folders recorded for accounts the settings leave out", n)
	}
	if n := one[int](t, w.db, `SELECT count(*) FROM folder f JOIN account a ON f.account_id = a.id WHERE a.email = ?`, gmailAddr); n == 0 {
		t.Error("no folders recorded for the chosen account")
	}
	// A nil choice behaves like Discover: every Gmail and Outlook account is on.
	again, err := DiscoverFor(ctx, w.client, w.db, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range again {
		if a.Email == outlookAddr && a.Enabled {
			t.Error("a nil choice turned on an account an earlier choice turned off")
		}
	}
}
