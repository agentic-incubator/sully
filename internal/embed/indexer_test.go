package embed

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/fake"
	"github.com/agentic-incubator/sully/internal/store"
	"github.com/agentic-incubator/sully/internal/store/storetest"
)

// Everything here is made up: Dana Reyes, Acme and the heron do not exist.

const (
	testModel = "nomic-embed-text"
	// planted is a sentence that appears only in message bodies. It must reach the model and nothing else.
	planted = "The heron lands on the frozen pond at midnight."
)

var testNow = time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)

// world is a made-up mail client, a temporary index that has recorded its messages, and a made-up
// embeddings server.
type world struct {
	t       *testing.T
	db      *store.DB
	mail    *fake.Client
	srv     *fakeServer
	account store.Account
	logs    []string
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, db: storetest.OpenTemp(t), mail: fake.New(""), srv: newFakeServer(t, 32)}
	ctx := context.Background()
	acct := w.mail.AddAccount("g", bridge.ProviderGmail, "dana@example.com")
	var err error
	if w.account, err = w.db.UpsertAccount(ctx, acct); err != nil {
		t.Fatal(err)
	}
	folders, err := w.mail.Folders(ctx, "g")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range folders {
		if _, err := w.db.UpsertFolder(ctx, w.account.ID, f); err != nil {
			t.Fatal(err)
		}
	}
	return w
}

// deliver puts a message in the made-up client's Inbox and records its metadata in the index.
func (w *world) deliver(id, subject, body string, age time.Duration) int64 {
	w.t.Helper()
	m := w.mail.Deliver("g", "INBOX", bridge.Message{
		MessageID: id, Subject: subject, Date: testNow.Add(-age),
		From: bridge.Address{Name: "Sam Okafor", Email: "sam@acme.example"},
		To:   []bridge.Address{{Name: "Dana Reyes", Email: "dana@example.com"}},
	}, body)
	return w.record(m)
}

func (w *world) record(m bridge.Message) int64 {
	w.t.Helper()
	id, _, err := w.db.UpsertMessage(context.Background(), w.account.ID, m, w.mail.ClientLink(m.MessageID), testNow)
	if err != nil {
		w.t.Fatal(err)
	}
	return id
}

func (w *world) indexer() *Indexer {
	return &Indexer{
		Store: w.db, Source: w.mail, Model: testModel,
		Client: &Client{BaseURL: w.srv.URL + "/v1", Model: testModel, LocalOnly: true},
		Now:    func() time.Time { return testNow },
		Log:    func(format string, args ...any) { w.logs = append(w.logs, fmt.Sprintf(format, args...)) },
	}
}

func (w *world) embedded() int {
	w.t.Helper()
	var n int
	if err := w.db.Reader().QueryRow(`SELECT count(*) FROM embedding`).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

func (w *world) waiting(model string) int {
	w.t.Helper()
	jobs, err := w.db.EmbedQueue(context.Background(), model, 0)
	if err != nil {
		w.t.Fatal(err)
	}
	return len(jobs)
}

func (w *world) inputs() []string {
	var out []string
	for _, r := range w.srv.seen() {
		out = append(out, r...)
	}
	return out
}

// bodyFunc and embedFunc let a test stand in for the mail client or the model.
type bodyFunc func(ctx context.Context, ref bridge.MessageRef, maxChars int) (bridge.Body, error)

func (f bodyFunc) Body(ctx context.Context, ref bridge.MessageRef, maxChars int) (bridge.Body, error) {
	return f(ctx, ref, maxChars)
}

type embedFunc func(ctx context.Context, texts []string) ([][]float32, error)

func (f embedFunc) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	return f(ctx, texts)
}

func TestIndexerEmbedsEveryWaitingMessage(t *testing.T) {
	w := newWorld(t)
	ids := map[string]int64{}
	for i := range 40 {
		id := fmt.Sprintf("m%02d@acme.example", i)
		ids[id] = w.deliver(id, fmt.Sprintf("Kitchen remodel quote %d", i), fmt.Sprintf("Hello Dana, here is revision %d. %s", i, planted), time.Duration(i)*time.Hour)
	}
	ix := w.indexer()
	done, err := ix.Run(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if done != 40 || w.embedded() != 40 || w.waiting(testModel) != 0 {
		t.Fatalf("done=%d embedded=%d waiting=%d, want 40, 40, 0", done, w.embedded(), w.waiting(testModel))
	}
	reqs := w.srv.seen()
	if len(reqs) != 3 || len(reqs[0]) != DefaultBatch || len(reqs[2]) != 8 {
		t.Errorf("40 messages should go to the model as 16, 16 and 8; got %d requests", len(reqs))
	}
	// The model was given the subject and the body, with the label nomic wants.
	want := "search_document: Kitchen remodel quote 0\n\nHello Dana, here is revision 0. " + planted
	if got := reqs[0][0]; got != want {
		t.Errorf("newest message was sent as %q, want %q", got, want)
	}
	// The index holds the vector for exactly that text, as int8, with when and by which model.
	var blob []byte
	var norm float64
	var dims int
	var model string
	var at int64
	err = w.db.Reader().QueryRow(`
		SELECT e.vector, e.norm, e.dims, e.model, m.embedded_at FROM embedding e JOIN message m ON m.id = e.message_id
		WHERE e.message_id = ?`, ids["m00@acme.example"]).Scan(&blob, &norm, &dims, &model, &at)
	if err != nil {
		t.Fatal(err)
	}
	q, n := Quantize(fakeVector(want, 32))
	if !bytes.Equal(blob, store.VectorBlob(q)) || norm != n || dims != 32 || model != testModel || at != testNow.Unix() {
		t.Errorf("stored embedding does not match the vector for the message's text (dims=%d model=%s at=%d)", dims, model, at)
	}
	// A second run has nothing to do and asks the model for nothing.
	done, err = ix.Run(context.Background(), 0)
	if err != nil || done != 0 || len(w.srv.seen()) != 3 {
		t.Errorf("second run: done=%d err=%v requests=%d, want 0, nil, 3", done, err, len(w.srv.seen()))
	}
}

// AGENTS.md: body text never goes on disk. After indexing, no file of the index holds a sentence that
// was only ever in a body, and neither does anything the indexer logged.
func TestIndexerKeepsNoBodyTextOnDisk(t *testing.T) {
	w := newWorld(t)
	for i := range 20 {
		w.deliver(fmt.Sprintf("m%02d@acme.example", i), "Kitchen remodel quote", "Hello Dana. "+planted+" Regards, Sam", time.Duration(i)*time.Hour)
	}
	w.srv.fail = func(in []string) (int, any) { // make the indexer take its "one at a time" path too
		if len(in) > 1 && strings.Contains(in[0], "m") {
			return http.StatusBadRequest, map[string]any{"error": map[string]any{"message": "cannot take this batch: " + in[0]}}
		}
		return 0, nil
	}
	ix := w.indexer()
	ix.Batch = 5
	if done, err := ix.Run(context.Background(), 0); err != nil || done != 20 {
		t.Fatalf("Run = %d, %v", done, err)
	}
	// The model did read the bodies; otherwise this test would prove nothing.
	if !strings.Contains(strings.Join(w.inputs(), "\n"), planted) {
		t.Fatal("the planted sentence never reached the model")
	}
	dir := filepath.Dir(w.db.Path())
	scan := func(when string) {
		t.Helper()
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		var all []byte
		for _, e := range entries {
			data, err := os.ReadFile(filepath.Join(dir, e.Name()))
			if err != nil {
				t.Fatal(err)
			}
			for _, secret := range []string{planted, "heron", "frozen pond", "Regards, Sam"} {
				if bytes.Contains(data, []byte(secret)) {
					t.Errorf("%s: %s holds body text (%q)", when, e.Name(), secret)
				}
			}
			all = append(all, data...)
		}
		if len(entries) == 0 || !bytes.Contains(all, []byte("Kitchen remodel quote")) {
			t.Fatalf("%s: the subject was not found in %d index files; the scan is not seeing the index", when, len(entries))
		}
	}
	scan("while open")
	if err := w.db.Close(); err != nil {
		t.Fatal(err)
	}
	scan("after closing")
	if len(w.logs) == 0 {
		t.Fatal("expected the indexer to log its one-at-a-time path")
	}
	for _, line := range w.logs {
		if strings.Contains(line, "heron") || strings.Contains(line, "Hello Dana") {
			t.Errorf("a log line holds body text: %q", line)
		}
	}
}

func TestIndexerUsesTheSubjectWhenTheBodyIsNotLocal(t *testing.T) {
	w := newWorld(t)
	w.deliver("here@acme.example", "Lease renewal", "Please sign by Friday.", time.Hour)
	w.deliver("partial@acme.example", "Parking permit", "Only the headers were downloaded.", 2*time.Hour)
	// A message the index knows but the client no longer has.
	w.record(bridge.Message{
		AccountRef: "g", FolderRef: "g:INBOX", Ref: "gone-1", MessageID: "gone@acme.example", Subject: "Venue deposit",
		Date: testNow.Add(-3 * time.Hour), From: bridge.Address{Email: "sam@acme.example"},
	})
	// One with no subject either.
	w.record(bridge.Message{
		AccountRef: "g", FolderRef: "g:INBOX", Ref: "gone-2", MessageID: "blank@acme.example",
		Date: testNow.Add(-4 * time.Hour), From: bridge.Address{Email: "sam@acme.example"},
	})
	ix := w.indexer()
	ix.Source = bodyFunc(func(ctx context.Context, ref bridge.MessageRef, maxChars int) (bridge.Body, error) {
		if ref.MessageID == "partial@acme.example" {
			return bridge.Body{}, fmt.Errorf("partial download: %w", bridge.ErrBodyNotLocal)
		}
		return w.mail.Body(ctx, ref, maxChars)
	})
	done, err := ix.Run(context.Background(), 0)
	if err != nil || done != 4 {
		t.Fatalf("Run = %d, %v; want 4, nil", done, err)
	}
	got := w.inputs()
	want := []string{
		"search_document: Lease renewal\n\nPlease sign by Friday.",
		"search_document: Parking permit",
		"search_document: Venue deposit",
		"search_document: (no subject)",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("the model was sent\n%q\nwant\n%q", got, want)
	}
	// They are not asked for again.
	if w.waiting(testModel) != 0 {
		t.Errorf("%d messages are still waiting", w.waiting(testModel))
	}
}

func TestIndexerStopsInsteadOfGuessing(t *testing.T) {
	ctx := context.Background()
	setup := func(t *testing.T) *world {
		w := newWorld(t)
		for i := range 6 {
			w.deliver(fmt.Sprintf("m%d@acme.example", i), "Quarterly review", "See you Thursday at 14:00.", time.Duration(i)*time.Hour)
		}
		return w
	}
	t.Run("no permission to read mail", func(t *testing.T) {
		w := setup(t)
		ix := w.indexer()
		ix.Source = bodyFunc(func(context.Context, bridge.MessageRef, int) (bridge.Body, error) {
			return bridge.Body{}, fmt.Errorf("Full Disk Access is off: %w", bridge.ErrPermission)
		})
		done, err := ix.Run(ctx, 0)
		if !errors.Is(err, bridge.ErrPermission) || done != 0 {
			t.Fatalf("Run = %d, %v; want 0 and ErrPermission", done, err)
		}
		if w.embedded() != 0 || len(w.srv.seen()) != 0 {
			t.Errorf("nothing should be embedded from subjects alone when mail cannot be read: %d stored, %d requests", w.embedded(), len(w.srv.seen()))
		}
	})
	t.Run("mail client closed", func(t *testing.T) {
		w := setup(t)
		ix := w.indexer()
		ix.Source = bodyFunc(func(context.Context, bridge.MessageRef, int) (bridge.Body, error) {
			return bridge.Body{}, bridge.ErrClientNotRunning
		})
		if done, err := ix.Run(ctx, 0); !errors.Is(err, bridge.ErrClientNotRunning) || done != 0 || w.embedded() != 0 {
			t.Fatalf("Run = %d, %v with %d stored", done, err, w.embedded())
		}
	})
	t.Run("server not running", func(t *testing.T) {
		w := setup(t)
		ix := w.indexer()
		w.srv.Close()
		if done, err := ix.Run(ctx, 0); !errors.Is(err, ErrServerDown) || done != 0 || w.embedded() != 0 {
			t.Fatalf("Run = %d, %v with %d stored", done, err, w.embedded())
		}
	})
	t.Run("model missing", func(t *testing.T) {
		w := setup(t)
		w.srv.fail = func([]string) (int, any) {
			return http.StatusNotFound, map[string]any{"error": map[string]any{"message": `model "nomic-embed-text" not found, try pulling it first`}}
		}
		done, err := w.indexer().Run(ctx, 0)
		if !errors.Is(err, ErrModelMissing) || done != 0 || w.embedded() != 0 {
			t.Fatalf("Run = %d, %v with %d stored", done, err, w.embedded())
		}
		if len(w.srv.seen()) != 1 {
			t.Errorf("a missing model should stop the run at once, not be retried per message: %d requests", len(w.srv.seen()))
		}
	})
	t.Run("model refuses everything", func(t *testing.T) {
		w := setup(t)
		w.srv.fail = func([]string) (int, any) {
			return http.StatusInternalServerError, map[string]any{"error": "the model crashed"}
		}
		done, err := w.indexer().Run(ctx, 0)
		if err == nil || done != 0 || w.embedded() != 0 {
			t.Fatalf("Run = %d, %v with %d stored; want an error and nothing stored", done, err, w.embedded())
		}
		if !strings.Contains(err.Error(), "even by its subject alone") {
			t.Errorf("error = %v", err)
		}
	})
	t.Run("not set up", func(t *testing.T) {
		if _, err := (&Indexer{}).Run(ctx, 0); err == nil {
			t.Fatal("an empty Indexer should refuse to run")
		}
	})
}

func TestIndexerHonoursCancelBetweenBatches(t *testing.T) {
	w := newWorld(t)
	for i := range 12 {
		w.deliver(fmt.Sprintf("m%02d@acme.example", i), "Status update", "All good.", time.Duration(i)*time.Hour)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ix := w.indexer()
	ix.Batch = 4
	calls := 0
	ix.Client = embedFunc(func(_ context.Context, texts []string) ([][]float32, error) {
		calls++
		cancel() // asked to stop while the first batch is with the model
		out := make([][]float32, len(texts))
		for i, text := range texts {
			out[i] = fakeVector(text, 8)
		}
		return out, nil
	})
	done, err := ix.Run(ctx, 0)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}
	if done != 4 || calls != 1 || w.embedded() != 4 {
		t.Errorf("done=%d calls=%d stored=%d; the batch in flight should be kept and no other started", done, calls, w.embedded())
	}
}

func TestIndexerGivesTheModelLessWhenATextIsTooLong(t *testing.T) {
	w := newWorld(t)
	long := strings.Repeat("The agenda has many points to cover this week. ", 60) // about 2,900 characters
	w.deliver("short1@acme.example", "Lunch", "Noon works.", time.Hour)
	longID := w.deliver("long@acme.example", "Agenda", long, 2*time.Hour)
	w.deliver("short2@acme.example", "Parking", "Level 2.", 3*time.Hour)
	w.srv.fail = func(in []string) (int, any) {
		for _, text := range in {
			if len(text) > 1000 {
				return http.StatusBadRequest, map[string]any{"error": map[string]any{"message": "input is too large to process"}}
			}
		}
		return 0, nil
	}
	done, err := w.indexer().Run(context.Background(), 0)
	if err != nil || done != 3 || w.embedded() != 3 {
		t.Fatalf("Run = %d, %v with %d stored; want all 3", done, err, w.embedded())
	}
	// The long message was embedded from the start of its text, not from the subject alone.
	var accepted string
	for _, in := range w.inputs() {
		if strings.HasPrefix(in, "search_document: Agenda") && len(in) <= 1000 {
			accepted = in
		}
	}
	if !strings.Contains(accepted, "The agenda has many points") {
		t.Errorf("the long message should be embedded from a shorter part of its text, got %q", accepted)
	}
	found := false
	for _, line := range w.logs {
		if strings.Contains(line, fmt.Sprintf("message %d", longID)) && strings.Contains(line, "shorter part") {
			found = true
		}
		if strings.Contains(line, "agenda has many") {
			t.Errorf("a log line holds body text: %q", line)
		}
	}
	if !found {
		t.Errorf("expected a log line about message %d, got %q", longID, w.logs)
	}
}

func TestIndexerLimitAndNewestFirst(t *testing.T) {
	w := newWorld(t)
	for i := range 10 {
		w.deliver(fmt.Sprintf("m%d@acme.example", i), fmt.Sprintf("Note %d", i), "Body.", time.Duration(i)*time.Hour)
	}
	ix := w.indexer()
	done, err := ix.Run(context.Background(), 3)
	if err != nil || done != 3 || w.embedded() != 3 {
		t.Fatalf("Run(3) = %d, %v with %d stored", done, err, w.embedded())
	}
	got := w.inputs()
	for i, want := range []string{"Note 0", "Note 1", "Note 2"} { // age grows with the number: 0 is newest
		if !strings.Contains(got[i], want) {
			t.Errorf("input %d = %q, want the message %q", i, got[i], want)
		}
	}
	done, err = ix.Run(context.Background(), 0)
	if err != nil || done != 7 || w.embedded() != 10 {
		t.Fatalf("Run(0) = %d, %v with %d stored", done, err, w.embedded())
	}
}

// After the person picks another embedding model, every message is embedded again: vectors from two
// models cannot be compared.
func TestIndexerReembedsForANewModel(t *testing.T) {
	w := newWorld(t)
	for i := range 5 {
		w.deliver(fmt.Sprintf("m%d@acme.example", i), "Invoice 2291", "Amount due: 64.00", time.Duration(i)*time.Hour)
	}
	if done, err := w.indexer().Run(context.Background(), 0); err != nil || done != 5 {
		t.Fatalf("first model: %d, %v", done, err)
	}
	ix := w.indexer()
	ix.Model = "embeddinggemma"
	ix.Client = &Client{BaseURL: w.srv.URL + "/v1", Model: "embeddinggemma"}
	if done, err := ix.Run(context.Background(), 0); err != nil || done != 5 {
		t.Fatalf("second model: %d, %v", done, err)
	}
	var n int
	if err := w.db.Reader().QueryRow(`SELECT count(*) FROM embedding WHERE model = 'embeddinggemma'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 5 || w.embedded() != 5 {
		t.Errorf("%d of %d vectors are from the new model, want 5 of 5", n, w.embedded())
	}
	last := w.inputs()[len(w.inputs())-1]
	if !strings.HasPrefix(last, "title: Invoice 2291 | text: Amount due") {
		t.Errorf("the new model should get its own labels, got %q", last)
	}
}

func TestIndexerSkipsMailForgottenMeanwhile(t *testing.T) {
	w := newWorld(t)
	for i := range 3 {
		w.deliver(fmt.Sprintf("m%d@acme.example", i), "Hello", "Body.", time.Duration(i)*time.Hour)
	}
	ix := w.indexer()
	ix.Client = embedFunc(func(ctx context.Context, texts []string) ([][]float32, error) {
		if _, err := w.db.Forget(ctx, store.ForgetFilter{All: true}); err != nil {
			return nil, err
		}
		out := make([][]float32, len(texts))
		for i, text := range texts {
			out[i] = fakeVector(text, 8)
		}
		return out, nil
	})
	done, err := ix.Run(context.Background(), 0)
	if err != nil || done != 0 || w.embedded() != 0 {
		t.Fatalf("Run = %d, %v with %d stored; forgotten mail must stay forgotten", done, err, w.embedded())
	}
}

func TestCut(t *testing.T) {
	tests := []struct {
		in   string
		max  int
		want string
	}{
		{"hello", 10, "hello"},
		{"hello", 3, "hel"},
		{"héllo", 2, "h"}, // é is two bytes: never split it
		{"héllo", 3, "hé"},
		{"日本語", 4, "日"},
		{"", 5, ""},
	}
	for _, tt := range tests {
		if got := cut(tt.in, tt.max); got != tt.want {
			t.Errorf("cut(%q, %d) = %q, want %q", tt.in, tt.max, got, tt.want)
		}
	}
}
