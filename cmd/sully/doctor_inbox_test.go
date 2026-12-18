package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/store"
	"github.com/agentic-incubator/sully/internal/store/storetest"
)

// Everything here is made up.

const (
	inboxGmail   = "dana@example.com"
	inboxOutlook = "dana.reyes@contoso.example"
)

var inboxNow = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)

// inboxIndex is an index with a Gmail account (Inbox, All Mail, Spam) and an Outlook account (Inbox,
// Archive, Junk), tracking the Inbox from a week and a day before inboxNow.
type inboxIndex struct {
	t       *testing.T
	db      *store.DB
	gmail   store.Account
	outlook store.Account
	n       int
}

func newInboxIndex(t *testing.T) *inboxIndex {
	t.Helper()
	ctx := context.Background()
	db := storetest.OpenTemp(t)
	x := &inboxIndex{t: t, db: db}
	var err error
	if x.gmail, err = db.UpsertAccount(ctx, bridge.Account{Ref: "g", Client: bridge.ClientAppleMail, Provider: bridge.ProviderGmail, Email: inboxGmail}); err != nil {
		t.Fatal(err)
	}
	if x.outlook, err = db.UpsertAccount(ctx, bridge.Account{Ref: "o", Client: bridge.ClientAppleMail, Provider: bridge.ProviderOutlook, Email: inboxOutlook}); err != nil {
		t.Fatal(err)
	}
	for _, f := range []struct {
		id int64
		bridge.Folder
	}{
		{x.gmail.ID, bridge.Folder{AccountRef: "g", Ref: "g:INBOX", Path: "INBOX", Role: bridge.RoleInbox}},
		{x.gmail.ID, bridge.Folder{AccountRef: "g", Ref: "g:All", Path: "[Gmail]/All Mail", Role: bridge.RoleAll}},
		{x.gmail.ID, bridge.Folder{AccountRef: "g", Ref: "g:Spam", Path: "[Gmail]/Spam", Role: bridge.RoleJunk}},
		{x.outlook.ID, bridge.Folder{AccountRef: "o", Ref: "o:Inbox", Path: "Inbox", Role: bridge.RoleInbox}},
		{x.outlook.ID, bridge.Folder{AccountRef: "o", Ref: "o:Archive", Path: "Archive", Role: bridge.RoleArchive}},
		{x.outlook.ID, bridge.Folder{AccountRef: "o", Ref: "o:Junk", Path: "Junk Email", Role: bridge.RoleJunk}},
	} {
		if _, err := db.UpsertFolder(ctx, f.id, f.Folder); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.SetMeta(ctx, store.MetaInboxSince, inboxNow.Add(-8*24*time.Hour).Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	return x
}

// put records count messages from one sender in a folder, a day before inboxNow.
func (x *inboxIndex) put(account store.Account, folder, from, subject string, h map[string]string, count int) {
	x.t.Helper()
	ref := "g"
	if account.ID == x.outlook.ID {
		ref = "o"
	}
	at := inboxNow.Add(-24 * time.Hour)
	for range count {
		x.n++
		m := bridge.Message{
			AccountRef: ref, FolderRef: folder, Ref: fmt.Sprint("r", x.n), MessageID: fmt.Sprintf("m%d@example.org", x.n),
			Date: at, Received: at, Subject: subject, From: bridge.Address{Email: from},
			ListUnsubscribe: h["List-Unsubscribe"], ListID: h["List-Id"],
		}
		if _, _, err := x.db.UpsertMessage(context.Background(), account.ID, m, "", at); err != nil {
			x.t.Fatal(err)
		}
	}
}

var listMail = map[string]string{"List-Unsubscribe": "<mailto:u@news.example.com>"}

func inboxLine(t *testing.T, checks []checkView, account string) checkView {
	t.Helper()
	for _, c := range checks {
		if strings.Contains(c.Name, account) || strings.Contains(c.Detail, account) {
			return c
		}
	}
	t.Fatalf("no line for %s in %+v", account, checks)
	return checkView{}
}

// R-SETUP-6: for each account, the doctor counts where new hideable mail landed in the last 7 days. It
// reports counts, not a verdict, and warns in plain words only when nearly all of it reached the Inbox
// of an account the person said to hide it in, or most of it kept out of one they said to leave alone.
func TestCheckInbox(t *testing.T) {
	ctx := context.Background()
	cfg := func(bulk ...string) config.Config {
		c := config.Default()
		c.Inbox.Bulk = bulk
		return c
	}

	t.Run("the rule is working: counts, no warning", func(t *testing.T) {
		x := newInboxIndex(t)
		x.put(x.gmail, "g:All", "letters@news.example.com", "This week in gardening", listMail, 5)
		x.put(x.gmail, "g:INBOX", "letters@other.example.com", "Another letter", listMail, 1)
		x.put(x.gmail, "g:Spam", "spam@junk.example", "Win big", listMail, 9) // left out of both sides
		c := inboxLine(t, checkInbox(ctx, x.db, cfg(inboxGmail), inboxNow), inboxGmail)
		if !c.OK || c.Warning || !strings.Contains(c.Detail, "5 kept out") || !strings.Contains(c.Detail, "1 reached the Inbox") {
			t.Errorf("%+v", c)
		}
	})
	t.Run("nearly all reached the Inbox: likely no rule yet", func(t *testing.T) {
		x := newInboxIndex(t)
		x.put(x.gmail, "g:INBOX", "letters@news.example.com", "This week in gardening", listMail, 6)
		c := inboxLine(t, checkInbox(ctx, x.db, cfg(inboxGmail), inboxNow), inboxGmail)
		if !c.Warning || c.Fix == "" {
			t.Errorf("want a warning with a fix: %+v", c)
		}
	})
	t.Run("kept out while the settings say leave the Inbox alone", func(t *testing.T) {
		x := newInboxIndex(t)
		x.put(x.outlook, "o:Archive", "letters@news.example.com", "This week in gardening", listMail, 6)
		c := inboxLine(t, checkInbox(ctx, x.db, cfg(), inboxNow), inboxOutlook)
		if !c.Warning || !strings.Contains(c.Fix, "inbox.bulk") {
			t.Errorf("want a warning that names inbox.bulk: %+v", c)
		}
	})
	t.Run("too little mail", func(t *testing.T) {
		x := newInboxIndex(t)
		x.put(x.gmail, "g:All", "letters@news.example.com", "This week in gardening", listMail, 4)
		c := inboxLine(t, checkInbox(ctx, x.db, cfg(inboxGmail), inboxNow), inboxGmail)
		if !c.OK || c.Warning || !strings.Contains(c.Detail, "too early to tell") {
			t.Errorf("%+v", c)
		}
	})
	t.Run("Outlook is measured on the rule's own condition", func(t *testing.T) {
		x := newInboxIndex(t)
		// A receipt with a way out is not hideable, but the Outlook rule's header condition moves it.
		x.put(x.outlook, "o:Archive", "receipts@shop.example.com", "Your receipt", listMail, 5)
		x.put(x.outlook, "o:Junk", "spam@junk.example", "Win big", listMail, 5)
		c := inboxLine(t, checkInbox(ctx, x.db, cfg(inboxOutlook), inboxNow), inboxOutlook)
		if !c.OK || c.Warning || !strings.Contains(c.Detail, "5 kept out") {
			t.Errorf("%+v", c)
		}
	})
	t.Run("Gmail says how many senders no filter covers", func(t *testing.T) {
		x := newInboxIndex(t)
		x.put(x.gmail, "g:All", "letters@news.example.com", "This week in gardening", listMail, 5)
		x.put(x.gmail, "g:INBOX", "hello@new.example.net", "Welcome aboard", listMail, 2)
		// The senders no filter covers are those whose hideable mail still reached the Inbox.
		c := inboxLine(t, checkInbox(ctx, x.db, cfg(inboxGmail), inboxNow), inboxGmail)
		if !strings.Contains(c.Detail, "1 sender no filter covers") {
			t.Errorf("%+v", c)
		}
	})
	t.Run("an [inbox] entry that names no account", func(t *testing.T) {
		x := newInboxIndex(t)
		checks := checkInbox(ctx, x.db, cfg("dana@fabrikam.example"), inboxNow)
		c := inboxLine(t, checks, "dana@fabrikam.example")
		if !c.Warning || !strings.Contains(c.Fix, "inbox.bulk") {
			t.Errorf("%+v", c)
		}
	})
}

// R-READ-3: per account, whether the mail app downloaded All Mail (Gmail) or Archive (Outlook), how
// many messages it holds, and how far back next to the Inbox. Mail kept out of the Inbox can only be
// found and briefed if it was downloaded.
func TestCheckDownloaded(t *testing.T) {
	ctx := context.Background()
	t.Run("both downloaded", func(t *testing.T) {
		x := newInboxIndex(t)
		x.put(x.gmail, "g:INBOX", "a@example.org", "Hello", nil, 1)
		x.put(x.gmail, "g:All", "a@example.org", "Hello again", nil, 3)
		x.put(x.outlook, "o:Inbox", "a@example.org", "Hello", nil, 1)
		x.put(x.outlook, "o:Archive", "a@example.org", "Hello again", nil, 2)
		for _, c := range checkDownloaded(ctx, x.db) {
			if !c.OK || c.Warning {
				t.Errorf("%+v", c)
			}
		}
		if c := inboxLine(t, checkDownloaded(ctx, x.db), inboxGmail); !strings.Contains(c.Detail, "3") {
			t.Errorf("the count is missing: %+v", c)
		}
	})
	t.Run("an empty All Mail", func(t *testing.T) {
		x := newInboxIndex(t)
		x.put(x.gmail, "g:INBOX", "a@example.org", "Hello", nil, 1)
		c := inboxLine(t, checkDownloaded(ctx, x.db), inboxGmail)
		if !c.Warning || !strings.Contains(c.Fix, "Mail") {
			t.Errorf("want a warning with the Apple Mail setting to change: %+v", c)
		}
	})
}
