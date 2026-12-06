package store

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strconv"
)

// Mail the person took back out of a month folder must stay where they put it, also after
// `sully forget` deleted everything sully knew about it and a later sync read it anew. The filing log
// that said so goes with the message, so Forget leaves one thing in its place: a keyed hash of the
// account and the Message-ID in the table held_back. Nothing about the mail can be read from it (no
// address, no subject, no date), and it cannot be matched to a message without the message itself and
// the key kept in this index. Candidates looks the hashes up and reports such mail as moved back.
//
// Mail without a Message-ID cannot be told apart again once it is forgotten, so it gets no mark.
//
// Forgetting everything (ForgetFilter.All) is the exception: it deletes the marks and the key as well,
// so that an emptied index holds nothing that came from mail.

// metaHeldBackKey is the meta key for the random key the hashes are made with (64 hex digits). It is
// made the first time a mark is written and never changes.
const metaHeldBackKey = "held_back_key"

const heldBackKeyBytes = 32

// What counts as taken back: the log says sully moved the message back (`sully unfile`), or the log
// says sully filed it and the message is no longer in the folder it was filed into (the person moved it
// on by hand). Both keep the filer away from the message as long as the log is there.
const takenBackSQL = `
	SELECT m.account_id, m.message_id_hdr
	FROM message m
	JOIN folder f ON f.id = m.folder_id
	WHERE (EXISTS (SELECT 1 FROM filing_log l WHERE l.message_id = m.id AND l.undone_at > 0)
	    OR EXISTS (SELECT 1 FROM filing_log l WHERE l.message_id = m.id AND l.confirmed_at > 0 AND l.undone_at = 0
	                 AND l.to_folder <> f.path))`

// takenBackForgottenSQL is the same among the messages Forget is about to delete.
const takenBackForgottenSQL = takenBackSQL + ` AND m.id IN (SELECT id FROM temp.forget_message)`

// rememberHeldBack writes a mark for every message the query lists. It runs inside Forget's
// transaction, before the messages and their filing log are deleted.
func rememberHeldBack(ctx context.Context, tx *sql.Tx, query string) error {
	type known struct {
		account int64
		header  string
	}
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	var marks []known
	for rows.Next() {
		var k known
		if err := rows.Scan(&k.account, &k.header); err != nil {
			_ = rows.Close()
			return err
		}
		if k.header = headerOf(k.header); k.header != "" {
			marks = append(marks, k)
		}
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil || len(marks) == 0 {
		return err
	}
	key, err := heldBackKey(ctx, tx)
	if err != nil {
		return err
	}
	for _, k := range marks {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO held_back (mark) VALUES (?)`, heldBackMark(key, k.account, k.header)); err != nil {
			return err
		}
	}
	return nil
}

// heldBackKey returns the key the marks are made with, making it first when there is none.
func heldBackKey(ctx context.Context, tx *sql.Tx) ([]byte, error) {
	var value string
	err := tx.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = ?`, metaHeldBackKey).Scan(&value)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if key, ok := parseHeldBackKey(value); ok {
		return key, nil
	}
	key := make([]byte, heldBackKeyBytes)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO meta (key, value) VALUES (?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value`, metaHeldBackKey, hex.EncodeToString(key))
	return key, err
}

func parseHeldBackKey(value string) ([]byte, bool) {
	key, err := hex.DecodeString(value)
	return key, err == nil && len(key) == heldBackKeyBytes
}

// heldBackMark is the keyed hash (HMAC-SHA-256) of an account and a Message-ID.
func heldBackMark(key []byte, accountID int64, header string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(strconv.FormatInt(accountID, 10)))
	h.Write([]byte{0})
	h.Write([]byte(header))
	return h.Sum(nil)
}

// markHeldBack sets UndoneAt on the candidates that carry a mark and have no log entry saying the same.
// The time of the first move back went with the log, so UndoneAt is then when sully read the mail anew.
func (d *DB) markHeldBack(ctx context.Context, cs []Candidate) error {
	if len(cs) == 0 {
		return nil
	}
	rows, err := d.ro.QueryContext(ctx, `SELECT mark FROM held_back`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	marks := map[string]bool{}
	for rows.Next() {
		var mark []byte
		if err := rows.Scan(&mark); err != nil {
			return err
		}
		marks[string(mark)] = true
	}
	if err := rows.Err(); err != nil || len(marks) == 0 {
		return err
	}
	value, err := d.Meta(ctx, metaHeldBackKey)
	if err != nil {
		return err
	}
	key, ok := parseHeldBackKey(value)
	if !ok {
		return nil // marks nobody can read any more: the mail is treated as new
	}
	for i := range cs {
		c := &cs[i]
		if !c.UndoneAt.IsZero() || c.MessageHdr == "" || !marks[string(heldBackMark(key, c.AccountID, c.MessageHdr))] {
			continue
		}
		if c.UndoneAt = c.FirstSeenAt; c.UndoneAt.IsZero() {
			c.UndoneAt = d.clock()
		}
	}
	return nil
}
