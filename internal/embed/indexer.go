package embed

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/store"
)

// Queue is the part of the index the Indexer needs: what is waiting, and where to put the result.
// *store.DB satisfies it.
type Queue interface {
	EmbedQueue(ctx context.Context, model string, limit int) ([]store.EmbedJob, error)
	PutEmbedding(ctx context.Context, messageID int64, model string, vector []int8, norm float64, at time.Time) error
}

// BodyReader reads one message's text from the mail client's local copy. Every bridge.Source satisfies it.
type BodyReader interface {
	Body(ctx context.Context, ref bridge.MessageRef, maxChars int) (bridge.Body, error)
}

// Embedder turns texts into vectors. *Client satisfies it.
type Embedder interface {
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}

var (
	_ Queue      = (*store.DB)(nil)
	_ BodyReader = bridge.Source(nil)
	_ Embedder   = (*Client)(nil)
)

// Defaults for the Indexer.
const (
	DefaultMaxChars = 6000 // of body text per message; about what a 2,000-token model can take
	DefaultBatch    = 16   // messages per request to the model
)

// queueChunk is how many waiting messages are listed at a time (in batches of Batch).
const queueChunk = 16

// Indexer embeds the messages that have no vector yet: it reads each body from the mail client's local
// copy, sends "subject + body" to the model, stores the vector and drops the text. The text is never
// logged, never written and never kept after the call that used it.
type Indexer struct {
	Store    Queue
	Source   BodyReader
	Client   Embedder
	Model    string
	MaxChars int                  // 0 = DefaultMaxChars
	Batch    int                  // 0 = DefaultBatch
	Now      func() time.Time     // nil = time.Now
	Log      func(string, ...any) // nil = say nothing; it is only ever given counts and message numbers

	// scheme is how the index's vectors are made, once this Indexer has checked it (see scheme.go).
	scheme Scheme
}

// Run embeds up to limit waiting messages, newest first (0 = all of them), and returns how many it
// stored. It stops between batches when ctx is done.
//
// A message whose body the mail client has not downloaded is embedded from its subject alone, so it is
// not asked for again on every run. A missing permission, a closed mail client, a stopped server or a
// missing model stops the run with an error instead: stamping the whole mailbox with subject-only
// vectors would be worse than waiting.
//
// When the Store remembers how its vectors were made (a SchemeStore, as *store.DB is), a run first
// compares that with the model, the labels and the "dims" setting it was given. If they differ, the old
// vectors are dropped and all mail is embedded again: vectors of two kinds cannot be compared.
func (ix *Indexer) Run(ctx context.Context, limit int) (done int, err error) {
	if ix.Store == nil || ix.Source == nil || ix.Client == nil || ix.Model == "" {
		return 0, errors.New("the indexer needs an index, a mail client, an embedding model and its name")
	}
	if err := ix.checkScheme(ctx); err != nil {
		return 0, err
	}
	batch := ix.Batch
	if batch <= 0 {
		batch = DefaultBatch
	}
	for limit <= 0 || done < limit {
		if err := ctx.Err(); err != nil {
			return done, err
		}
		want := batch * queueChunk
		if limit > 0 && limit-done < want {
			want = limit - done
		}
		jobs, err := ix.Store.EmbedQueue(ctx, ix.Model, want)
		if err != nil {
			return done, fmt.Errorf("list the mail waiting to be indexed: %w", err)
		}
		if len(jobs) == 0 {
			return done, nil
		}
		stored := 0
		for start := 0; start < len(jobs); start += batch {
			if err := ctx.Err(); err != nil {
				return done, err
			}
			n, err := ix.embedBatch(ctx, jobs[start:min(start+batch, len(jobs))])
			done += n
			stored += n
			if err != nil {
				return done, err
			}
		}
		if stored == 0 {
			// Every message listed was deleted meanwhile. Stop instead of asking for the list again.
			return done, nil
		}
	}
	return done, nil
}

// embedBatch embeds one batch and stores the vectors. Every job ends with a stored vector, or the batch
// ends with an error: nothing is skipped and left at the head of the queue.
func (ix *Indexer) embedBatch(ctx context.Context, jobs []store.EmbedJob) (int, error) {
	maxChars := ix.MaxChars
	if maxChars <= 0 {
		maxChars = DefaultMaxChars
	}
	texts := make([]string, len(jobs))
	defer clear(texts) // the bodies go no further than this call
	for i, job := range jobs {
		body, err := ix.Source.Body(ctx, job.Ref, maxChars)
		switch {
		case err == nil:
			texts[i] = documentText(ix.Model, job, cut(body.Text, maxChars))
		case errors.Is(err, bridge.ErrBodyNotLocal) || errors.Is(err, bridge.ErrNotFound):
			texts[i] = documentText(ix.Model, job, "")
		case ctx.Err() != nil:
			return 0, ctx.Err()
		default:
			return 0, fmt.Errorf("read message %d from the mail client: %w", job.MessageID, err)
		}
	}
	vecs, err := ix.Client.Embed(ctx, texts)
	if err == nil && len(vecs) != len(texts) {
		err = fmt.Errorf("the embedding model returned %d vectors for %d messages", len(vecs), len(texts))
	}
	if err != nil {
		if stops(ctx, err) {
			return 0, err
		}
		// The model refused the batch. One text may be the cause (too long for a small model, say), so
		// go through them one at a time.
		ix.logf("the model refused a batch of %d messages; trying them one at a time", len(jobs))
		vecs = make([][]float32, len(texts))
		for i := range texts {
			if vecs[i], err = ix.embedOne(ctx, jobs[i], texts[i]); err != nil {
				return 0, err
			}
		}
	}
	now := time.Now
	if ix.Now != nil {
		now = ix.Now
	}
	// The model's work on this batch is done, so it is stored even when ctx was cancelled meanwhile;
	// Run stops before the next batch.
	storeCtx := context.WithoutCancel(ctx)
	if err := ix.keepScheme(storeCtx, vecs); err != nil {
		return 0, err
	}
	done := 0
	for i, job := range jobs {
		q, norm := Quantize(vecs[i])
		err := ix.Store.PutEmbedding(storeCtx, job.MessageID, ix.Model, q, norm, now())
		if errors.Is(err, store.ErrNotFound) {
			continue // the message was forgotten while it was being embedded
		}
		if err != nil {
			return done, fmt.Errorf("store the vector for message %d: %w", job.MessageID, err)
		}
		done++
	}
	return done, nil
}

// embedOne embeds a single message, giving the model less and less of the text when it refuses: the
// whole text, half, a quarter, then the subject alone.
func (ix *Indexer) embedOne(ctx context.Context, job store.EmbedJob, text string) ([]float32, error) {
	subjectOnly := documentText(ix.Model, job, "")
	attempts := []string{text}
	for size := len(text) / 2; size >= len(subjectOnly)+200 && len(attempts) < 3; size /= 2 {
		attempts = append(attempts, cut(text, size))
	}
	if text != subjectOnly {
		attempts = append(attempts, subjectOnly)
	}
	defer clear(attempts)
	var lastErr error
	for n, attempt := range attempts {
		vecs, err := ix.Client.Embed(ctx, []string{attempt})
		if err == nil && len(vecs) == 1 {
			if n > 0 {
				ix.logf("message %d: the model could not take the whole text, so a shorter part was indexed", job.MessageID)
			}
			return vecs[0], nil
		}
		if err == nil {
			err = errors.New("the embedding model returned no vector")
		}
		if stops(ctx, err) {
			return nil, err
		}
		lastErr = err
	}
	return nil, fmt.Errorf("the embedding model refused message %d even by its subject alone: %w", job.MessageID, lastErr)
}

// stops reports whether an error means the whole run should stop, not just one message.
func stops(ctx context.Context, err error) bool {
	return ctx.Err() != nil ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, ErrServerDown) || errors.Is(err, ErrModelMissing) || errors.Is(err, ErrNotLocal)
}

// documentText builds what the model reads for one message. A message with neither a subject nor a
// readable body still gives the model something to embed.
func documentText(model string, job store.EmbedJob, body string) string {
	subject := job.Subject
	if strings.TrimSpace(subject) == "" && strings.TrimSpace(body) == "" {
		subject = "(no subject)"
	}
	return DocumentText(model, subject, body)
}

// cut shortens s to at most maxBytes without splitting a character.
func cut(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	for maxBytes > 0 && !utf8.RuneStart(s[maxBytes]) {
		maxBytes--
	}
	return s[:maxBytes]
}

func (ix *Indexer) logf(format string, args ...any) {
	if ix.Log != nil {
		ix.Log(format, args...)
	}
}
