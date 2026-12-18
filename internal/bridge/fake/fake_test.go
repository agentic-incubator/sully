package fake

import (
	"context"
	"testing"

	"github.com/agentic-incubator/sully/internal/bridge"
)

// The fake plays the person: what they do changes the made-up client, and sully sees it on its next read.
func TestThePersonsOwnChanges(t *testing.T) {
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
	page, err := c.Messages(ctx, bridge.ListQuery{AccountRef: "g"})
	if err != nil || len(page.Messages) != 1 {
		t.Fatalf("Messages = %+v, %v", page, err)
	}
	got := page.Messages[0]
	if !got.Seen || got.FolderRef != "g:Receipts" || got.Ref == m.Ref || c.Where("b@example.org") != "Receipts" {
		t.Errorf("message after the person read and moved it = %+v", got)
	}
}
