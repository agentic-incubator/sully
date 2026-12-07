package store

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
)

// failOnAttachment makes recording any attachment called name fail, the way a full disk would: late,
// after the message's addresses, row, recipients and labels are already written.
func failOnAttachment(t *testing.T, d *DB, name string) {
	t.Helper()
	exec(t, d, fmt.Sprintf(`CREATE TRIGGER fail_attachment BEFORE INSERT ON attachment WHEN NEW.filename = '%s'
		BEGIN SELECT RAISE(ABORT, 'made-up failure'); END`, name))
}

// page is four made-up messages; each has a sender and a label no other message has.
func page() []bridge.Message {
	var out []bridge.Message
	for i := range 4 {
		m := mail(fmt.Sprintf("page%d@example.org", i), fmt.Sprintf("only%d@northwind.example", i), fmt.Sprintf("Page message %d", i), time.Duration(i)*time.Minute)
		m.Labels = []string{fmt.Sprintf("Only label %d", i)}
		m.Attachments = []bridge.Attachment{{Part: "2", Filename: fmt.Sprintf("file%d.pdf", i), MIMEType: "application/pdf", Size: 10}}
		out = append(out, m)
	}
	return out
}

func links(msgs []bridge.Message) []string {
	out := make([]string, len(msgs))
	for i, m := range msgs {
		out[i] = "message://%3C" + m.MessageID + "%3E"
	}
	return out
}

func TestUpsertMessagesRecordsAPage(t *testing.T) {
	f := newFixture(t)
	msgs := page()
	got, err := f.UpsertMessages(ctx, f.gmail.ID, msgs, links(msgs), t0)
	if err != nil || len(got) != len(msgs) {
		t.Fatalf("UpsertMessages = %v, %v; want %d recorded", got, err, len(msgs))
	}
	for i, r := range got {
		if !r.Created || r.ID != one[int64](t, f.DB, `SELECT id FROM message WHERE message_id_hdr = ?`, msgs[i].MessageID) {
			t.Errorf("result %d = %+v, want the new row of %s", i, r, msgs[i].MessageID)
		}
	}
	// Seeing the page again changes nothing and creates nothing.
	again, err := f.UpsertMessages(ctx, f.gmail.ID, msgs, links(msgs), t0.Add(time.Hour))
	if err != nil || len(again) != len(msgs) {
		t.Fatalf("second UpsertMessages = %v, %v", again, err)
	}
	for i, r := range again {
		if r.Created || r.ID != got[i].ID {
			t.Errorf("second look %d = %+v, want the same row, not created", i, r)
		}
	}
}

// A page gives the same index as recording its messages one by one.
func TestUpsertMessagesMatchesOneByOne(t *testing.T) {
	batch, single := newFixture(t), newFixture(t)
	msgs := page()
	msgs[1].InReplyTo, msgs[1].References = msgs[0].MessageID, []string{msgs[0].MessageID}
	msgs[1].Subject = "Re: " + msgs[0].Subject
	if _, err := batch.UpsertMessages(ctx, batch.gmail.ID, msgs, links(msgs), t0); err != nil {
		t.Fatal(err)
	}
	for _, m := range msgs {
		single.put(t, m)
	}
	for _, table := range []string{"message", "thread", "address", "message_recipient", "message_reference", "label", "message_label", "attachment", "message_fts"} {
		if a, b := dump(t, batch.DB, table), dump(t, single.DB, table); !slices.Equal(a, b) {
			t.Errorf("%s differs:\npage:      %v\none by one: %v", table, a, b)
		}
	}
}

// A message that fails leaves nothing behind; the ones before it stay; the ones after it are not tried.
func TestUpsertMessagesStopsAtAFailureLikeOneByOne(t *testing.T) {
	f := newFixture(t)
	failOnAttachment(t, f.DB, "file2.pdf")
	msgs := page()
	got, err := f.UpsertMessages(ctx, f.gmail.ID, msgs, links(msgs), t0)
	if err == nil || !strings.Contains(err.Error(), "made-up failure") {
		t.Fatalf("UpsertMessages error = %v, want the made-up failure", err)
	}
	if len(got) != 2 {
		t.Fatalf("recorded %d messages, want the 2 before the failing one", len(got))
	}
	for i, m := range msgs {
		want := 0
		if i < 2 {
			want = 1
		}
		checks := map[string]int{
			"message":    one[int](t, f.DB, `SELECT count(*) FROM message WHERE message_id_hdr = ?`, m.MessageID),
			"address":    one[int](t, f.DB, `SELECT count(*) FROM address WHERE email = ?`, m.From.Email),
			"label":      one[int](t, f.DB, `SELECT count(*) FROM label WHERE name = ?`, m.Labels[0]),
			"attachment": one[int](t, f.DB, `SELECT count(*) FROM attachment WHERE filename = ?`, m.Attachments[0].Filename),
		}
		for what, n := range checks {
			if n != want {
				t.Errorf("message %d: %d %s rows, want %d", i, n, what, want)
			}
		}
	}
	if n := one[int](t, f.DB, `SELECT count(*) FROM thread`); n != 2 {
		t.Errorf("%d threads, want 2: the failing message's thread must go with it", n)
	}
	if n := one[int](t, f.DB, `SELECT count(*) FROM message_fts`); n != 2 {
		t.Errorf("%d search rows, want 2", n)
	}

	// Once the cause is gone, the same page records the rest.
	exec(t, f.DB, `DROP TRIGGER fail_attachment`)
	got, err = f.UpsertMessages(ctx, f.gmail.ID, msgs, links(msgs), t0)
	if err != nil || len(got) != 4 || got[0].Created || !got[2].Created {
		t.Fatalf("UpsertMessages after the fix = %+v, %v", got, err)
	}
}

func TestUpsertMessagesKeepsNothingWhenCancelled(t *testing.T) {
	f := newFixture(t)
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	msgs := page()
	got, err := f.UpsertMessages(cctx, f.gmail.ID, msgs, links(msgs), t0)
	if err == nil || len(got) != 0 {
		t.Fatalf("UpsertMessages with a cancelled context = %v, %v; want nothing and an error", got, err)
	}
	if n := one[int](t, f.DB, `SELECT count(*) FROM message`); n != 0 {
		t.Errorf("%d messages recorded, want none", n)
	}
}

func TestUpsertMessagesChecksItsArguments(t *testing.T) {
	f := newFixture(t)
	if _, err := f.UpsertMessages(ctx, f.gmail.ID, page(), nil, t0); err == nil {
		t.Error("a page without its client links must be refused")
	}
	if got, err := f.UpsertMessages(ctx, f.gmail.ID, nil, nil, t0); err != nil || len(got) != 0 {
		t.Errorf("an empty page = %v, %v; want nothing", got, err)
	}
}

// dump returns every row of a table as text, sorted.
func dump(t *testing.T, d *DB, table string) []string {
	t.Helper()
	rows, err := d.Reader().Query(`SELECT * FROM ` + table)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	cols, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprint(vals...))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}
