package applemail

import (
	"errors"
	"strings"
	"testing"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/applemail/applemailtest"
)

// TestMoveOnGmailIsReportedAsLabelled: on a real Mac, every scripted Gmail move only adds the
// destination label. sully must say so, not report a move, and must not keep asking.
func TestMoveOnGmailIsReportedAsLabelled(t *testing.T) {
	var id int64
	f := realFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) {
		id = md.AddMessage(applemailtest.Message{Labels: []string{"INBOX"}, MessageID: "g1@mail.example.com"})
	})
	ref := bridge.MessageRef{AccountRef: gmail, FolderRef: f.md.MailboxURL(gmail, "INBOX"), Ref: itoa(id), MessageID: "g1@mail.example.com"}
	month := bridge.Folder{AccountRef: gmail, Ref: f.md.MailboxURL(gmail, "2026/11"), Path: "2026/11"}
	res, err := f.b.Move(ctx, []bridge.MessageRef{ref}, month)
	if err != nil {
		t.Fatal(err)
	}
	got := res[0].Err
	if !errors.Is(got, ErrLabelledNotMoved) || !errors.Is(got, bridge.ErrCopiedNotMoved) {
		t.Fatalf("a Gmail move that only added a label: %v", got)
	}
	if !strings.Contains(got.Error(), `labelled "2026/11" but still in the Inbox`) {
		t.Errorf("the words should say what happened: %v", got)
	}
	if res[0].NewRef != "" {
		t.Errorf("NewRef %q for a message that did not move", res[0].NewRef)
	}
	if f.runner.state.Where(id) != "INBOX" {
		t.Errorf("the made-up Gmail moved the message to %q; it must keep it in the Inbox", f.runner.state.Where(id))
	}

	// Asked again: the message already shows in both, so Mail is not asked to add the label again.
	runs := f.runner.calls(scripts.Move)
	res, _ = f.b.Move(ctx, []bridge.MessageRef{ref}, month)
	if !errors.Is(res[0].Err, ErrLabelledNotMoved) || f.runner.calls(scripts.Move) != runs {
		t.Errorf("asked again: %v, %d more runs", res[0].Err, f.runner.calls(scripts.Move)-runs)
	}

	// Undo, as `sully unfile` asks: from the month folder back to the Inbox. Nothing can change, and
	// sully says so instead of reporting success.
	back := bridge.MessageRef{AccountRef: gmail, FolderRef: month.Ref, Ref: itoa(id), MessageID: "g1@mail.example.com"}
	res, err = f.b.Move(ctx, []bridge.MessageRef{back}, bridge.Folder{AccountRef: gmail, Ref: f.md.MailboxURL(gmail, "INBOX"), Path: "INBOX"})
	if err != nil || !errors.Is(res[0].Err, ErrLabelledNotMoved) {
		t.Fatalf("undo on Gmail: %+v %v", res, err)
	}
	if !strings.Contains(res[0].Err.Error(), `labelled the Inbox but still in "2026/11"`) {
		t.Errorf("undo words: %v", res[0].Err)
	}
}

// TestGmailMoveThatWorksIsAMove: when the label does come off (as with the made-up Mail's default),
// the Gmail message is moved and keeps its number, its row in All Mail.
func TestGmailMoveThatWorksIsAMove(t *testing.T) {
	var id int64
	f := newFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) {
		id = md.AddMessage(applemailtest.Message{Labels: []string{"INBOX"}, MessageID: "g2@mail.example.com"})
	})
	ref := bridge.MessageRef{AccountRef: gmail, FolderRef: f.md.MailboxURL(gmail, "INBOX"), Ref: itoa(id), MessageID: "g2@mail.example.com"}
	res, err := f.b.Move(ctx, []bridge.MessageRef{ref}, bridge.Folder{AccountRef: gmail, Path: "2026/11"})
	if err != nil || res[0].Err != nil || res[0].NewRef != itoa(id) {
		t.Fatalf("%+v %v", res, err)
	}
}
