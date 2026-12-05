package query

import (
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/agentic-incubator/sully/internal/store"
)

// The fixture must be what the tests think it is: two accounts that are on, more than 200 messages.
func TestFixtureMailbox(t *testing.T) {
	mb := newMailbox(t)
	var on, messages int
	if err := mb.db.Reader().QueryRow(`SELECT count(*) FROM account WHERE enabled = 1`).Scan(&on); err != nil {
		t.Fatal(err)
	}
	if err := mb.db.Reader().QueryRow(`SELECT count(*) FROM message m JOIN account a ON a.id = m.account_id WHERE a.enabled = 1`).Scan(&messages); err != nil {
		t.Fatal(err)
	}
	if on != 2 || messages != mb.total || messages < 200 {
		t.Fatalf("fixture: %d accounts on, %d messages (the fixture counted %d); want 2 accounts and 200+ messages", on, messages, mb.total)
	}
}

func TestNewRefusesAHandleThatCanWrite(t *testing.T) {
	mb := newMailbox(t)
	if _, err := New(mb.db.Reader(), Options{}); err != nil {
		t.Fatalf("the store's read-only handle should be accepted: %v", err)
	}

	writable, err := sql.Open("sqlite", "file:"+mb.db.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = writable.Close() }()
	var before, after int
	if err := writable.QueryRow(`SELECT total_changes()`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if _, err := New(writable, Options{}); !errors.Is(err, ErrNotReadOnly) {
		t.Fatalf("a handle that can write must be refused with ErrNotReadOnly, got %v", err)
	}
	// The check itself changed nothing.
	if err := writable.QueryRow(`SELECT total_changes()`).Scan(&after); err != nil || after != before {
		t.Errorf("the check changed %d rows (%v); it must not write", after-before, err)
	}

	// Read-only by the file mode alone is read-only too.
	modeRO, err := sql.Open("sqlite", "file:"+mb.db.Path()+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = modeRO.Close() }()
	if _, err := New(modeRO, Options{}); err != nil {
		t.Errorf("a mode=ro handle should be accepted: %v", err)
	}

	if _, err := New(nil, Options{}); err == nil {
		t.Error("New(nil) should fail")
	}

	// Some other database is not sully's index.
	otherPath := filepath.Join(t.TempDir(), "other.db")
	other, err := sql.Open("sqlite", "file:"+otherPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Close() }()
	if _, err := other.Exec(`CREATE TABLE notes (id INTEGER PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	if _, err := New(other, Options{}); err == nil || errors.Is(err, ErrNotReadOnly) {
		t.Errorf("a database that is not sully's index should be refused with its own error, got %v", err)
	}
}

func TestNewDefaults(t *testing.T) {
	mb := newMailbox(t)
	e, err := New(mb.db.Reader(), Options{ResultLimit: 5000})
	if err != nil {
		t.Fatal(err)
	}
	if e.opts.ResultLimit != maxLimit || e.opts.WindowLimit != DefaultWindowLimit || e.opts.LoopHorizon != DefaultLoopHorizon ||
		e.opts.SQLTimeout != DefaultSQLTimeout || e.opts.Now == nil {
		t.Errorf("defaults not applied: %+v", e.opts)
	}
	e, _ = New(mb.db.Reader(), Options{})
	if e.opts.ResultLimit != DefaultResultLimit {
		t.Errorf("ResultLimit = %d, want %d", e.opts.ResultLimit, DefaultResultLimit)
	}
	if e.limit(0) != 20 || e.limit(7) != 7 || e.limit(1_000_000) != maxLimit {
		t.Errorf("limit: %d %d %d", e.limit(0), e.limit(7), e.limit(1_000_000))
	}
}

// bannedKeys are JSON field names that would mean body text is being returned. Results carry metadata only.
var bannedKeys = map[string]bool{
	"body": true, "bodies": true, "snippet": true, "text": true, "content": true, "contents": true,
	"preview": true, "html": true, "plain": true, "excerpt": true, "quote": true, "quoted": true,
}

var snakeCase = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)

// assertMetadataOnly marshals a result the way the CLI and the tools will and checks its field names:
// snake_case, and none that is named like body text.
func assertMetadataOnly(t *testing.T, name string, result any) {
	t.Helper()
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if string(raw) == "null" {
		t.Errorf("%s: marshals to null; an empty result must be [] or {}", name)
	}
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	fields := 0
	var walk func(v any, freeKeys bool)
	walk = func(v any, freeKeys bool) {
		switch x := v.(type) {
		case map[string]any:
			for k, child := range x {
				fields++
				if bannedKeys[k] {
					t.Errorf("%s: the result has a field named %q; results never carry body text", name, k)
				}
				if !freeKeys && !snakeCase.MatchString(k) {
					t.Errorf("%s: field %q is not snake_case", name, k)
				}
				walk(child, false)
			}
		case []any:
			for _, child := range x {
				walk(child, freeKeys)
			}
		}
	}
	walk(decoded, false)
	if fields == 0 {
		if _, isList := decoded.([]any); !isList {
			t.Errorf("%s: nothing to check in %s", name, raw)
		}
	}
}

// reopenReadOnly closes the mailbox's index and opens it again the way a tool process would: read-only.
func (mb *mailbox) reopenReadOnly() *store.DB {
	mb.t.Helper()
	path := mb.db.Path()
	if err := mb.db.Close(); err != nil {
		mb.t.Fatal(err)
	}
	ro, err := store.OpenReadOnly(path)
	if err != nil {
		mb.t.Fatal(err)
	}
	mb.t.Cleanup(func() { _ = ro.Close() })
	return ro
}
