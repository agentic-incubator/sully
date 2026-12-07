package syncer

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/agentic-incubator/sully/internal/bridge"
)

// breakIndex makes recording any attachment called boom.pdf fail inside the index, late in recording a
// message, after its address, row, recipients and labels are written. It returns the undo.
func breakIndex(t *testing.T, w world) func() {
	t.Helper()
	raw, err := sql.Open("sqlite", w.db.Path()) // a second handle, for the test's own trigger
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	if _, err := raw.Exec(`CREATE TRIGGER fail_attachment BEFORE INSERT ON attachment WHEN NEW.filename = 'boom.pdf'
		BEGIN SELECT RAISE(ABORT, 'made-up failure'); END`); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if _, err := raw.Exec(`DROP TRIGGER fail_attachment`); err != nil {
			t.Fatal(err)
		}
	}
}

// A page is written in one transaction, but a message that can't be recorded still behaves as when
// each message had its own: it leaves nothing behind, the messages before it are recorded and counted,
// and the cursor stays where it was so the next run reads the page again.
func TestRunRecordsAPageUpToAMessageThatFails(t *testing.T) {
	w := newWorld(t)
	w.deliver("g", "INBOX", "p1@example.org", "one@example.org", "First", 1)
	w.run(t, Options{Accounts: []string{gmailAddr}})
	cursor := account(t, w.db, gmailAddr).SyncCursor

	w.deliver("g", "INBOX", "p2@example.org", "two@example.org", "Second", 2)
	w.deliver("g", "INBOX", "p3@example.org", "three@example.org", "Third", 3)
	at := t0
	w.client.Deliver("g", "INBOX", bridge.Message{
		MessageID: "p4@example.org", Date: at, Received: at, Subject: "Fourth, with a file",
		From: bridge.Address{Email: "only-four@example.org"}, To: []bridge.Address{{Email: gmailAddr}},
		Labels:      []string{"Only on four"},
		Attachments: []bridge.Attachment{{Part: "2", Filename: "boom.pdf", MIMEType: "application/pdf", Size: 10}},
	}, "")
	w.deliver("g", "INBOX", "p5@example.org", "five@example.org", "Fifth", 5)
	fix := breakIndex(t, w)

	var progress []Progress
	res, err := Run(ctx, w.client, w.db, Options{Accounts: []string{gmailAddr}, Progress: func(p Progress) { progress = append(progress, p) }})
	if err == nil || !strings.Contains(err.Error(), "made-up failure") {
		t.Fatalf("Run error = %v, want the made-up failure", err)
	}
	if want := (Result{Folders: 2, Seen: 2, New: 2}); res != want {
		t.Errorf("run = %+v, want %+v (the two messages before the failing one)", res, want)
	}
	if got := subjects(t, w.db); strings.Join(got, "|") != "First|Second|Third" {
		t.Errorf("index holds %q, want the first three only", got)
	}
	for _, q := range []string{
		`SELECT count(*) FROM address WHERE email IN ('only-four@example.org', 'five@example.org')`,
		`SELECT count(*) FROM label WHERE name = 'Only on four'`,
		`SELECT count(*) FROM attachment`,
	} {
		if n := one[int](t, w.db, q); n != 0 {
			t.Errorf("%s = %d, want 0: the failing message must leave nothing behind", q, n)
		}
	}
	if got := account(t, w.db, gmailAddr).SyncCursor; got != cursor {
		t.Errorf("cursor moved to %q, past a message that was not recorded (was %q)", got, cursor)
	}
	if len(progress) != 0 {
		t.Errorf("progress reported for a page that did not finish: %+v", progress)
	}

	fix()
	res = w.run(t, Options{Accounts: []string{gmailAddr}})
	if res.New != 2 || res.Seen != 4 {
		t.Errorf("run after the fix = %+v, want the page read again: 4 seen, 2 new", res)
	}
	if n := one[int](t, w.db, `SELECT count(*) FROM message`); n != 5 {
		t.Errorf("%d messages in the index, want 5", n)
	}
}
