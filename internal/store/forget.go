package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// *DB is the one real implementation of Writer.
var _ Writer = (*DB)(nil)

// ErrLogNotCleared is returned by Forget, together with the number of messages it deleted, when the mail
// is gone from the index but the index's log file could not be emptied because another sully (usually
// `sully watch`) was using it. Nothing can be searched or read through sully any more; the old pages
// leave the log file the next time it is emptied.
var ErrLogNotCleared = errors.New("the mail was forgotten, but another sully is using the index, so its log file could not be emptied yet; stop `sully watch`, run the same forget again, then start it again")

// Forget deletes messages and everything that hangs off them: recipients, label links, attachments,
// references, embeddings, the filing log, purchases and search rows. Then it tidies what they leave
// behind: empty threads, addresses and labels nothing points at any more, and sender statistics.
//
// One thing is kept about mail the person had taken back out of a month folder: a keyed hash of its
// account and Message-ID (see heldback.go), so that sully does not file it a second time after reading
// it anew. Nothing about the mail can be read from it. All is the exception: it deletes these marks and
// the key they are made with, so the index keeps nothing that came from mail.
//
// By sender it takes an exact address or "*@domain"; by folder, a folder path (in every account). With
// All it also deletes briefs' records and the folder list, and resets each account's sync cursor; the
// accounts themselves and whether they are turned on stay. The person's own addresses (MarkMe) are
// kept: they come from the account list, not from mail.
//
// It returns how many messages were deleted. With ErrLogNotCleared the deletion did happen.
func (d *DB) Forget(ctx context.Context, f ForgetFilter) (int64, error) {
	where, args, err := forgetWhere(f)
	if err != nil {
		return 0, err
	}
	var n int64
	err = d.inTx(ctx, func(tx *sql.Tx) error {
		var err error
		if f.All {
			n, err = forgetAll(ctx, tx)
		} else {
			n, err = forgetSome(ctx, tx, where, args)
		}
		return err
	})
	if err != nil {
		return 0, err
	}
	// Deleted rows are overwritten in the file (secure_delete), but older copies of those pages can still
	// sit in the write-ahead log. Folding the log into the file and cutting it to nothing removes them.
	rw, err := d.writer()
	if err != nil {
		return n, err
	}
	//
	// The checkpoint waits for readers to finish while it holds the write lock, so every other writer
	// waits behind it. It waits checkpointWaitMS, not the writer's longer wait, and then reports
	// ErrLogNotCleared; the writer's own wait is put back afterwards.
	conn, err := rw.Conn(ctx)
	if err != nil {
		return n, fmt.Errorf("%w: %w", ErrLogNotCleared, err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := conn.ExecContext(ctx, fmt.Sprintf("PRAGMA busy_timeout = %d", checkpointWaitMS)); err != nil {
		return n, fmt.Errorf("%w: %w", ErrLogNotCleared, err)
	}
	// Should this fail, the connection keeps the shorter wait until it is closed: writes from this sully
	// then give up sooner, nothing worse.
	defer func() {
		_, _ = conn.ExecContext(context.WithoutCancel(ctx), fmt.Sprintf("PRAGMA busy_timeout = %d", writerWaitMS))
	}()
	var busy, logFrames, checkpointed int
	if err := conn.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logFrames, &checkpointed); err != nil {
		return n, fmt.Errorf("%w: %w", ErrLogNotCleared, err)
	}
	if busy != 0 {
		return n, ErrLogNotCleared
	}
	return n, nil
}

// forgetWhere turns the filter into a condition on message. Exactly one field must be set.
func forgetWhere(f ForgetFilter) (string, []any, error) {
	sender, folder := strings.TrimSpace(f.Sender), strings.TrimSpace(f.Folder)
	set := 0
	for _, on := range []bool{sender != "", folder != "", f.All} {
		if on {
			set++
		}
	}
	if set != 1 {
		return "", nil, errors.New("say what to forget: one sender, one folder, or everything (exactly one of them)")
	}
	switch {
	case f.All:
		return "", nil, nil
	case folder != "":
		return `folder_id IN (SELECT id FROM folder WHERE path = ?)`, []any{folder}, nil
	case strings.HasPrefix(sender, "*@"):
		domain := cleanEmail(sender[2:])
		if domain == "" || strings.ContainsAny(domain, "*@") {
			return "", nil, errors.New(`a sender to forget is an address like dana@example.com, or a whole domain like *@example.com`)
		}
		return `from_address_id IN (SELECT id FROM address WHERE domain = ?)`, []any{domain}, nil
	default:
		if strings.Contains(sender, "*") || !strings.Contains(sender, "@") {
			return "", nil, errors.New(`a sender to forget is an address like dana@example.com, or a whole domain like *@example.com`)
		}
		return `from_address_id IN (SELECT id FROM address WHERE email = ?)`, []any{cleanEmail(sender)}, nil
	}
}

func forgetSome(ctx context.Context, tx *sql.Tx, where string, args []any) (int64, error) {
	// The ids go into temp tables first: the threads are needed after their messages are gone.
	steps := []struct {
		q    string
		args []any
	}{
		{`DROP TABLE IF EXISTS temp.forget_message`, nil},
		{`DROP TABLE IF EXISTS temp.forget_thread`, nil},
		{`CREATE TEMP TABLE forget_message (id INTEGER PRIMARY KEY)`, nil},
		{`CREATE TEMP TABLE forget_thread (id INTEGER PRIMARY KEY)`, nil},
		{`INSERT INTO temp.forget_message SELECT id FROM message WHERE ` + where, args},
		{`INSERT OR IGNORE INTO temp.forget_thread SELECT thread_id FROM message
		  WHERE id IN (SELECT id FROM temp.forget_message) AND thread_id IS NOT NULL`, nil},
		// The search index has no foreign key, so its rows go first, by hand.
		{`DELETE FROM message_fts WHERE rowid IN (SELECT id FROM temp.forget_message)`, nil},
	}
	for _, s := range steps {
		if _, err := tx.ExecContext(ctx, s.q, s.args...); err != nil {
			return 0, err
		}
	}
	// Deleting a message cascades to its recipients, label links, attachments, references, embedding,
	// filing log and purchases.
	res, err := tx.ExecContext(ctx, `DELETE FROM message WHERE id IN (SELECT id FROM temp.forget_message)`)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	if err := threadRecount(ctx, tx); err != nil {
		return 0, err
	}
	if err := forgetOrphans(ctx, tx); err != nil {
		return 0, err
	}
	for _, q := range []string{`DROP TABLE temp.forget_message`, `DROP TABLE temp.forget_thread`} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return 0, err
		}
	}
	return n, nil
}

// forgetOrphans deletes what no message points at any more.
func forgetOrphans(ctx context.Context, tx *sql.Tx) error {
	for _, q := range []string{
		`DELETE FROM sender_stats WHERE address_id NOT IN (SELECT from_address_id FROM message WHERE from_address_id IS NOT NULL)`,
		`DELETE FROM address WHERE is_me = 0
		   AND id NOT IN (SELECT from_address_id FROM message WHERE from_address_id IS NOT NULL)
		   AND id NOT IN (SELECT address_id FROM message_recipient)`,
		`DELETE FROM label WHERE id NOT IN (SELECT label_id FROM message_label)`,
	} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

func forgetAll(ctx context.Context, tx *sql.Tx) (int64, error) {
	var n int64
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM message`).Scan(&n); err != nil {
		return 0, err
	}
	// Forgetting everything means everything: the "moved back" marks and the key they were made with go
	// too, so the index holds nothing that came from mail. The price is that mail the person moved back
	// may be filed again after the next sync; the command says so before it runs.
	// The search index is dropped and made again, so not even its word list survives.
	var ftsSQL string
	if err := tx.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'message_fts'`).Scan(&ftsSQL); err != nil {
		return 0, err
	}
	for _, q := range []string{
		`DROP TABLE message_fts`,
		ftsSQL,
		`INSERT INTO message_fts(message_fts, rank) VALUES ('secure-delete', 1)`,
		`DELETE FROM purchase`,
		`DELETE FROM filing_log`,
		`DELETE FROM embedding`,
		`DELETE FROM message_reference`,
		`DELETE FROM attachment`,
		`DELETE FROM message_label`,
		`DELETE FROM message_recipient`,
		`DELETE FROM message`,
		`DELETE FROM thread`,
		`DELETE FROM label`,
		`DELETE FROM sender_stats`,
		`DELETE FROM address WHERE is_me = 0`,
		`UPDATE address SET display_name = ''`,
		`DELETE FROM brief`,
		`DELETE FROM folder`,
		`UPDATE account SET sync_cursor = ''`,
		`DELETE FROM held_back`,
	} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return 0, err
		}
	}
	// The key 0.1.1 kept its held-back marks under (the held_back table stays, so a 0.1.1 index
	// opens unchanged; nothing writes either since 0.2.0, but forgetting everything clears them).
	if _, err := tx.ExecContext(ctx, `DELETE FROM meta WHERE key = ?`, "held_back_key"); err != nil {
		return 0, err
	}
	return n, nil
}

// threadRecount recomputes the counters of the threads listed in temp.forget_thread, and deletes the
// ones left empty. Used after messages were deleted.
func threadRecount(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `
		UPDATE thread SET
		  message_count   = (SELECT count(*) FROM message WHERE thread_id = thread.id),
		  first_at        = (SELECT coalesce(min(received_at), 0) FROM message WHERE thread_id = thread.id),
		  last_at         = (SELECT coalesce(max(received_at), 0) FROM message WHERE thread_id = thread.id),
		  root_message_id = coalesce((SELECT message_id_hdr FROM message WHERE thread_id = thread.id ORDER BY received_at, id LIMIT 1), '')
		WHERE id IN (SELECT id FROM temp.forget_thread)`); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM thread WHERE message_count = 0 AND id IN (SELECT id FROM temp.forget_thread)`)
	return err
}
