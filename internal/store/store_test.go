package store

import (
	"os"
	"path/filepath"
	"testing"
)

func openTemp(t *testing.T) *DB {
	t.Helper()
	d, err := Open(filepath.Join(t.TempDir(), "idx", "sully.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func TestOpenCreatesSchemaAndIsPrivate(t *testing.T) {
	d := openTemp(t)
	var n int
	if err := d.Reader().QueryRow(`SELECT count(*) FROM sqlite_master WHERE name IN ('message','message_fts','embedding','filing_log','purchase')`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 5 {
		t.Fatalf("want 5 core tables, got %d", n)
	}
	fi, err := os.Stat(d.Path())
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("index file mode = %v, want 0600", fi.Mode().Perm())
	}
	// Opening again must not run the schema twice or fail.
	d2, err := Open(d.Path())
	if err != nil {
		t.Fatal(err)
	}
	_ = d2.Close()
}

// The read-only handle is the safety case for every tool: it must refuse all writes.
func TestReaderRefusesWrites(t *testing.T) {
	d := openTemp(t)
	for _, q := range []string{
		`INSERT INTO meta(key, value) VALUES ('x', 'y')`,
		`DELETE FROM message`,
		`CREATE TABLE evil(x)`,
		`DROP TABLE message`,
		`PRAGMA query_only = 0; INSERT INTO meta(key, value) VALUES ('x', 'y')`,
	} {
		if _, err := d.Reader().Exec(q); err == nil {
			t.Errorf("read-only handle accepted %q", q)
		}
	}
	ro, err := OpenReadOnly(d.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ro.Close() }()
	if _, err := ro.writer(); err == nil {
		t.Error("OpenReadOnly must have no writer")
	}
}
