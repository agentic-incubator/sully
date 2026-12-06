package embed

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"math/rand/v2"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/store"
)

// seedVectors gives each of n made-up messages a random vector and returns them by message id.
func seedVectors(t *testing.T, w *world, n, dims int, model string) map[int64][]float32 {
	t.Helper()
	rng := rand.New(rand.NewPCG(42, uint64(dims))) //nolint:gosec // seeded on purpose: the test must repeat exactly
	out := map[int64][]float32{}
	for i := range n {
		id := w.deliver(fmt.Sprintf("v%03d@acme.example", i), fmt.Sprintf("Note %d", i), "Body.", time.Duration(i)*time.Minute)
		v := randomVector(rng, dims)
		q, norm := Quantize(v)
		if err := w.db.PutEmbedding(context.Background(), id, model, q, norm, testNow); err != nil {
			t.Fatal(err)
		}
		out[id] = v
	}
	return out
}

// bruteForce ranks the same vectors with Cosine, the slow and obvious way.
func bruteForce(vectors map[int64][]float32, q []int8, qnorm float64, allow func(int64) bool) []Hit {
	var out []Hit
	for id, v := range vectors {
		if allow != nil && !allow(id) {
			continue
		}
		dv, dn := Quantize(v)
		out = append(out, Hit{MessageID: id, Score: Cosine(q, dv, qnorm, dn)})
	}
	sort.Slice(out, func(i, j int) bool { return better(out[i], out[j]) })
	return out
}

func TestSearchRanksByCosine(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	const dims = 64
	vectors := seedVectors(t, w, 120, dims, testModel)
	rng := rand.New(rand.NewPCG(7, 7)) //nolint:gosec // seeded on purpose: the test must repeat exactly
	q, qnorm := Quantize(randomVector(rng, dims))
	want := bruteForce(vectors, q, qnorm, nil)

	got, err := Search(ctx, w.db.Reader(), testModel, q, qnorm, 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 10 {
		t.Fatalf("got %d hits, want 10", len(got))
	}
	for i := range got {
		if got[i].MessageID != want[i].MessageID || math.Abs(got[i].Score-want[i].Score) > 1e-12 {
			t.Errorf("hit %d = %+v, want %+v", i, got[i], want[i])
		}
	}

	// A limit larger than the index returns everything, still in order.
	all, err := Search(ctx, w.db.Reader(), testModel, q, qnorm, 1000, nil)
	if err != nil || len(all) != 120 {
		t.Fatalf("limit 1000: %d hits, %v", len(all), err)
	}
	if !sort.SliceIsSorted(all, func(i, j int) bool { return better(all[i], all[j]) }) {
		t.Error("hits are not best first")
	}

	// A filter leaves messages out before ranking.
	even := func(id int64) bool { return id%2 == 0 }
	filtered, err := Search(ctx, w.db.Reader(), testModel, q, qnorm, 5, even)
	if err != nil {
		t.Fatal(err)
	}
	wantFiltered := bruteForce(vectors, q, qnorm, even)
	for i := range filtered {
		if filtered[i].MessageID%2 != 0 || filtered[i].MessageID != wantFiltered[i].MessageID {
			t.Errorf("filtered hit %d = %+v, want %+v", i, filtered[i], wantFiltered[i])
		}
	}

	// A message's own vector finds itself first, with a score of 1.
	var selfID int64
	for id := range vectors {
		selfID = max(selfID, id)
	}
	sq, sn := Quantize(vectors[selfID])
	self, err := Search(ctx, w.db.Reader(), testModel, sq, sn, 1, nil)
	if err != nil || len(self) != 1 || self[0].MessageID != selfID || math.Abs(self[0].Score-1) > 1e-12 {
		t.Errorf("searching for a stored vector: %+v, %v", self, err)
	}
}

func TestSearchComparesLikeWithLike(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	seedVectors(t, w, 10, 64, testModel)
	rng := rand.New(rand.NewPCG(9, 9)) //nolint:gosec // seeded on purpose: the test must repeat exactly
	q, qnorm := Quantize(randomVector(rng, 64))
	tests := []struct {
		name  string
		model string
		q     []int8
		qnorm float64
		limit int
		want  int
	}{
		{"same model and size", testModel, q, qnorm, 5, 5},
		{"another model's vectors are never compared", "embeddinggemma", q, qnorm, 5, 0},
		{"another size is never compared", testModel, q[:32], qnorm, 5, 0},
		{"no limit, no hits", testModel, q, qnorm, 0, 0},
		{"a zero query finds nothing", testModel, make([]int8, 64), 0, 5, 0},
		{"an empty query finds nothing", testModel, nil, 1, 5, 0},
	}
	for _, tt := range tests {
		got, err := Search(ctx, w.db.Reader(), tt.model, tt.q, tt.qnorm, tt.limit, nil)
		if err != nil || len(got) != tt.want {
			t.Errorf("%s: %d hits, %v; want %d", tt.name, len(got), err, tt.want)
		}
	}
}

func TestSearchTiesGoToTheNewerMessage(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	v := []float32{1, 2, 3, 4}
	q, norm := Quantize(v)
	var ids []int64
	for i := range 5 {
		id := w.deliver(fmt.Sprintf("same%d@acme.example", i), "Same", "Body.", time.Duration(i)*time.Minute)
		if err := w.db.PutEmbedding(ctx, id, testModel, q, norm, testNow); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] > ids[j] })
	for range 3 {
		got, err := Search(ctx, w.db.Reader(), testModel, q, norm, 3, nil)
		if err != nil || len(got) != 3 {
			t.Fatal(got, err)
		}
		for i := range got {
			if got[i].MessageID != ids[i] {
				t.Errorf("hit %d is message %d, want %d", i, got[i].MessageID, ids[i])
			}
		}
	}
}

func TestSearchWorksOnAReadOnlyIndex(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	seedVectors(t, w, 20, 16, testModel)
	path := w.db.Path()
	if err := w.db.Close(); err != nil {
		t.Fatal(err)
	}
	ro, err := store.OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ro.Close() }()
	rng := rand.New(rand.NewPCG(3, 3)) //nolint:gosec // seeded on purpose: the test must repeat exactly
	q, qnorm := Quantize(randomVector(rng, 16))
	got, err := Search(ctx, ro.Reader(), testModel, q, qnorm, 5, nil)
	if err != nil || len(got) != 5 {
		t.Fatalf("Search on a read-only index: %d hits, %v", len(got), err)
	}
}

func TestSearchStopsWhenCancelled(t *testing.T) {
	w := newWorld(t)
	seedVectors(t, w, 5, 16, testModel)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	q, qnorm := Quantize([]float32{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16})
	if _, err := Search(ctx, w.db.Reader(), testModel, q, qnorm, 5, nil); err == nil {
		t.Fatal("a cancelled search should return an error")
	}
}

func TestDotMatchesCosine(t *testing.T) {
	rng := rand.New(rand.NewPCG(11, 11)) //nolint:gosec // seeded on purpose: the test must repeat exactly
	for _, dims := range []int{1, 2, 3, 4, 5, 7, 8, 9, 255, 768, 1024} {
		a, na := Quantize(randomVector(rng, dims))
		b, nb := Quantize(randomVector(rng, dims))
		got := float64(dot(a, store.VectorBlob(b))) / (na * nb)
		if want := Cosine(a, b, na, nb); math.Abs(got-want) > 1e-12 {
			t.Errorf("%d dims: dot gives %v, Cosine gives %v", dims, got, want)
		}
	}
	// The extremes fit: -127 * -127 over many dimensions.
	lo := make([]int8, 4096)
	for i := range lo {
		lo[i] = -127
	}
	if got := dot(lo, store.VectorBlob(lo)); got != 4096*127*127 {
		t.Errorf("dot of the extremes = %d", got)
	}
}

// seedBench fills an index with n random vectors in one go, straight into the embedding table: going
// through the store one message at a time would take minutes and measure nothing more.
func seedBench(b *testing.B, n, dims int) *store.DB {
	b.Helper()
	path := filepath.Join(b.TempDir(), "sully.db")
	d, err := store.Open(path)
	if err != nil {
		b.Fatal(err)
	}
	if err := d.Close(); err != nil {
		b.Fatal(err)
	}
	rw, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		b.Fatal(err)
	}
	tx, err := rw.Begin()
	if err != nil {
		b.Fatal(err)
	}
	ins, err := tx.Prepare(`INSERT INTO embedding (message_id, model, dims, vector, norm) VALUES (?, ?, ?, ?, ?)`)
	if err != nil {
		b.Fatal(err)
	}
	rng := rand.New(rand.NewPCG(100, 768)) //nolint:gosec // seeded on purpose: the benchmark must repeat exactly
	for id := 1; id <= n; id++ {
		q, norm := Quantize(randomVector(rng, dims))
		if _, err := ins.Exec(id, testModel, dims, store.VectorBlob(q), norm); err != nil {
			b.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
	if err := rw.Close(); err != nil {
		b.Fatal(err)
	}
	ro, err := store.OpenReadOnly(path)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = ro.Close() })
	return ro
}

// The design promises a search over 100,000 messages in "well under a second" with no SQLite extension.
// Run it with: go test ./internal/embed -run '^$' -bench Search100k -benchtime 5x
func BenchmarkSearch100k(b *testing.B) {
	if testing.Short() {
		b.Skip("builds a 100,000-message index; skipped with -short")
	}
	const n, dims = 100_000, 768
	ro := seedBench(b, n, dims)
	rng := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // seeded on purpose: the benchmark must repeat exactly
	q, qnorm := Quantize(randomVector(rng, dims))
	ctx := context.Background()
	if hits, err := Search(ctx, ro.Reader(), testModel, q, qnorm, 20, nil); err != nil || len(hits) != 20 {
		b.Fatalf("warm-up search: %d hits, %v", len(hits), err)
	}
	b.ResetTimer()
	for b.Loop() {
		hits, err := Search(ctx, ro.Reader(), testModel, q, qnorm, 20, nil)
		if err != nil || len(hits) != 20 {
			b.Fatalf("%d hits, %v", len(hits), err)
		}
	}
	b.ReportMetric(float64(b.Elapsed().Milliseconds())/float64(b.N), "ms/search")
}

// Mail that left its folder and was put aside is never a hit, with or without a filter of the caller's.
func TestSearchSkipsMailThatWasPutAside(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	const dims = 32
	vectors := seedVectors(t, w, 40, dims, testModel)
	rng := rand.New(rand.NewPCG(11, 11)) //nolint:gosec // seeded on purpose: the test must repeat exactly
	q, qnorm := Quantize(randomVector(rng, dims))
	best := bruteForce(vectors, q, qnorm, nil)

	// The three best hits leave their folder: the folder's listing no longer holds them.
	gone := map[int64]bool{best[0].MessageID: true, best[1].MessageID: true, best[2].MessageID: true}
	var folderID, accountID int64
	if err := w.db.Reader().QueryRow(`SELECT folder_id, account_id FROM message WHERE id = ?`, best[0].MessageID).Scan(&folderID, &accountID); err != nil {
		t.Fatal(err)
	}
	rows, err := w.db.Reader().Query(`SELECT id, message_id_hdr FROM message WHERE folder_id = ?`, folderID)
	if err != nil {
		t.Fatal(err)
	}
	var still []string
	for rows.Next() {
		var id int64
		var key string
		if err := rows.Scan(&id, &key); err != nil {
			t.Fatal(err)
		}
		if !gone[id] {
			still = append(still, key)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	_ = rows.Close()
	if n, err := w.db.MarkLeftFolder(ctx, accountID, folderID, still); err != nil || n != 3 {
		t.Fatalf("MarkLeftFolder = %d, %v; want 3", n, err)
	}

	present := func(id int64) bool { return !gone[id] }
	want := bruteForce(vectors, q, qnorm, present)
	for name, allow := range map[string]func(int64) bool{"no filter": nil, "a filter that allows everything": func(int64) bool { return true }} {
		got, err := Search(ctx, w.db.Reader(), testModel, q, qnorm, 1000, allow)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 37 {
			t.Fatalf("%s: %d hits, want the 37 that stayed", name, len(got))
		}
		for i := range got {
			if gone[got[i].MessageID] || got[i].MessageID != want[i].MessageID {
				t.Fatalf("%s: hit %d = %+v, want %+v", name, i, got[i], want[i])
			}
		}
	}
}
