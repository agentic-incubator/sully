package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/agentic-incubator/sully/internal/store/schema"
)

// threadWindow is how far apart two messages with the same subject may be and still be one conversation.
const threadWindow = 30 * 24 * 60 * 60 // seconds

// maxThreadRefs caps how many References ids are looked up when placing a message in a thread.
const maxThreadRefs = 50

// NormalizeSubject strips reply and forward prefixes (Re:, Fwd:, Fw:, AW:, SV:), lowercases the rest and
// collapses runs of spaces, so "RE: Fwd:  Kitchen remodel" and "kitchen remodel" compare equal.
func NormalizeSubject(s string) string { return schema.NormalizeSubject(s) }

// threadByProviderSQL finds the thread the provider named. Its last term (the id is not empty) repeats the
// WHERE clause of the partial index thread_provider; without it SQLite can't use that index and scans
// every thread of the account for each new message, which made a first sync of a large mailbox crawl.
// TestThreadByProviderUsesItsIndex holds the plan in place.
const threadByProviderSQL = `SELECT id FROM thread
	WHERE account_id = ? AND provider_thread_id = ? AND provider_thread_id <> ''
	ORDER BY id LIMIT 1`

// threadInput is what assignThread needs to know about a message that is new to the index.
type threadInput struct {
	accountID        int64
	hdr              string   // stored message_id_hdr
	providerThreadID string   // "" when the client exposes none
	refs             []string // In-Reply-To and References, cleaned
	subjectNorm      string
	received         int64
	participants     []int64 // address ids of the sender and recipients
}

// assignThread finds the conversation a new message belongs to, or starts one. In order: the provider's
// own thread id; a reply chain (In-Reply-To / References) that touches a message we know; the same
// subject within 30 days among mail that shares a participant other than the person themselves.
func assignThread(ctx context.Context, tx sqlRunner, in threadInput) (int64, error) {
	lookups := []func() (int64, error){
		func() (int64, error) { return threadByReferences(ctx, tx, in) },
		func() (int64, error) { return threadBySubject(ctx, tx, in) },
	}
	if in.providerThreadID != "" {
		// The provider knows best: when it names the thread, nothing else is tried.
		lookups = []func() (int64, error){func() (int64, error) {
			return oneID(tx.QueryRowContext(ctx, threadByProviderSQL, in.accountID, in.providerThreadID))
		}}
	}
	for _, find := range lookups {
		id, err := find()
		if err != nil || id != 0 {
			return id, err
		}
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO thread (account_id, provider_thread_id, subject_norm) VALUES (?, ?, ?)`,
		in.accountID, in.providerThreadID, in.subjectNorm)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// oneID scans a single id, returning 0 when there is no row.
func oneID(row *sql.Row) (int64, error) {
	var id int64
	err := row.Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

func threadByReferences(ctx context.Context, tx sqlRunner, in threadInput) (int64, error) {
	refs := in.refs
	if len(refs) > maxThreadRefs {
		refs = refs[len(refs)-maxThreadRefs:] // the nearest ancestors are last
	}
	if len(refs) > 0 {
		// A message we know is one this message answers or cites.
		args := []any{in.accountID}
		for _, r := range refs {
			args = append(args, r)
		}
		id, err := oneID(tx.QueryRowContext(ctx, `
			SELECT thread_id FROM message
			WHERE account_id = ? AND message_id_hdr IN (`+schema.Marks(len(refs))+`) AND thread_id IS NOT NULL
			ORDER BY received_at DESC LIMIT 1`, args...))
		if err != nil || id != 0 {
			return id, err
		}
	}
	// A message we know answers or cites this one (the reply was recorded first), or cites the same
	// earlier mail (two replies to something the index does not hold).
	keys := append([]string(nil), refs...)
	if h := headerOf(in.hdr); h != "" {
		keys = append(keys, h)
	}
	if len(keys) == 0 {
		return 0, nil
	}
	args := make([]any, 0, len(keys)+1)
	for _, k := range keys {
		args = append(args, k)
	}
	args = append(args, in.accountID)
	return oneID(tx.QueryRowContext(ctx, `
		SELECT m.thread_id FROM message_reference r
		CROSS JOIN message m ON m.id = r.message_id -- CROSS JOIN: start from the few matching references
		WHERE r.ref_message_id_hdr IN (`+schema.Marks(len(keys))+`) AND m.account_id = ? AND m.thread_id IS NOT NULL
		ORDER BY m.received_at DESC LIMIT 1`, args...))
}

func threadBySubject(ctx context.Context, tx sqlRunner, in threadInput) (int64, error) {
	if in.subjectNorm == "" || len(in.participants) == 0 {
		return 0, nil
	}
	// The person's own addresses are on every message of the account, so they do not count as a shared
	// participant: two shops each sending "Your receipt" are not one conversation.
	ph := schema.Marks(len(in.participants))
	args := []any{in.accountID, in.subjectNorm, in.received - threadWindow, in.received + threadWindow}
	for range 2 {
		for _, p := range in.participants {
			args = append(args, p)
		}
	}
	return oneID(tx.QueryRowContext(ctx, `
		SELECT m.thread_id FROM thread t
		JOIN message m ON m.thread_id = t.id
		WHERE t.account_id = ? AND t.subject_norm = ? AND t.subject_norm <> '' AND m.received_at BETWEEN ? AND ?
		  AND (m.from_address_id IN (SELECT id FROM address WHERE is_me = 0 AND id IN (`+ph+`))
		    OR EXISTS (SELECT 1 FROM message_recipient r JOIN address a ON a.id = r.address_id
		               WHERE r.message_id = m.id AND a.is_me = 0 AND r.address_id IN (`+ph+`)))
		ORDER BY m.received_at DESC LIMIT 1`, args...))
}

// threadAdd counts a newly recorded message into its thread. The earliest message is the thread's root.
func threadAdd(ctx context.Context, tx sqlRunner, threadID int64, hdr string, received int64) error {
	// Every expression on the right reads the row as it was before this UPDATE.
	_, err := tx.ExecContext(ctx, `
		UPDATE thread SET
		  root_message_id = CASE WHEN message_count = 0 OR ? < first_at THEN ? ELSE root_message_id END,
		  first_at        = CASE WHEN message_count = 0 OR ? < first_at THEN ? ELSE first_at END,
		  last_at         = CASE WHEN message_count = 0 OR ? > last_at THEN ? ELSE last_at END,
		  message_count   = message_count + 1
		WHERE id = ?`, received, hdr, received, received, received, received, threadID)
	return err
}
