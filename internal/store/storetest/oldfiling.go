package storetest

import (
	"database/sql"
	"net/url"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/store"
)

// OldFiling is one row of filing_log as sully 0.1.1 wrote it. Since 0.2.0 sully never files mail and
// the program has no code that writes this table; the table stays, so an index from 0.1.1 opens
// unchanged, and a few readers still look at old rows. Their tests seed such rows with Filed.
type OldFiling struct {
	MessageID int64 // message.id
	From, To  string
	Requested time.Time
	Confirmed time.Time // zero: the move never happened
	Undone    time.Time // zero: not moved back
	Error     string
}

// Filed writes one old filing row into d and returns its id. It uses its own connection to the
// index file, since the index itself offers no way to write the table any more.
func Filed(tb testing.TB, d *store.DB, f OldFiling) int64 {
	tb.Helper()
	q := url.Values{}
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "busy_timeout(5000)")
	db, err := sql.Open("sqlite", "file:"+d.Path()+"?"+q.Encode())
	if err != nil {
		tb.Fatalf("open the index to seed a filing: %v", err)
	}
	defer func() { _ = db.Close() }()
	res, err := db.Exec(`INSERT INTO filing_log (message_id, from_folder, to_folder, requested_at, confirmed_at, undone_at, error)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, f.MessageID, f.From, f.To, unix(f.Requested), unix(f.Confirmed), unix(f.Undone), f.Error)
	if err != nil {
		tb.Fatalf("seed a filing: %v", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		tb.Fatal(err)
	}
	return id
}

// Undo marks an old filing row as moved back at the given time.
func Undo(tb testing.TB, d *store.DB, logID int64, at time.Time) {
	tb.Helper()
	db, err := sql.Open("sqlite", "file:"+d.Path()+"?_pragma=busy_timeout(5000)")
	if err != nil {
		tb.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec(`UPDATE filing_log SET undone_at = ? WHERE id = ?`, unix(at), logID); err != nil {
		tb.Fatalf("mark a filing as moved back: %v", err)
	}
}

func unix(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}
