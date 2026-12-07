package applemail

import (
	"testing"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/applemail/applemailtest"
)

// TestMoveWithoutAHeaderInTheIndex: Mail did not record a message's Message-ID in its index, so the
// listing took it from the .emlx file and the ref carries one the index cannot match. The message
// still moves, followed by its own row and its global number, as it did before the move check.
func TestMoveWithoutAHeaderInTheIndex(t *testing.T) {
	var id int64
	f := realFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) {
		id = md.AddMessage(applemailtest.Message{Account: outlook, Mailbox: "Inbox", MessageID: "nohdr@shop.example.com", NoMessageID: true})
	})
	month, err := f.b.EnsureFolder(ctx, outlook, "2026/12")
	if err != nil {
		t.Fatal(err)
	}
	res, err := f.b.Move(ctx, []bridge.MessageRef{outlookRef(f.md, id, "nohdr@shop.example.com")}, month)
	if err != nil || res[0].Err != nil {
		t.Fatalf("a message with no Message-ID in the index: %+v %v", res, err)
	}
	if res[0].NewRef == "" || res[0].NewRef == itoa(id) {
		t.Errorf("NewRef = %q, want the new number Exchange gave it", res[0].NewRef)
	}
}

// TestMoveKeepsTwoCopiesApart: mail to yourself on Exchange is two messages with one Message-ID, one
// in the Inbox and one in Sent Items. Each copy is moved and checked by its own row.
func TestMoveKeepsTwoCopiesApart(t *testing.T) {
	const mid = "self@shop.example.com"
	var inbox, sent int64
	f := realFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) {
		inbox = md.AddMessage(applemailtest.Message{Account: outlook, Mailbox: "Inbox", MessageID: mid})
		sent = md.AddMessage(applemailtest.Message{Account: outlook, Mailbox: "Sent Items", MessageID: mid})
	})
	month, err := f.b.EnsureFolder(ctx, outlook, "2026/12")
	if err != nil {
		t.Fatal(err)
	}
	refIn := outlookRef(f.md, inbox, mid)
	refSent := bridge.MessageRef{AccountRef: outlook, FolderRef: f.md.MailboxURL(outlook, "Sent Items"), Ref: itoa(sent), MessageID: mid}
	res, err := f.b.Move(ctx, []bridge.MessageRef{refIn, refSent}, month)
	if err != nil || res[0].Err != nil || res[1].Err != nil {
		t.Fatalf("filing both copies: %+v %v", res, err)
	}
	if res[0].NewRef == "" || res[1].NewRef == "" || res[0].NewRef == res[1].NewRef {
		t.Fatalf("NewRefs %q and %q: each copy must get its own row", res[0].NewRef, res[1].NewRef)
	}

	// Unfile the Inbox copy only: the other copy stays in the month folder, and that is not "still in
	// the source".
	back := bridge.MessageRef{AccountRef: outlook, FolderRef: month.Ref, Ref: res[0].NewRef, MessageID: mid}
	home := bridge.Folder{AccountRef: outlook, Ref: f.md.MailboxURL(outlook, "Inbox"), Path: "Inbox"}
	got, err := f.b.Move(ctx, []bridge.MessageRef{back}, home)
	if err != nil || got[0].Err != nil || got[0].NewRef == "" {
		t.Fatalf("unfiling one copy: %+v %v", got, err)
	}
	page, err := f.b.Messages(ctx, bridge.ListQuery{FolderRef: month.Ref})
	if err != nil || len(page.Messages) != 1 || page.Messages[0].Ref != res[1].NewRef {
		t.Errorf("the month folder now holds %+v, want only the Sent copy", page.Messages)
	}
}

// TestMoveTwoCopiesInOneFolder: two copies in one folder are two rows, and both are sent to Mail.
func TestMoveTwoCopiesInOneFolder(t *testing.T) {
	const mid = "twice@shop.example.com"
	var a, b int64
	f := realFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) {
		a = md.AddMessage(applemailtest.Message{Account: outlook, Mailbox: "Inbox", MessageID: mid})
		b = md.AddMessage(applemailtest.Message{Account: outlook, Mailbox: "Inbox", MessageID: mid})
	})
	month, err := f.b.EnsureFolder(ctx, outlook, "2026/12")
	if err != nil {
		t.Fatal(err)
	}
	res, err := f.b.Move(ctx, []bridge.MessageRef{outlookRef(f.md, a, mid), outlookRef(f.md, b, mid)}, month)
	if err != nil || res[0].Err != nil || res[1].Err != nil {
		t.Fatalf("%+v %v", res, err)
	}
	if res[0].NewRef == res[1].NewRef {
		t.Errorf("both copies were given row %s", res[0].NewRef)
	}
	if args := moveArgs(t, f.runner.state); len(args[len(args)-1].IDs) != 2 {
		t.Errorf("Mail was asked to move %v, want both rows", args[len(args)-1].IDs)
	}
}
