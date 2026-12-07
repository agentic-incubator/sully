package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/store/schema"
)

// VectorBlob turns an int8 vector into the bytes stored in embedding.vector: one byte per dimension.
func VectorBlob(v []int8) []byte { return schema.VectorBlob(v) }

// BlobVector is the reverse of VectorBlob.
func BlobVector(b []byte) []int8 { return schema.BlobVector(b) }

// embedQueueSQL lists what is waiting for a vector. Mail put aside under ElsewherePath is not: the mail
// client no longer has it where the index thinks, so its body could not be read anyway.
var embedQueueSQL = schema.Lines(`
	SELECT m.id, a.client_account_ref, f.client_ref, m.client_ref, m.message_id_hdr, m.subject
	FROM message m
	JOIN account a ON a.id = m.account_id
	JOIN folder f ON f.id = m.folder_id
	LEFT JOIN embedding e ON e.message_id = m.id
	WHERE a.enabled = 1 AND`, schema.Present("m"), `AND (e.message_id IS NULL OR e.model <> ?)
	ORDER BY m.received_at DESC, m.id DESC
	LIMIT ?`)

// EmbedWaiting counts the messages EmbedQueue would list for model, without listing them.
func (d *DB) EmbedWaiting(ctx context.Context, model string) (int, error) {
	var n int
	err := d.ro.QueryRowContext(ctx, `SELECT count(*) FROM (`+embedQueueSQL+`)`, model, -1).Scan(&n)
	return n, err
}

// EmbedQueue lists messages of accounts that are turned on which have no embedding made by model (none
// at all, or one from another model). Newest first, so fresh mail becomes searchable first. limit 0
// means no limit. Mail that left its folder and was put aside (ElsewherePath) is not listed.
func (d *DB) EmbedQueue(ctx context.Context, model string, limit int) ([]EmbedJob, error) {
	if limit <= 0 {
		limit = -1
	}
	rows, err := d.ro.QueryContext(ctx, embedQueueSQL, model, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []EmbedJob
	for rows.Next() {
		var j EmbedJob
		var r bridge.MessageRef
		if err := rows.Scan(&j.MessageID, &r.AccountRef, &r.FolderRef, &r.Ref, &r.MessageID, &j.Subject); err != nil {
			return nil, err
		}
		r.MessageID = headerOf(r.MessageID)
		j.Ref = r
		out = append(out, j)
	}
	return out, rows.Err()
}

// PutEmbedding stores the vector for a message, replacing any earlier one, and notes on the message
// when and with which model it was embedded. The vector is the only trace of a body the index keeps.
func (d *DB) PutEmbedding(ctx context.Context, messageID int64, model string, vector []int8, norm float64, at time.Time) error {
	if model == "" || len(vector) == 0 {
		return errors.New("an embedding needs a model name and a vector")
	}
	return d.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE message SET embedded_at = ?, embed_model = ? WHERE id = ?`, unix(at), model, messageID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		_, err = tx.ExecContext(ctx, `
			INSERT INTO embedding (message_id, model, dims, vector, norm) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (message_id) DO UPDATE SET model = excluded.model, dims = excluded.dims, vector = excluded.vector, norm = excluded.norm`,
			messageID, model, len(vector), VectorBlob(vector), norm)
		return err
	})
}

// PutEmbeddings stores a batch of vectors, replacing earlier ones, in one transaction, and notes on each
// message when and with which model it was embedded. A message that is gone from the index (forgotten
// meanwhile) is passed over. It returns how many vectors it stored.
func (d *DB) PutEmbeddings(ctx context.Context, model string, rows []EmbeddingRow, at time.Time) (int, error) {
	if model == "" {
		return 0, errors.New("an embedding needs a model name")
	}
	for _, r := range rows {
		if len(r.Vector) == 0 {
			return 0, errors.New("an embedding needs a vector")
		}
	}
	stored := 0
	err := d.inTx(ctx, func(tx *sql.Tx) error {
		stored = 0
		mark, err := tx.PrepareContext(ctx, `UPDATE message SET embedded_at = ?, embed_model = ? WHERE id = ?`)
		if err != nil {
			return err
		}
		defer func() { _ = mark.Close() }()
		put, err := tx.PrepareContext(ctx, `
			INSERT INTO embedding (message_id, model, dims, vector, norm, subject_only) VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (message_id) DO UPDATE SET model = excluded.model, dims = excluded.dims, vector = excluded.vector,
			  norm = excluded.norm, subject_only = excluded.subject_only`)
		if err != nil {
			return err
		}
		defer func() { _ = put.Close() }()
		for _, r := range rows {
			res, err := mark.ExecContext(ctx, unix(at), model, r.MessageID)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				continue
			}
			without := 0
			if r.SubjectOnly {
				without = 1
			}
			if _, err := put.ExecContext(ctx, r.MessageID, model, len(r.Vector), VectorBlob(r.Vector), r.Norm, without); err != nil {
				return err
			}
			stored++
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return stored, nil
}

var subjectOnlySQL = schema.Lines(`
	SELECT m.id, a.client_account_ref, f.client_ref, m.client_ref, m.message_id_hdr, m.subject
	FROM embedding e
	JOIN message m ON m.id = e.message_id
	JOIN account a ON a.id = m.account_id
	JOIN folder f ON f.id = m.folder_id
	WHERE e.subject_only = 1 AND e.model = ? AND m.id > ? AND a.enabled = 1 AND`, schema.Present("m"), `
	ORDER BY m.id
	LIMIT ?`)

// SubjectOnlyQueue lists, in message order after afterID, up to limit messages whose vector for model was
// made without their text. The nightly job looks at them again once the mail app may have downloaded
// the text.
func (d *DB) SubjectOnlyQueue(ctx context.Context, model string, afterID int64, limit int) ([]EmbedJob, error) {
	if limit <= 0 {
		limit = -1
	}
	rows, err := d.ro.QueryContext(ctx, subjectOnlySQL, model, afterID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []EmbedJob
	for rows.Next() {
		var j EmbedJob
		var r bridge.MessageRef
		if err := rows.Scan(&j.MessageID, &r.AccountRef, &r.FolderRef, &r.Ref, &r.MessageID, &j.Subject); err != nil {
			return nil, err
		}
		r.MessageID = headerOf(r.MessageID)
		j.Ref = r
		out = append(out, j)
	}
	return out, rows.Err()
}

// SubjectOnlyCount counts the messages whose vector for model was made without their text.
func (d *DB) SubjectOnlyCount(ctx context.Context, model string) (int, error) {
	var n int
	err := d.ro.QueryRowContext(ctx, `SELECT count(*) FROM (`+subjectOnlySQL+`)`, model, 0, -1).Scan(&n)
	return n, err
}

// TextCheckRow is one message for `sully embed --check`: where it is, and how far search by meaning
// has got with it.
type TextCheckRow struct {
	AccountID   int64
	Email       string
	Ref         bridge.MessageRef
	Prepared    bool // has a vector for the model
	SubjectOnly bool // that vector was made without the text
}

var textCheckSQL = schema.Lines(`
	SELECT a.id, a.email, a.client_account_ref, f.client_ref, m.client_ref, m.message_id_hdr,
	       e.message_id IS NOT NULL AND e.model = ?, coalesce(e.subject_only, 0) = 1 AND e.model = ?
	FROM message m
	JOIN account a ON a.id = m.account_id
	JOIN folder f ON f.id = m.folder_id
	LEFT JOIN embedding e ON e.message_id = m.id
	WHERE a.enabled = 1 AND`, schema.Present("m"), `
	ORDER BY a.id, m.id`)

// EachTextCheck calls fn for every message of the turned-on accounts, account by account. fn returning
// an error stops it.
func (d *DB) EachTextCheck(ctx context.Context, model string, fn func(TextCheckRow) error) error {
	rows, err := d.ro.QueryContext(ctx, textCheckSQL, model, model)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var r TextCheckRow
		if err := rows.Scan(&r.AccountID, &r.Email, &r.Ref.AccountRef, &r.Ref.FolderRef, &r.Ref.Ref, &r.Ref.MessageID, &r.Prepared, &r.SubjectOnly); err != nil {
			return err
		}
		r.Ref.MessageID = headerOf(r.Ref.MessageID)
		if err := fn(r); err != nil {
			return err
		}
	}
	return rows.Err()
}

// ResetEmbeddings drops every vector in the index and records how vectors are made from now on, in one
// step, so the index never holds vectors of two kinds or a note that does not fit its vectors. scheme is
// the new value of the MetaEmbedScheme setting; "" removes the setting (the next vector stored writes it
// again). The messages stay, are no longer marked as embedded, and so are listed by EmbedQueue again.
// It returns how many vectors were dropped.
func (d *DB) ResetEmbeddings(ctx context.Context, scheme string) (dropped int64, err error) {
	err = d.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM embedding`)
		if err != nil {
			return err
		}
		if dropped, err = res.RowsAffected(); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE message SET embedded_at = 0, embed_model = '' WHERE embedded_at <> 0 OR embed_model <> ''`); err != nil {
			return err
		}
		if scheme == "" {
			_, err = tx.ExecContext(ctx, `DELETE FROM meta WHERE key = ?`, MetaEmbedScheme)
			return err
		}
		_, err = tx.ExecContext(ctx, `
			INSERT INTO meta (key, value) VALUES (?, ?)
			ON CONFLICT (key) DO UPDATE SET value = excluded.value`, MetaEmbedScheme, scheme)
		return err
	})
	if err != nil {
		return 0, err
	}
	return dropped, nil
}
