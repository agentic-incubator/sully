package embed

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/store"
)

func TestSchemeIsKeptAsOneShortLine(t *testing.T) {
	s := Scheme{Model: "nomic-embed-text", Dims: 768, Cut: 0, Text: "nomic/1"}
	line := s.String()
	if line != `{"model":"nomic-embed-text","dims":768,"cut":0,"text":"nomic/1"}` {
		t.Errorf("String = %s", line)
	}
	if got, ok := ParseScheme(line); !ok || got != s {
		t.Errorf("ParseScheme(String) = %+v, %v", got, ok)
	}
	for _, bad := range []string{"", "nomic-embed-text", "{}", `{"model":"m","dims":0,"cut":0,"text":"none/1"}`, `{"model":"","dims":8,"cut":0,"text":"none/1"}`,
		`{"model":"m","dims":8,"cut":-1,"text":"none/1"}`, `{"model":"m","dims":8,"cut":0,"text":""}`, `{"model":"m","dims":8,"cut":0,"text":"none/1","more":1}`, `[1]`} {
		if got, ok := ParseScheme(bad); ok || got != (Scheme{}) {
			t.Errorf("ParseScheme(%q) = %+v, %v; want it refused", bad, got, ok)
		}
	}
	if got := TextScheme("nomic-embed-text:v1.5"); got != fmt.Sprintf("nomic/%d", PrefixVersion) {
		t.Errorf("TextScheme = %q", got)
	}
	if got := TextScheme("bge-m3"); got != fmt.Sprintf("none/%d", PrefixVersion) {
		t.Errorf("TextScheme = %q", got)
	}

	made := Scheme{Model: "nomic-embed-text", Dims: 256, Cut: 256, Text: TextScheme("nomic-embed-text")}
	for _, c := range []struct {
		model string
		cut   int
		want  bool
	}{
		{"nomic-embed-text", 256, true},
		{"nomic-embed-text", 0, false},   // the setting was removed: the whole vector is wanted now
		{"nomic-embed-text", 128, false}, // a smaller cut
		{"mxbai-embed-large", 256, false},
	} {
		if got := made.MadeFor(c.model, c.cut); got != c.want {
			t.Errorf("MadeFor(%q, %d) = %v, want %v", c.model, c.cut, got, c.want)
		}
	}
	if !made.Comparable("nomic-embed-text", 256) || made.Comparable("nomic-embed-text", 768) || made.Comparable("bge-m3", 256) {
		t.Error("Comparable must hold for the same model and size only")
	}
	old := made
	old.Text = "nomic/0"
	if old.MadeFor("nomic-embed-text", 256) || old.Comparable("nomic-embed-text", 256) {
		t.Error("vectors made with other labels are not made for, or comparable with, today's")
	}
}

// The labels in prefix.go are part of how a vector is made. This holds them still: whoever changes one
// must raise PrefixVersion, or indexes made with the old label would be compared with the new.
func TestPrefixVersionCoversTheLabels(t *testing.T) {
	var b strings.Builder
	for _, s := range prefixSchemes {
		fmt.Fprintf(&b, "%s|%s|%q|%q\n", s.name, s.match, s.document("S", "B"), s.query("Q"))
	}
	const labelsOfVersion1 = `none|embeddinggemma-2|"S\n\nB"|"Q"
embeddinggemma|embeddinggemma|"title: S | text: B"|"task: search result | query: Q"
nomic|nomic-embed-text|"search_document: S\n\nB"|"search_query: Q"
qwen3|qwen3-embedding|"S\n\nB"|"Instruct: Given a search query, retrieve the emails that answer it\nQuery:Q"
mxbai|mxbai-embed-large|"S\n\nB"|"Represent this sentence for searching relevant passages: Q"
`
	if PrefixVersion != 1 {
		t.Fatalf("PrefixVersion is %d: put the labels of that version in this test", PrefixVersion)
	}
	if got := b.String(); got != labelsOfVersion1 {
		t.Errorf("the labels changed. Raise PrefixVersion, so that existing indexes are embedded again, and update this test.\n got:\n%s\nwant:\n%s", got, labelsOfVersion1)
	}
}

// vectorKinds returns the model and size of the stored vectors, as "model/dims" with how many of each.
func (w *world) vectorKinds() map[string]int {
	w.t.Helper()
	rows, err := w.db.Reader().Query(`SELECT model || '/' || dims, count(*) FROM embedding GROUP BY 1`)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]int{}
	for rows.Next() {
		var kind string
		var n int
		if err := rows.Scan(&kind, &n); err != nil {
			w.t.Fatal(err)
		}
		out[kind] = n
	}
	if err := rows.Err(); err != nil {
		w.t.Fatal(err)
	}
	return out
}

func (w *world) recorded() (Scheme, bool) {
	w.t.Helper()
	s, ok, err := ReadScheme(context.Background(), w.db.Reader())
	if err != nil {
		w.t.Fatal(err)
	}
	return s, ok
}

func (w *world) requests() int { return len(w.srv.seen()) }

func TestIndexerRecordsHowTheVectorsWereMade(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	if _, ok := w.recorded(); ok {
		t.Fatal("an index with no vectors must not say how they were made")
	}
	for i := range 5 {
		w.deliver(fmt.Sprintf("m%d@acme.example", i), fmt.Sprintf("Note %d", i), "Body.", time.Duration(i)*time.Hour)
	}
	ix := w.indexer()
	if done, err := ix.Run(ctx, 0); err != nil || done != 5 {
		t.Fatalf("Run = %d, %v", done, err)
	}
	want := Scheme{Model: testModel, Dims: 32, Cut: 0, Text: fmt.Sprintf("nomic/%d", PrefixVersion)}
	if got, ok := w.recorded(); !ok || got != want {
		t.Fatalf("recorded scheme = %+v, %v; want %+v", got, ok, want)
	}
	if got, err := w.db.Meta(ctx, store.MetaEmbedScheme); err != nil || got != want.String() {
		t.Errorf("the index keeps %q, %v", got, err)
	}

	// Nothing changed: another run, by the same indexer or a new one, asks the model for nothing.
	asked := w.requests()
	for _, again := range []*Indexer{ix, w.indexer()} {
		if done, err := again.Run(ctx, 0); err != nil || done != 0 {
			t.Errorf("a second run = %d, %v; want nothing to do", done, err)
		}
	}
	if w.requests() != asked || w.embedded() != 5 {
		t.Errorf("a run with nothing new sent %d requests and left %d vectors", w.requests()-asked, w.embedded())
	}
	// New mail joins the vectors that are there.
	w.deliver("new@acme.example", "One more", "Body.", 0)
	if done, err := w.indexer().Run(ctx, 0); err != nil || done != 1 || w.embedded() != 6 {
		t.Errorf("new mail: done %d, %v, %d vectors", done, err, w.embedded())
	}
	if len(w.logs) != 0 {
		t.Errorf("nothing changed, yet the indexer said %q", w.logs)
	}
}

func TestIndexerEmbedsAgainWhenTheSchemeChanges(t *testing.T) {
	ctx := context.Background()
	const mails = 5
	for _, tc := range []struct {
		name string
		// change alters the settings, the model server or the index after a first run, and may deliver
		// new mail; it returns the indexer for the second run.
		change   func(t *testing.T, w *world) *Indexer
		newMail  int
		wantKind string
		want     Scheme
	}{
		{
			name: "another model",
			change: func(_ *testing.T, w *world) *Indexer {
				ix := w.indexer()
				ix.Model = "mxbai-embed-large"
				ix.Client.(*Client).Model = "mxbai-embed-large"
				return ix
			},
			wantKind: "mxbai-embed-large/32",
			want:     Scheme{Model: "mxbai-embed-large", Dims: 32, Text: TextScheme("mxbai-embed-large")},
		},
		{
			// The settings ask for shorter vectors. Nothing is waiting, and the model's name is the same.
			name: "another dims setting",
			change: func(_ *testing.T, w *world) *Indexer {
				ix := w.indexer()
				ix.Client.(*Client).Dims = 16
				return ix
			},
			wantKind: testModel + "/16",
			want:     Scheme{Model: testModel, Dims: 16, Cut: 16, Text: TextScheme(testModel)},
		},
		{
			// The model was replaced under the same name and now returns longer vectors. Nothing in the
			// settings shows it; the first new mail does.
			name: "another size under the same name",
			change: func(_ *testing.T, w *world) *Indexer {
				w.srv.mu.Lock()
				w.srv.dims = 48
				w.srv.mu.Unlock()
				w.deliver("new@acme.example", "One more", "Body.", 0)
				return w.indexer()
			},
			newMail:  1,
			wantKind: testModel + "/48",
			want:     Scheme{Model: testModel, Dims: 48, Text: TextScheme(testModel)},
		},
		{
			// The index was made by a sully whose labels for this model were different.
			name: "other labels",
			change: func(t *testing.T, w *world) *Indexer {
				old := Scheme{Model: testModel, Dims: 32, Text: "nomic/0"}
				if err := w.db.SetMeta(ctx, store.MetaEmbedScheme, old.String()); err != nil {
					t.Fatal(err)
				}
				return w.indexer()
			},
			wantKind: testModel + "/32",
			want:     Scheme{Model: testModel, Dims: 32, Text: TextScheme(testModel)},
		},
		{
			name: "a note that cannot be read",
			change: func(t *testing.T, w *world) *Indexer {
				if err := w.db.SetMeta(ctx, store.MetaEmbedScheme, "nomic-embed-text, I think"); err != nil {
					t.Fatal(err)
				}
				return w.indexer()
			},
			wantKind: testModel + "/32",
			want:     Scheme{Model: testModel, Dims: 32, Text: TextScheme(testModel)},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			for i := range mails {
				w.deliver(fmt.Sprintf("m%d@acme.example", i), fmt.Sprintf("Note %d", i), "Body.", time.Duration(i+1)*time.Hour)
			}
			if done, err := w.indexer().Run(ctx, 0); err != nil || done != mails {
				t.Fatalf("first run = %d, %v", done, err)
			}
			ix := tc.change(t, w)
			total := mails + tc.newMail
			done, err := ix.Run(ctx, 0)
			if err != nil || done != total {
				t.Fatalf("the run after the change = %d, %v; want all %d messages embedded again", done, err, total)
			}
			// Every vector is of the new kind: the index never mixes two.
			if kinds := w.vectorKinds(); len(kinds) != 1 || kinds[tc.wantKind] != total {
				t.Errorf("vectors by kind = %v, want %d of %s", kinds, total, tc.wantKind)
			}
			if got, ok := w.recorded(); !ok || got != tc.want {
				t.Errorf("recorded scheme = %+v, %v; want %+v", got, ok, tc.want)
			}
			if len(w.logs) != 1 || !strings.Contains(w.logs[0], "5 messages will be indexed again") {
				t.Errorf("the indexer said %q, want one line saying 5 messages are indexed again", w.logs)
			}
			if n := w.waiting(ix.Model); n != 0 {
				t.Errorf("%d messages still wait", n)
			}
			// And it settles: the next run has nothing to do.
			asked := w.requests()
			if done, err := ix.Run(ctx, 0); err != nil || done != 0 || w.requests() != asked {
				t.Errorf("the run after that = %d, %v, %d requests; want nothing to do", done, err, w.requests()-asked)
			}
		})
	}
}

// A changed setting that names a model nobody can reach (a typing mistake, a server that is not running)
// must not cost the vectors that are there: the run stops and the index is left as it was.
func TestIndexerKeepsTheOldVectorsWhenTheNewModelCannotBeUsed(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	for i := range 4 {
		w.deliver(fmt.Sprintf("m%d@acme.example", i), fmt.Sprintf("Note %d", i), "Body.", time.Duration(i+1)*time.Hour)
	}
	if _, err := w.indexer().Run(ctx, 0); err != nil {
		t.Fatal(err)
	}
	was, _ := w.recorded()
	changed := func() *Indexer {
		ix := w.indexer()
		ix.Model = "bge-m3"
		ix.Client.(*Client).Model = "bge-m3"
		return ix
	}
	var probe []string
	down := changed()
	down.Client = embedFunc(func(_ context.Context, texts []string) ([][]float32, error) {
		probe = append(probe, texts...)
		return nil, ErrModelMissing
	})
	done, err := down.Run(ctx, 0)
	if !errors.Is(err, ErrModelMissing) || done != 0 || !strings.Contains(err.Error(), "left as it is") {
		t.Fatalf("Run with a model that is not there = %d, %v; want it to stop and say the index was left alone", done, err)
	}
	if got, ok := w.recorded(); !ok || got != was || w.embedded() != 4 || w.vectorKinds()[testModel+"/32"] != 4 {
		t.Fatalf("after the failed run: scheme %+v (%v), vectors %v; want everything as it was", got, ok, w.vectorKinds())
	}
	// The model was asked for one vector only, of a word that is no mail's.
	if len(probe) != 1 || probe[0] != "sully" {
		t.Errorf("the model was sent %q before anything was dropped, want one fixed word", probe)
	}

	// With the model there, the change goes through.
	if done, err := changed().Run(ctx, 0); err != nil || done != 4 {
		t.Fatalf("the next run = %d, %v; want all 4", done, err)
	}
	want := Scheme{Model: "bge-m3", Dims: 32, Text: TextScheme("bge-m3")}
	if got, ok := w.recorded(); !ok || got != want || w.vectorKinds()["bge-m3/32"] != 4 {
		t.Errorf("recorded scheme = %+v, %v, vectors %v; want %+v", got, ok, w.vectorKinds(), want)
	}
}

// A run that is stopped between dropping the old vectors and storing the first new one leaves an index
// that says nothing about how its vectors are made. The next run carries on from there.
func TestIndexerCarriesOnAfterAnInterruptedChange(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	for i := range 4 {
		w.deliver(fmt.Sprintf("m%d@acme.example", i), fmt.Sprintf("Note %d", i), "Body.", time.Duration(i+1)*time.Hour)
	}
	if _, err := w.indexer().Run(ctx, 0); err != nil {
		t.Fatal(err)
	}
	changed := func() *Indexer {
		ix := w.indexer()
		ix.Model = "bge-m3"
		ix.Client.(*Client).Model = "bge-m3"
		return ix
	}
	// The model answers the first question and is gone for the mail itself.
	calls := 0
	stopped := changed()
	stopped.Client = embedFunc(func(_ context.Context, texts []string) ([][]float32, error) {
		if calls++; calls > 1 {
			return nil, ErrServerDown
		}
		return [][]float32{fakeVector(texts[0], 32)}, nil
	})
	if done, err := stopped.Run(ctx, 0); !errors.Is(err, ErrServerDown) || done != 0 {
		t.Fatalf("the interrupted run = %d, %v", done, err)
	}
	if _, ok := w.recorded(); ok || w.embedded() != 0 {
		t.Fatalf("after the interrupted change: scheme recorded %v, %d vectors; want neither", ok, w.embedded())
	}
	if done, err := changed().Run(ctx, 0); err != nil || done != 4 {
		t.Fatalf("the next run = %d, %v; want all 4", done, err)
	}
	want := Scheme{Model: "bge-m3", Dims: 32, Text: TextScheme("bge-m3")}
	if got, ok := w.recorded(); !ok || got != want {
		t.Errorf("recorded scheme = %+v, %v; want %+v", got, ok, want)
	}
}

// queueOnly is an index that cannot remember how its vectors were made.
type queueOnly struct{ Queue }

func TestIndexerWorksWithAStoreThatKeepsNoScheme(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	w.deliver("m1@acme.example", "Note", "Body.", time.Hour)
	ix := w.indexer()
	ix.Store = queueOnly{w.db}
	if done, err := ix.Run(ctx, 0); err != nil || done != 1 {
		t.Fatalf("Run = %d, %v", done, err)
	}
	if _, ok := w.recorded(); ok {
		t.Error("a store that keeps no scheme was written one")
	}
}

// Vectors of different sizes in one answer are a broken model, not something to store.
func TestIndexerRefusesVectorsOfDifferentSizes(t *testing.T) {
	ctx := context.Background()
	w := newWorld(t)
	w.deliver("m1@acme.example", "Note one", "Body.", time.Hour)
	w.deliver("m2@acme.example", "Note two", "Body.", 2*time.Hour)
	ix := w.indexer()
	ix.Client = embedFunc(func(_ context.Context, texts []string) ([][]float32, error) {
		out := make([][]float32, len(texts))
		for i := range texts {
			out[i] = fakeVector(texts[i], 8+8*i)
		}
		return out, nil
	})
	if done, err := ix.Run(ctx, 0); err == nil || done != 0 || !strings.Contains(err.Error(), "different sizes") {
		t.Fatalf("Run = %d, %v; want it refused", done, err)
	}
	if _, ok := w.recorded(); ok || w.embedded() != 0 {
		t.Error("nothing may be stored or recorded from such an answer")
	}
}
