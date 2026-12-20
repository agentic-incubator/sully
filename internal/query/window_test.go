package query

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/store"
	"github.com/agentic-incubator/sully/internal/store/storetest"
)

func checkList(t *testing.T, name string, l MessageList, want ...string) {
	t.Helper()
	if l.Count != len(want) || !slices.Equal(subjects(l.Messages), want) {
		t.Errorf("%s = %d: %v, want %d: %v", name, l.Count, subjects(l.Messages), len(want), want)
	}
}

// The last 24 hours of the made-up mailbox: 15 messages in two accounts.
func TestWindowLastDay(t *testing.T) {
	mb := newMailbox(t)
	e := mb.engine(Options{})
	w, err := e.Window(ctx, ago(day), fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	assertMetadataOnly(t, "window", w)
	if raw, _ := json.Marshal(w); strings.Contains(string(raw), "null") {
		t.Errorf("the window has a null in it; empty lists must be []: %s", raw)
	}

	if !w.Start.Equal(ago(day)) || !w.End.Equal(fixedNow) || w.Total != 15 || w.Truncated {
		t.Errorf("start %s, end %s, total %d, truncated %v", w.Start, w.End, w.Total, w.Truncated)
	}
	wantAccounts := []AccountCount{
		// The rest of what came in was filed into a month folder after it reached the Inbox.
		{Account: meGmail, Provider: "gmail", Received: 8, Sent: 0, Unread: 8, Bulk: 6, InInbox: 6},
		{Account: meWork, Provider: "outlook", Received: 6, Sent: 1, Unread: 3, Bulk: 2, InInbox: 5},
	}
	if !slices.Equal(w.Accounts, wantAccounts) {
		t.Errorf("accounts = %+v, want %+v", w.Accounts, wantAccounts)
	}

	// Every message is in exactly one of the three lists, newest first. The mail in the trash, the
	// draft and the account that is turned off are in none.
	checkList(t, "personal", w.Personal, "Lunch on Friday?", "Re: Kitchen remodel quote", "Venue deposit", "Quarterly review agenda",
		"Re: Offsite planning", "Offsite planning")
	checkList(t, "bulk", w.Bulk, "Out for delivery: your package arrives today", "Today's deals", "Your flight itinerary: SEA to LIS",
		"Your order #1042 receipt", "New sign-in to your account", "Your hotel reservation is confirmed", "Your verification code",
		"Your order has shipped")
	checkList(t, "sent", w.Sent, "Re: Offsite planning")
	if w.Personal.Count+w.Bulk.Count+w.Sent.Count != w.Total {
		t.Errorf("the three lists hold %d messages, the window %d", w.Personal.Count+w.Bulk.Count+w.Sent.Count, w.Total)
	}
	for _, m := range w.Bulk.Messages {
		if !m.Bulk {
			t.Errorf("%q is in the bulk list without its bulk flag", m.Subject)
		}
	}
	for _, m := range w.Personal.Messages {
		if m.Bulk {
			t.Errorf("%q is in the personal list with a bulk flag", m.Subject)
		}
	}
	if w.Sent.Messages[0].From.Email != meWork {
		t.Errorf("sent = %+v", w.Sent.Messages[0])
	}

	checkList(t, "security", w.Security, "New sign-in to your account", "Your verification code")
	checkList(t, "receipts", w.Receipts, "Your order #1042 receipt", "Your order has shipped")
	checkList(t, "travel", w.Travel, "Your flight itinerary: SEA to LIS", "Your hotel reservation is confirmed")
	checkList(t, "deliveries", w.Deliveries, "Out for delivery: your package arrives today", "Your order has shipped")
	// The shop's noreply@ mail has no header that marks it as automated. It still says "bulk" in every
	// list it is in, not in one and not in another.
	for name, list := range map[string]MessageList{"bulk": w.Bulk, "receipts": w.Receipts, "deliveries": w.Deliveries, "security": w.Security, "travel": w.Travel} {
		for _, m := range list.Messages {
			if !m.Bulk {
				t.Errorf("%q is not marked bulk in the %s list", m.Subject, name)
			}
		}
	}

	// People first, then machines; each group newest first.
	var newEmails []string
	for _, s := range w.NewSenders {
		newEmails = append(newEmails, s.Email)
	}
	wantNew := []string{
		riley.Email, morgan.Email, "tracking@northwind-parcel.example", "orders@fablebooks.example", "security@contoso.example",
		"reservations@tailspin-hotels.example", "noreply@fabrikam.example",
	}
	if !slices.Equal(newEmails, wantNew) || w.NewSendersCount != len(wantNew) {
		t.Fatalf("new senders = %v (%d), want %v", newEmails, w.NewSendersCount, wantNew)
	}
	if got := w.NewSenders[1]; got.Name != "Morgan Blake" || got.Domain != "acme.example" || got.Count != 2 || got.Bulk ||
		!got.FirstSeen.Equal(ago(10*hour)) || got.LatestMessageID != mb.id("m1@acme.example") {
		t.Errorf("Morgan = %+v", got)
	}
	for i, s := range w.NewSenders {
		if s.Bulk != (i >= 2) {
			t.Errorf("%s: bulk = %v", s.Email, s.Bulk)
		}
	}

	if !slices.Equal(w.AttachmentsReceived, []KindCount{{Kind: "pdf", Count: 2, Size: 91_000}}) {
		t.Errorf("attachments received = %+v", w.AttachmentsReceived)
	}

	// One conversation moved. The daily deals are one long thread too, but bulk mail does not count.
	if len(w.ThreadsMoved) != 1 || w.ThreadsMovedCount != 1 {
		t.Fatalf("threads that moved = %+v", w.ThreadsMoved)
	}
	if got := w.ThreadsMoved[0]; got.Subject != "Offsite planning" || got.NewMessages != 3 || got.MessageCount != 3 ||
		got.Latest.ID != mb.id("o3@contoso.example") || got.ThreadID != got.Latest.ThreadID {
		t.Errorf("moved = %+v", got)
	}
}

func TestWindowWiderAndCapped(t *testing.T) {
	mb := newMailbox(t)

	month, err := mb.engine(Options{}).Window(ctx, ago(30*day), fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	var moved []string
	for _, th := range month.ThreadsMoved {
		moved = append(moved, th.Subject)
	}
	if !slices.Equal(moved, []string{"Offsite planning", "Kitchen remodel quote", "Paint colours", "Q3 VAT return"}) {
		t.Errorf("threads that moved in 30 days = %v", moved)
	}
	if month.ThreadsMoved[1].NewMessages != 5 || month.ThreadsMoved[3].NewMessages != 4 {
		t.Errorf("new messages: kitchen %d, VAT %d", month.ThreadsMoved[1].NewMessages, month.ThreadsMoved[3].NewMessages)
	}
	if month.Personal.Count+month.Bulk.Count+month.Sent.Count != month.Total || month.Total != 96 || month.Truncated {
		t.Errorf("30 days: %d + %d + %d of %d, truncated %v", month.Personal.Count, month.Bulk.Count, month.Sent.Count, month.Total, month.Truncated)
	}
	// Dana's own mail is never "received", and Sam, who has written for weeks, is not new.
	for _, m := range append(slices.Clone(month.Personal.Messages), month.Bulk.Messages...) {
		if m.From.Email == meGmail || m.From.Email == meWork {
			t.Errorf("%q from Dana is listed as received", m.Subject)
		}
		if strings.Contains(m.Subject, "Hidden") || m.Folder == "[Gmail]/Trash" || m.Folder == "[Gmail]/Drafts" {
			t.Errorf("%q in %s should not be in a window", m.Subject, m.Folder)
		}
	}
	for _, s := range month.NewSenders {
		if s.Email == sam.Email || s.Email == meGmail {
			t.Errorf("%s is listed as new", s.Email)
		}
	}
	// Two PDFs came in the last day and three earlier in the month: the quote, the VAT return and the
	// November invoice. The lease Dana sent is not "received".
	if len(month.AttachmentsReceived) != 1 || month.AttachmentsReceived[0].Kind != "pdf" || month.AttachmentsReceived[0].Count != 5 {
		t.Errorf("attachments received in 30 days = %+v", month.AttachmentsReceived)
	}

	// A small limit cuts the lists and says so; the counts stay exact.
	small, err := mb.engine(Options{WindowLimit: 3}).Window(ctx, ago(day), fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if small.Total != 15 || small.Personal.Count != 6 || len(small.Personal.Messages) != 3 || small.Bulk.Count != 8 || len(small.Bulk.Messages) != 3 ||
		small.NewSendersCount != 7 || len(small.NewSenders) != 3 || !small.Truncated {
		t.Errorf("capped: total %d, personal %d/%d, bulk %d/%d, new senders %d/%d, truncated %v", small.Total, len(small.Personal.Messages),
			small.Personal.Count, len(small.Bulk.Messages), small.Bulk.Count, len(small.NewSenders), small.NewSendersCount, small.Truncated)
	}
	if small.Personal.Messages[0].Subject != "Lunch on Friday?" {
		t.Errorf("a capped list keeps the newest: %v", subjects(small.Personal.Messages))
	}
}

func TestWindowEmptyAndInvalid(t *testing.T) {
	mb := newMailbox(t)
	e := mb.engine(Options{})

	w, err := e.Window(ctx, fixedNow, fixedNow.Add(hour))
	if err != nil {
		t.Fatal(err)
	}
	assertMetadataOnly(t, "empty window", w)
	raw, _ := json.Marshal(w)
	if strings.Contains(string(raw), "null") {
		t.Errorf("an empty window has a null in it: %s", raw)
	}
	if w.Total != 0 || len(w.Accounts) != 2 || w.Accounts[0].Received != 0 || w.Personal.Count != 0 || w.Accounts[0].InInbox != 0 {
		t.Errorf("empty window = %s", raw)
	}

	if _, err := e.Window(ctx, fixedNow, ago(day)); err == nil {
		t.Error("a window that ends before it starts should be an error")
	}
	if _, err := e.Window(ctx, fixedNow, fixedNow); err == nil {
		t.Error("a window of no length should be an error")
	}
	var zero WindowData
	if _, err := e.Window(ctx, zero.Start, fixedNow); err == nil {
		t.Error("a window with no start should be an error")
	}
}

// inboxMailbox is a small made-up index for the Inbox counts: a Gmail account whose mail sits in All
// Mail with an Inbox label or not, and an Outlook account with folders.
func inboxMailbox(t *testing.T) *mailbox {
	t.Helper()
	mb := &mailbox{t: t, db: storetest.OpenTemp(t), accounts: map[string]store.Account{}, folders: map[string]store.Folder{},
		ids: map[string]int64{}, embedder: &topicEmbedder{}}
	mb.db.SetClock(func() time.Time { return fixedNow })
	mb.account("g", bridge.ProviderGmail, meGmail, "INBOX:inbox", "[Gmail]/All Mail:all", "[Gmail]/Sent Mail:sent", "[Gmail]/Trash:trash")
	mb.account("o", bridge.ProviderOutlook, meWork, "Inbox:inbox", "Newsletters:other")
	person := bridge.Address{Name: "Pat Lee", Email: "pat@example.org"}
	list := bridge.Address{Name: "Weekly Notes", Email: "news@lists.example.net"}
	mb.put(msg{account: "g", folder: "INBOX", id: "in@example.org", from: person, subject: "In the Inbox", at: ago(2 * time.Hour)})
	mb.put(msg{account: "g", folder: "[Gmail]/All Mail", id: "label@example.org", from: person, subject: "Inbox label", at: ago(3 * time.Hour), labels: []string{"Inbox"}})
	mb.put(msg{account: "g", folder: "[Gmail]/All Mail", id: "skipped@example.net", from: list, subject: "Skipped the Inbox", at: ago(20 * time.Hour), listID: "notes.lists.example.net"})
	archived := mb.put(msg{account: "g", folder: "INBOX", id: "archived@example.org", from: person, subject: "Read, then archived", at: ago(4 * time.Hour)})
	if err := mb.db.MessageMoved(ctx, archived, mb.folders["g:[Gmail]/All Mail"].ID, "ref-archived"); err != nil {
		t.Fatal(err)
	}
	mb.put(msg{account: "g", folder: "[Gmail]/Sent Mail", id: "mine@example.com", from: dana, to: []bridge.Address{person}, subject: "My answer", at: ago(5 * time.Hour)})
	mb.put(msg{account: "g", folder: "[Gmail]/Trash", id: "trash@example.org", from: person, subject: "Thrown away", at: ago(6 * time.Hour)})
	mb.put(msg{account: "o", folder: "Inbox", id: "work@contoso.example", from: person, subject: "Work in the Inbox", at: ago(time.Hour)})
	mb.put(msg{account: "o", folder: "Newsletters", id: "rule@lists.example.net", from: list, subject: "Kept out by a rule", at: ago(2 * time.Hour), listID: "notes.lists.example.net"})
	return mb
}

// The window reads the store's note of when Inbox tracking began by its key. The query package may not
// import the store (TestPackageSourceOnlyReads), so it keeps its own copy of the key.
func TestInboxSinceKeyMatchesTheStore(t *testing.T) {
	if metaInboxSince != store.MetaInboxSince {
		t.Errorf("the window reads %q, the store writes %q", metaInboxSince, store.MetaInboxSince)
	}
}

func setInboxSince(t *testing.T, mb *mailbox, at time.Time) {
	t.Helper()
	if err := mb.db.SetMeta(ctx, store.MetaInboxSince, at.UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
}

// Each account says how much of the mail it received is in the Inbox now and how much never reached
// it (R-BRIEF-2). Mail that reached the Inbox and was archived later is in neither, and the person's
// own mail and the trash are left out.
func TestWindowCountsTheInbox(t *testing.T) {
	mb := inboxMailbox(t)
	setInboxSince(t, mb, ago(10*day))
	w, err := mb.engine(Options{}).Window(ctx, ago(day), fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][3]int{}
	for _, a := range w.Accounts {
		got[a.Account] = [3]int{a.InInbox, a.SkippedInbox, a.InboxUnknown}
	}
	want := map[string][3]int{meGmail: {2, 1, 0}, meWork: {1, 1, 0}}
	if !maps.Equal(got, want) {
		t.Errorf("in the Inbox, skipped it, not known = %v, want %v", got, want)
	}

	// The index began noting who reached the Inbox 12 hours ago. Mail it first saw before then may have
	// been in the Inbox without it knowing: it is counted as not known, never as skipped.
	setInboxSince(t, mb, ago(12*time.Hour))
	w, err = mb.engine(Options{}).Window(ctx, ago(day), fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if a := w.Accounts[0]; a.Account != meGmail || a.InInbox != 2 || a.SkippedInbox != 0 || a.InboxUnknown != 1 {
		t.Errorf("Gmail with tracking begun mid-window = %+v, want 2 in the Inbox, 0 skipped, 1 not known", a)
	}

	// A first sync sees mail that came in before it for the first time, some of it already archived by
	// hand. That mail arrived before tracking began: it is not known, never skipped, however late sully
	// first saw it.
	late := bridge.Message{AccountRef: "g", FolderRef: "g:[Gmail]/All Mail", Ref: "ref-late", MessageID: "late@example.org",
		Date: ago(18 * time.Hour), Received: ago(18 * time.Hour), Subject: "Archived before sully looked", From: bridge.Address{Email: "pat@example.org"}}
	if _, _, err := mb.db.UpsertMessage(ctx, mb.accounts["g"].ID, late, "message://%3Clate@example.org%3E", ago(time.Hour)); err != nil {
		t.Fatal(err)
	}
	w, err = mb.engine(Options{}).Window(ctx, ago(day), fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if a := w.Accounts[0]; a.SkippedInbox != 0 || a.InboxUnknown != 2 {
		t.Errorf("Gmail with mail first seen late = %+v, want 0 skipped, 2 not known", a)
	}
}
