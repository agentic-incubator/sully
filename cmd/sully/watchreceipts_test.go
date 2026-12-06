package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// Every merchant, order and amount in these tests is made up.

// newReceipt delivers a made-up receipt for 18.40 that arrives now.
func (w *world) newReceipt(order string, received time.Time) int64 {
	return w.deliver(mail{from: "receipts@northwind.example", fromName: "Northwind Market", subject: "Your receipt " + order, received: received,
		body: "Northwind Market\r\nTotal: USD 18.40\r\n" + canary})
}

// The watcher reads new receipts last, after filing; never the mail that was there before sully's
// first look; and never for an engine that may not be shown mail.
func TestTheWatcherReadsNewReceipts(t *testing.T) {
	w, m, out := reviewing(t) // last year's receipts are in the mail before the first look
	m.script = func(req chatRequest) reply {
		if len(req.offered()) != 0 {
			t.Errorf("the reader of receipts was offered the tools %v", req.offered())
		}
		return say(`{"purchases": [{"kind": "purchase", "merchant": "Northwind Market", "amount": "18.40", "currency": "USD"}]}`)
	}
	settings := func(engine string) { w.settings(briefSettings(out, "\n[file]\ndelay = \"0\"\n") + engine) }
	settings("\n[engine]\npreset = \"ollama\"\nbase_url = \"" + m.url + "\"\nmodel = \"tiny-model\"\n")
	w.ok("sync")
	fresh := w.newReceipt("NW-7", start.Add(time.Minute))
	w.fromRiley("lunch on Friday?", start.Add(2*time.Minute))
	w.now = start.Add(10 * time.Minute)

	res := w.ok("watch", "--once")
	w.places("after one check", map[int64]string{fresh: "2026/12"})
	filed, read := strings.Index(res.stderr, "filed 2 messages"), strings.Index(res.stderr, "read 1 new receipt for the review of the year: 1 purchase kept")
	if filed < 0 || read < filed {
		t.Errorf("the watcher should file first and read the receipt after:\n%s", res.stderr)
	}
	if _, chats := m.sent(); len(chats) != 1 || !strings.Contains(m.everything(), canary) || strings.Contains(m.everything(), "NW-1") {
		t.Fatalf("the engine was asked %d times, want once, for the new receipt only", len(chats))
	}
	v := w.object(exitOK, "review", "--year", "2026", "--no-model", "--dry-run", "--json")
	if path(t, v, "receipts") != float64(1) || path(t, v, "receipts_unread") != float64(0) {
		t.Errorf("after the watcher read a receipt, the review counts %v and %v unread", path(t, v, "receipts"), path(t, v, "receipts_unread"))
	}
	// Nothing new: nothing is read twice.
	w.mailSyncs()
	if res := w.ok("watch", "--once"); strings.Contains(res.stderr, "receipt") {
		t.Errorf("a check with nothing new said:\n%s", res.stderr)
	}

	// The engine stops answering. The watcher says so in one line, files all the same, and ends well.
	settings("\n[engine]\npreset = \"ollama\"\nbase_url = \"" + nowhereServer + "\"\nmodel = \"tiny-model\"\n")
	later := w.newReceipt("NW-8", start.Add(11*time.Minute))
	w.newReceipt("NW-9", start.Add(12*time.Minute))
	w.now = start.Add(20 * time.Minute)
	res = w.ok("watch", "--once")
	w.places("with the engine down", map[int64]string{later: "2026/12"})
	if strings.Count(res.stderr, "could not read new receipts:") != 1 || !strings.Contains(res.stderr, "not answering at "+nowhereServer) ||
		!strings.Contains(res.stderr, "Mail is still checked and filed as usual") || !strings.Contains(res.stderr, "filed 2 messages") {
		t.Errorf("the watcher with the engine down said:\n%s", res.stderr)
	}

	// An engine that is not on this computer is shown no mail: nothing is read, and nothing is said.
	w.mailSyncs()
	cloud := m.elsewhere(t)
	settings(cloud)
	w.newReceipt("NW-10", start.Add(21*time.Minute))
	w.now = start.Add(30 * time.Minute)
	if res = w.ok("watch", "--once"); strings.Contains(res.stderr, "receipt") || !strings.Contains(res.stderr, "filed 1 message") {
		t.Errorf("the watcher with an engine elsewhere said:\n%s", res.stderr)
	}
	if _, chats := m.sent(); len(chats) != 1 {
		t.Fatalf("an engine elsewhere was asked to read receipts (%d requests in all)", len(chats))
	}

	// With engine.tools on it may read them: a bounded round, the rest waits.
	w.mailSyncs()
	old := watchReceiptRound
	watchReceiptRound = 2
	t.Cleanup(func() { watchReceiptRound = old })
	settings(cloud + "tools = true\n")
	w.now = start.Add(40 * time.Minute)
	res = w.ok("watch", "--once")
	if !strings.Contains(res.stderr, "read 2 new receipts for the review of the year: 2 purchases kept; 1 more receipt is waiting") {
		t.Errorf("a bounded round said:\n%s", res.stderr)
	}
	if said := res.stdout + res.stderr; strings.Contains(said, canary) {
		t.Errorf("the watcher printed the text of a mail:\n%s", said)
	}
	w.noTextInTheIndex()
}

// After a failure, reading receipts is left alone for five minutes, then twice as long each time, up
// to an hour; the failure is news once, and so is the recovery.
func TestReceiptPace(t *testing.T) {
	var p receiptPace
	now := start
	if !p.due(now) || p.worked() {
		t.Fatal("a fresh pace should be due, and working is no news")
	}
	var told []bool
	var pauses []string
	for range 6 {
		told = append(told, p.failed(now))
		pauses = append(pauses, p.pause.String())
		if p.due(now.Add(p.pause-time.Second)) || !p.due(now.Add(p.pause)) {
			t.Errorf("after a pause of %s reading is due at the wrong time", p.pause)
		}
		now = now.Add(p.pause)
	}
	if got := fmt.Sprint(told, pauses); got != "[true false false false false false] [5m0s 10m0s 20m0s 40m0s 1h0m0s 1h0m0s]" {
		t.Errorf("the pauses after failures: %s", got)
	}
	if !p.worked() || p.worked() || !p.due(now) {
		t.Error("the recovery should be news once, and reading due again at once")
	}

	p.wait(7, now)
	if !p.waiting(7, now) || !p.waiting(7, now.Add(receiptRetry-time.Second)) || p.waiting(7, now.Add(receiptRetry)) || p.waiting(8, now) {
		t.Error("a mail that could not be read should wait for an hour, and only that mail")
	}
}
