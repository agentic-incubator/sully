package embed

import (
	"container/heap"
	"context"
	"database/sql"
	"sort"
	"strings"

	"github.com/agentic-incubator/sully/internal/store/schema"
)

// Hit is one message found by vector search. Score is the cosine similarity with the query: 1 means the
// same direction, 0 unrelated.
type Hit struct {
	MessageID int64   `json:"message_id"`
	Score     float64 `json:"score"`
}

// Search returns the limit messages whose vectors are closest to q, best first. It reads every vector
// of the model once on the read-only handle and keeps only the best few in memory: no SQLite extension
// is needed, and at 100,000 messages it takes a fraction of a second (see BenchmarkSearch100k).
//
// q and qnorm come from Quantize (or Client.EmbedQuery). Only vectors made by model with the same
// number of dimensions as q are compared. allow, when not nil, is asked for each message id and can
// leave a message out (for a sender, folder or date filter). Mail that left its folder and was put aside
// (store.ElsewherePath) is never returned, whatever allow says.
func Search(ctx context.Context, ro *sql.DB, model string, q []int8, qnorm float64, limit int, allow func(id int64) bool) ([]Hit, error) {
	if limit <= 0 || len(q) == 0 || qnorm == 0 {
		return nil, nil
	}
	aside, err := putAside(ctx, ro)
	if err != nil {
		return nil, err
	}
	rows, err := ro.QueryContext(ctx, `SELECT message_id, vector, norm FROM embedding WHERE model = ? AND dims = ?`, model, len(q))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	top := make(hitHeap, 0, limit+1)
	var (
		id   int64
		blob sql.RawBytes // points into the driver's buffer; used before the next row is read
		norm float64
	)
	for rows.Next() {
		if err := rows.Scan(&id, &blob, &norm); err != nil {
			return nil, err
		}
		if len(blob) != len(q) || norm == 0 || aside[id] {
			continue
		}
		if allow != nil && !allow(id) {
			continue
		}
		h := Hit{MessageID: id, Score: float64(dot(q, blob)) / (qnorm * norm)}
		if len(top) < limit {
			heap.Push(&top, h)
		} else if better(h, top[0]) {
			top[0] = h
			heap.Fix(&top, 0)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := []Hit(top)
	sort.Slice(out, func(i, j int) bool { return better(out[i], out[j]) })
	return out, nil
}

// putAsideSQL lists the messages under store.ElsewherePath. They are few (mail that left its folder and
// was not seen again), and the list is read through the index on message.folder_id.
var putAsideSQL = strings.Join([]string{`SELECT id FROM message WHERE`, schema.PutAside("")}, " ")

// putAside returns the ids of the messages that were put aside; nil when there are none.
func putAside(ctx context.Context, ro *sql.DB) (map[int64]bool, error) {
	rows, err := ro.QueryContext(ctx, putAsideSQL)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out map[int64]bool
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		if out == nil {
			out = map[int64]bool{}
		}
		out[id] = true
	}
	return out, rows.Err()
}

// dot is the dot product of an int8 vector and a stored one (one signed byte per dimension). Each
// product is at most 127*127, so even thousands of dimensions stay far inside an int32. Four running
// sums let the processor work on four numbers at once.
func dot(q []int8, b []byte) int32 {
	b = b[:len(q)]
	var s0, s1, s2, s3 int32
	i := 0
	for ; i+4 <= len(q); i += 4 {
		s0 += int32(q[i]) * int32(int8(b[i]))     //nolint:gosec // a stored byte is an int8 by definition
		s1 += int32(q[i+1]) * int32(int8(b[i+1])) //nolint:gosec // as above
		s2 += int32(q[i+2]) * int32(int8(b[i+2])) //nolint:gosec // as above
		s3 += int32(q[i+3]) * int32(int8(b[i+3])) //nolint:gosec // as above
	}
	for ; i < len(q); i++ {
		s0 += int32(q[i]) * int32(int8(b[i])) //nolint:gosec // as above
	}
	return s0 + s1 + s2 + s3
}

// better orders hits: higher score first, and for equal scores the newer message (higher id) first, so
// results never depend on the order rows happen to be read in.
func better(a, b Hit) bool {
	if a.Score != b.Score {
		return a.Score > b.Score
	}
	return a.MessageID > b.MessageID
}

// hitHeap keeps the worst of the best hits on top, ready to be replaced.
type hitHeap []Hit

func (h hitHeap) Len() int           { return len(h) }
func (h hitHeap) Less(i, j int) bool { return better(h[j], h[i]) }
func (h hitHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *hitHeap) Push(x any)        { *h = append(*h, x.(Hit)) }
func (h *hitHeap) Pop() any {
	old := *h
	n := len(old)
	x := old[n-1]
	*h = old[:n-1]
	return x
}
