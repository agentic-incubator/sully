package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge/applemail/applemailtest"
)

// messagesInIndex counts the messages sully's index holds.
func (w *world) messagesInIndex() int {
	w.t.Helper()
	var n int
	if err := w.index().Reader().QueryRow(`SELECT COUNT(*) FROM message`).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

func TestForget(t *testing.T) {
	w := newWorld(t)
	w.deliver(mail{subject: "one", from: senderSentinel + "@northwind.example", received: start.Add(-72 * time.Hour)})
	w.deliver(mail{subject: "two", from: senderSentinel + "@northwind.example", received: start.Add(-48 * time.Hour)})
	w.deliver(mail{account: applemailtest.OutlookAccount, subject: "three", received: start.Add(-24 * time.Hour)})
	w.ok("sync")
	if n := w.messagesInIndex(); n != 3 {
		t.Fatalf("the index holds %d messages, want 3", n)
	}
	mailBefore := w.mailApp().Messages

	for _, args := range [][]string{{"forget"}, {"forget", "--all", "--folder", "INBOX"}, {"forget", "everything"}} {
		if res := w.sully(args...); res.code != exitUsage {
			t.Errorf("sully %v: exit %d", args, res.code)
		}
	}
	// Nobody to ask and no --yes: nothing is forgotten.
	unattended := w.sully("forget", "--all")
	if unattended.code != exitFailure || !strings.Contains(unattended.stderr, needsYes) || w.messagesInIndex() != 3 {
		t.Errorf("forget with nobody to ask: exit %d, stderr %q, %d messages left", unattended.code, unattended.stderr, w.messagesInIndex())
	}
	// Asked, and the answer is no.
	answer(t, true)
	no := w.sullyWith(context.Background(), "n\n", "forget", "--all")
	if no.code != exitOK || !strings.Contains(no.stderr, "Forget everything sully knows about your mail? Your mail itself is not touched. But sully also forgets what it filed") || !strings.Contains(no.stderr, "can no longer move that mail back. And mail you moved back to the Inbox may be filed again. [y/N]") || !strings.Contains(no.stderr, "Nothing was forgotten") || w.messagesInIndex() != 3 {
		t.Errorf("forget answered with no: exit %d, stderr %q, %d messages left", no.code, no.stderr, w.messagesInIndex())
	}
	// Forgetting some mail keeps what was moved back held back, so that question does not warn of it.
	for _, some := range [][]string{{"forget", "--sender", "*@northwind.example"}, {"forget", "--folder", "2026/12"}} {
		no := w.sullyWith(context.Background(), "n\n", some...)
		if no.code != exitOK || !strings.Contains(no.stderr, "can no longer move that mail back. [y/N]") || strings.Contains(no.stderr, "filed again") ||
			!strings.Contains(no.stderr, "Nothing was forgotten") || w.messagesInIndex() != 3 {
			t.Errorf("sully %v answered with no: exit %d, stderr %q, %d messages left", some, no.code, no.stderr, w.messagesInIndex())
		}
	}
	answer(t, false)

	bySender := w.object(exitOK, "forget", "--sender", "*@northwind.example", "--yes", "--json")
	if path(t, bySender, "forgotten") != float64(2) || w.messagesInIndex() != 1 {
		t.Errorf("forget --sender = %v, %d messages left", bySender, w.messagesInIndex())
	}
	all := w.ok("forget", "--all", "--yes")
	if !strings.Contains(all.stdout, "Forgot 1 message.") || !strings.Contains(all.stdout, "Your mail itself is untouched") {
		t.Errorf("forget --all printed %q", all.stdout)
	}
	if n := w.messagesInIndex(); n != 0 {
		t.Errorf("after forget --all the index holds %d messages", n)
	}

	// The mail itself was never touched, and forgetting does not move the line between old and new.
	if fmt.Sprint(w.mailApp().Messages) != fmt.Sprint(mailBefore) {
		t.Errorf("forget changed the mail")
	}
	if n := len(w.mailApp().Calls); n != 0 {
		t.Errorf("forget ran %d scripts", n)
	}
	if since := w.filingSince(); since != "2026-12-05T10:00:00Z" {
		t.Errorf("after forget --all, filing-since = %q", since)
	}
	w.now = start.Add(time.Hour)
	if v := w.object(exitOK, "sync", "--json"); path(t, v, "new") != float64(3) || path(t, v, "first_sync") != false {
		t.Errorf("the sync after forget --all = %v", v)
	}
	if plan := w.object(exitOK, "file", "--dry-run", "--json"); path(t, plan, "plan", "backlog") != float64(3) || path(t, plan, "plan", "due") != float64(0) {
		t.Errorf("after forgetting and syncing again, the old mail is not the backlog: %v", plan)
	}
}

func TestForgetBeforeTheFirstSync(t *testing.T) {
	w := newWorld(t)
	if res := w.ok("forget", "--all", "--yes"); !strings.Contains(res.stdout, "nothing to forget") {
		t.Errorf("forget with no index printed %q", res.stdout)
	}
	if _, err := os.Stat(w.db); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("forget with no index created one: %v", err)
	}
}
