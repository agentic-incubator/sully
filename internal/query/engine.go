// Package query is the one read API over sully's index. The command line, the MCP server and the local
// model's tools all call it, so they cannot disagree about what a search or a subscription is.
//
// It only reads. An Engine is built from the index's read-only handle and nothing else, New refuses a
// handle that can write, and no method returns body text: bodies stay in the mail client and are read
// there, by the caller, through the bridge.
package query

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"time"

	sqlite "modernc.org/sqlite"

	"github.com/agentic-incubator/sully/internal/period"
	"github.com/agentic-incubator/sully/internal/view"
)

// Errors callers can test for with errors.Is.
var (
	// ErrNotReadOnly is returned by New for a database handle that can write.
	ErrNotReadOnly = errors.New("the index must be opened read-only for searches and tools")
	// ErrNotFound means no such message or thread is in the index (or its account is turned off).
	ErrNotFound = errors.New("not found in sully's index")
	// ErrNoEmbedding means the message has no vector yet, so similar mail cannot be found.
	ErrNoEmbedding = errors.New("sully has not indexed this message's text yet; run `sully sync` and try again")
)

// Defaults for Options.
const (
	DefaultResultLimit = 20
	DefaultWindowLimit = 2000
	DefaultLoopHorizon = 45 * 24 * time.Hour
	DefaultSQLTimeout  = 5 * time.Second
)

// maxLimit caps what a caller of the Go API may ask for in one call. Tools are capped lower, at ResultLimit.
const maxLimit = 1000

// QueryEmbedder turns a search query into the vector form the index stores. *embed.Client satisfies it.
type QueryEmbedder interface {
	EmbedQuery(ctx context.Context, text string) (vector []int8, norm float64, err error)
}

// Options configures an Engine. The zero value works: keyword-only search, 20 results, no sql tool.
type Options struct {
	Embedder    QueryEmbedder        // nil = keyword-only search
	EmbedModel  string               // the model whose vectors Search compares against
	Now         func() time.Time     // nil = time.Now; its time zone decides where a day or month starts
	ResultLimit int                  // rows a call returns by default, and the most a tool may return (20)
	AllowSQL    bool                 // turns on SQL and the sql tool
	SQLTimeout  time.Duration        // longest one SQL call may run (5s)
	WindowLimit int                  // most messages in each list of a Window (2000); counts stay exact
	LoopHorizon time.Duration        // how far back NeedsYou and WaitingOn look (45 days)
	Calendar    period.Calendar      // where a week starts and which days are work days; zero = period.Default()
	Views       *view.Set            // the views list_views and run_view offer; nil = sully's curated views
	Log         func(string, ...any) // nil = say nothing; never given mail text
}

// Engine answers questions about the index. It holds the read-only handle and has no way to write.
type Engine struct {
	ro   *sql.DB
	opts Options

	schemeNote sync.Once // the note that searching by meaning is off is given once, not on every search
}

// New returns an Engine over the index's read-only handle (store.DB.Reader()). It checks that the
// handle really cannot write, by attempting a change that would alter nothing and is rolled back, and
// returns ErrNotReadOnly when the attempt is accepted.
func New(ro *sql.DB, opts Options) (*Engine, error) {
	if ro == nil {
		return nil, errors.New("no index was given")
	}
	if err := verifyReadOnly(context.Background(), ro); err != nil {
		return nil, err
	}
	if opts.ResultLimit <= 0 {
		opts.ResultLimit = DefaultResultLimit
	}
	if opts.Calendar == (period.Calendar{}) {
		opts.Calendar = period.Default()
	}
	opts.ResultLimit = min(opts.ResultLimit, maxLimit)
	if opts.WindowLimit <= 0 {
		opts.WindowLimit = DefaultWindowLimit
	}
	if opts.LoopHorizon <= 0 {
		opts.LoopHorizon = DefaultLoopHorizon
	}
	if opts.SQLTimeout <= 0 {
		opts.SQLTimeout = DefaultSQLTimeout
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Views == nil {
		curated, lists := view.Curated()
		opts.Views = view.Load(view.Source{Curated: curated, ShippedLists: lists})
	}
	return &Engine{ro: ro, opts: opts}, nil
}

// sqliteReadOnly is SQLite's primary result code for "attempt to write a readonly database".
const sqliteReadOnly = 8

// verifyReadOnly is the only statement in this package that is not a SELECT. On a read-only handle
// (mode=ro, or query_only) SQLite refuses it before looking at a single row.
func verifyReadOnly(ctx context.Context, ro *sql.DB) error {
	tx, err := ro.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("open sully's index: %w", err)
	}
	_, writeErr := tx.ExecContext(ctx, `UPDATE meta SET value = value WHERE 0`)
	_ = tx.Rollback()
	if writeErr == nil {
		return ErrNotReadOnly
	}
	var se *sqlite.Error
	if errors.As(writeErr, &se) && se.Code()&0xff == sqliteReadOnly {
		return nil
	}
	return fmt.Errorf("this does not look like sully's index, or it could not be checked: %w", writeErr)
}

func (e *Engine) logf(format string, args ...any) {
	if e.opts.Log != nil {
		e.opts.Log(format, args...)
	}
}

// limit turns a caller's limit into the one used: the default when none is given, never more than maxLimit.
func (e *Engine) limit(n int) int {
	if n <= 0 {
		return e.opts.ResultLimit
	}
	return min(n, maxLimit)
}

func (e *Engine) now() time.Time { return e.opts.Now() }

// fromUnix turns what the index stores (Unix seconds, 0 for "never") into a time, in UTC.
func fromUnix(n int64) time.Time {
	if n == 0 {
		return time.Time{}
	}
	return time.Unix(n, 0).UTC()
}
