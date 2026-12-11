package query

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/view"
)

func toolNames(specs []ToolSpec) []string {
	out := make([]string, len(specs))
	for i, s := range specs {
		out[i] = s.Name
	}
	return out
}

// jsonFields lists the JSON names of a struct's fields, and the struct types of those that are objects.
func jsonFields(t reflect.Type) (names []string, nested map[string]reflect.Type) {
	nested = map[string]reflect.Type{}
	for i := range t.NumField() {
		f := t.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		names = append(names, name)
		ft := f.Type
		if ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		if ft.Kind() == reflect.Struct {
			nested[name] = ft
		}
	}
	sort.Strings(names)
	return names, nested
}

// checkSchema compares a JSON Schema object with the Go struct the arguments are decoded into: the same
// properties, nothing extra allowed, every property typed and described.
func checkSchema(t *testing.T, where string, schema map[string]any, args reflect.Type) {
	t.Helper()
	if schema["type"] != "object" || schema["additionalProperties"] != false {
		t.Errorf("%s: the schema must be an object that allows no other properties: %v", where, schema)
	}
	props, _ := schema["properties"].(map[string]any)
	var have []string
	for name := range props {
		have = append(have, name)
	}
	sort.Strings(have)
	want, nested := jsonFields(args)
	if !slices.Equal(have, want) {
		t.Errorf("%s: the schema has properties %v, the arguments are %v", where, have, want)
	}
	for name, raw := range props {
		prop, _ := raw.(map[string]any)
		if prop["type"] == nil || prop["description"] == nil || prop["description"] == "" {
			t.Errorf("%s.%s: needs a type and a description: %v", where, name, prop)
		}
		if sub, ok := nested[name]; ok {
			checkSchema(t, where+"."+name, prop, sub)
		}
	}
	if required, ok := schema["required"].([]any); ok {
		for _, name := range required {
			if _, ok := props[name.(string)]; !ok {
				t.Errorf("%s: requires %q, which is not a property", where, name)
			}
		}
	}
}

var exampleInDescription = regexp.MustCompile(`Example: (\{.*\})$`)

func TestToolCatalogue(t *testing.T) {
	mb := newMailbox(t)
	base := []string{"search", "get_thread", "read_message", "subscriptions", "senders", "attachments", "stats", "list_views", "run_view"}
	aliases := []string{"search_metadata", "list_thread", "find_similar_messages"}

	off := mb.engine(Options{}).Tools()
	if want := slices.Concat(base, aliases); !slices.Equal(toolNames(off), want) {
		t.Errorf("tools = %v, want %v", toolNames(off), want)
	}
	on := mb.engine(Options{AllowSQL: true}).Tools()
	if want := slices.Concat(base, []string{"sql"}, aliases); !slices.Equal(toolNames(on), want) {
		t.Errorf("tools with sql allowed = %v, want %v", toolNames(on), want)
	}
	if raw := asJSON(t, on); !strings.Contains(raw, `"input_schema":{"type":"object"`) || !strings.Contains(raw, `"read_only":true`) {
		t.Errorf("the catalogue does not marshal as expected: %.300s", raw)
	}

	aliasOf := map[string]string{"search_metadata": "search", "list_thread": "get_thread"}
	for _, def := range toolDefs {
		spec := def.spec
		if !spec.ReadOnly {
			t.Errorf("%s is not marked read-only; every tool is", spec.Name)
		}
		if spec.NeedsBridge != (spec.Name == "read_message") {
			t.Errorf("%s: needs_bridge = %v", spec.Name, spec.NeedsBridge)
		}
		if spec.AliasOf != aliasOf[spec.Name] {
			t.Errorf("%s: alias_of = %q, want %q", spec.Name, spec.AliasOf, aliasOf[spec.Name])
		}
		// Short, concrete, one example, and the example is a call the tool accepts.
		if len(spec.Description) < 40 || len(spec.Description) > 420 {
			t.Errorf("%s: the description is %d characters; keep it short", spec.Name, len(spec.Description))
		}
		example := exampleInDescription.FindStringSubmatch(spec.Description)
		if example == nil {
			t.Errorf("%s: the description needs to end with one example: %q", spec.Name, spec.Description)
			continue
		}
		if err := decodeArgs(json.RawMessage(example[1]), def.args()); err != nil {
			t.Errorf("%s: its own example %s is not accepted: %v", spec.Name, example[1], err)
		}
		var schema map[string]any
		if err := json.Unmarshal(spec.InputSchema, &schema); err != nil {
			t.Errorf("%s: the schema is not JSON: %v", spec.Name, err)
			continue
		}
		checkSchema(t, spec.Name, schema, reflect.TypeOf(def.args()).Elem())
	}
}

func asJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestCall(t *testing.T) {
	mb := newMailbox(t)
	e := mb.engine(Options{AllowSQL: true})
	call := func(name, args string) any {
		t.Helper()
		got, err := e.Call(ctx, name, json.RawMessage(args))
		if err != nil {
			t.Fatalf("%s %s: %v", name, args, err)
		}
		assertMetadataOnly(t, name+" "+args, got)
		return got
	}

	// search, with words, filters and dates a model would write.
	found := call("search", `{"query": "kitchen remodel", "limit": 2}`).([]MessageSummary)
	if len(found) != 2 || !strings.Contains(found[0].Subject, "Kitchen remodel") {
		t.Errorf("search = %v", subjects(found))
	}
	recent := call("search", `{"filters": {"from": "*@acme.example", "since": "7d", "folder": "inbox"}}`).([]MessageSummary)
	if !slices.Equal(subjects(recent), []string{"Venue deposit", "Quarterly review agenda", "Re: Offsite planning", "Offsite planning"}) {
		t.Errorf("mail from Acme in the inbox this week = %v", subjects(recent))
	}
	november := call("search", `{"query": "", "filters": {"from": "billing@northwind-internet.example", "since": "2026-10-01", "until": "2026-11-08"}}`).([]MessageSummary)
	if len(november) != 2 {
		t.Errorf("invoices from 1 October to 8 November (the 8th included) = %v", subjects(november))
	}
	if got := call("search_metadata", `{"query": "kitchen remodel", "limit": 2}`); asJSON(t, got) != asJSON(t, found) {
		t.Errorf("search_metadata is not the same as search")
	}
	// No arguments at all is a valid call, and a huge limit is cut to the engine's.
	for _, args := range []string{``, `null`, `{}`, ` { } `, `{"limit": 5000}`, `{"limit": -1}`, `{"query": null, "filters": null}`} {
		if got := call("search", args).([]MessageSummary); len(got) != DefaultResultLimit {
			t.Errorf("search %s returned %d messages, want %d", args, len(got), DefaultResultLimit)
		}
	}

	// Threads.
	kitchen, err := e.Message(ctx, mb.id("k1@northwind.example"))
	if err != nil {
		t.Fatal(err)
	}
	thread := call("get_thread", fmt.Sprintf(`{"thread_id": %d}`, kitchen.ThreadID)).([]MessageSummary)
	if len(thread) != 5 || thread[0].ID != kitchen.ID || thread[4].ID != mb.id("k5@northwind.example") {
		t.Errorf("get_thread = %v", subjects(thread))
	}
	if got := call("list_thread", fmt.Sprintf(`{"thread_id": %d}`, kitchen.ThreadID)); asJSON(t, got) != asJSON(t, thread) {
		t.Error("list_thread is not the same as get_thread")
	}
	// Thirty daily deals share a thread; a tool returns the latest twenty.
	deals, err := e.Message(ctx, mb.id("deals00@shop.example"))
	if err != nil {
		t.Fatal(err)
	}
	long := call("get_thread", fmt.Sprintf(`{"thread_id": %d}`, deals.ThreadID)).([]MessageSummary)
	if len(long) != DefaultResultLimit || long[len(long)-1].ID != deals.ID {
		t.Errorf("a long thread: %d messages, the last one %d (want %d, ending with %d)", len(long), long[len(long)-1].ID, DefaultResultLimit, deals.ID)
	}

	similar := call("find_similar_messages", fmt.Sprintf(`{"id": %d, "limit": 3}`, kitchen.ID)).([]MessageSummary)
	if len(similar) != 3 {
		t.Fatalf("find_similar_messages = %v", subjects(similar))
	}
	for _, m := range similar {
		if !strings.Contains(m.Subject, "Kitchen remodel") || m.ID == kitchen.ID {
			t.Errorf("similar to the kitchen quote: %q", m.Subject)
		}
	}

	// People and subscriptions.
	if got := call("subscriptions", `{"never_opened": true}`).([]Subscription); len(got) != 1 || got[0].Email != "deals@shop.example" {
		t.Errorf("subscriptions never opened = %+v", got)
	}
	if got := call("subscriptions", `{"cadence": "weekly", "limit": 1}`).([]Subscription); len(got) != 1 || got[0].Email != "digest@godigest.example" {
		t.Errorf("weekly subscriptions = %+v", got)
	}
	renewals := call("subscriptions", `{"renewals_within": "30d"}`).([]Renewal)
	if len(renewals) != 3 || renewals[0].Email != "billing@northwind-internet.example" || renewals[0].DaysUntil != 3 {
		t.Errorf("renewals within 30 days = %+v", renewals)
	}
	if got := call("subscriptions", `{"renewals_within": "2 weeks", "limit": 1}`).([]Renewal); len(got) != 1 {
		t.Errorf("renewals, limit 1 = %+v", got)
	}
	if got := call("senders", `{"kind": "personal", "new_since": "1h"}`).([]Sender); len(got) != 1 || got[0].Email != riley.Email {
		t.Errorf("new people in the last hour = %+v", got)
	}
	if got := call("senders", `{"replied_to": true, "domain": "acme.example", "sort": "recent", "since": "12h"}`).([]Sender); len(got) != 2 ||
		got[0].Email != sam.Email || got[0].Count != 1 || got[1].Count != 2 {
		t.Errorf("answered senders at Acme in the last 12 hours = %+v", got)
	}

	// Files and counts.
	if got := call("attachments", `{"name": "lease", "type": "pdf"}`).([]AttachmentHit); len(got) != 1 || got[0].Filename != "lease-signed.pdf" {
		t.Errorf("attachments = %+v", got)
	}
	if got := call("attachments", `{"since": "24h", "sort": "size", "min_size": 1}`).([]AttachmentHit); len(got) != 2 || got[0].Filename != "itinerary.pdf" {
		t.Errorf("attachments in the last day, largest first = %+v", got)
	}
	if got := call("stats", `{"group_by": "sender", "window": {"since": "24h"}, "limit": 3}`).([]StatRow); len(got) != 3 || got[0].Key != sam.Email {
		t.Errorf("top senders of the last day = %+v", got)
	}
	if got := call("stats", `{"group_by": "month", "limit": 2}`).([]StatRow); len(got) != 2 || got[0].Key != "2026-11" || got[1].Key != "2026-12" {
		t.Errorf("the latest two months = %+v", got)
	}
	if got := call("stats", `{"group_by": "label"}`).([]StatRow); len(got) != 3 {
		t.Errorf("labels = %+v", got)
	}

	// sql: rows are capped at the engine's limit and the result says when there were more.
	some := call("sql", `{"select": "SELECT id, subject FROM message ORDER BY id", "max_rows": 5}`).(SQLResult)
	if !slices.Equal(some.Columns, []string{"id", "subject"}) || len(some.Rows) != 5 || !some.Truncated {
		t.Errorf("sql = %+v", some)
	}
	if capped := call("sql", `{"select": "SELECT id FROM message", "max_rows": 100000}`).(SQLResult); len(capped.Rows) != DefaultResultLimit || !capped.Truncated {
		t.Errorf("sql with a huge max_rows: %d rows, truncated %v", len(capped.Rows), capped.Truncated)
	}
	if one := call("sql", `{"select": "SELECT count(*) FROM message WHERE seen = 0;"}`).(SQLResult); len(one.Rows) != 1 || one.Truncated {
		t.Errorf("sql count = %+v", one)
	}
	if none := call("sql", `{"select": "SELECT id FROM message WHERE 0"}`).(SQLResult); none.Rows == nil || len(none.Rows) != 0 {
		t.Errorf("sql with no rows = %+v", none)
	}
}

func TestCallRefusesBadCalls(t *testing.T) {
	mb := newMailbox(t)
	e := mb.engine(Options{AllowSQL: true})
	kitchen := mb.id("k1@northwind.example")

	cases := []struct{ name, args, hint string }{
		{"search", `{"query": "x", "colour": "red"}`, `no argument named "colour"`},
		{"search", `{"filters": {"sender": "sam"}}`, `no argument named "sender"`},
		{"search", `{"limit": "five"}`, `"limit" must be a number`},
		{"search", `{"query": 7}`, `"query" must be text in quotes`},
		{"search", `{"filters": "from sam"}`, `"filters" must be an object`},
		{"search", `{"filters": {"unread": "yes"}}`, `must be true or false`},
		{"search", `[1, 2]`, "one JSON object"},
		{"search", `"kitchen"`, "one JSON object"},
		{"search", `{"query": "a"} {"query": "b"}`, "nothing after it"},
		{"search", `{"query": "a"}, 1`, "nothing after it"},
		{"search", `{"query": `, "not valid JSON"},
		{"search", `{"filters": {"since": "last tuesday"}}`, "since: write a date like"},
		{"search", `{"filters": {"until": "soon"}}`, "until: write a date like"},
		{"get_thread", `{}`, "give the thread_id"},
		{"get_thread", `{"thread_id": 999999}`, "not found"},
		{"get_thread", `{"thread_id": "1"}`, "must be a number"},
		{"find_similar_messages", `{}`, "give the id"},
		{"find_similar_messages", `{"id": 999999}`, "not found"},
		{"find_similar_messages", fmt.Sprintf(`{"id": %d}`, mb.id("r1@tailspin.example")), "has not indexed"},
		{"subscriptions", `{"cadence": "fortnightly"}`, "cadence must be"},
		{"subscriptions", `{"renewals_within": "soon"}`, "renewals_within: write a length of time"},
		{"senders", `{"kind": "robots"}`, "kind must be"},
		{"senders", `{"new_since": "whenever"}`, "new_since: write a date"},
		{"attachments", `{"sort": "name"}`, "sort must be"},
		{"stats", `{}`, "group_by must be"},
		{"stats", `{"group_by": "sender", "since": "7d"}`, `no argument named "since"`},
		{"sql", `{"select": "DELETE FROM message"}`, "must start with SELECT"},
		{"sql", `{"select": "SELECT 1; DROP TABLE message"}`, "one query at a time"},
		{"sql", `{}`, "empty"},
		{"sql", `{"query": "SELECT 1"}`, `no argument named "query"`},
		{"read_message", fmt.Sprintf(`{"id": %d, "folder": "INBOX"}`, kitchen), `no argument named "folder"`},
	}
	for _, c := range cases {
		got, err := e.Call(ctx, c.name, json.RawMessage(c.args))
		if err == nil || got != nil {
			t.Errorf("%s %s: got %v, %v; want an error", c.name, c.args, got, err)
			continue
		}
		if !strings.Contains(err.Error(), c.hint) || !strings.HasPrefix(err.Error(), c.name+": ") {
			t.Errorf("%s %s: %q, want it to start with the tool's name and mention %q", c.name, c.args, err, c.hint)
		}
	}

	// Tools that do not exist, however plausible.
	for _, name := range []string{"", "delete_message", "send", "move_message", "mark_read", "Search", "search ", "needs_you"} {
		if _, err := e.Call(ctx, name, nil); !errors.Is(err, ErrUnknownTool) || !strings.Contains(err.Error(), "get_thread") {
			t.Errorf("tool %q: %v, want ErrUnknownTool and the list of tools", name, err)
		}
	}
	// sql is not there unless it was turned on.
	off := mb.engine(Options{})
	if _, err := off.Call(ctx, "sql", json.RawMessage(`{"select": "SELECT 1"}`)); !errors.Is(err, ErrSQLOff) {
		t.Errorf("sql while off: %v, want ErrSQLOff", err)
	}
	if _, err := off.Call(ctx, "nope", nil); err == nil || strings.Contains(err.Error(), "sql") {
		t.Errorf("the list of tools should not offer sql while it is off: %v", err)
	}
}

func TestReadMessageIsLeftToTheCaller(t *testing.T) {
	mb := newMailbox(t)
	e := mb.engine(Options{})
	k5 := mb.id("k5@northwind.example")

	if got, err := e.Call(ctx, "read_message", json.RawMessage(fmt.Sprintf(`{"id": %d}`, k5))); !errors.Is(err, ErrNeedsBridge) || got != nil {
		t.Errorf("Call(read_message) = %v, %v; want ErrNeedsBridge", got, err)
	}
	for args, want := range map[string]int{
		fmt.Sprintf(`{"id": %d}`, k5):                        MaxReadChars,
		fmt.Sprintf(`{"id": %d, "max_chars": 500}`, k5):      500,
		fmt.Sprintf(`{"id": %d, "max_chars": 999999}`, k5):   MaxReadChars,
		fmt.Sprintf(`{"id": %d, "max_chars": -5}`, k5):       MaxReadChars,
		fmt.Sprintf(`{"max_chars": 100, "id": %d}`, k5):      100,
		fmt.Sprintf(`{"id": %d, "max_chars": null}`, k5):     MaxReadChars,
		fmt.Sprintf(`  {"id": %d, "max_chars": 8000}  `, k5): MaxReadChars,
	} {
		req, err := e.PrepareRead(ctx, json.RawMessage(args))
		if err != nil {
			t.Errorf("PrepareRead(%s): %v", args, err)
			continue
		}
		if req.MaxChars != want || req.Message.ID != k5 || req.Message.Subject != "Re: Kitchen remodel quote" ||
			req.Ref.Ref != "ref-k5@northwind.example" || req.Ref.MessageID != "k5@northwind.example" || req.Ref.AccountRef != "g" || req.Ref.FolderRef != "g:INBOX" {
			t.Errorf("PrepareRead(%s) = %+v, want %d characters of message %d", args, req, want, k5)
		}
	}
	for args, hint := range map[string]string{
		``:                  "give the id",
		`{}`:                "give the id",
		`{"id": 0}`:         "give the id",
		`{"id": -4}`:        "give the id",
		`{"id": 999999}`:    "not found",
		`{"id": "12"}`:      "must be a number",
		`{"id": 1, "x": 1}`: "no argument named",
		fmt.Sprintf(`{"id": %d}`, mb.id("x1@litware.example")): "not found", // the account that is turned off
	} {
		if req, err := e.PrepareRead(ctx, json.RawMessage(args)); err == nil || !strings.Contains(err.Error(), hint) {
			t.Errorf("PrepareRead(%s) = %+v, %v; want an error mentioning %q", args, req, err, hint)
		}
	}
}

func TestParseWhen(t *testing.T) {
	seattle := time.FixedZone("PST", -8*3600)
	now := fixedNow.In(seattle) // Saturday 5 December 2026, 01:00 in Seattle
	midnight := time.Date(2026, 12, 5, 0, 0, 0, 0, seattle)
	cases := []struct {
		in       string
		endOfDay bool
		want     time.Time
	}{
		{"", false, time.Time{}},
		{"  ", true, time.Time{}},
		{"now", false, now},
		{"12h", false, now.Add(-12 * time.Hour)},
		{"7d", false, now.Add(-7 * day)},
		{"7d", true, now.Add(-7 * day)},
		{" 7D ", false, now.Add(-7 * day)},
		{"7 days", false, now.Add(-7 * day)},
		{"7 days ago", false, now.Add(-7 * day)},
		{"2w", false, now.Add(-14 * day)},
		{"3mo", false, now.Add(-90 * day)},
		{"1y", false, now.Add(-365 * day)},
		{"1 year", false, now.Add(-365 * day)},
		{"today", false, midnight},
		{"today", true, midnight.AddDate(0, 0, 1)},
		{"Yesterday", false, midnight.AddDate(0, 0, -1)},
		{"yesterday", true, midnight},
		{"2026-11-30", false, time.Date(2026, 11, 30, 0, 0, 0, 0, seattle)},
		{"2026-11-30", true, time.Date(2026, 12, 1, 0, 0, 0, 0, seattle)},
		{"2026-11", false, time.Date(2026, 11, 1, 0, 0, 0, 0, seattle)},
		{"2026-11", true, time.Date(2026, 12, 1, 0, 0, 0, 0, seattle)},
		{"2026-11-30T09:00:00Z", true, time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)},
		{"2026-11-30T09:00:00+01:00", false, time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC)},
		{"2026-11-30 09:30", true, time.Date(2026, 11, 30, 9, 30, 0, 0, seattle)},
		{"2026-11-30T09:30:15", false, time.Date(2026, 11, 30, 9, 30, 15, 0, seattle)},
	}
	for _, c := range cases {
		got, err := parseWhen(c.in, now, c.endOfDay)
		if err != nil || !got.Equal(c.want) {
			t.Errorf("parseWhen(%q, end of day %v) = %s, %v; want %s", c.in, c.endOfDay, got, err, c.want)
		}
	}
	for _, bad := range []string{"last tuesday", "7", "d", "-7d", "7x", "7.5d", "9999999d", "123456789012345678901234567890d", "101y", "999999h", "999999y", "2026-13-01", "2026-02-30", "30/11/2026", "tomorrowish", "7d; DROP TABLE message"} {
		if got, err := parseWhen(bad, now, false); err == nil {
			t.Errorf("parseWhen(%q) = %s, want an error", bad, got)
		}
	}
	for in, want := range map[string]time.Duration{"14d": 14 * day, "2 weeks": 14 * day, "36h": 36 * time.Hour, "1mo": 30 * day, "0d": 0, "100y": 100 * 365 * day, "876000h": 100 * 365 * day} {
		if got, err := parseSpan(in); err != nil || got != want {
			t.Errorf("parseSpan(%q) = %s, %v; want %s", in, got, err, want)
		}
	}
}

// hashFiles returns a fingerprint of every file in a directory.
func hashFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		out[entry.Name()] = fmt.Sprintf("%x", sha256.Sum256(raw))
	}
	return out
}

// TestToolsAreReadOnly is the proof behind "every tool reads": every exported method of the Engine and
// every tool in the catalogue works on an index that was opened read-only, the index's bytes are the
// same afterwards, a handle that can write is refused, and the package's own source has no statement
// that writes.
func TestToolsAreReadOnly(t *testing.T) {
	mb := newMailbox(t)
	kitchen := mb.id("k1@northwind.example")
	var threadID int64
	if err := mb.db.Reader().QueryRow(`SELECT thread_id FROM message WHERE id = ?`, kitchen).Scan(&threadID); err != nil {
		t.Fatal(err)
	}
	path := mb.db.Path()

	// A handle that can write is refused.
	writable, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := New(writable, Options{}); !errors.Is(err, ErrNotReadOnly) {
		t.Fatalf("New on a handle that can write: %v, want ErrNotReadOnly", err)
	}
	if err := writable.Close(); err != nil {
		t.Fatal(err)
	}

	// Open the index the way a tool process does: read-only, nothing else holding it.
	ro := mb.reopenReadOnly()
	before := hashFiles(t, filepath.Dir(path))
	if before[filepath.Base(path)] == "" {
		t.Fatalf("the index file %s is not among the files being watched: %v", path, before)
	}
	e, err := New(ro.Reader(), Options{
		Embedder: mb.embedder, EmbedModel: testModel, AllowSQL: true, Now: func() time.Time { return fixedNow },
	})
	if err != nil {
		t.Fatalf("New on a read-only index: %v", err)
	}

	idArgs := json.RawMessage(fmt.Sprintf(`{"id": %d}`, kitchen))
	methods := map[string]func() error{
		"Search": func() error {
			got, err := e.Search(ctx, SearchRequest{Query: "renovation contractor kitchen", Filters: Filters{Since: ago(30 * day)}})
			if err == nil && len(got) == 0 {
				err = errors.New("found nothing")
			}
			return err
		},
		"Message": func() error { _, err := e.Message(ctx, kitchen); return err },
		"Ref":     func() error { _, err := e.Ref(ctx, kitchen); return err },
		"Thread":  func() error { _, err := e.Thread(ctx, threadID); return err },
		"Similar": func() error { _, err := e.Similar(ctx, kitchen, 5); return err },
		"Subscriptions": func() error {
			got, err := e.Subscriptions(ctx, SubFilters{})
			if err == nil && len(got) == 0 {
				err = errors.New("found nothing")
			}
			return err
		},
		"Renewals":    func() error { _, err := e.Renewals(ctx, 30*day); return err },
		"Senders":     func() error { _, err := e.Senders(ctx, SenderFilters{Since: ago(30 * day)}); return err },
		"Attachments": func() error { _, err := e.Attachments(ctx, AttachmentFilters{Type: "pdf"}); return err },
		"Stats": func() error {
			for _, by := range []string{"sender", "domain", "label", "folder", "month"} {
				if _, err := e.Stats(ctx, by, Range{}); err != nil {
					return err
				}
			}
			return nil
		},
		"NeedsYou": func() error {
			got, err := e.NeedsYou(ctx, LoopOptions{IncludeCC: true, VIP: []string{"*@acme.example"}})
			if err == nil && len(got) != 5 {
				err = fmt.Errorf("found %d loops, want 5", len(got))
			}
			return err
		},
		"WaitingOn":      func() error { _, err := e.WaitingOn(ctx, 3*day); return err },
		"WaitingOnSince": func() error { _, err := e.WaitingOnSince(ctx, 3*day, time.Time{}); return err },
		"Window": func() error {
			w, err := e.Window(ctx, ago(day), fixedNow)
			if err == nil && w.Total != 15 {
				err = fmt.Errorf("the window has %d messages, want 15", w.Total)
			}
			return err
		},
		"ListSenders": func() error { _, err := e.ListSenders(ctx, ago(30*day), fixedNow); return err },
		"MessagesFrom": func() error {
			_, err := e.MessagesFrom(ctx, ago(30*day), fixedNow, []string{"github.com", "example.com"})
			return err
		},
		"SQL":         func() error { _, _, err := e.SQL(ctx, "SELECT count(*) FROM message", 0); return err },
		"Tools":       func() error { _ = e.Tools(); return nil },
		"Call":        func() error { _, err := e.Call(ctx, "search", json.RawMessage(`{"query": "lease"}`)); return err },
		"PrepareRead": func() error { _, err := e.PrepareRead(ctx, idArgs); return err },
		"RunView": func() error {
			r, err := view.Load(view.Source{}).ResolveOneOff(view.View{
				Conditions: view.Conditions{Kind: []string{"subscription", "invitation"}, Open: "needs-you", To: []string{"*"}, Label: []string{"*"}},
				When:       "last 30d", GroupBy: "sender",
			})
			if err == nil {
				_, err = e.RunView(ctx, r, ViewOptions{})
			}
			return err
		},
	}
	// Every exported method is in the table above. A new one fails here until it is added and proven.
	engine := reflect.TypeOf(e)
	for i := range engine.NumMethod() {
		if name := engine.Method(i).Name; methods[name] == nil {
			t.Errorf("Engine.%s is exported but not covered by TestToolsAreReadOnly", name)
		}
	}
	if len(methods) != engine.NumMethod() {
		t.Errorf("the table has %d methods, the Engine %d", len(methods), engine.NumMethod())
	}
	for name, run := range methods {
		if err := run(); err != nil {
			t.Errorf("Engine.%s on a read-only index: %v", name, err)
		}
	}

	// Every tool, called the way a model would.
	toolArgs := map[string]string{
		"search":                `{"query": "invoice", "filters": {"since": "90d", "has_attachment": true}, "limit": 5}`,
		"search_metadata":       `{"query": "kitchen"}`,
		"get_thread":            fmt.Sprintf(`{"thread_id": %d}`, threadID),
		"list_thread":           fmt.Sprintf(`{"thread_id": %d}`, threadID),
		"read_message":          string(idArgs),
		"find_similar_messages": string(idArgs),
		"subscriptions":         `{"receipts_only": true}`,
		"senders":               `{"kind": "personal"}`,
		"attachments":           `{"type": "pdf"}`,
		"stats":                 `{"group_by": "month"}`,
		"list_views":            `{}`,
		"run_view":              `{"kind": ["newsletter", "invitation", "subscription"], "to": "*", "label": ["*"], "when": "last 30d", "group_by": "sender"}`,
		"sql":                   `{"select": "SELECT subject FROM message ORDER BY received_at DESC", "max_rows": 3}`,
	}
	tools := e.Tools()
	if len(tools) != len(toolArgs) {
		t.Errorf("%d tools, %d sets of arguments: every tool must be called here", len(tools), len(toolArgs))
	}
	for _, spec := range tools {
		args, ok := toolArgs[spec.Name]
		if !ok {
			t.Errorf("tool %s is not covered by TestToolsAreReadOnly", spec.Name)
			continue
		}
		if !spec.ReadOnly {
			t.Errorf("tool %s is not marked read-only", spec.Name)
		}
		result, err := e.Call(ctx, spec.Name, json.RawMessage(args))
		if spec.NeedsBridge {
			if !errors.Is(err, ErrNeedsBridge) {
				t.Errorf("tool %s: %v, want ErrNeedsBridge (the caller reads the body)", spec.Name, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("tool %s on a read-only index: %v", spec.Name, err)
			continue
		}
		assertMetadataOnly(t, "tool "+spec.Name, result)
	}
	// A write that slipped past every check would still fail: the handle cannot write.
	if _, _, err := e.runSelect(ctx, "DELETE FROM message", 1); err == nil {
		t.Error("the read-only index accepted a DELETE")
	}

	if err := ro.Close(); err != nil {
		t.Fatal(err)
	}
	if after := hashFiles(t, filepath.Dir(path)); !reflect.DeepEqual(before, after) {
		t.Errorf("the index's files changed while it was only being read:\nbefore %v\nafter  %v", before, after)
	}
}

var writingSQL = regexp.MustCompile(`(?i)\b(insert\s+(or\s+\w+\s+)?into|update\s+\w+\s+set|delete\s+from|replace\s+into|create\s+(temp\s+|temporary\s+|virtual\s+|unique\s+)?(table|index|trigger|view)|drop\s+(table|index|trigger|view)|alter\s+table|attach\s+database|pragma\s+\w+\s*=)`)

// The package's own source holds exactly one statement that is not a read: the probe New uses to check
// that the handle cannot write. Nothing else may execute, prepare or begin anything.
func TestPackageSourceOnlyReads(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	checked := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		checked++
		for _, imp := range file.Imports {
			if path, _ := strconv.Unquote(imp.Path.Value); strings.HasSuffix(path, "/internal/store") {
				t.Errorf("%s imports the store: the query package must not be able to reach the writer", name)
			}
		}
		for _, decl := range file.Decls {
			fn := "(package level)"
			if f, ok := decl.(*ast.FuncDecl); ok {
				fn = f.Name.Name
			}
			allowed := name == "engine.go" && fn == "verifyReadOnly"
			ast.Inspect(decl, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.CallExpr:
					if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
						switch sel.Sel.Name {
						case "Exec", "ExecContext", "Prepare", "PrepareContext", "Begin", "BeginTx":
							if !allowed {
								t.Errorf("%s: %s calls %s; only verifyReadOnly may", name, fn, sel.Sel.Name)
							}
						}
					}
				case *ast.BasicLit:
					if x.Kind == token.STRING && writingSQL.MatchString(x.Value) && !allowed {
						t.Errorf("%s: %s holds SQL that writes: %s", name, fn, x.Value)
					}
				}
				return true
			})
		}
	}
	if checked < 10 {
		t.Errorf("only %d source files were checked; is the test running in the package's folder?", checked)
	}
	// The check itself must be able to see a write.
	for _, stmt := range []string{"INSERT INTO meta VALUES (1)", "insert or replace into meta values (1)", "UPDATE message SET seen = 1",
		"DELETE FROM message", "CREATE TABLE x (a)", "CREATE VIRTUAL TABLE x USING fts5(a)", "DROP TABLE x", "PRAGMA query_only = 0"} {
		if !writingSQL.MatchString(stmt) {
			t.Errorf("the check does not recognise %q as a write", stmt)
		}
	}
}
