package syncer

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/store"
)

var inboxAndSent = []string{bridge.RoleInbox, bridge.RoleSent}

// where returns the folder path and role the index has a message in.
func where(t *testing.T, db *store.DB, messageID string) string {
	t.Helper()
	return one[string](t, db, `SELECT f.path || '|' || f.role FROM message m JOIN folder f ON f.id = m.folder_id WHERE m.message_id_hdr = ?`, messageID)
}

// candidates returns the Message-IDs the index has in an account's Inbox and Sent, oldest first,
// leaving out mail an old (0.1.1) filing still holds in a month folder.
func candidates(t *testing.T, db *store.DB, email string) []string {
	t.Helper()
	return inboxAndSentMail(t, db, account(t, db, email).ID, false)
}

// inboxAndSentMail is candidates for one account, or every account (0), unread mail only or all.
func inboxAndSentMail(t *testing.T, db *store.DB, accountID int64, unreadOnly bool) []string {
	t.Helper()
	unread := 0
	if unreadOnly {
		unread = 1
	}
	rows, err := db.Reader().Query(`SELECT m.message_id_hdr FROM message m
		JOIN folder f ON f.id = m.folder_id
		JOIN account a ON a.id = m.account_id
		WHERE a.enabled = 1 AND (? = 0 OR a.id = ?) AND f.role IN ('inbox', 'sent') AND (? = 0 OR m.seen = 0)
		  AND NOT EXISTS (SELECT 1 FROM filing_log l WHERE l.message_id = m.id AND l.confirmed_at > 0 AND l.undone_at = 0)
		ORDER BY m.received_at, m.id`, accountID, accountID, unread)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		out = append(out, strings.Trim(id, "<>"))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// A cursor only ever reports new mail. That the person has read a message since is learned by
// listing the Inbox again, which is what `keep_unread` ("file only after you've read it") depends on.
func TestRefreshPicksUpReadAndStarredMail(t *testing.T) {
	w := newWorld(t)
	w.deliver("g", "INBOX", "r1@example.org", "sam@northwind.example", "Read later", 1)
	w.deliver("g", "INBOX", "r2@example.org", "sam@northwind.example", "Still unread", 2)
	w.deliver("o", "INBOX", "r3@example.org", "billing@acme.example", "Other account", 3)
	if got, want := w.run(t, Options{Refresh: inboxAndSent}), (Result{Accounts: 2, Folders: 4, Seen: 3, New: 3, Refreshed: 3}); got != want {
		t.Fatalf("first run = %+v, want %+v", got, want)
	}
	cursor := account(t, w.db, gmailAddr).SyncCursor
	unread := func() []string {
		t.Helper()
		return inboxAndSentMail(t, w.db, 0, true)
	}

	// The person reads one message. Nothing new arrived, so a run by cursor alone learns nothing.
	if !w.client.MarkRead("r1@example.org") {
		t.Fatal("the made-up client lost the message")
	}
	if got, want := w.run(t, Options{}), (Result{Accounts: 2, Folders: 4}); got != want {
		t.Errorf("run by cursor = %+v, want %+v", got, want)
	}
	if got := unread(); !slices.Equal(got, []string{"r1@example.org", "r2@example.org", "r3@example.org"}) {
		t.Fatalf("without a refresh the index should still think all three unread, got %v", got)
	}

	// With a refresh the flag is picked up. Mail the index already had is not counted as seen or new.
	if got, want := w.run(t, Options{Refresh: inboxAndSent}), (Result{Accounts: 2, Folders: 4, Refreshed: 3}); got != want {
		t.Errorf("refresh run = %+v, want %+v", got, want)
	}
	if got := unread(); !slices.Equal(got, []string{"r2@example.org", "r3@example.org"}) {
		t.Errorf("after the refresh the unread candidates are %v", got)
	}
	if got := account(t, w.db, gmailAddr).SyncCursor; got != cursor || got == "" {
		t.Errorf("the refresh moved the saved cursor from %q to %q", cursor, got)
	}
	if n := one[int](t, w.db, `SELECT count(*) FROM message`); n != 3 {
		t.Errorf("%d messages after the refresh, want 3", n)
	}
	if n := one[int](t, w.db, `SELECT count(*) FROM message WHERE first_seen_at <> ?`, t0.Unix()); n != 0 {
		t.Error("a refresh must not change when sully first saw a message")
	}
	// Reading only ever reads: since 0.2.0 no bridge has a way to change mail (TestTheBridgeOnlyReads).
}

func TestRefreshNoticesMailThePersonMovedOrDeleted(t *testing.T) {
	w := newWorld(t)
	for i := range 5 {
		w.deliver("g", "INBOX", fmt.Sprintf("m%d@example.org", i), "sam@northwind.example", fmt.Sprintf("Message %d", i), i)
	}
	w.deliver("g", "[Gmail]/Sent Mail", "s1@example.com", gmailAddr, "Sent", 6)
	w.deliver("g", "Receipts", "elsewhere@example.org", "billing@acme.example", "Filed by hand long ago", 7)
	w.run(t, Options{})
	cursor := account(t, w.db, gmailAddr).SyncCursor

	// The person drags one message to a folder and deletes another. Neither is "new mail".
	w.client.MoveByHand("m1@example.org", "Receipts")
	w.client.Remove("m3@example.org")
	if got, want := w.run(t, Options{}), (Result{Accounts: 2, Folders: 5}); got != want {
		t.Errorf("run by cursor = %+v, want %+v", got, want)
	}
	if got := candidates(t, w.db, gmailAddr); len(got) != 6 {
		t.Fatalf("without a refresh the index should still offer all six, got %v", got)
	}

	// A refresh in small pages: what is still there stays, what left is put aside, nothing is deleted.
	got := w.run(t, Options{Refresh: inboxAndSent, PageSize: 2})
	if want := (Result{Accounts: 2, Folders: 5, Refreshed: 4, Left: 2}); got != want {
		t.Errorf("refresh run = %+v, want %+v", got, want)
	}
	if got := candidates(t, w.db, gmailAddr); !slices.Equal(got, []string{"m0@example.org", "m2@example.org", "m4@example.org", "s1@example.com"}) {
		t.Errorf("candidates after the refresh = %v", got)
	}
	for id, want := range map[string]string{
		"m1@example.org":        store.ElsewherePath + "|other", // sully does not guess where it went
		"m3@example.org":        store.ElsewherePath + "|other",
		"m0@example.org":        "INBOX|inbox",
		"elsewhere@example.org": "Receipts|other", // a folder that is not refreshed is not touched
	} {
		if got := where(t, w.db, id); got != want {
			t.Errorf("%s is in %q, want %q", id, got, want)
		}
	}
	if n := one[int](t, w.db, `SELECT count(*) FROM message`); n != 7 {
		t.Errorf("%d messages in the index, want all 7 kept", n)
	}
	if got := account(t, w.db, gmailAddr).SyncCursor; got != cursor {
		t.Errorf("the refresh moved the saved cursor from %q to %q", cursor, got)
	}
	// A second refresh has nothing more to put aside.
	if got, want := w.run(t, Options{Refresh: inboxAndSent}), (Result{Accounts: 2, Folders: 5, Refreshed: 4}); got != want {
		t.Errorf("second refresh = %+v, want %+v", got, want)
	}

	// A later sync that sees the dragged message in its real folder puts it right.
	w.run(t, Options{Full: true})
	if got := where(t, w.db, "m1@example.org"); got != "Receipts|other" {
		t.Errorf("after a full read the dragged message is in %q", got)
	}
	// And when the person drags it back into the Inbox, a refresh alone finds it there again.
	w.client.MoveByHand("m1@example.org", "INBOX")
	w.run(t, Options{Refresh: inboxAndSent})
	if got := where(t, w.db, "m1@example.org"); got != "INBOX|inbox" {
		t.Errorf("dragged back, the message is in %q", got)
	}
	if got := candidates(t, w.db, gmailAddr); !slices.Contains(got, "m1@example.org") {
		t.Errorf("dragged back, the message should be a candidate again: %v", got)
	}
}

func TestRefreshOnlyTheRolesAsked(t *testing.T) {
	w := newWorld(t)
	w.deliver("g", "INBOX", "i1@example.org", "sam@northwind.example", "Inbox", 1)
	w.deliver("g", "[Gmail]/Sent Mail", "s1@example.com", gmailAddr, "Sent", 2)
	w.run(t, Options{})
	w.client.Remove("i1@example.org")
	w.client.Remove("s1@example.com")
	if got, want := w.run(t, Options{Refresh: []string{bridge.RoleSent}, Accounts: []string{gmailAddr}}), (Result{Accounts: 1, Folders: 2, Left: 1}); got != want {
		t.Errorf("run = %+v, want %+v", got, want)
	}
	if got := candidates(t, w.db, gmailAddr); !slices.Equal(got, []string{"i1@example.org"}) {
		t.Errorf("only Sent was refreshed, so the Inbox message should still be offered: %v", got)
	}
}

// loading is a mail client that lists nothing when asked for one folder, as one that has only just
// been opened and has not loaded its mailboxes yet.
type loading struct{ bridge.Source }

func (l loading) Messages(ctx context.Context, q bridge.ListQuery) (bridge.Page, error) {
	if q.FolderRef != "" {
		return bridge.Page{Next: q.Cursor, Done: true}, nil
	}
	return l.Source.Messages(ctx, q)
}

func TestRefreshDistrustsAnEmptyListing(t *testing.T) {
	w := newWorld(t)
	for i := range store.EmptyListingGuard + 1 {
		w.deliver("g", "INBOX", fmt.Sprintf("g%d@example.org", i), "sam@northwind.example", "Mail", i)
	}
	w.deliver("o", "INBOX", "o1@example.org", "billing@acme.example", "A small Inbox", 1)
	w.run(t, Options{})

	res, err := Run(ctx, loading{w.client}, w.db, Options{Refresh: inboxAndSent})
	if err != nil {
		t.Fatal(err)
	}
	// The big Inbox is left as it is. The Inbox of one message is small enough to believe it was emptied.
	if want := (Result{Accounts: 2, Folders: 4, Left: 1}); res != want {
		t.Errorf("run = %+v, want %+v", res, want)
	}
	if got := candidates(t, w.db, gmailAddr); len(got) != store.EmptyListingGuard+1 {
		t.Errorf("%d candidates left in the big Inbox, want all %d", len(got), store.EmptyListingGuard+1)
	}
	if got := where(t, w.db, "g0@example.org"); got != "INBOX|inbox" {
		t.Errorf("a message of the big Inbox is in %q", got)
	}
	// Once the client has loaded, the same refresh finds everything still there.
	if got, want := w.run(t, Options{Refresh: inboxAndSent}), (Result{Accounts: 2, Folders: 4, Refreshed: store.EmptyListingGuard + 2}); got != want {
		t.Errorf("after loading = %+v, want %+v", got, want)
	}
	if got := where(t, w.db, "o1@example.org"); got != "INBOX|inbox" {
		t.Errorf("the small Inbox's message was not put right: %q", got)
	}
}

// halfList is a mail client whose listing of one folder breaks after the first page.
type halfList struct {
	bridge.Source
	err error
}

func (h halfList) Messages(ctx context.Context, q bridge.ListQuery) (bridge.Page, error) {
	if q.FolderRef != "" && q.Cursor != "" {
		return bridge.Page{}, h.err
	}
	return h.Source.Messages(ctx, q)
}

func TestRefreshNeedsTheWholeListing(t *testing.T) {
	w := newWorld(t)
	for i := range 4 {
		w.deliver("g", "INBOX", fmt.Sprintf("h%d@example.org", i), "sam@northwind.example", "Mail", i)
	}
	w.run(t, Options{})
	w.client.Remove("h0@example.org")

	res, err := Run(ctx, halfList{w.client, bridge.ErrPermission}, w.db, Options{Refresh: inboxAndSent, PageSize: 2, Accounts: []string{gmailAddr}})
	if !errors.Is(err, bridge.ErrPermission) {
		t.Fatalf("err = %v, want the listing's error", err)
	}
	// Half a list proves nothing: no message is put aside, not even the one that really is gone.
	if res.Left != 0 || res.Accounts != 0 {
		t.Errorf("run = %+v", res)
	}
	if got := candidates(t, w.db, gmailAddr); len(got) != 4 {
		t.Errorf("%d candidates after a broken listing, want all 4 untouched", len(got))
	}

	// A stuck listing is an error too, not an endless loop and not a reason to put mail aside.
	_, err = Run(ctx, stuckFolder{w.client}, w.db, Options{Refresh: inboxAndSent, Accounts: []string{gmailAddr}})
	if err == nil || len(candidates(t, w.db, gmailAddr)) != 4 {
		t.Errorf("stuck listing: err = %v, candidates = %v", err, candidates(t, w.db, gmailAddr))
	}

	// A run that is stopped during the refresh puts nothing aside either.
	stopCtx, stop := context.WithCancel(ctx)
	defer stop()
	_, err = Run(stopCtx, stopping{w.client, stop}, w.db, Options{Refresh: inboxAndSent, PageSize: 2, Accounts: []string{gmailAddr}})
	if !errors.Is(err, context.Canceled) || len(candidates(t, w.db, gmailAddr)) != 4 {
		t.Errorf("stopped refresh: err = %v, candidates = %v", err, candidates(t, w.db, gmailAddr))
	}
}

// stuckFolder keeps saying a folder has more mail without ever moving its cursor.
type stuckFolder struct{ bridge.Source }

func (s stuckFolder) Messages(ctx context.Context, q bridge.ListQuery) (bridge.Page, error) {
	if q.FolderRef != "" {
		return bridge.Page{Next: q.Cursor, Done: false}, nil
	}
	return s.Source.Messages(ctx, q)
}

// stopping cancels the run when the first page of a folder's listing has been read.
type stopping struct {
	bridge.Source
	stop context.CancelFunc
}

func (s stopping) Messages(ctx context.Context, q bridge.ListQuery) (bridge.Page, error) {
	page, err := s.Source.Messages(ctx, q)
	if q.FolderRef != "" {
		s.stop()
	}
	return page, err
}
