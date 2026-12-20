package store

import (
	"slices"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
)

// Step 5, part 5: in Apple Mail a Gmail message is stored in All Mail and carries the Inbox as a
// label, and sync can meet either first. So the index keeps whether it ever saw a message in the
// Inbox (folder or label), sets it once and never clears it, and keeps the moment it began tracking
// so that mail recorded before then is not counted as "never in the Inbox".
func TestInInboxEver(t *testing.T) {
	f := newFixture(t)
	mustFolder(t, f.DB, f.gmail.ID, bridge.Folder{AccountRef: "g", Ref: "g:All", Path: "[Gmail]/All Mail", Role: bridge.RoleAll})

	since, err := f.Meta(ctx, MetaInboxSince)
	if err != nil || since == "" {
		t.Fatalf("a new index should say when it began tracking the Inbox, got %q, %v", since, err)
	}
	if _, err := time.Parse(time.RFC3339, since); err != nil {
		t.Errorf("%s = %q is not an RFC 3339 time: %v", MetaInboxSince, since, err)
	}

	ever := func(id int64) bool {
		t.Helper()
		return one[int](t, f.DB, `SELECT in_inbox_ever FROM message WHERE id = ?`, id) == 1
	}
	inInbox := f.put(t, mail("a@example.org", "letters@news.example.com", "In the Inbox folder", time.Minute))
	labelled := mail("b@example.org", "letters@news.example.com", "In All Mail with the Inbox label", 2*time.Minute)
	labelled.FolderRef, labelled.Labels = "g:All", []string{"INBOX"}
	labelledID := f.put(t, labelled)
	hidden := mail("c@example.org", "letters@news.example.com", "Only ever in All Mail", 3*time.Minute)
	hidden.FolderRef = "g:All"
	hiddenID := f.put(t, hidden)
	if !ever(inInbox) || !ever(labelledID) || ever(hiddenID) {
		t.Errorf("in_inbox_ever: folder %v, label %v, neither %v", ever(inInbox), ever(labelledID), ever(hiddenID))
	}

	// Met first in All Mail, later with the Inbox label: set.
	hidden.Labels = []string{"INBOX"}
	f.put(t, hidden)
	if !ever(hiddenID) {
		t.Error("a message seen in the Inbox on a later sync should be marked")
	}
	// Archived by hand afterwards: still marked. It reached the Inbox once.
	hidden.Labels = nil
	f.put(t, hidden)
	if !ever(hiddenID) {
		t.Error("in_inbox_ever was cleared when the message left the Inbox")
	}
}

// InboxLanding lists the mail an account received in a span, first seen after tracking began, with
// what the doctor needs to count it: the list headers, whether it ever reached the Inbox, and its
// folder's role. Mail in Junk, Spam, Trash, Sent or Drafts is left out of both sides.
func TestInboxLanding(t *testing.T) {
	f := newFixture(t)
	mustFolder(t, f.DB, f.gmail.ID, bridge.Folder{AccountRef: "g", Ref: "g:All", Path: "[Gmail]/All Mail", Role: bridge.RoleAll})
	mustFolder(t, f.DB, f.gmail.ID, bridge.Folder{AccountRef: "g", Ref: "g:Spam", Path: "[Gmail]/Spam", Role: bridge.RoleJunk})
	mustFolder(t, f.DB, f.gmail.ID, bridge.Folder{AccountRef: "g", Ref: "g:Trash", Path: "[Gmail]/Trash", Role: bridge.RoleTrash})
	// Tracking began when the made-up clock says, so the test does not depend on the day it runs.
	if err := f.SetMeta(ctx, MetaInboxSince, t0.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}

	in := func(folder string, m bridge.Message) bridge.Message {
		m.FolderRef, m.ListUnsubscribe = folder, "<mailto:u@news.example.com>"
		return m
	}
	f.put(t, in(inboxG, mail("1@example.org", "letters@news.example.com", "Reached the Inbox", time.Minute)))
	f.put(t, in("g:All", mail("2@example.org", "letters@news.example.com", "Kept out", 2*time.Minute)))
	f.put(t, in("g:Spam", mail("3@example.org", "letters@news.example.com", "Spam", 3*time.Minute)))
	f.put(t, in("g:Trash", mail("4@example.org", "letters@news.example.com", "Trash", 4*time.Minute)))
	f.put(t, in(sentG, mail("5@example.org", me, "Sent", 5*time.Minute)))

	got, err := f.InboxLanding(ctx, f.gmail.ID, t0, t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	var subjects []string
	for _, l := range got {
		subjects = append(subjects, l.Subject)
		if l.ListUnsubscribe == "" {
			t.Errorf("%q: the list headers were not read", l.Subject)
		}
		if want := l.Subject == "Reached the Inbox"; l.InInboxEver != want {
			t.Errorf("%q: InInboxEver = %v, want %v", l.Subject, l.InInboxEver, want)
		}
	}
	slices.Sort(subjects)
	if want := []string{"Kept out", "Reached the Inbox"}; !slices.Equal(subjects, want) {
		t.Errorf("InboxLanding = %v, want %v", subjects, want)
	}

	// Mail first seen before tracking began is not counted.
	if err := f.SetMeta(ctx, MetaInboxSince, t0.Add(time.Hour).Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if got, err := f.InboxLanding(ctx, f.gmail.ID, t0, t0.Add(2*time.Hour)); err != nil || len(got) != 0 {
		t.Errorf("mail recorded before tracking began was counted: %d, %v", len(got), err)
	}

	// A first sync sees older mail for the first time, some already archived by hand: it arrived before
	// tracking began, so it is not counted however late sully first saw it.
	late := in("g:All", mail("6@example.org", "letters@news.example.com", "Archived before sully looked", 30*time.Minute))
	if _, _, err := f.UpsertMessage(ctx, f.gmail.ID, late, "message://%3C6@example.org%3E", t0.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got, err := f.InboxLanding(ctx, f.gmail.ID, t0, t0.Add(4*time.Hour)); err != nil || len(got) != 0 {
		t.Errorf("mail that arrived before tracking began, first seen after, was counted: %+v, %v", got, err)
	}
}

// R-READ-3: per folder of an account, how many messages the index holds and the oldest one's date,
// so the doctor can say whether All Mail or Archive was downloaded at all, and how far back.
func TestFolderSpans(t *testing.T) {
	f := newFixture(t)
	mustFolder(t, f.DB, f.gmail.ID, bridge.Folder{AccountRef: "g", Ref: "g:All", Path: "[Gmail]/All Mail", Role: bridge.RoleAll})
	all := func(m bridge.Message) bridge.Message { m.FolderRef = "g:All"; return m }
	f.put(t, mail("1@example.org", "a@example.org", "Inbox", 48*time.Hour))
	f.put(t, all(mail("2@example.org", "a@example.org", "Old", -30*24*time.Hour)))
	f.put(t, all(mail("3@example.org", "a@example.org", "Newer", time.Hour)))

	spans, err := f.FolderSpans(ctx, f.gmail.ID)
	if err != nil {
		t.Fatal(err)
	}
	byRole := map[string]FolderSpan{}
	for _, s := range spans {
		byRole[s.Role] = s
	}
	if s := byRole[bridge.RoleAll]; s.Count != 2 || !s.Oldest.Equal(t0.Add(-30*24*time.Hour)) {
		t.Errorf("All Mail span = %+v", s)
	}
	if s := byRole[bridge.RoleInbox]; s.Count != 1 || !s.Oldest.Equal(t0.Add(48*time.Hour)) {
		t.Errorf("Inbox span = %+v", s)
	}
	if s, ok := byRole[bridge.RoleYearMonth]; ok && s.Count != 0 {
		t.Errorf("an empty folder should count 0, got %+v", s)
	}
}
