package store

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
)

// folderOf returns the path and role of the folder the index has a message in.
func folderOf(t *testing.T, f fixture, messageID int64) string {
	t.Helper()
	return one[string](t, f.DB, `SELECT fo.path || '|' || fo.role FROM message m JOIN folder fo ON fo.id = m.folder_id WHERE m.id = ?`, messageID)
}

func TestMessageKey(t *testing.T) {
	for _, tc := range []struct {
		m    bridge.Message
		want string
	}{
		{bridge.Message{MessageID: " <a@example.org> ", Ref: "7"}, "a@example.org"},
		{bridge.Message{MessageID: "a@example.org"}, "a@example.org"},
		{bridge.Message{Ref: "900"}, "noid:900"},
		{bridge.Message{}, ""},
	} {
		if got := MessageKey(tc.m); got != tc.want {
			t.Errorf("MessageKey(%+v) = %q, want %q", tc.m, got, tc.want)
		}
	}
	// It is the key UpsertMessage stores.
	f := newFixture(t)
	withID, noID := mail("k1@example.org", "a@example.org", "With an id", 0), mail("", "a@example.org", "Without", 0)
	noID.Ref = "901"
	for _, m := range []bridge.Message{withID, noID} {
		id := f.put(t, m)
		if got := one[string](t, f.DB, `SELECT message_id_hdr FROM message WHERE id = ?`, id); got != MessageKey(m) {
			t.Errorf("stored key %q, MessageKey says %q", got, MessageKey(m))
		}
	}
}

func TestMarkLeftFolder(t *testing.T) {
	f := newFixture(t)
	inbox, _ := f.FolderByPath(ctx, f.gmail.ID, "INBOX")
	sent, _ := f.FolderByPath(ctx, f.gmail.ID, "[Gmail]/Sent Mail")
	stays := f.put(t, mail("stays@example.org", "a@example.org", "Still in the Inbox", 0))
	dragged := f.put(t, mail("dragged@example.org", "a@example.org", "Dragged to a folder", time.Minute))
	deleted := f.put(t, mail("deleted@example.org", "a@example.org", "Deleted", 2*time.Minute))
	reply := mail("reply@example.com", me, "Re: Still in the Inbox", 3*time.Minute)
	reply.FolderRef = sentG
	inSent := f.put(t, reply)
	work := mail("work@acme.example", "billing@acme.example", "Another account", 0)
	work.AccountRef, work.FolderRef = "o", inboxO
	other := f.putIn(t, f.outlook.ID, work)

	n, err := f.MarkLeftFolder(ctx, f.gmail.ID, inbox.ID, []string{"<stays@example.org>", "never-recorded@example.org"})
	if err != nil || n != 2 {
		t.Fatalf("MarkLeftFolder = %d, %v; want 2", n, err)
	}
	for id, want := range map[int64]string{
		stays:   "INBOX|inbox",
		dragged: ElsewherePath + "|other",
		deleted: ElsewherePath + "|other",
		inSent:  "[Gmail]/Sent Mail|sent", // another folder of the account is not touched
		other:   "Inbox|inbox",            // nor another account
	} {
		if got := folderOf(t, f, id); got != want {
			t.Errorf("message %d is in %q, want %q", id, got, want)
		}
	}
	// Nothing was deleted, and the placeholder is not a folder of the mail client.
	if n := one[int](t, f.DB, `SELECT count(*) FROM message`); n != 5 {
		t.Errorf("%d messages in the index, want 5", n)
	}
	elsewhere, err := f.FolderByPath(ctx, f.gmail.ID, ElsewherePath)
	if err != nil || elsewhere.ClientRef != "" || elsewhere.Role != bridge.RoleOther {
		t.Errorf("placeholder folder = %+v, %v", elsewhere, err)
	}
	// What left is no longer a filing candidate.
	cs, err := f.Candidates(ctx, f.gmail.ID, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := hdrs(cs); !slices.Equal(got, []string{"stays@example.org", "reply@example.com"}) {
		t.Errorf("candidates = %v", got)
	}

	// Asking again changes nothing, and one placeholder serves the account.
	if n, err := f.MarkLeftFolder(ctx, f.gmail.ID, inbox.ID, []string{"stays@example.org"}); err != nil || n != 0 {
		t.Errorf("second MarkLeftFolder = %d, %v; want 0", n, err)
	}
	if n, err := f.MarkLeftFolder(ctx, f.gmail.ID, sent.ID, nil); err != nil || n != 1 {
		t.Errorf("an emptied Sent folder: %d, %v; want 1", n, err)
	}
	if n := one[int](t, f.DB, `SELECT count(*) FROM folder WHERE path = ?`, ElsewherePath); n != 1 {
		t.Errorf("%d placeholder folders, want 1", n)
	}
	// The placeholder itself is never swept.
	if n, err := f.MarkLeftFolder(ctx, f.gmail.ID, elsewhere.ID, nil); err != nil || n != 0 {
		t.Errorf("sweeping the placeholder = %d, %v", n, err)
	}

	// A later sync sees the dragged message in a real folder and puts it right; its history stays.
	firstSeen := one[int64](t, f.DB, `SELECT first_seen_at FROM message WHERE id = ?`, dragged)
	seenAgain := mail("dragged@example.org", "a@example.org", "Dragged to a folder", time.Minute)
	seenAgain.FolderRef, seenAgain.Ref = "g:Receipts", "ref-after-drag"
	id, created, err := f.UpsertMessage(ctx, f.gmail.ID, seenAgain, "", t0.Add(time.Hour))
	if err != nil || created || id != dragged {
		t.Fatalf("UpsertMessage = %d, %v, %v; want the same row", id, created, err)
	}
	if got := folderOf(t, f, dragged); got != "Receipts|other" {
		t.Errorf("after being seen again the message is in %q", got)
	}
	if got := one[int64](t, f.DB, `SELECT first_seen_at FROM message WHERE id = ?`, dragged); got != firstSeen {
		t.Error("being put aside and found again must not reset first_seen_at")
	}

	// A folder of another account is refused rather than swept.
	if _, err := f.MarkLeftFolder(ctx, f.outlook.ID, inbox.ID, nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("a folder of another account: err = %v, want ErrNotFound", err)
	}
	if got := folderOf(t, f, stays); got != "INBOX|inbox" {
		t.Errorf("the refused call moved a message to %q", got)
	}
}

func TestMarkLeftFolderKnowsMailWithoutAMessageID(t *testing.T) {
	f := newFixture(t)
	inbox, _ := f.FolderByPath(ctx, f.gmail.ID, "INBOX")
	noID := mail("", "a@example.org", "No Message-ID", 0)
	noID.Ref = "900"
	kept := f.put(t, noID)
	gone := mail("", "a@example.org", "No Message-ID either", time.Minute)
	gone.Ref = "901"
	left := f.put(t, gone)

	// The client still lists the first one, under the key MessageKey gives.
	if n, err := f.MarkLeftFolder(ctx, f.gmail.ID, inbox.ID, []string{MessageKey(noID)}); err != nil || n != 1 {
		t.Fatalf("MarkLeftFolder = %d, %v; want 1", n, err)
	}
	if got := folderOf(t, f, kept); got != "INBOX|inbox" {
		t.Errorf("listed mail without a Message-ID was put in %q", got)
	}
	if got := folderOf(t, f, left); got != ElsewherePath+"|other" {
		t.Errorf("unlisted mail without a Message-ID is in %q", got)
	}
	// Its client ref changed (the index keeps the key it was first recorded under): still known.
	exec(t, f.DB, `UPDATE message SET client_ref = '955' WHERE id = ?`, kept)
	if n, err := f.MarkLeftFolder(ctx, f.gmail.ID, inbox.ID, []string{"noid:955"}); err != nil || n != 0 {
		t.Errorf("after its ref changed: %d, %v; want 0", n, err)
	}
}

func TestMarkLeftFolderDistrustsAnEmptyListing(t *testing.T) {
	f := newFixture(t)
	inbox, _ := f.FolderByPath(ctx, f.gmail.ID, "INBOX")
	for i := range EmptyListingGuard {
		f.put(t, mail(fmt.Sprintf("g%d@example.org", i), "a@example.org", "Mail", time.Duration(i)*time.Minute))
	}
	last := f.put(t, mail("last@example.org", "a@example.org", "One more", time.Hour))
	inInbox := func() int {
		t.Helper()
		return one[int](t, f.DB, `SELECT count(*) FROM message WHERE folder_id = ?`, inbox.ID)
	}

	// 21 messages in the index and the client lists none: it is still loading. Nothing changes.
	for _, empty := range [][]string{nil, {}, {" ", "<>"}} {
		if n, err := f.MarkLeftFolder(ctx, f.gmail.ID, inbox.ID, empty); err != nil || n != 0 {
			t.Errorf("empty listing %q: %d, %v; want 0", empty, n, err)
		}
	}
	if got := inInbox(); got != EmptyListingGuard+1 {
		t.Fatalf("%d messages left in the Inbox, want all %d", got, EmptyListingGuard+1)
	}
	if n := one[int](t, f.DB, `SELECT count(*) FROM folder WHERE path = ?`, ElsewherePath); n != 0 {
		t.Error("a distrusted listing must not even make the placeholder folder")
	}
	// A listing with something in it is believed, however much is missing.
	if n, err := f.MarkLeftFolder(ctx, f.gmail.ID, inbox.ID, []string{"last@example.org"}); err != nil || n != EmptyListingGuard {
		t.Errorf("a listing of one: %d, %v; want %d put aside", n, err, EmptyListingGuard)
	}
	if got := folderOf(t, f, last); got != "INBOX|inbox" {
		t.Errorf("the listed message is in %q", got)
	}
	// And a small folder that really was emptied is believed too.
	if n, err := f.MarkLeftFolder(ctx, f.gmail.ID, inbox.ID, nil); err != nil || n != 1 || inInbox() != 0 {
		t.Errorf("emptying a folder of one: %d, %v; %d left", n, err, inInbox())
	}
}

// Mail that left its folder is kept, but it is not queued for embedding and counts for nothing in
// sender_stats until a sync finds it in a real folder again.
func TestMailPutAsideIsNotEmbeddedOrCounted(t *testing.T) {
	f := newFixture(t)
	inbox, _ := f.FolderByPath(ctx, f.gmail.ID, "INBOX")
	sent, _ := f.FolderByPath(ctx, f.gmail.ID, "[Gmail]/Sent Mail")
	if err := f.MarkMe(ctx, []string{me}); err != nil {
		t.Fatal(err)
	}
	stays := f.put(t, mail("stays@example.org", "a@example.org", "Still in the Inbox", 0))
	leaves := f.put(t, mail("leaves@example.org", "a@example.org", "Will be deleted", 24*time.Hour))
	f.put(t, mail("gone1@example.org", "gone@example.org", "All of this sender's mail leaves", 0))
	f.put(t, mail("gone2@example.org", "gone@example.org", "This one too", time.Hour))
	reply := mail("reply@example.com", me, "Re: Still in the Inbox", 2*time.Hour)
	reply.FolderRef, reply.InReplyTo, reply.To = sentG, "stays@example.org", []bridge.Address{{Email: "a@example.org"}}
	f.put(t, reply)

	queued := func() []int64 {
		t.Helper()
		jobs, err := f.EmbedQueue(ctx, "test-embed", 0)
		if err != nil {
			t.Fatal(err)
		}
		ids := make([]int64, len(jobs))
		for i, j := range jobs {
			ids[i] = j.MessageID
		}
		slices.Sort(ids)
		return ids
	}
	stats := func() map[string]string {
		t.Helper()
		if err := f.RebuildSenderStats(ctx); err != nil {
			t.Fatal(err)
		}
		rows, err := f.Reader().Query(`SELECT a.email, s.count, s.first_seen, s.last_seen, s.median_gap_days, s.you_replied
			FROM sender_stats s JOIN address a ON a.id = s.address_id ORDER BY a.email`)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		out := map[string]string{}
		for rows.Next() {
			var email string
			var count, replied int
			var first, last int64
			var gap float64
			if err := rows.Scan(&email, &count, &first, &last, &gap, &replied); err != nil {
				t.Fatal(err)
			}
			out[email] = fmt.Sprintf("count %d, %s to %s, every %.0f days, replied %d", count,
				time.Unix(first, 0).UTC().Format("2 Jan 15:04"), time.Unix(last, 0).UTC().Format("2 Jan 15:04"), gap, replied)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}

	if got := queued(); len(got) != 5 {
		t.Fatalf("%d messages wait for a vector, want all 5", len(got))
	}
	if got := stats(); got["a@example.org"] != "count 2, 5 Dec 09:00 to 6 Dec 09:00, every 1 days, replied 1" ||
		got["gone@example.org"] != "count 2, 5 Dec 09:00 to 5 Dec 10:00, every 0 days, replied 0" || len(got) != 3 {
		t.Fatalf("sender_stats before anything left = %v", got)
	}

	// The Inbox now lists one mail only, and the Sent folder was emptied.
	if n, err := f.MarkLeftFolder(ctx, f.gmail.ID, inbox.ID, []string{"stays@example.org"}); err != nil || n != 3 {
		t.Fatalf("MarkLeftFolder(Inbox) = %d, %v; want 3", n, err)
	}
	if n, err := f.MarkLeftFolder(ctx, f.gmail.ID, sent.ID, nil); err != nil || n != 1 {
		t.Fatalf("MarkLeftFolder(Sent) = %d, %v; want 1", n, err)
	}
	if got := queued(); !slices.Equal(got, []int64{stays}) {
		t.Errorf("waiting for a vector: %v, want only the mail that stayed (%d)", got, stays)
	}
	got := stats()
	// One mail of a@ is left; gone@ has none and no row; Dana's own address has none either. The answer
	// Dana wrote still counts as an answer after it left the Sent folder.
	if got["a@example.org"] != "count 1, 5 Dec 09:00 to 5 Dec 09:00, every 0 days, replied 1" || len(got) != 1 {
		t.Errorf("sender_stats after the mail left = %v", got)
	}
	if n := one[int](t, f.DB, `SELECT count(*) FROM message`); n != 5 {
		t.Errorf("%d messages in the index, want all 5 kept", n)
	}

	// A sync finds the deleted mail in a real folder after all: it waits for a vector and counts again.
	seenAgain := mail("leaves@example.org", "a@example.org", "Will be deleted", 24*time.Hour)
	seenAgain.FolderRef = "g:Receipts"
	if _, _, err := f.UpsertMessage(ctx, f.gmail.ID, seenAgain, "", t0); err != nil {
		t.Fatal(err)
	}
	if got := queued(); !slices.Equal(got, []int64{stays, leaves}) {
		t.Errorf("waiting for a vector after it was found again: %v, want %v", got, []int64{stays, leaves})
	}
	if got := stats(); got["a@example.org"] != "count 2, 5 Dec 09:00 to 6 Dec 09:00, every 1 days, replied 1" {
		t.Errorf("sender_stats after it was found again = %v", got)
	}
}
