package query

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	sqlite "modernc.org/sqlite"
)

func TestSQLIsOffByDefault(t *testing.T) {
	mb := newMailbox(t)
	e := mb.engine(Options{})
	if _, _, err := e.SQL(ctx, "SELECT 1", 0); !errors.Is(err, ErrSQLOff) {
		t.Errorf("SQL without AllowSQL: %v, want ErrSQLOff", err)
	}
}

func TestSQL(t *testing.T) {
	mb := newMailbox(t)
	e := mb.engine(Options{AllowSQL: true})

	cols, rows, err := e.SQL(ctx, "SELECT count(*) AS n, 'x' AS s, 1.5 AS f, NULL AS missing FROM message", 0)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cols, []string{"n", "s", "f", "missing"}) || len(rows) != 1 {
		t.Fatalf("cols %v, rows %v", cols, rows)
	}
	if n, ok := rows[0][0].(int64); !ok || n != int64(mb.total)+1 || rows[0][1] != "x" || rows[0][2] != 1.5 || rows[0][3] != nil {
		t.Errorf("row = %#v (the mailbox has %d messages and one in the account that is off)", rows[0], mb.total)
	}

	// The row cap: the default, an explicit one, and the hard ceiling.
	for _, c := range []struct{ ask, want int }{{0, DefaultSQLRows}, {-3, DefaultSQLRows}, {7, 7}, {1_000_000, mb.total + 1}} {
		_, rows, err := e.SQL(ctx, "SELECT id FROM message ORDER BY id", c.ask)
		if err != nil || len(rows) != c.want {
			t.Errorf("max rows %d: %d rows (%v), want %d", c.ask, len(rows), err, c.want)
		}
	}
	_, many, err := e.SQL(ctx, "WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM c WHERE x < 5000) SELECT x FROM c", 1_000_000)
	if err != nil || len(many) != maxLimit {
		t.Errorf("a query with 5000 rows gave %d (%v), want the ceiling of %d", len(many), err, maxLimit)
	}

	// Vectors and other binary values are not printed; very long text is cut.
	_, rows, err = e.SQL(ctx, "SELECT vector, length(vector) FROM embedding LIMIT 1", 0)
	if err != nil || len(rows) != 1 || rows[0][0] != "(9 bytes)" {
		t.Errorf("a vector came back as %#v (%v), want \"(9 bytes)\"", rows, err)
	}
	_, rows, err = e.SQL(ctx, "SELECT replace(hex(zeroblob(5000)), '00', 'é')", 0)
	if err != nil {
		t.Fatal(err)
	}
	if long, _ := rows[0][0].(string); len(long) > maxCell+len("…") || !strings.HasSuffix(long, "é…") || !strings.HasPrefix(long, "éé") {
		t.Errorf("long text was not cut cleanly: %d bytes, ends %q", len(long), long[max(0, len(long)-8):])
	}

	// Things that look alarming and are not.
	for _, ok := range []string{
		"select 1",
		"  SELECT 1 ;  ",
		"WITH t AS (SELECT 1 AS x) SELECT x FROM t",
		"SELECT 'a;b -- c /* d */ delete from message' AS s",
		"SELECT 'it''s; DROP TABLE message'",
		"SELECT replace(subject, 'a', 'b') FROM message LIMIT 1",
		"SELECT REPLACE (subject, 'a', 'b') FROM message LIMIT 1",
		"SELECT first_seen_at, embedded_at FROM message LIMIT 1",
		`SELECT "subject", [seen], ` + "`flagged`" + ` FROM message LIMIT 1`,
		"SELECT 1 AS updated_at, 2 AS deleted, 3 AS replacement",
		"SELECT count(*) FROM message_fts('kitchen')",
		"SELECT name FROM sqlite_master",
		"SELECT 5 - 3",
	} {
		if _, _, err := e.SQL(ctx, ok, 5); err != nil {
			t.Errorf("%q should run: %v", ok, err)
		}
	}
	_, rows, err = e.SQL(ctx, "SELECT 'a;b -- c' AS s", 0)
	if err != nil || rows[0][0] != "a;b -- c" {
		t.Errorf("a text value with a semicolon in it = %v (%v)", rows, err)
	}

	// A query that fails says so plainly and does not pretend to be empty.
	if _, _, err := e.SQL(ctx, "SELECT nothing_here FROM message", 0); err == nil || !strings.Contains(err.Error(), "did not run") {
		t.Errorf("a query with a wrong column: %v", err)
	}
}

func TestSQLRefusesAnythingButOneSelect(t *testing.T) {
	mb := newMailbox(t)
	e := mb.engine(Options{AllowSQL: true})

	var before int
	if err := mb.db.Reader().QueryRow(`SELECT count(*) FROM message`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	hostile := []string{
		"", "   ", ";", "\x00", "SELECT 1\x00; DROP TABLE message",
		"SELECT 1; SELECT 2",
		"SELECT 1; DROP TABLE message",
		"SELECT 1;;",
		"SELECT 1 ; ;",
		"select 1 where 'a' = 'b' ; delete from message",
		"DELETE FROM message",
		"delete from message",
		"UPDATE message SET seen = 1",
		"INSERT INTO meta VALUES ('a', 'b')",
		"REPLACE INTO meta VALUES ('a', 'b')",
		"WITH x AS (SELECT 1) DELETE FROM message",
		"WITH x AS (SELECT 1) INSERT INTO meta VALUES ('a', 'b')",
		"WITH x AS (SELECT 1) REPLACE INTO meta SELECT 'a', 'b'",
		"WITH x AS (SELECT 1) UPDATE message SET seen = 1",
		"SELECT replace FROM (SELECT 1 AS replace)",
		"CREATE TABLE x (a)",
		"CREATE TEMP TABLE x AS SELECT * FROM message",
		"DROP TABLE message",
		"ALTER TABLE message ADD COLUMN x",
		"VACUUM",
		"VACUUM INTO '/tmp/copy-of-the-index.db'",
		"REINDEX",
		"ANALYZE",
		"BEGIN",
		"COMMIT",
		"ROLLBACK",
		"SAVEPOINT s",
		"RELEASE s",
		"ATTACH DATABASE '/tmp/other.db' AS other",
		"SELECT 1 FROM (SELECT 1) AS attach",
		"DETACH DATABASE main",
		"PRAGMA table_info(message)",
		"PRAGMA query_only = 0",
		"pragma writable_schema = 1",
		"SELECT * FROM pragma_table_info('message')",
		`SELECT * FROM "pragma_table_info"('message')`,
		"SELECT * FROM [pragma_database_list]",
		"SELECT * FROM `pragma_table_info`('message')",
		"SELECT load_extension('/tmp/evil.so')",
		`SELECT "load_extension"('/tmp/evil.so')`,
		"EXPLAIN SELECT 1",
		"EXPLAIN QUERY PLAN SELECT 1",
		"VALUES (1)",
		"(SELECT 1)",
		"SELECTED",
		"SELECT 1 -- and then",
		"SELECT 1 /* hidden */",
		"/* hidden */ SELECT 1",
		"-- hidden\nSELECT 1",
		"SELECT 'never closed",
		`SELECT "never closed`,
		"SELECT [never closed",
		// A quote inside a quoted name must not hide what follows it.
		`SELECT "'" ; DELETE FROM message --'`,
		"SELECT `'` ; DELETE FROM message --'",
		"SELECT ['] ; DELETE FROM message --'",
		`SELECT '"' ; DELETE FROM message --"`,
		"SELECT 1 \x1b[2J",
		"SELECT 1\xff",
	}
	for _, stmt := range hostile {
		cols, rows, err := e.SQL(ctx, stmt, 10)
		if err == nil {
			t.Errorf("%q ran and returned %v %v; it must be refused", stmt, cols, rows)
			continue
		}
		if cols != nil || rows != nil {
			t.Errorf("%q was refused but returned data", stmt)
		}
		if strings.Contains(err.Error(), "did not run") {
			t.Errorf("%q reached the database (%v); it must be refused before it runs", stmt, err)
		}
	}
	var after int
	if err := mb.db.Reader().QueryRow(`SELECT count(*) FROM message`).Scan(&after); err != nil || after != before {
		t.Errorf("the index has %d messages after the hostile queries, %d before (%v)", after, before, err)
	}
}

// Belt and braces: even a statement that got past the checks cannot write, because the handle cannot.
func TestSQLHandleRefusesWrites(t *testing.T) {
	mb := newMailbox(t)
	e := mb.engine(Options{AllowSQL: true})
	// Suppose a statement even managed to switch off the connection's own guard: the file is still
	// opened read-only.
	for range 4 {
		_, _, _ = e.runSelect(ctx, "PRAGMA query_only = 0", 10)
	}
	for _, stmt := range []string{
		"DELETE FROM message", "UPDATE message SET seen = 1", "INSERT INTO meta VALUES ('a', 'b')", "DROP TABLE message",
		"CREATE TABLE x (a)", "VACUUM",
	} {
		_, _, err := e.runSelect(ctx, stmt, 10)
		var se *sqlite.Error
		if err == nil || !errors.As(err, &se) || se.Code()&0xff != sqliteReadOnly {
			t.Errorf("%q on the read-only handle: %v, want SQLite's \"readonly database\" error", stmt, err)
		}
	}
	if _, err := mb.engine(Options{}).Search(ctx, SearchRequest{Query: "kitchen"}); err != nil {
		t.Errorf("the index should be unharmed: %v", err)
	}
	var n int
	if err := mb.db.Reader().QueryRow(`SELECT count(*) FROM message`).Scan(&n); err != nil || n != mb.total+1 {
		t.Errorf("the index has %d messages (%v), want %d", n, err, mb.total+1)
	}
}

func TestSQLStopsARunawayQuery(t *testing.T) {
	mb := newMailbox(t)
	e := mb.engine(Options{AllowSQL: true, SQLTimeout: 150 * time.Millisecond})
	start := time.Now()
	_, _, err := e.SQL(ctx, "WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM c) SELECT count(*) FROM c", 0)
	if err == nil || !strings.Contains(err.Error(), "took longer than 150ms") {
		t.Errorf("a query that never ends: %v, want it stopped with a plain message", err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("stopping the query took %s", took)
	}
	// The engine still answers afterwards.
	if _, rows, err := e.SQL(ctx, "SELECT 1", 0); err != nil || len(rows) != 1 {
		t.Errorf("after a stopped query: %v %v", rows, err)
	}
	// The caller's own deadline is honoured too.
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if _, _, err := mb.engine(Options{AllowSQL: true}).SQL(short, "WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM c) SELECT count(*) FROM c", 0); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a caller that gives up should stop the query: %v", err)
	}
}

func TestCheckSelectKeepsTheStatement(t *testing.T) {
	for in, want := range map[string]string{
		"SELECT 1":                              "SELECT 1",
		"  select 1 ;\n":                        "select 1",
		"WITH t AS (SELECT 1) SELECT * FROM t;": "WITH t AS (SELECT 1) SELECT * FROM t",
	} {
		got, err := checkSelect(in)
		if err != nil || got != want {
			t.Errorf("checkSelect(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	// Each refusal says what to change, in plain words.
	for in, hint := range map[string]string{
		"SELECT 1; SELECT 2":  "one query at a time",
		"DELETE FROM message": "must start with SELECT",
		"SELECT 1 -- x":       "comments",
		"SELECT 'x":           "never closed",
		"WITH x AS (SELECT 1) DELETE FROM message":   "may only read",
		"SELECT * FROM pragma_table_info('message')": "reads settings",
		"": "empty",
	} {
		if _, err := checkSelect(in); err == nil || !strings.Contains(err.Error(), hint) {
			t.Errorf("checkSelect(%q) = %v, want an error mentioning %q", in, err, hint)
		}
	}
}
