package store

import (
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// PutEmbeddings stores a batch in one step, passes over a message that is gone, and remembers which
// vectors were made from the subject alone; SubjectOnlyQueue lists those, in message order.
func TestPutEmbeddingsAndSubjectOnly(t *testing.T) {
	f := newFixture(t)
	a := f.put(t, mail("b1@example.org", "a@example.org", "One", 0))
	b := f.put(t, mail("b2@example.org", "a@example.org", "Two", time.Hour))
	c := f.put(t, mail("b3@example.org", "a@example.org", "Three", 2*time.Hour))
	rows := []EmbeddingRow{
		{MessageID: a, Vector: []int8{1, 2}, Norm: 2.2},
		{MessageID: b, Vector: []int8{3, 4}, Norm: 5, SubjectOnly: true},
		{MessageID: 9999, Vector: []int8{1}, Norm: 1},
		{MessageID: c, Vector: []int8{5, 6}, Norm: 7.8, SubjectOnly: true},
	}
	n, err := f.PutEmbeddings(ctx, "nomic-embed-text", rows, t0)
	if err != nil || n != 3 {
		t.Fatalf("PutEmbeddings = %d, %v; want 3", n, err)
	}
	if w, _ := f.EmbedWaiting(ctx, "nomic-embed-text"); w != 0 {
		t.Errorf("%d still waiting", w)
	}
	ids := func(after int64, limit int) []int64 {
		t.Helper()
		jobs, err := f.SubjectOnlyQueue(ctx, "nomic-embed-text", after, limit)
		if err != nil {
			t.Fatal(err)
		}
		var out []int64
		for _, j := range jobs {
			out = append(out, j.MessageID)
		}
		return out
	}
	if got := ids(0, 0); !slices.Equal(got, []int64{b, c}) {
		t.Errorf("subject-only queue %v, want %v", got, []int64{b, c})
	}
	if got := ids(b, 1); !slices.Equal(got, []int64{c}) {
		t.Errorf("after %d: %v", b, got)
	}
	if got := ids(0, 0); len(got) != 2 {
		t.Fatal("queue changed")
	}
	if n, _ := f.SubjectOnlyCount(ctx, "nomic-embed-text"); n != 2 {
		t.Errorf("SubjectOnlyCount = %d", n)
	}
	if n, _ := f.SubjectOnlyCount(ctx, "other-model"); n != 0 {
		t.Errorf("another model's count = %d", n)
	}
	// Made again with the text: no longer listed.
	if _, err := f.PutEmbeddings(ctx, "nomic-embed-text", []EmbeddingRow{{MessageID: b, Vector: []int8{9, 9}, Norm: 12.7}}, t0); err != nil {
		t.Fatal(err)
	}
	if got := ids(0, 0); !slices.Equal(got, []int64{c}) {
		t.Errorf("after preparing %d again: %v", b, got)
	}
	var seen, subjectOnly int
	if err := f.EachTextCheck(ctx, "nomic-embed-text", func(r TextCheckRow) error {
		seen++
		if !r.Prepared {
			t.Errorf("message %s not prepared", r.Ref.Ref)
		}
		if r.SubjectOnly {
			subjectOnly++
		}
		return nil
	}); err != nil || seen != 3 || subjectOnly != 1 {
		t.Errorf("EachTextCheck: %d rows, %d subject-only, %v", seen, subjectOnly, err)
	}
	if _, err := f.PutEmbeddings(ctx, "", rows, t0); err == nil {
		t.Error("stored without a model name")
	}
	if _, err := f.PutEmbeddings(ctx, "m", []EmbeddingRow{{MessageID: a}}, t0); err == nil {
		t.Error("stored an empty vector")
	}
}

// An index made before subject_only existed gets the column when it is opened, and its vectors count
// as made with their text.
func TestOpenAddsSubjectOnlyToAnOlderIndex(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sully.db")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.rw.Exec(`ALTER TABLE embedding DROP COLUMN subject_only`); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	d, err = Open(path)
	if err != nil {
		t.Fatalf("open an index without subject_only: %v", err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if n := one[int](t, d, `SELECT count(*) FROM pragma_table_info('embedding') WHERE name = 'subject_only'`); n != 1 {
		t.Fatal("subject_only was not added")
	}
}
