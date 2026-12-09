package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const madeUpBrief = `# Your mail, 1 to 7 December

## Needs you (2)

- [Contract to sign](message:%3Cone@example.com%3E) from Ann at Example Co
- [Quote for the roof](message:%3Ctwo@example.com%3E) from Bob

## Subscriptions (1)

- [Plan renews on 12 December](message:%3Cthree@example.com%3E)

### Renewing soon

- [Second plan](message:%3Cfour@example.com%3E) and the same one again [here](message:%3Cfour@example.com%3E)

## Unsubscribe (1)

- [A list](https://example.com/unsub) [mail](message:%3Cfive@example.com%3E)

### Can't unsubscribe (1)

- [No link](message:%3Csix@example.com%3E)

## Something new

- [Odd](message:%3Cseven@example.com%3E)
`

func TestParseBrief(t *testing.T) {
	secs := parseBrief(madeUpBrief)
	want := map[string]int{"needs-you": 2, "subscriptions": 2, "unsubscribe": 1, "no-unsubscribe": 1, "?Something new": 1}
	for name, n := range want {
		s := secs[name]
		if s == nil {
			t.Errorf("no section %q; got %v", name, slices.Collect(func(yield func(string) bool) {
				for k := range secs {
					if !yield(k) {
						return
					}
				}
			}))
			continue
		}
		if len(s.Links) != n {
			t.Errorf("%s: %d links, want %d", name, len(s.Links), n)
		}
	}
	if len(secs) != len(want) {
		t.Errorf("%d sections, want %d", len(secs), len(want))
	}
	if secs["needs-you"].Shown != 2 || secs["subscriptions"].Shown != 1 {
		t.Errorf("heading counts: %d, %d", secs["needs-you"].Shown, secs["subscriptions"].Shown)
	}
	if !secs["subscriptions"].Links["message:%3Cfour@example.com%3E"] {
		t.Error("a sub-heading's rows belong to the section above it")
	}
}

func TestAgreementAndLeftOut(t *testing.T) {
	refLinks := map[string]bool{"a": true, "b": true, "c": true, "d": true}
	got := map[string]bool{"a": true, "b": true, "x": true}
	a := agree(refLinks, got)
	if a.Both != 2 || a.recall() != 0.5 || a.precision() != 2.0/3 {
		t.Errorf("agree = %+v, recall %v, precision %v", a, a.recall(), a.precision())
	}
	if r := agree(nil, got).recall(); r != -1 {
		t.Errorf("recall with an empty reference = %v, want -1", r)
	}
	secs := parseBrief(madeUpBrief)
	// Waiting on had candidates and is missing; Needs you listed some; Unsubscribe is sully's own.
	// Deadlines has no messages of its own, but the reference listed some.
	ref := map[string]*section{"deadlines": {Links: map[string]bool{"message:x": true}}}
	out := leftOut(map[string]int{"needs-you": 3, "waiting-on": 2, "unsubscribe": 4}, secs, ref)
	if !slices.Equal(out, []string{"deadlines", "waiting-on"}) {
		t.Errorf("left out = %v", out)
	}
	// A section whose request was cut off twice says so, and counts as lost even with some rows.
	lost := parseBrief("## Travel (1)\n\n- a trip [open](message:t)\n\n" + lostNote + " this time: its answer kept going.\n")
	if out := leftOut(nil, lost, nil); !slices.Equal(out, []string{"travel lost"}) {
		t.Errorf("left out = %v, want travel lost", out)
	}
	model := modelLinks(secs)
	if len(model) != 4 || model["message:%3Cfive@example.com%3E"] {
		t.Errorf("model links = %v: only the sections the model writes count", model)
	}
	if !strings.HasSuffix(markdownPath("/x/2026-12-08-weekly.html"), "/x/2026-12-08-weekly.md") {
		t.Error(markdownPath("/x/2026-12-08-weekly.html"))
	}
}

func TestSameInputs(t *testing.T) {
	var a, b briefOut
	if err := json.Unmarshal([]byte(`{"window_start":"s","window_end":"e","messages":5,"messages_read":4,"candidates":[{"section":"needs-you","count":2}]}`), &a); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(`{"window_start":"s","window_end":"e","messages":5,"messages_read":4,"candidates":[{"section":"needs-you","count":3}]}`), &b); err != nil {
		t.Fatal(err)
	}
	later := a
	later.WindowEnd = "a minute later"
	if !sameInputs(a, later) {
		t.Error("a --since window that ends a minute later, with the same mail, is the same input")
	}
	if !sameInputs(a, a) || sameInputs(a, b) {
		t.Error("a run handed a different number of candidates did not get the same mail")
	}
}

func TestReceipts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "index.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE message (id INTEGER PRIMARY KEY, extracted_at INTEGER)`,
		`CREATE TABLE purchase (id INTEGER PRIMARY KEY, message_id INTEGER, kind TEXT, amount_minor INTEGER, currency TEXT, merchant TEXT)`,
		`INSERT INTO message VALUES (1, 100), (2, 100), (3, 50), (4, 100)`,
		`INSERT INTO purchase (message_id, kind, amount_minor, currency, merchant) VALUES
			(1, 'purchase', 1999, 'USD', 'Example Store'), (2, 'refund', 500, 'USD', 'Example Store'),
			(3, 'purchase', 700, 'EUR', 'Old Shop')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	_ = db.Close()
	got, err := readReceipts(context.Background(), path, 100)
	if err != nil {
		t.Fatal(err)
	}
	// Mail 3 was read before the run; mail 4 was read and had no purchase.
	if len(got) != 3 || len(got[1]) != 1 || len(got[4]) != 0 || got[3] != nil {
		t.Fatalf("receipts = %v", got)
	}
	if _, ok := got[4]; !ok {
		t.Error("a mail read with no purchase is still in the sample")
	}

	ref := map[int64][]receiptRow{
		1: {{"purchase", 1999, "USD"}, {"purchase", 500, "USD"}},
		2: {{"refund", 500, "USD"}},
		3: {{"subscription", 900, "EUR"}},
		4: nil,
	}
	run := map[int64][]receiptRow{
		1: {{"purchase", 1999, "USD"}, {"purchase", 1999, "USD"}},
		2: {{"refund", 500, "USD"}},
		4: {{"purchase", 100, "USD"}},
	}
	s := compareReceipts(ref, run)
	want := receiptScore{Sample: 4, Unread: 1, RefRows: 4, Matched: 2, Missed: 2, Extra: 2}
	if s != want {
		t.Errorf("compare = %+v, want %+v", s, want)
	}
}

func TestProxyOverridesAndKeepsNoText(t *testing.T) {
	var seen map[string]any
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &seen)
		_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"length","message":{"content":"secret answer text","reasoning":"secret thoughts"}}],"usage":{"prompt_tokens":120,"completion_tokens":30}}`)
	}))
	defer up.Close()
	var log strings.Builder
	p := &proxy{upstream: up.URL, client: up.Client(), log: &log}
	p.set(callTag{Run: "D", Step: "weekly"}, map[string]any{"temperature": 1.0, "top_k": 64, "reasoning_effort": "none", "max_tokens": nil})
	front := httptest.NewServer(p)
	defer front.Close()
	resp, err := http.Post(front.URL+"/v1/chat/completions", "application/json",
		strings.NewReader(`{"model":"m","temperature":0.3,"max_tokens":65536,"reasoning_effort":"high","messages":[{"role":"user","content":"secret mail text"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if !strings.Contains(string(body), "secret answer text") {
		t.Error("the answer did not reach sully")
	}
	if seen["temperature"] != 1.0 || seen["top_k"] != 64.0 || seen["reasoning_effort"] != "none" {
		t.Errorf("sent = %v: the overrides replace what sully set", seen)
	}
	if _, ok := seen["max_tokens"]; ok {
		t.Error("a null override removes the field")
	}
	line := log.String()
	if strings.Contains(line, "secret") {
		t.Errorf("the log holds text: %s", line)
	}
	var c call
	if err := json.Unmarshal([]byte(line), &c); err != nil {
		t.Fatal(err)
	}
	if c.Run != "D" || c.Step != "weekly" || c.Finish != "length" || c.PromptTokens != 120 || c.CompletionTokens != 30 ||
		c.AnswerChars != len("secret answer text") || c.Sent["reasoning_effort"] != "none" {
		t.Errorf("logged %+v", c)
	}
}

// Each call of a step gets its own seed, from the run's: a request sent again is sampled afresh.
func TestProxySeedsEachCall(t *testing.T) {
	var seeds []any
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &req)
		seeds = append(seeds, req["seed"])
		_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"stop","message":{"content":"x"}}]}`)
	}))
	defer up.Close()
	p := &proxy{upstream: up.URL, client: up.Client(), log: io.Discard}
	front := httptest.NewServer(p)
	defer front.Close()
	post := func() {
		resp, err := http.Post(front.URL+"/v1/chat/completions", "application/json", strings.NewReader(`{"model":"m"}`))
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
	}
	var plan map[string]any // as the plan file gives it: the seed is a JSON number
	_ = json.Unmarshal([]byte(`{"seed":2}`), &plan)
	p.set(callTag{Run: "D2", Step: "weekly"}, plan)
	post()
	post()
	p.set(callTag{Run: "D2", Step: "monthly"}, plan)
	post()
	p.set(callTag{Run: "B1", Step: "daily"}, nil)
	post()
	if got := fmt.Sprint(seeds); got != "[2000 2001 2000 <nil>]" {
		t.Errorf("seeds = %s", got)
	}
}

func TestCloseTokens(t *testing.T) {
	if !closeTokens(21109, 21143) || closeTokens(21109, 19000) || !closeTokens(0, 500) {
		t.Error("prompts within 1% are the same mail; further apart are not")
	}
}

func TestResidentKB(t *testing.T) {
	ps := "  1000 /usr/bin/ollama serve\n 500000 /Applications/Ollama.app/ollama runner --model x\n 200 zsh\n 300000 llama-server --model y\n"
	if kb := residentKB(ps, []string{"ollama runner", "llama-server"}); kb != 800000 {
		t.Errorf("resident = %d", kb)
	}
}

func TestPlanCheck(t *testing.T) {
	p := Plan{Sully: "s", Master: "m", BaseConfig: "c", Out: "o", Upstream: "u", Listen: "l",
		Runs: []Run{{Name: "A", Model: "x"}, {Name: "A", Model: "y"}}, Reference: "B"}
	err := p.check()
	if err == nil || !strings.Contains(err.Error(), "name of its own") || !strings.Contains(err.Error(), "reference") {
		t.Errorf("check = %v", err)
	}
	p.Runs[1].Name, p.Reference = "B", "B"
	if err := p.check(); err != nil {
		t.Error(err)
	}
	p.Runs[0].Group, p.Runs[1].Group, p.Reference = "Q", "Q", "Q"
	if err := p.check(); err != nil {
		t.Errorf("a reference naming a group: %v", err)
	}
	p.Steps = []Window{{Name: "review", Args: []string{"x"}}}
	if err := p.check(); err == nil {
		t.Error("a step may not take the review's name")
	}
}

func TestReferenceIsWhatMostRunsListed(t *testing.T) {
	run := func(name string, links ...string) *runData {
		set := map[string]bool{}
		for _, l := range links {
			set[l] = true
		}
		return &runData{run: Run{Name: name, Group: "A", Model: "m"},
			steps:    map[string]stepRecord{"weekly": {Step: "weekly"}},
			briefs:   map[string]briefOut{"weekly": {}},
			sections: map[string]map[string]*section{"weekly": {"needs-you": {Name: "needs-you", Links: set}}}}
	}
	runs := []*runData{run("A1", "a", "b", "c"), run("A2", "a", "b"), run("A3", "a", "x"), {run: Run{Name: "D", Model: "n"}}}
	ref := reference(Plan{Reference: "A"}, runs)
	got := ref.sections["weekly"]["needs-you"].Links
	if len(got) != 2 || !got["a"] || !got["b"] {
		t.Errorf("reference = %v, want what 2 of 3 runs listed: a and b", got)
	}
	if ref.steps["weekly"].Exit != 0 {
		t.Error("the reference's step failed although every run passed")
	}
	if one := reference(Plan{Reference: "A2"}, runs); one != runs[1] {
		t.Error("a reference naming one run is that run")
	}
	if reference(Plan{Reference: "Z"}, runs) != nil {
		t.Error("a reference naming nothing is nil")
	}
}

func TestMajorityReceipts(t *testing.T) {
	buy := receiptRow{"purchase", 1000, "USD"}
	sub := receiptRow{"subscription", 999, "USD"}
	got := majorityReceipts([]map[int64][]receiptRow{
		{1: {buy, buy}, 2: {sub}, 3: nil},
		{1: {buy}, 2: {sub}},
		{1: {buy, buy, sub}, 4: {sub}},
	})
	// Mail 1: buy twice in 2 of 3 runs, sub in 1. Mail 2: read by 2 of 3. Mails 3 and 4: one run each.
	if len(got) != 2 || len(got[1]) != 2 || got[1][0] != buy || len(got[2]) != 1 {
		t.Errorf("majority = %v", got)
	}
}

func TestSpread(t *testing.T) {
	if s := spread([]float64{0.5, 0.9, 0.7}, pctOf); s != "70% (50% to 90%)" {
		t.Error(s)
	}
	if s := spread([]float64{3, 3}, whole); s != "3" {
		t.Error(s)
	}
	if s := spread(nil, whole); s != "" {
		t.Error(s)
	}
}
