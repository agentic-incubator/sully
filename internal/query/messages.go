package query

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/embed"
	"github.com/agentic-incubator/sully/internal/store/schema"
)

// Message returns one message's summary. It answers for any message of an account that is turned on,
// also one that left its folder and was put aside (its Folder is then "(elsewhere)"): the caller holds
// its id already.
func (e *Engine) Message(ctx context.Context, id int64) (MessageSummary, error) {
	out, err := e.summaries(ctx, []int64{id})
	if err != nil {
		return MessageSummary{}, err
	}
	if len(out) == 0 {
		return MessageSummary{}, fmt.Errorf("message %d: %w", id, ErrNotFound)
	}
	return out[0], nil
}

// Ref returns what a bridge needs to find the message in the mail client: to read its body
// (bridge.Source.Body) or to open it. The query package itself never asks for a body.
func (e *Engine) Ref(ctx context.Context, id int64) (bridge.MessageRef, error) {
	var ref bridge.MessageRef
	err := e.ro.QueryRowContext(ctx, `
		SELECT ac.client_account_ref, f.client_ref, m.client_ref, m.message_id_hdr
		FROM message m JOIN account ac ON ac.id = m.account_id JOIN folder f ON f.id = m.folder_id
		WHERE m.id = ? AND ac.enabled = 1`, id).Scan(&ref.AccountRef, &ref.FolderRef, &ref.Ref, &ref.MessageID)
	if errors.Is(err, sql.ErrNoRows) {
		return bridge.MessageRef{}, fmt.Errorf("message %d: %w", id, ErrNotFound)
	}
	if err != nil {
		return bridge.MessageRef{}, err
	}
	ref.MessageID = schema.HeaderOfKey(ref.MessageID)
	return ref, nil
}

// Thread returns a conversation's messages, oldest first. Messages that left their folder and were put
// aside are left out.
func (e *Engine) Thread(ctx context.Context, threadID int64) ([]MessageSummary, error) {
	ids, err := e.ids(ctx, schema.Lines(`
		SELECT m.id FROM message m JOIN account ac ON ac.id = m.account_id
		WHERE m.thread_id = ? AND`, visible, `
		ORDER BY m.received_at, m.id`), threadID)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("thread %d: %w", threadID, ErrNotFound)
	}
	return e.summaries(ctx, ids)
}

// Similar returns the messages whose text means much the same as message id's, closest first. Score is
// the cosine similarity (1 = the same). It needs the message to have been indexed by `sully sync` or
// the watcher; otherwise it returns ErrNoEmbedding.
func (e *Engine) Similar(ctx context.Context, id int64, limit int) ([]MessageSummary, error) {
	if _, err := e.Message(ctx, id); err != nil {
		return nil, err
	}
	var (
		model string
		blob  []byte
		norm  float64
	)
	err := e.ro.QueryRowContext(ctx, `SELECT model, vector, norm FROM embedding WHERE message_id = ?`, id).Scan(&model, &blob, &norm)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("message %d: %w", id, ErrNoEmbedding)
	}
	if err != nil {
		return nil, err
	}
	q := schema.BlobVector(blob)
	limit = e.limit(limit)
	// A few spare hits, in case some belong to an account that is turned off.
	hits, err := embed.Search(ctx, e.ro, model, q, norm, limit+10, func(other int64) bool { return other != id })
	if err != nil {
		return nil, err
	}
	ids := make([]int64, len(hits))
	scores := make(map[int64]float64, len(hits))
	for i, h := range hits {
		ids[i] = h.MessageID
		scores[h.MessageID] = h.Score
	}
	out, err := e.summaries(ctx, ids)
	if err != nil {
		return nil, err
	}
	if len(out) > limit {
		out = out[:limit]
	}
	for i := range out {
		out[i].Score = scores[out[i].ID]
	}
	return out, nil
}
