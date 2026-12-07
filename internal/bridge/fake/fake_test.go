package fake

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/agentic-incubator/sully/internal/bridge"
)

func roleOf(t *testing.T, c *Client, accountRef, path string) string {
	t.Helper()
	folders, err := c.Folders(context.Background(), accountRef)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range folders {
		if f.Path == path {
			return f.Role
		}
	}
	t.Fatalf("no folder %q", path)
	return ""
}

func TestEnsureFolderStampsOnlyNewMonthFolders(t *testing.T) {
	ctx := context.Background()
	c := New("")
	c.AddAccount("g", bridge.ProviderGmail, "dana@example.com")
	c.Deliver("g", "Receipts", bridge.Message{MessageID: "r1@example.org"}, "")

	cases := []struct {
		path, want string
	}{
		{"INBOX", bridge.RoleInbox},             // moving mail back must never re-label the Inbox
		{"[Gmail]/Sent Mail", bridge.RoleSent},  // nor Sent
		{"Receipts", bridge.RoleOther},          // an existing folder keeps its role
		{"2026/12", bridge.RoleYearMonth},       // a new month folder
		{"2026/12 Dec", bridge.RoleYearMonth},   // another naming pattern
		{"2026/December", bridge.RoleYearMonth}, // and another
		{"Projects/Kitchen", bridge.RoleOther},  // new, but not a month folder
		{"2025", bridge.RoleOther},              // a year alone is not a month folder
	}
	for _, tc := range cases {
		f, err := c.EnsureFolder(ctx, "g", tc.path)
		if err != nil {
			t.Fatalf("EnsureFolder(%q): %v", tc.path, err)
		}
		if f.Role != tc.want || roleOf(t, c, "g", tc.path) != tc.want {
			t.Errorf("EnsureFolder(%q) returned role %q and lists %q, want %q", tc.path, f.Role, roleOf(t, c, "g", tc.path), tc.want)
		}
	}
	// Asking again changes nothing.
	if f, _ := c.EnsureFolder(ctx, "g", "2026/12"); f.Role != bridge.RoleYearMonth {
		t.Errorf("second ensure of 2026/12 returned role %q", f.Role)
	}
	// The year level made on the way to a month folder is an ordinary folder.
	if got := roleOf(t, c, "g", "2026"); got != bridge.RoleOther {
		t.Errorf("the year level is a %q folder, want other", got)
	}
	// A folder that was there before sully is never re-labelled, even when its name looks like a month.
	c.Deliver("g", "2019/06", bridge.Message{MessageID: "old@example.org"}, "")
	if f, _ := c.EnsureFolder(ctx, "g", "2019/06"); f.Role != bridge.RoleOther {
		t.Errorf("an existing folder was re-labelled %q", f.Role)
	}
}

func TestMoveCallsCountsRequestsNotMessages(t *testing.T) {
	ctx := context.Background()
	c := New("")
	c.AddAccount("o", bridge.ProviderOutlook, "dana@example.org")
	var refs []bridge.MessageRef
	for range 3 {
		refs = append(refs, bridge.RefOf(c.Deliver("o", "INBOX", bridge.Message{}, "")))
	}
	month, err := c.EnsureFolder(ctx, "o", "2026/12")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Move(ctx, refs[:2], month); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Move(ctx, refs[2:], month); err != nil {
		t.Fatal(err)
	}
	if c.MoveCalls != 2 {
		t.Errorf("MoveCalls = %d, want 2 (one per request)", c.MoveCalls)
	}
	if len(c.Calls) != 4 { // one ensure, three per-message move entries
		t.Errorf("Calls = %v, want one ensure and three moves", c.Calls)
	}
	c.Down = true
	if _, err := c.Move(ctx, refs, month); err == nil {
		t.Fatal("a closed client must refuse")
	}
	if c.MoveCalls != 2 {
		t.Errorf("a request the closed client refused was counted: MoveCalls = %d", c.MoveCalls)
	}
}

// TestMoveRenumbersLikeExchange: a moved message gets a new ref, as on Exchange. Its old ref alone no
// longer finds it; with its Message-ID it is still found, as the Apple Mail bridge finds it.
func TestMoveRenumbersLikeExchange(t *testing.T) {
	ctx := context.Background()
	c := New("")
	c.AddAccount("o", bridge.ProviderOutlook, "dana@example.org")
	m := c.Deliver("o", "INBOX", bridge.Message{MessageID: "r1@example.org"}, "")
	month, _ := c.EnsureFolder(ctx, "o", "2026/12")

	byRef := bridge.MessageRef{AccountRef: "o", FolderRef: m.FolderRef, Ref: m.Ref} // no Message-ID
	res, err := c.Move(ctx, []bridge.MessageRef{byRef}, month)
	if err != nil || res[0].Err != nil {
		t.Fatalf("a message found by its ref alone: %+v %v", res, err)
	}
	if res[0].NewRef == "" || res[0].NewRef == m.Ref {
		t.Fatalf("NewRef = %q, want a new ref (was %q)", res[0].NewRef, m.Ref)
	}
	inbox := bridge.Folder{AccountRef: "o", Ref: "o:INBOX", Path: "INBOX"}
	stale := bridge.MessageRef{AccountRef: "o", FolderRef: month.Ref, Ref: m.Ref}
	if res, _ := c.Move(ctx, []bridge.MessageRef{stale}, inbox); !errors.Is(res[0].Err, bridge.ErrNotFound) {
		t.Errorf("the old ref alone still found the message: %+v", res[0])
	}
	stale.MessageID = m.MessageID
	if res, _ := c.Move(ctx, []bridge.MessageRef{stale}, inbox); res[0].Err != nil || c.Where(m.MessageID) != "INBOX" {
		t.Errorf("the old ref with the Message-ID: %+v, message in %q", res[0], c.Where(m.MessageID))
	}
}

// TestGmailHabitKeepsTheSource: with HabitKeepsSource a move only adds the destination label. The
// message stays where it was, and Move says so instead of reporting a move.
func TestGmailHabitKeepsTheSource(t *testing.T) {
	ctx := context.Background()
	c := New("")
	c.AddAccount("g", bridge.ProviderGmail, "dana@example.com")
	c.Habits = map[string]string{"g": HabitKeepsSource}
	m := c.Deliver("g", "INBOX", bridge.Message{MessageID: "g1@example.org"}, "")
	month, _ := c.EnsureFolder(ctx, "g", "2026/12")

	res, err := c.Move(ctx, []bridge.MessageRef{bridge.RefOf(m)}, month)
	if err != nil {
		t.Fatal(err)
	}
	if !errors.Is(res[0].Err, bridge.ErrCopiedNotMoved) || !strings.Contains(res[0].Err.Error(), `labelled "2026/12" but still in the Inbox`) {
		t.Errorf("a Gmail move that only labels: %v", res[0].Err)
	}
	if res[0].NewRef != "" || c.Where(m.MessageID) != "INBOX" {
		t.Errorf("NewRef %q, message in %q: it must stay in the Inbox", res[0].NewRef, c.Where(m.MessageID))
	}
	page, _ := c.Messages(ctx, bridge.ListQuery{AccountRef: "g"})
	if len(page.Messages) != 1 || !slices.Contains(page.Messages[0].Labels, "2026/12") || page.Messages[0].Ref != m.Ref {
		t.Errorf("listing after the move: %+v", page.Messages)
	}
}

func TestThePersonsOwnChangesAreNotCalls(t *testing.T) {
	ctx := context.Background()
	c := New("")
	c.AddAccount("g", bridge.ProviderGmail, "dana@example.com")
	c.Deliver("g", "INBOX", bridge.Message{MessageID: "a@example.org"}, "")
	if !c.MarkRead("a@example.org") || c.MarkRead("nobody@example.org") {
		t.Error("MarkRead should report whether the client has the message")
	}
	if !c.MoveByHand("a@example.org", "Receipts") || c.MoveByHand("nobody@example.org", "Receipts") {
		t.Error("MoveByHand should report whether the client has the message")
	}
	if !c.Remove("a@example.org") || c.Remove("a@example.org") {
		t.Error("Remove should report whether the client had the message")
	}
	m := c.Deliver("g", "INBOX", bridge.Message{MessageID: "b@example.org"}, "")
	c.MarkRead("b@example.org")
	c.MoveByHand("b@example.org", "Receipts")
	if len(c.Calls) != 0 || c.MoveCalls != 0 {
		t.Errorf("what the person does is not something sully asked for: %v, %d", c.Calls, c.MoveCalls)
	}
	page, err := c.Messages(ctx, bridge.ListQuery{AccountRef: "g"})
	if err != nil || len(page.Messages) != 1 {
		t.Fatalf("Messages = %+v, %v", page, err)
	}
	got := page.Messages[0]
	if !got.Seen || got.FolderRef != "g:Receipts" || got.Ref == m.Ref || c.Where("b@example.org") != "Receipts" {
		t.Errorf("message after the person read and moved it = %+v", got)
	}
}
