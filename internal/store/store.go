// Package store is sully's own index: one SQLite file with metadata, embeddings and derived rows.
//
// It holds no body text, ever. It is opened with a pure-Go driver, so the binary needs no C compiler.
// Two handles exist: a read-write one used by sync, the watcher and the filer, and a read-only one
// (mode=ro, query_only) that every search, tool and brief uses. A tool can't write even by mistake.
package store

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite" // the pure-Go SQLite driver, registered as "sqlite"
)

//go:embed schema.sql
var schemaSQL string

// SchemaVersion is stored in PRAGMA user_version. Raise it and add a step in migrate when the schema
// changes in a way an older sully can't work with: an older sully refuses an index with a higher number.
//
// A column that an older sully can simply ignore is added by addColumns instead, without raising it, so
// going back to the previous release keeps working.
const SchemaVersion = 1

// ErrNotFound is returned when a row does not exist.
var ErrNotFound = errors.New("not found in sully's index")

// ErrReadOnly is returned by every write method of an index opened with OpenReadOnly.
var ErrReadOnly = errors.New("the index is open read-only")

// DB is sully's index.
type DB struct {
	path string
	rw   *sql.DB // nil when opened read-only
	ro   *sql.DB
	now  func() time.Time // nil = time.Now; see SetClock
}

// DefaultPath returns where the index lives: $SULLY_DB, else $XDG_DATA_HOME/sully/sully.db, else
// ~/.local/share/sully/sully.db (on macOS too, as the design says).
func DefaultPath() (string, error) {
	if p := os.Getenv("SULLY_DB"); p != "" {
		return p, nil
	}
	if x := os.Getenv("XDG_DATA_HOME"); x != "" {
		return filepath.Join(x, "sully", "sully.db"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", "sully", "sully.db"), nil
}

// Open opens the index for reading and writing, creating and migrating it if needed. The folder is
// created with mode 0700 and the file with 0600: the index describes a person's mail.
func Open(path string) (*DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	rw, err := sql.Open("sqlite", dsn(path, false))
	if err != nil {
		return nil, err
	}
	rw.SetMaxOpenConns(1) // one writer; SQLite allows no more
	d := &DB{path: path, rw: rw}
	if err := d.migrate(context.Background()); err != nil {
		_ = rw.Close()
		return nil, fmt.Errorf("prepare the index at %s: %w", path, err)
	}
	if err := d.startInboxTracking(context.Background()); err != nil {
		_ = rw.Close()
		return nil, fmt.Errorf("prepare the index at %s: %w", path, err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = rw.Close()
		return nil, err
	}
	ro, err := sql.Open("sqlite", dsn(path, true))
	if err != nil {
		_ = rw.Close()
		return nil, err
	}
	d.ro = ro
	return d, nil
}

// OpenReadOnly opens an existing index for reading only. Every write method then fails.
func OpenReadOnly(path string) (*DB, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	ro, err := sql.Open("sqlite", dsn(path, true))
	if err != nil {
		return nil, err
	}
	if err := ro.Ping(); err != nil {
		_ = ro.Close()
		return nil, err
	}
	return &DB{path: path, ro: ro}, nil
}

// Reader returns the read-only handle. Searches, tools and briefs must use this and nothing else.
func (d *DB) Reader() *sql.DB { return d.ro }

// Path returns the file the index lives in.
func (d *DB) Path() string { return d.path }

// Close closes both handles.
func (d *DB) Close() error {
	var first error
	for _, h := range []*sql.DB{d.ro, d.rw} {
		if h == nil {
			continue
		}
		if err := h.Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// How long, in milliseconds, a statement waits for a lock another sully holds before it fails with
// "database is locked". See dsn for the writer's, and Forget for the checkpoint's.
const (
	writerWaitMS     = 30000
	readerWaitMS     = 5000
	checkpointWaitMS = 5000
)

func dsn(path string, readOnly bool) string {
	q := url.Values{}
	q.Add("_pragma", "foreign_keys(1)")
	if readOnly {
		q.Add("_pragma", fmt.Sprintf("busy_timeout(%d)", readerWaitMS))
		q.Set("mode", "ro")
		q.Add("_pragma", "query_only(1)")
	} else {
		// Write transactions take the write lock when they begin (BEGIN IMMEDIATE); with the default, a
		// transaction that reads first and writes later fails at once with "database is locked".
		//
		// `sully watch` and a command such as `sully sync` then wait for each other, but SQLite's wait is
		// not fair. The waiting writer looks again only every 100 ms, and a writer that runs one
		// transaction after another frees the lock for microseconds in between, so the waiting one
		// usually gets in only when the other has finished. 30 seconds gives such a run time to finish;
		// one that writes without a break for longer still makes the other fail with "database is
		// locked". Readers do not wait for writers, so the read-only handle keeps 5 seconds.
		q.Add("_pragma", fmt.Sprintf("busy_timeout(%d)", writerWaitMS))
		q.Set("_txlock", "immediate")
		q.Add("_pragma", "journal_mode(WAL)")
		q.Add("_pragma", "synchronous(NORMAL)")
		// Overwrite deleted rows with zeros, so `sully forget` leaves no readable trace in the file.
		q.Add("_pragma", "secure_delete(1)")
	}
	return "file:" + (&url.URL{Path: path}).EscapedPath() + "?" + q.Encode()
}

func (d *DB) migrate(ctx context.Context) error {
	var v int
	if err := d.rw.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	if v > SchemaVersion {
		return fmt.Errorf("the index was written by a newer sully (schema %d, this sully knows %d)", v, SchemaVersion)
	}
	if v == SchemaVersion {
		return d.addColumns(ctx)
	}
	tx, err := d.rw.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if v < 1 {
		if _, err := tx.ExecContext(ctx, schemaSQL); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", SchemaVersion)); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return d.addColumns(ctx)
}

// addedColumns are the columns added to schema.sql since its first release. An index made before one
// was added gets it from addColumns. Each must have a default, and an older sully must be able to
// ignore it.
var addedColumns = []struct{ table, column, definition string }{
	// The fingerprint of the listing last recorded (see listingHash). An empty one matches no listing,
	// so the first sync after the column is added records every message once more and fills it in.
	{"message", "listing_hash", `TEXT NOT NULL DEFAULT ''`},
	// 1 when the vector was made from the subject and sender alone, because the mail app had not
	// downloaded the message's text. The nightly job looks at these again (see SubjectOnlyQueue). A vector
	// stored before the column was added counts as made with its text.
	{"embedding", "subject_only", `INTEGER NOT NULL DEFAULT 0`},
	// Which rhythm a brief belongs to: '' for the main brief ([brief]), or weekly, monthly or yearly
	// ([rhythms]). Every brief written before the column was added was a main brief.
	{"brief", "rhythm", `TEXT NOT NULL DEFAULT ''`},
	// 1 once sync has seen the message in the Inbox, as a folder or as a Gmail label; never cleared
	// (see MetaInboxSince for when tracking began).
	{"message", "in_inbox_ever", `INTEGER NOT NULL DEFAULT 0`},
}

// addColumns adds the columns of addedColumns that the index does not have yet. Only when one is
// missing does it take the write lock, and it looks again under the lock, so two sullys opening the
// same index at once do not both add it.
func (d *DB) addColumns(ctx context.Context) error {
	type querier interface {
		QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	}
	has := func(q querier, table, column string) (bool, error) {
		var n int
		err := q.QueryRowContext(ctx, `SELECT count(*) FROM pragma_table_info(?) WHERE name = ?`, table, column).Scan(&n)
		return n > 0, err
	}
	missing := false
	for _, c := range addedColumns {
		ok, err := has(d.rw, c.table, c.column)
		if err != nil {
			return err
		}
		missing = missing || !ok
	}
	if !missing {
		return nil
	}
	return d.inTx(ctx, func(tx *sql.Tx) error {
		for _, c := range addedColumns {
			ok, err := has(tx, c.table, c.column)
			if err != nil {
				return err
			}
			if ok {
				continue
			}
			// Fixed names from the list above only.
			if _, err := tx.ExecContext(ctx, `ALTER TABLE `+c.table+` ADD COLUMN `+c.column+` `+c.definition); err != nil { //nolint:gosec // G202: fixed names only
				return fmt.Errorf("add %s.%s to the index: %w", c.table, c.column, err)
			}
		}
		return nil
	})
}

// writer returns the read-write handle, or an error when the index was opened read-only.
func (d *DB) writer() (*sql.DB, error) {
	if d.rw == nil {
		return nil, ErrReadOnly
	}
	return d.rw, nil
}
