package applemail

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/applemail/applemailtest"
)

const outlook = applemailtest.OutlookAccount

// realFixture is a fixture whose made-up Mail treats moves as the real one did on a Mac.
func realFixture(t *testing.T, variant string, fill func(md *applemailtest.MailDir)) *fixture {
	t.Helper()
	f := newFixture(t, variant, fill)
	applemailtest.RealHabits(f.runner.state)
	return f
}

func outlookRef(md *applemailtest.MailDir, id int64, messageID string) bridge.MessageRef {
	return bridge.MessageRef{AccountRef: outlook, FolderRef: md.MailboxURL(outlook, "Inbox"), Ref: itoa(id), MessageID: messageID}
}

// TestMoveFindsAnExchangeMessageUnderItsNewNumber: Exchange gives a moved message a new number and
// Mail does not say which. The move must report it, and moving the message back with the old number
// (what the filing log keeps) must still find it by its Message-ID.
func TestMoveFindsAnExchangeMessageUnderItsNewNumber(t *testing.T) {
	for _, variant := range []string{applemailtest.VariantMacOS26, applemailtest.VariantMacOS15} {
		t.Run(variant, func(t *testing.T) {
			var id int64
			f := realFixture(t, variant, func(md *applemailtest.MailDir) {
				id = md.AddMessage(applemailtest.Message{Account: outlook, Mailbox: "Inbox", MessageID: "order-77@shop.example.com", Subject: "Order 77"})
			})
			month, err := f.b.EnsureFolder(ctx, outlook, "2026/12")
			if err != nil {
				t.Fatal(err)
			}
			ref := outlookRef(f.md, id, "order-77@shop.example.com")
			res, err := f.b.Move(ctx, []bridge.MessageRef{ref}, month)
			if err != nil || len(res) != 1 {
				t.Fatalf("Move: %v %v", res, err)
			}
			if res[0].Err != nil {
				t.Fatalf("the move failed: %v", res[0].Err)
			}
			if res[0].NewRef == "" || res[0].NewRef == ref.Ref {
				t.Fatalf("NewRef = %q, want the new number Exchange gave the message (old %s)", res[0].NewRef, ref.Ref)
			}
			newNumber := res[0].NewRef
			page, err := f.b.Messages(ctx, bridge.ListQuery{FolderRef: month.Ref})
			if err != nil || len(page.Messages) != 1 || page.Messages[0].Ref != res[0].NewRef {
				t.Fatalf("listing 2026/12: %+v %v, want the message under %s", page.Messages, err, res[0].NewRef)
			}

			// Undo with the number from before the move, as `sully unfile` does from the filing log. The
			// older layout keeps no Message-ID header in the index, so there only the new number works.
			back := bridge.MessageRef{AccountRef: outlook, FolderRef: month.Ref, Ref: ref.Ref, MessageID: ref.MessageID}
			if variant == applemailtest.VariantMacOS15 {
				back.Ref = res[0].NewRef
			}
			inbox := bridge.Folder{AccountRef: outlook, Ref: f.md.MailboxURL(outlook, "Inbox"), Path: "Inbox"}
			res, err = f.b.Move(ctx, []bridge.MessageRef{back}, inbox)
			if err != nil || res[0].Err != nil {
				t.Fatalf("moving back with the old number: %v %v", res, err)
			}
			if res[0].NewRef == "" {
				t.Error("moving back gave no new number")
			}
			args := moveArgs(t, f.runner.state)
			if got := args[len(args)-1].IDs; len(got) != 1 || itoa(got[0]) != newNumber {
				t.Errorf("Mail was asked to move %v; it must be the message's current number, not the stale %s", got, ref.Ref)
			}
		})
	}
}

// TestMoveFindsAMessageByMessageIDAlone: a filing log entry with no number at all still moves.
func TestMoveFindsAMessageByMessageIDAlone(t *testing.T) {
	var id int64
	f := realFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) {
		id = md.AddMessage(applemailtest.Message{Account: outlook, Mailbox: "Inbox", MessageID: "a1@shop.example.com"})
	})
	ref := outlookRef(f.md, id, "a1@shop.example.com")
	ref.Ref = ""
	res, err := f.b.Move(ctx, []bridge.MessageRef{ref}, bridge.Folder{AccountRef: outlook, Path: "Archive"})
	if err != nil || res[0].Err != nil || res[0].NewRef == "" {
		t.Fatalf("%+v %v", res, err)
	}
	ref.FolderRef = f.md.MailboxURL(outlook, "Archive")
	// Gone from the index altogether: said plainly, and Mail is not asked.
	f.md.Exec(`DELETE FROM messages`)
	runs := f.runner.calls(scripts.Move)
	res, err = f.b.Move(ctx, []bridge.MessageRef{ref}, bridge.Folder{AccountRef: outlook, Path: "Inbox"})
	if err != nil || !errors.Is(res[0].Err, bridge.ErrNotFound) {
		t.Fatalf("a message Mail no longer has: %+v %v", res, err)
	}
	if f.runner.calls(scripts.Move) != runs {
		t.Error("Mail was asked to move a message its index no longer has")
	}
}

// TestMoveIsCheckedInTheIndex: Mail answering "done" is not enough. When the index never shows the
// message leaving the source, the move fails, after a bounded number of checks.
func TestMoveIsCheckedInTheIndex(t *testing.T) {
	var ids []int64
	f := newFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) {
		for _, mid := range []string{"x1@shop.example.com", "x2@shop.example.com"} {
			ids = append(ids, md.AddMessage(applemailtest.Message{Account: outlook, Mailbox: "Inbox", MessageID: mid}))
		}
	})
	f.runner.state.HoldSync = true // Mail says done, but its index never changes
	sleeps := 0
	f.b.sleep = func(context.Context, time.Duration) error { sleeps++; return nil }
	refs := []bridge.MessageRef{outlookRef(f.md, ids[0], "x1@shop.example.com"), outlookRef(f.md, ids[1], "x2@shop.example.com")}
	res, err := f.b.Move(ctx, refs, bridge.Folder{AccountRef: outlook, Path: "Archive"})
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range res {
		if r.Err == nil || !strings.Contains(r.Err.Error(), "still in the Inbox") {
			t.Errorf("message %d: %v, want a failure saying it is still in the Inbox", i, r.Err)
		}
		if r.NewRef != "" {
			t.Errorf("message %d: NewRef %q for a move that did not happen", i, r.NewRef)
		}
	}
	if sleeps != defaultMoveCheckTries-1 {
		t.Errorf("waited %d times for one batch, want %d: the checks are made once per batch, and bounded", sleeps, defaultMoveCheckTries-1)
	}

	// Mail is slow, but writes the move before the checks run out: the move counts.
	f = newFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) {
		ids = ids[:0]
		for _, mid := range []string{"x1@shop.example.com", "x2@shop.example.com"} {
			ids = append(ids, md.AddMessage(applemailtest.Message{Account: outlook, Mailbox: "Inbox", MessageID: mid}))
		}
	})
	f.runner.state.HoldSync = true
	refs = []bridge.MessageRef{outlookRef(f.md, ids[0], "x1@shop.example.com"), outlookRef(f.md, ids[1], "x2@shop.example.com")}
	sleeps = 0
	f.b.sleep = func(context.Context, time.Duration) error {
		sleeps++
		if sleeps == 3 {
			return f.runner.state.SyncIndex()
		}
		return nil
	}
	res, err = f.b.Move(ctx, refs, bridge.Folder{AccountRef: outlook, Path: "Archive"})
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range res {
		if r.Err != nil || r.NewRef == "" {
			t.Errorf("message %d after a slow sync: %+v", i, r)
		}
	}
	if sleeps != 3 {
		t.Errorf("kept waiting after the move showed: %d waits", sleeps)
	}

	// Asked again later (the run before gave up too soon), a message already in the destination is not
	// sent to Mail again.
	runs := f.runner.calls(scripts.Move)
	res, err = f.b.Move(ctx, refs, bridge.Folder{AccountRef: outlook, Path: "Archive"})
	if err != nil || res[0].Err != nil || res[1].Err != nil {
		t.Fatalf("%+v %v", res, err)
	}
	if f.runner.calls(scripts.Move) != runs {
		t.Error("Mail was asked to move mail that is already there")
	}
}
