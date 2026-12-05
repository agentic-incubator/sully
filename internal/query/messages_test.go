package query

import (
	"errors"
	"strings"
	"testing"

	"github.com/agentic-incubator/sully/internal/bridge"
)

func TestMessage(t *testing.T) {
	mb := newMailbox(t)
	e := mb.engine(Options{})

	got, err := e.Message(ctx, mb.id("k3@northwind.example"))
	if err != nil {
		t.Fatal(err)
	}
	first, _ := e.Message(ctx, mb.id("k1@northwind.example"))
	if got.ThreadID == 0 || got.ThreadID != first.ThreadID {
		t.Errorf("thread id %d, want the kitchen thread %d", got.ThreadID, first.ThreadID)
	}
	if got.Account != meGmail || got.Provider != "gmail" || !got.Date.Equal(ago(8*day)) {
		t.Errorf("account %s/%s date %s", got.Account, got.Provider, got.Date)
	}
	if got.From != (Address{Name: "Priya Nair", Email: "priya@northwind.example"}) || len(got.To) != 1 || got.To[0].Email != meGmail {
		t.Errorf("from %+v to %+v", got.From, got.To)
	}
	if got.Subject != "Re: Kitchen remodel quote" || got.Folder != "INBOX" || len(got.Labels) != 1 || got.Labels[0] != "Clients" {
		t.Errorf("subject %q folder %q labels %v", got.Subject, got.Folder, got.Labels)
	}
	if len(got.Attachments) != 1 || got.Attachments[0] != (AttachmentInfo{Filename: "quote-v2.pdf", MIMEType: "application/pdf", Size: 240_000}) {
		t.Errorf("attachments %+v", got.Attachments)
	}
	if !got.Seen || got.Flagged || got.Bulk {
		t.Errorf("seen=%v flagged=%v bulk=%v", got.Seen, got.Flagged, got.Bulk)
	}
	if got.ClientLink != "message://%3Ck3@northwind.example%3E" || !strings.HasPrefix(got.WebLink, "https://mail.google.com/mail/u/0/#search/rfc822msgid%3A") {
		t.Errorf("links %q %q", got.ClientLink, got.WebLink)
	}
	assertMetadataOnly(t, "Message", got)

	// Inline images are not attachments a person would look for.
	vat, _ := e.Message(ctx, mb.id("v1@fabrikam.example"))
	if len(vat.Attachments) != 1 || vat.Attachments[0].Filename != "vat-return-q3.pdf" || !vat.Flagged {
		t.Errorf("v1: attachments %+v flagged %v", vat.Attachments, vat.Flagged)
	}
	// Copied recipients are kept apart from direct ones.
	agenda, _ := e.Message(ctx, mb.id("m1@acme.example"))
	if len(agenda.To) != 1 || agenda.To[0].Email != sam.Email || len(agenda.Cc) != 1 || agenda.Cc[0].Email != meWork {
		t.Errorf("m1: to %+v cc %+v", agenda.To, agenda.Cc)
	}
	// List and automated mail is marked.
	for id, want := range map[string]bool{"digest00@godigest.example": true, "f1@contoso-air.example": true, "h1@tailspin-hotels.example": true,
		"sh1@fabrikam.example": false, "s1@acme.example": false} {
		m, err := e.Message(ctx, mb.id(id))
		if err != nil || m.Bulk != want {
			t.Errorf("%s: bulk=%v (%v), want %v", id, m.Bulk, err, want)
		}
	}
	// A message with nobody in To still has lists, not nulls.
	empty := mb.put(msg{account: "g", folder: "INBOX", id: "bare@example.org", from: bridge.Address{Email: "bare@example.org"}, subject: "Bare", at: ago(day)})
	bare, err := e.Message(ctx, empty)
	if err != nil || bare.To == nil || bare.Labels == nil || bare.Attachments == nil {
		t.Errorf("bare message: %+v, %v", bare, err)
	}

	for name, id := range map[string]int64{"unknown": 999_999, "account turned off": mb.id("x1@litware.example")} {
		if _, err := e.Message(ctx, id); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: want ErrNotFound, got %v", name, err)
		}
		if _, err := e.Ref(ctx, id); !errors.Is(err, ErrNotFound) {
			t.Errorf("Ref %s: want ErrNotFound, got %v", name, err)
		}
	}
}

func TestRef(t *testing.T) {
	mb := newMailbox(t)
	e := mb.engine(Options{})

	got, err := e.Ref(ctx, mb.id("k5@northwind.example"))
	want := bridge.MessageRef{AccountRef: "g", FolderRef: "g:INBOX", Ref: "ref-k5@northwind.example", MessageID: "k5@northwind.example"}
	if err != nil || got != want {
		t.Errorf("Ref = %+v, %v; want %+v", got, err, want)
	}
	// A filed message is found where it is now.
	got, err = e.Ref(ctx, mb.id("f1@contoso-air.example"))
	want = bridge.MessageRef{AccountRef: "g", FolderRef: "g:2026/12", Ref: "moved-f1@contoso-air.example", MessageID: "f1@contoso-air.example"}
	if err != nil || got != want {
		t.Errorf("Ref of a filed message = %+v, %v; want %+v", got, err, want)
	}
	// Mail with no Message-ID is known by the client's own id alone.
	id, _, err := mb.db.UpsertMessage(ctx, mb.accounts["o"].ID, bridge.Message{
		AccountRef: "o", FolderRef: "o:Inbox", Ref: "client-77", Subject: "No id", Date: ago(day), From: sam,
	}, "", fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	got, err = e.Ref(ctx, id)
	want = bridge.MessageRef{AccountRef: "o", FolderRef: "o:Inbox", Ref: "client-77"}
	if err != nil || got != want {
		t.Errorf("Ref of a message without Message-ID = %+v, %v; want %+v", got, err, want)
	}
}

func TestThread(t *testing.T) {
	mb := newMailbox(t)
	e := mb.engine(Options{})
	first, err := e.Message(ctx, mb.id("k1@northwind.example"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := e.Thread(ctx, first.ThreadID)
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, m := range got {
		ids = append(ids, m.ID)
	}
	want := []int64{mb.id("k1@northwind.example"), mb.id("k2@example.com"), mb.id("k3@northwind.example"), mb.id("k4@example.com"), mb.id("k5@northwind.example")}
	if len(ids) != len(want) {
		t.Fatalf("thread has %d messages, want 5: %q", len(ids), subjects(got))
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Errorf("position %d is message %d, want %d (oldest first)", i, ids[i], want[i])
		}
	}
	// Both sides of the conversation, from two folders.
	if got[0].Folder != "INBOX" || got[1].Folder != "[Gmail]/Sent Mail" || got[1].From.Email != meGmail {
		t.Errorf("folders %q, %q", got[0].Folder, got[1].Folder)
	}
	assertMetadataOnly(t, "Thread", got)

	if _, err := e.Thread(ctx, 999_999); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown thread: want ErrNotFound, got %v", err)
	}
	hidden := mb.id("x1@litware.example")
	var hiddenThread int64
	if err := mb.db.Reader().QueryRow(`SELECT thread_id FROM message WHERE id = ?`, hidden).Scan(&hiddenThread); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Thread(ctx, hiddenThread); !errors.Is(err, ErrNotFound) {
		t.Errorf("thread of an account that is turned off: want ErrNotFound, got %v", err)
	}
}

func TestSimilar(t *testing.T) {
	mb := newMailbox(t)
	e := mb.engine(Options{})

	got, err := e.Similar(ctx, mb.id("k1@northwind.example"), 4)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 {
		t.Fatalf("got %d, want the 4 other kitchen messages: %q", len(got), subjects(got))
	}
	for i, m := range got {
		if m.ID == mb.id("k1@northwind.example") {
			t.Error("a message is not similar to itself")
		}
		if !strings.Contains(m.Subject, "Kitchen remodel quote") || m.Score < 0.99 {
			t.Errorf("unexpected neighbour %q with score %v", m.Subject, m.Score)
		}
		if i > 0 && m.Score > got[i-1].Score {
			t.Error("neighbours are not closest first")
		}
	}
	assertMetadataOnly(t, "Similar", got)

	// The nearest mail of the tax thread is the tax thread, never the account that is turned off.
	tax, err := e.Similar(ctx, mb.id("v1@fabrikam.example"), 10)
	if err != nil {
		t.Fatal(err)
	}
	for i, m := range tax {
		if m.ID == mb.id("x1@litware.example") {
			t.Error("Similar returned mail of an account that is turned off")
		}
		if i < 3 && !strings.Contains(m.Subject, "Q3 VAT return") {
			t.Errorf("neighbour %d of the VAT mail is %q", i, m.Subject)
		}
	}
	if len(tax) != 10 {
		t.Errorf("got %d neighbours, want 10", len(tax))
	}

	if _, err := e.Similar(ctx, mb.id("status000@contoso.example"), 5); !errors.Is(err, ErrNoEmbedding) {
		t.Errorf("a message with no vector: want ErrNoEmbedding, got %v", err)
	}
	if _, err := e.Similar(ctx, 999_999, 5); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown message: want ErrNotFound, got %v", err)
	}
	if _, err := e.Similar(ctx, mb.id("x1@litware.example"), 5); !errors.Is(err, ErrNotFound) {
		t.Errorf("account turned off: want ErrNotFound, got %v", err)
	}
}
