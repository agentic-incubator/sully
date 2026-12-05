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

// SchemaVersion is stored in PRAGMA user_version. Raise it and add a step in migrate when the schema changes.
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

func dsn(path string, readOnly bool) string {
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "foreign_keys(1)")
	if readOnly {
		q.Set("mode", "ro")
		q.Add("_pragma", "query_only(1)")
	} else {
		// Write transactions take the write lock when they begin (BEGIN IMMEDIATE). `sully watch` and a
		// command such as `sully sync` then take turns, waiting up to busy_timeout; with the default,
		// a transaction that reads first and writes later fails at once with "database is locked".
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
		return nil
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
	return tx.Commit()
}

// writer returns the read-write handle, or an error when the index was opened read-only.
func (d *DB) writer() (*sql.DB, error) {
	if d.rw == nil {
		return nil, ErrReadOnly
	}
	return d.rw, nil
}
