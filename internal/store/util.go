package store

import (
	"context"
	"database/sql"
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

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// cleanID strips the angle brackets and spaces around a Message-ID.
func cleanID(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "<")
	s = strings.TrimSuffix(s, ">")
	return strings.TrimSpace(s)
}

// headerOf returns the real Message-ID for a stored message_id_hdr: "" when the mail had none.
func headerOf(stored string) string { return schema.HeaderOfKey(stored) }

func cleanEmail(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func domainOf(email string) string {
	if i := strings.LastIndex(email, "@"); i >= 0 {
		return email[i+1:]
	}
	return ""
}

// jsonList writes a list of ids or names as JSON text, to be bound as one value and read in SQL with
// json_each(?). A list of any length then needs no change to the SQL text.
func jsonList[T int64 | string](values []T) (string, error) {
	if values == nil {
		return "[]", nil
	}
	b, err := json.Marshal(values)
	return string(b), err
}

// placeholders returns "?,?,?" with n question marks.
func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat("?,", n-1) + "?"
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

// stmt joins the pieces of a statement, each on a line of its own. Every piece is fixed text from
// sully's own source (a constant, or a condition from package schema); what a person or a mail supplied
// is bound to a "?" and never part of the text.
func stmt(parts ...string) string { return strings.Join(parts, "\n") }
