package store

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
)

// seedLargeIndex fills an index with n made-up messages in one transaction, straight into the tables:
// up to 2,000 senders, every tenth message a reply from the person to the message before it.
func seedLargeIndex(tb testing.TB, d *DB, n int) {
	tb.Helper()
	const senders = 2000
	err := d.inTx(ctx, func(tx *sql.Tx) error {
		for _, q := range []string{
			`INSERT INTO account (id, provider, email, client, client_account_ref) VALUES (1, 'gmail', 'dana@example.com', 'applemail', 'g')`,
			`INSERT INTO folder (id, account_id, path, client_ref, role) VALUES (1, 1, 'INBOX', 'g:INBOX', 'inbox'), (2, 1, 'Sent', 'g:Sent', 'sent')`,
			`INSERT INTO address (id, email, domain, is_me) VALUES (1, 'dana@example.com', 'example.com', 1)`,
		} {
			if _, err := tx.Exec(q); err != nil {
				return err
			}
		}
		for s := range senders {
			if _, err := tx.Exec(`INSERT INTO address (id, email, domain) VALUES (?, ?, 'example.org')`, s+2, fmt.Sprintf("sender%d@example.org", s)); err != nil {
				return err
			}
		}
		msg, err := tx.Prepare(`INSERT INTO message (id, account_id, folder_id, thread_id, message_id_hdr, in_reply_to, received_at, subject, from_address_id, seen, list_unsubscribe)
			VALUES (?, 1, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		thread, err := tx.Prepare(`INSERT INTO thread (id, account_id, message_count) VALUES (?, 1, 2)`)
		if err != nil {
			return err
		}
		ref, err := tx.Prepare(`INSERT INTO message_reference (message_id, ref_message_id_hdr, kind) VALUES (?, ?, 'in_reply_to')`)
		if err != nil {
			return err
		}
		rcpt, err := tx.Prepare(`INSERT INTO message_recipient (message_id, address_id, role) VALUES (?, ?, 'to')`)
		if err != nil {
			return err
		}
		start := t0.Add(-3 * 365 * 24 * time.Hour).Unix()
		for i := 1; i <= n; i++ {
			sender := int64((i*7919)%senders) + 2
			hdr := fmt.Sprintf("m%d@example.org", i)
			at := start + int64(i)*900
			threadID := int64((i + 1) / 2)
			if i%2 == 1 {
				if _, err := thread.Exec(threadID); err != nil {
					return err
				}
			}
			if i%10 == 0 { // the person answers the message before this one
				prev := fmt.Sprintf("m%d@example.org", i-1)
				if _, err := msg.Exec(i, 2, threadID, hdr, prev, at, "Re: made-up subject", 1, 1, ""); err != nil {
					return err
				}
				if _, err := ref.Exec(i, prev); err != nil {
					return err
				}
				if _, err := rcpt.Exec(i, int64(((i-1)*7919)%senders)+2); err != nil {
					return err
				}
				continue
			}
			unsub := ""
			if sender%3 == 0 {
				unsub = "<https://example.org/unsub>"
			}
			if _, err := msg.Exec(i, 1, threadID, hdr, "", at, "Made-up subject", sender, i%4 == 0, unsub); err != nil {
				return err
			}
			if _, err := rcpt.Exec(i, 1); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		tb.Fatal(err)
	}
}

// BenchmarkRebuildSenderStats100k measures the nightly rebuild on an index of 100,000 messages. It must
// stay at a few seconds. Run it with:
//
//	go test ./internal/store -run '^$' -bench RebuildSenderStats100k -benchtime 3x
func BenchmarkRebuildSenderStats100k(b *testing.B) {
	if testing.Short() {
		b.Skip("seeds 100,000 messages")
	}
	d, err := Open(filepath.Join(b.TempDir(), "sully.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	seedLargeIndex(b, d, 100_000)
	b.ResetTimer()
	for b.Loop() {
		if err := d.RebuildSenderStats(ctx); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	var rows, replied int
	if err := d.Reader().QueryRow(`SELECT count(*), sum(you_replied) FROM sender_stats`).Scan(&rows, &replied); err != nil {
		b.Fatal(err)
	}
	// 1,800 of the 2,000 senders get to send in this seed, plus the person; 200 of them get a reply.
	if rows != 1801 || replied != 200 {
		b.Fatalf("sender_stats has %d rows, %d replied to; want 1801 and 200", rows, replied)
	}
}

// BenchmarkUpsertMessage measures recording one new message with a sender, two recipients, a label and
// an attachment: the cost of a first sync, per message.
func BenchmarkUpsertMessage(b *testing.B) {
	if testing.Short() {
		b.Skip("writes thousands of messages")
	}
	d, err := Open(filepath.Join(b.TempDir(), "sully.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	a, err := d.UpsertAccount(ctx, bridge.Account{Ref: "g", Client: bridge.ClientAppleMail, Provider: bridge.ProviderGmail, Email: me})
	if err != nil {
		b.Fatal(err)
	}
	if _, err := d.UpsertFolder(ctx, a.ID, bridge.Folder{Ref: inboxG, Path: "INBOX", Role: bridge.RoleInbox}); err != nil {
		b.Fatal(err)
	}
	i := 0
	for b.Loop() {
		i++
		m := mail(fmt.Sprintf("bench%d@example.org", i), fmt.Sprintf("sender%d@example.org", i%500), fmt.Sprintf("Made-up subject %d", i%2000), time.Duration(i)*time.Minute)
		m.Cc = []bridge.Address{{Email: "sam@northwind.example"}}
		m.Labels = []string{"Inbox"}
		m.Attachments = []bridge.Attachment{{Filename: "made-up.pdf", MIMEType: "application/pdf", Size: 10}}
		if _, _, err := d.UpsertMessage(ctx, a.ID, m, "", t0); err != nil {
			b.Fatal(err)
		}
	}
}
