package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
)

// VectorBlob turns an int8 vector into the bytes stored in embedding.vector: one byte per dimension.
func VectorBlob(v []int8) []byte {
	b := make([]byte, len(v))
	for i, x := range v {
		b[i] = byte(x) //nolint:gosec // G115: no overflow, the same eight bits stored as a byte (-1 is 0xff)
	}
	return b
}

// BlobVector is the reverse of VectorBlob.
func BlobVector(b []byte) []int8 {
	v := make([]int8, len(b))
	for i, x := range b {
		v[i] = int8(x) //nolint:gosec // G115: no overflow, the same eight bits read as a signed number (0xff is -1)
	}
	return v
}

// EmbedQueue lists messages of accounts that are turned on which have no embedding made by model (none
// at all, or one from another model). Newest first, so fresh mail becomes searchable first. limit 0
// means no limit.
func (d *DB) EmbedQueue(ctx context.Context, model string, limit int) ([]EmbedJob, error) {
	if limit <= 0 {
		limit = -1
	}
	rows, err := d.ro.QueryContext(ctx, `
		SELECT m.id, a.client_account_ref, f.client_ref, m.client_ref, m.message_id_hdr, m.subject
		FROM message m
		JOIN account a ON a.id = m.account_id
		JOIN folder f ON f.id = m.folder_id
		LEFT JOIN embedding e ON e.message_id = m.id
		WHERE a.enabled = 1 AND (e.message_id IS NULL OR e.model <> ?)
		ORDER BY m.received_at DESC, m.id DESC
		LIMIT ?`, model, limit)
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
