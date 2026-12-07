package embed

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/store"
	"github.com/agentic-incubator/sully/internal/textcut"
)

// Queue is the part of the index the Indexer needs: what is waiting, and where to put the result.
// *store.DB satisfies it.
type Queue interface {
	EmbedQueue(ctx context.Context, model string, limit int) ([]store.EmbedJob, error)
	PutEmbeddings(ctx context.Context, model string, rows []store.EmbeddingRow, at time.Time) (int, error)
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
	DefaultMaxChars = 5000 // of body text per message
	DefaultBatch    = 16   // messages per request to the model
	DefaultReaders  = 4    // messages read from the mail client's files at once
)

// queueChunk is how many batches of waiting messages are listed at a time. A chunk is worked through
// as one pipeline, so a larger one keeps the model busier; each listing sorts the whole queue.
const queueChunk = 64

// Indexer embeds the messages that have no vector yet: it reads each body from the mail client's local
// copy, sends "subject + body" to the model, stores the vector and drops the text. The text is never
// logged, never written and never kept after the call that used it.
//
// The work runs as a pipeline, so the model, which is the slow part, never waits for the files or the
// index: Readers read the next batch while the model works on this one, and one writer stores each
// batch the model has finished in a single transaction.
type Indexer struct {
	Store    Queue
	Source   BodyReader
	Client   Embedder
	Model    string
	MaxChars int                  // 0 = DefaultMaxChars
	Batch    int                  // 0 = DefaultBatch
	Readers  int                  // 0 = DefaultReaders
	Now      func() time.Time     // nil = time.Now
	Log      func(string, ...any) // nil = say nothing; it is only ever given counts and message numbers

	// FetchMissing lets the indexer ask the mail client for a message whose text is not on this
	// computer, which is slow (up to a minute a message for Apple Mail) and makes the client download
	// it. Off, only what is on this computer is read, when the Source can tell (a bridge.LocalReader),
	// and such a message is embedded from its subject and marked so the nightly job looks again later.
	FetchMissing bool

	// Progress, when set, is called after each stored batch with how many messages this run has stored.
	Progress func(done int)
	// Stats, when set, adds up how this Indexer's runs went. Only counts and times, never text.
	Stats *Stats

	// scheme is how the index's vectors are made, once this Indexer has checked it (see scheme.go).
	scheme  Scheme
	statsMu sync.Mutex
}

// Stats says where the time of a run went and what was read. Read time is added up over all readers, so
// it can be more than the run's own time.
type Stats struct {
	Messages    int           // vectors stored
	WithText    int           // made from the subject and the text
	SubjectOnly int           // made from the subject alone: the text was not on this computer
	AskedClient int           // messages the mail client was asked to fetch (FetchMissing)
	Read        time.Duration // reading and unpacking messages
	Model       time.Duration // waiting for the model
	Store       time.Duration // writing to the index
}

// Run embeds up to limit waiting messages, newest first (0 = all of them), and returns how many it
// stored. It stops between batches when ctx is done.
//
// A message whose body is not on this computer is embedded from its subject alone, so it is not asked
// for again on every run. A missing permission, a closed mail client, a stopped server or a missing model
// stops the run with an error instead: stamping the whole mailbox with subject-only vectors would be
// worse than waiting.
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
	batch := ix.batch()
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
		n, err := ix.pipeline(ctx, jobs, done, false)
		done += n
		if err != nil {
			return done, err
		}
		if n == 0 {
			// Every message listed was deleted meanwhile. Stop instead of asking for the list again.
			return done, nil
		}
	}
	return done, nil
}

func (ix *Indexer) batch() int {
	if ix.Batch > 0 {
		return ix.Batch
	}
	return DefaultBatch
}

func (ix *Indexer) maxChars() int {
	if ix.MaxChars > 0 {
		return ix.MaxChars
	}
	return DefaultMaxChars
}

// read is one batch on its way through the pipeline.
type read struct {
	jobs  []store.EmbedJob
	texts []string
	bare  []bool // made from the subject alone
	vecs  [][]float32
}

// pipeline embeds jobs in batches: readers, then the model, then one writer, each working on a different
// batch at the same time. With recheck, a message whose text is still not on this computer is left as
// it is instead of being embedded again from its subject. before is how many messages this run stored
// earlier, for Progress. It returns how many vectors it stored.
func (ix *Indexer) pipeline(ctx context.Context, jobs []store.EmbedJob, before int, recheck bool) (int, error) {
	batch := ix.batch()
	run, stop := context.WithCancelCause(ctx)
	defer stop(nil)

	toModel := make(chan *read, 2)
	toStore := make(chan *read, 2)
	var wg sync.WaitGroup

	// Readers: one batch at a time, its messages read in parallel.
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(toModel)
		for start := 0; start < len(jobs); start += batch {
			r, err := ix.readBatch(run, jobs[start:min(start+batch, len(jobs))], recheck)
			if err != nil {
				stop(err)
				return
			}
			if len(r.jobs) == 0 {
				continue
			}
			select {
			case toModel <- r:
			case <-run.Done():
				clear(r.texts)
				return
			}
		}
	}()

	// The model.
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(toStore)
		for r := range toModel {
			if run.Err() != nil {
				clear(r.texts)
				continue
			}
			// A batch sent to the model is finished and stored even when the run is stopped meanwhile,
			// so the model's work is not thrown away; the run stops before the next batch.
			began := time.Now()
			err := ix.embedRead(context.WithoutCancel(run), r)
			ix.add(func(s *Stats) { s.Model += time.Since(began) })
			clear(r.texts) // the bodies go no further than this
			if err != nil {
				stop(err)
				continue
			}
			toStore <- r
		}
	}()

	// One writer. The model's work on a batch is done, so it is stored even when ctx was cancelled
	// meanwhile; the run stops before the next batch.
	stored := 0
	var storeErr error
	storeCtx := context.WithoutCancel(ctx)
	for r := range toStore {
		if storeErr != nil {
			continue
		}
		began := time.Now()
		n, err := ix.storeRead(storeCtx, r)
		ix.add(func(s *Stats) { s.Store += time.Since(began) })
		stored += n
		if err != nil {
			storeErr = err
			stop(err)
			continue
		}
		if ix.Progress != nil && n > 0 {
			ix.Progress(before + stored)
		}
	}
	wg.Wait()
	if storeErr != nil {
		return stored, storeErr
	}
	if err := context.Cause(run); err != nil && !errors.Is(err, context.Canceled) {
		return stored, err
	}
	if err := ctx.Err(); err != nil {
		return stored, err
	}
	return stored, nil
}

// readBatch reads the texts of one batch, Readers at a time. With recheck, messages whose text is still
// not on this computer are dropped from the batch.
func (ix *Indexer) readBatch(ctx context.Context, jobs []store.EmbedJob, recheck bool) (*read, error) {
	began := time.Now()
	defer func() { ix.add(func(s *Stats) { s.Read += time.Since(began) }) }()
	maxChars := ix.maxChars()
	r := &read{jobs: jobs, texts: make([]string, len(jobs)), bare: make([]bool, len(jobs))}
	readers := ix.Readers
	if readers <= 0 {
		readers = DefaultReaders
	}
	errs := make([]error, len(jobs))
	asked := make([]bool, len(jobs))
	var wg sync.WaitGroup
	next := make(chan int)
	for range min(readers, len(jobs)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				body, wasAsked, err := ix.body(ctx, jobs[i].Ref, maxChars)
				asked[i] = wasAsked
				switch {
				case err == nil:
					r.texts[i] = documentText(ix.Model, jobs[i], cut(body.Text, maxChars))
				case errors.Is(err, bridge.ErrBodyNotLocal) || errors.Is(err, bridge.ErrNotFound):
					r.texts[i] = documentText(ix.Model, jobs[i], "")
					r.bare[i] = true
				default:
					errs[i] = err
				}
			}
		}()
	}
	for i := range jobs {
		next <- i
	}
	close(next)
	wg.Wait()
	nAsked := 0
	for i, err := range errs {
		if asked[i] {
			nAsked++
		}
		if err == nil {
			continue
		}
		clear(r.texts)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("read message %d from the mail client: %w", jobs[i].MessageID, err)
	}
	ix.add(func(s *Stats) { s.AskedClient += nAsked })
	if recheck {
		keep := 0
		for i := range r.jobs {
			if r.bare[i] {
				continue
			}
			r.jobs[keep], r.texts[keep], r.bare[keep] = r.jobs[i], r.texts[i], false
			keep++
		}
		clear(r.texts[keep:])
		r.jobs, r.texts, r.bare = r.jobs[:keep], r.texts[:keep], r.bare[:keep]
	}
	return r, nil
}

// body reads one message's text: from this computer only, unless FetchMissing allows asking the mail
// client. It says whether the client was asked.
func (ix *Indexer) body(ctx context.Context, ref bridge.MessageRef, maxChars int) (bridge.Body, bool, error) {
	local, canTell := ix.Source.(bridge.LocalReader)
	if !canTell {
		b, err := ix.Source.Body(ctx, ref, maxChars)
		return b, false, err
	}
	b, err := local.LocalBody(ctx, ref, maxChars)
	if !errors.Is(err, bridge.ErrBodyNotLocal) || !ix.FetchMissing {
		return b, false, err
	}
	b, err = ix.Source.Body(ctx, ref, maxChars)
	return b, true, err
}

// embedRead asks the model for the vectors of one batch. When it refuses the batch, one text may be the
// cause (too long for a small model, say), so it goes through them one at a time.
func (ix *Indexer) embedRead(ctx context.Context, r *read) error {
	vecs, err := ix.Client.Embed(ctx, r.texts)
	if err == nil && len(vecs) != len(r.texts) {
		err = fmt.Errorf("the embedding model returned %d vectors for %d messages", len(vecs), len(r.texts))
	}
	if err != nil {
		if stops(ctx, err) {
			return err
		}
		ix.logf("the model refused a batch of %d messages; trying them one at a time", len(r.jobs))
		vecs = make([][]float32, len(r.texts))
		for i := range r.texts {
			if vecs[i], err = ix.embedOne(ctx, r.jobs[i], r.texts[i]); err != nil {
				return err
			}
		}
	}
	r.vecs = vecs
	return nil
}

// storeRead stores one batch's vectors in one transaction.
func (ix *Indexer) storeRead(ctx context.Context, r *read) (int, error) {
	if err := ix.keepScheme(ctx, r.vecs); err != nil {
		return 0, err
	}
	now := time.Now
	if ix.Now != nil {
		now = ix.Now
	}
	rows := make([]store.EmbeddingRow, len(r.jobs))
	for i, job := range r.jobs {
		q, norm := Quantize(r.vecs[i])
		rows[i] = store.EmbeddingRow{MessageID: job.MessageID, Vector: q, Norm: norm, SubjectOnly: r.bare[i]}
	}
	n, err := ix.Store.PutEmbeddings(ctx, ix.Model, rows, now())
	if err != nil {
		return 0, fmt.Errorf("store the vectors of %d messages: %w", len(rows), err)
	}
	bare := 0
	for _, b := range r.bare {
		if b {
			bare++
		}
	}
	ix.add(func(s *Stats) {
		s.Messages += n
		s.SubjectOnly += min(bare, n)
		s.WithText += n - min(bare, n)
	})
	return n, nil
}

// Recheck looks again at up to limit messages that were embedded from their subject alone (0 = all of
// them), and embeds again, with their text, those whose text is now on this computer. The others are
// left as they are. It returns how many it embedded again.
func (ix *Indexer) Recheck(ctx context.Context, limit int) (int, error) {
	q, ok := ix.Store.(RecheckQueue)
	if !ok || ix.Source == nil || ix.Client == nil || ix.Model == "" {
		return 0, nil
	}
	if err := ix.checkScheme(ctx); err != nil {
		return 0, err
	}
	done, looked := 0, 0
	var after int64
	for limit <= 0 || looked < limit {
		want := ix.batch() * queueChunk
		if limit > 0 && limit-looked < want {
			want = limit - looked
		}
		jobs, err := q.SubjectOnlyQueue(ctx, ix.Model, after, want)
		if err != nil {
			return done, fmt.Errorf("list the mail prepared without its text: %w", err)
		}
		if len(jobs) == 0 {
			return done, nil
		}
		after = jobs[len(jobs)-1].MessageID
		looked += len(jobs)
		n, err := ix.pipeline(ctx, jobs, done, true)
		done += n
		if err != nil {
			return done, err
		}
	}
	return done, nil
}

// RecheckQueue is the part of the index Recheck needs. *store.DB satisfies it.
type RecheckQueue interface {
	SubjectOnlyQueue(ctx context.Context, model string, afterID int64, limit int) ([]store.EmbedJob, error)
}

var _ RecheckQueue = (*store.DB)(nil)

func (ix *Indexer) add(f func(*Stats)) {
	if ix.Stats == nil {
		return
	}
	ix.statsMu.Lock()
	defer ix.statsMu.Unlock()
	f(ix.Stats)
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
	out, _ := textcut.Bytes(s, maxBytes)
	return out
}

func (ix *Indexer) logf(format string, args ...any) {
	if ix.Log != nil {
		ix.Log(format, args...)
	}
}
