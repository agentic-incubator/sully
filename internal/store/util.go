package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/store/schema"
)

// noIDPrefix starts message_id_hdr for mail that has no Message-ID header: "noid:<client_ref>".
const noIDPrefix = schema.NoIDPrefix

// SetClock replaces the clock the store uses where a method takes no time of its own (the "move in
// flight" window of Candidates, the default created_at of a brief). Tests use it; nil restores time.Now.
func (d *DB) SetClock(now func() time.Time) { d.now = now }

func (d *DB) clock() time.Time {
	if d.now != nil {
		return d.now()
	}
	return time.Now()
}

// unix turns a time into what the index stores: Unix seconds, with 0 for the zero time.
func unix(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

// fromUnix is the reverse of unix: 0 becomes the zero time, everything else a UTC time.
func fromUnix(n int64) time.Time {
	if n == 0 {
		return time.Time{}
	}
	return time.Unix(n, 0).UTC()
}

// headerOf returns the real Message-ID for a stored message_id_hdr: "" when the mail had none.
func headerOf(stored string) string { return schema.HeaderOfKey(stored) }

func cleanEmail(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// jsonList writes a list of ids or names as JSON text, to be bound as one value and read in SQL with
// json_each(?). A list of any length then needs no change to the SQL text.
func jsonList[T int64 | string](values []T) (string, error) {
	if values == nil {
		return "[]", nil
	}
	b, err := json.Marshal(values)
	return string(b), err
}

// inTx runs fn in one write transaction. The index has a single writer connection, so fn must use tx
// for everything it does: reaching for another handle inside fn would wait for ever.
func (d *DB) inTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	rw, err := d.writer()
	if err != nil {
		return err
	}
	tx, err := rw.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// sqlRunner is what recording a message needs of a transaction: *sql.Tx, or the connection of
// inQuietTx.
type sqlRunner interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// preparer is a sqlRunner that can also prepare statements: *sql.Tx and *sql.Conn.
type preparer interface {
	sqlRunner
	PrepareContext(ctx context.Context, query string) (*sql.Stmt, error)
}

// stmtCache runs statements on a transaction, preparing each distinct statement once and reusing it.
// Recording a page of mail runs the same few statements for every message; without it SQLite parses
// every one of them again each time. Close it before the transaction ends.
type stmtCache struct {
	tx    preparer
	stmts map[string]*sql.Stmt
}

func newStmtCache(tx preparer) *stmtCache { return &stmtCache{tx: tx, stmts: map[string]*sql.Stmt{}} }

func (c *stmtCache) stmt(ctx context.Context, query string) (*sql.Stmt, error) {
	if s, ok := c.stmts[query]; ok {
		return s, nil
	}
	s, err := c.tx.PrepareContext(ctx, query)
	if err != nil {
		return nil, err
	}
	c.stmts[query] = s
	return s, nil
}

func (c *stmtCache) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	s, err := c.stmt(ctx, query)
	if err != nil {
		return nil, err
	}
	return s.ExecContext(ctx, args...)
}

func (c *stmtCache) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	s, err := c.stmt(ctx, query)
	if err != nil {
		return nil, err
	}
	return s.QueryContext(ctx, args...)
}

// QueryRowContext reports a failure to prepare through Scan, as *sql.Tx does: the statement is then
// run unprepared, and fails again with the same error.
func (c *stmtCache) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	s, err := c.stmt(ctx, query)
	if err != nil {
		return c.tx.QueryRowContext(ctx, query, args...)
	}
	return s.QueryRowContext(ctx, args...)
}

// Close closes every prepared statement.
func (c *stmtCache) Close() {
	for _, s := range c.stmts {
		_ = s.Close()
	}
	clear(c.stmts)
}

// inQuietTx runs fn in one write transaction, like inTx, for work made of many short statements.
//
// database/sql starts a goroutine for every query run in a *sql.Tx (to close its rows if the
// transaction ends first), and the SQLite driver one for every statement run with a context that can
// be cancelled. Recording a page of mail runs thousands of statements, and those goroutines were
// most of a sync's CPU time. So the transaction is begun and ended by hand on one connection, and fn
// gets a context that can't be cancelled: it must check the real one itself, between steps.
//
// Waiting for the connection follows ctx. Waiting for the write lock does not: Ctrl-C does not end a
// wait for a lock that another sully holds, which lasts at most writerWaitMS.
func (d *DB) inQuietTx(ctx context.Context, fn func(quiet context.Context, tx preparer) error) (err error) {
	rw, err := d.writer()
	if err != nil {
		return err
	}
	conn, err := rw.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	quiet := context.WithoutCancel(ctx)
	if _, err := conn.ExecContext(quiet, `BEGIN IMMEDIATE`); err != nil {
		return err
	}
	done := false
	defer func() {
		if !done {
			// Never hand the connection back with a transaction open. If even this fails, the
			// connection is dropped from the pool rather than reused.
			if _, rbErr := conn.ExecContext(quiet, `ROLLBACK`); rbErr != nil {
				_ = conn.Raw(func(any) error { return driver.ErrBadConn })
			}
		}
	}()
	if err := fn(quiet, conn); err != nil {
		return err
	}
	if _, err := conn.ExecContext(quiet, `COMMIT`); err != nil {
		return err
	}
	done = true
	return nil
}

// changed runs one UPDATE or DELETE on the writer and returns ErrNotFound when it touched no row.
func (d *DB) changed(ctx context.Context, query string, args ...any) error {
	rw, err := d.writer()
	if err != nil {
		return err
	}
	res, err := rw.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
