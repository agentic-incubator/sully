package embed

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
)

// localSource stands in for a mail client that can tell what is on this computer: the messages whose
// Message-ID is in notLocal have no text here, and the client hands their text over only when asked
// through Body.
type localSource struct {
	inner    BodyReader
	notLocal map[string]bool
	mu       sync.Mutex
	asked    int
}

func (s *localSource) Body(ctx context.Context, ref bridge.MessageRef, maxChars int) (bridge.Body, error) {
	s.mu.Lock()
	if s.notLocal[ref.MessageID] {
		s.asked++
	}
	s.mu.Unlock()
	return s.inner.Body(ctx, ref, maxChars)
}

func (s *localSource) LocalBody(ctx context.Context, ref bridge.MessageRef, maxChars int) (bridge.Body, error) {
	s.mu.Lock()
	missing := s.notLocal[ref.MessageID]
	s.mu.Unlock()
	if missing {
		return bridge.Body{}, bridge.ErrBodyNotLocal
	}
	return s.inner.Body(ctx, ref, maxChars)
}

// By default only what is on this computer is read: a message whose text is not here is prepared from
// its subject, marked, and the client is not asked. With FetchMissing it is asked.
func TestIndexerReadsOnlyWhatIsOnTheComputer(t *testing.T) {
	w := newWorld(t)
	w.deliver("here@acme.example", "Invoice here", "Body that is here. "+planted, time.Hour)
	w.deliver("away@acme.example", "Invoice away", "Body that is away. "+planted, 2*time.Hour)
	src := &localSource{inner: w.mail, notLocal: map[string]bool{"away@acme.example": true}}
	ix := w.indexer()
	ix.Source = src
	ix.Stats = &Stats{}
	if n, err := ix.Run(context.Background(), 0); err != nil || n != 2 {
		t.Fatalf("run: %d, %v", n, err)
	}
	if src.asked != 0 {
		t.Errorf("the client was asked for %d texts", src.asked)
	}
	for _, in := range w.inputs() {
		if strings.Contains(in, "away") && strings.Contains(in, planted) {
			t.Errorf("text that is not on the computer reached the model: %q", in)
		}
		if strings.Contains(in, "here") && !strings.Contains(in, planted) {
			t.Errorf("text that is on the computer did not reach the model: %q", in)
		}
	}
	if got := *ix.Stats; got.Messages != 2 || got.WithText != 1 || got.SubjectOnly != 1 || got.AskedClient != 0 {
		t.Errorf("stats %+v", got)
	}
	if n, _ := w.db.SubjectOnlyCount(context.Background(), testModel); n != 1 {
		t.Errorf("%d marked as prepared without text, want 1", n)
	}

	// Recheck: still not here, so nothing changes; once it is here, it is prepared again with its text.
	if n, err := ix.Recheck(context.Background(), 0); err != nil || n != 0 {
		t.Errorf("recheck with the text still away: %d, %v", n, err)
	}
	src.notLocal = map[string]bool{}
	if n, err := ix.Recheck(context.Background(), 0); err != nil || n != 1 {
		t.Errorf("recheck once the text is here: %d, %v", n, err)
	}
	if n, _ := w.db.SubjectOnlyCount(context.Background(), testModel); n != 0 {
		t.Errorf("%d still marked as prepared without text", n)
	}
	in := w.inputs()
	if last := in[len(in)-1]; !strings.Contains(last, "away") || !strings.Contains(last, planted) {
		t.Errorf("the text prepared again: %q", last)
	}

	// FetchMissing asks the client for what is not here.
	w2 := newWorld(t)
	w2.deliver("away@acme.example", "Invoice away", "Body that is away. "+planted, time.Hour)
	src2 := &localSource{inner: w2.mail, notLocal: map[string]bool{"away@acme.example": true}}
	ix2 := w2.indexer()
	ix2.Source, ix2.FetchMissing, ix2.Stats = src2, true, &Stats{}
	if n, err := ix2.Run(context.Background(), 0); err != nil || n != 1 || src2.asked != 1 || ix2.Stats.AskedClient != 1 || ix2.Stats.WithText != 1 {
		t.Errorf("with FetchMissing: %d, %v, asked %d, stats %+v", n, err, src2.asked, *ix2.Stats)
	}
}

// While the model works on one batch, the next one is read: the model never waits for the files.
func TestIndexerReadsWhileTheModelWorks(t *testing.T) {
	w := newWorld(t)
	for i := range 6 {
		w.deliver(fmt.Sprintf("m%d@acme.example", i), fmt.Sprintf("Note %d", i), "Text "+planted, time.Duration(i+1)*time.Hour)
	}
	var mu sync.Mutex
	reads := 0
	readMore := make(chan struct{}, 10)
	src := bodyFunc(func(ctx context.Context, ref bridge.MessageRef, maxChars int) (bridge.Body, error) {
		mu.Lock()
		reads++
		mu.Unlock()
		readMore <- struct{}{}
		return w.mail.Body(ctx, ref, maxChars)
	})
	calls := 0
	ix := w.indexer()
	ix.Source, ix.Batch, ix.Readers = src, 2, 1
	ix.Client = embedFunc(func(ctx context.Context, texts []string) ([][]float32, error) {
		calls++
		if calls == 1 {
			// Hold the first batch until a message of the second batch has been read.
			deadline := time.After(5 * time.Second)
			for {
				mu.Lock()
				n := reads
				mu.Unlock()
				if n > 2 {
					break
				}
				select {
				case <-readMore:
				case <-deadline:
					return nil, errors.New("the next batch was not read while the model worked")
				}
			}
		}
		out := make([][]float32, len(texts))
		for i := range out {
			out[i] = []float32{1, 0, 0, float32(i)}
		}
		return out, nil
	})
	if n, err := ix.Run(context.Background(), 0); err != nil || n != 6 {
		t.Fatalf("run: %d, %v", n, err)
	}
}

// A run that is stopped still stores what the model has finished, and says how far it got.
func TestIndexerReportsProgressPerBatch(t *testing.T) {
	w := newWorld(t)
	for i := range 5 {
		w.deliver(fmt.Sprintf("p%d@acme.example", i), fmt.Sprintf("Note %d", i), "Text", time.Duration(i+1)*time.Hour)
	}
	ix := w.indexer()
	ix.Batch = 2
	var seen []int
	ix.Progress = func(done int) { seen = append(seen, done) }
	if n, err := ix.Run(context.Background(), 0); err != nil || n != 5 {
		t.Fatalf("run: %d, %v", n, err)
	}
	if fmt.Sprint(seen) != "[2 4 5]" {
		t.Errorf("progress %v, want [2 4 5]", seen)
	}
	if w.embedded() != 5 {
		t.Errorf("%d stored", w.embedded())
	}
}

// A mail client error that is not "not downloaded" stops the run, and nothing half-read is stored.
func TestIndexerStopsOnAReadError(t *testing.T) {
	w := newWorld(t)
	w.deliver("e@acme.example", "Note", "Text", time.Hour)
	ix := w.indexer()
	ix.Source = bodyFunc(func(context.Context, bridge.MessageRef, int) (bridge.Body, error) {
		return bridge.Body{}, bridge.ErrPermission
	})
	if _, err := ix.Run(context.Background(), 0); !errors.Is(err, bridge.ErrPermission) {
		t.Errorf("got %v", err)
	}
	if w.embedded() != 0 {
		t.Error("something was stored")
	}
}

// BenchmarkIndexer measures the pipeline on made-up mail with a model that takes a fixed time per text
// and files that take a fixed time to read. With the stages overlapping, a run takes about as long as
// the model alone.
func BenchmarkIndexer(b *testing.B) {
	const messages = 512
	modelPerText := 400 * time.Microsecond
	readPerMessage := 300 * time.Microsecond
	for range b.N {
		b.StopTimer()
		t := &testing.T{}
		w := newWorld(t)
		for i := range messages {
			w.deliver(fmt.Sprintf("b%d@acme.example", i), fmt.Sprintf("Note %d", i), strings.Repeat("Made-up text. ", 300), time.Duration(i+1)*time.Minute)
		}
		ix := w.indexer()
		ix.Source = bodyFunc(func(ctx context.Context, ref bridge.MessageRef, maxChars int) (bridge.Body, error) {
			time.Sleep(readPerMessage)
			return w.mail.Body(ctx, ref, maxChars)
		})
		ix.Client = embedFunc(func(_ context.Context, texts []string) ([][]float32, error) {
			time.Sleep(time.Duration(len(texts)) * modelPerText)
			out := make([][]float32, len(texts))
			for i := range out {
				out[i] = []float32{1, float32(i), 0, 0}
			}
			return out, nil
		})
		b.StartTimer()
		began := time.Now()
		if n, err := ix.Run(context.Background(), 0); err != nil || n != messages {
			b.Fatalf("run: %d, %v", n, err)
		}
		b.ReportMetric(float64(messages)/time.Since(began).Seconds(), "msgs/s")
		b.ReportMetric(float64(time.Second)/float64(modelPerText), "model-limit-msgs/s")
	}
}
