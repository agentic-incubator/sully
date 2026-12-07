package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/embed"
	"github.com/agentic-incubator/sully/internal/engine"
	"github.com/agentic-incubator/sully/internal/query"
	"github.com/agentic-incubator/sully/internal/store"
)

// lookupIn opens a lookup in this world, the way a command that reads mail does.
func (w *world) lookupIn(a *app) *lookup {
	w.t.Helper()
	l, err := a.lookup()
	if err != nil {
		w.t.Fatal(err)
	}
	return l
}

// idOf finds a message in sully's index by a word of its subject.
func (w *world) idOf(l *lookup, subject string) int64 {
	w.t.Helper()
	found, err := l.q.Search(context.Background(), query.SearchRequest{Limit: 200})
	if err != nil {
		w.t.Fatal(err)
	}
	for _, m := range found {
		if strings.Contains(m.Subject, subject) {
			return m.ID
		}
	}
	w.t.Fatalf("sully's index holds no message with %q in its subject", subject)
	return 0
}

func TestLookupOpensTheIndexForReadingOnly(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()

	// Before the first sync there is nothing to look in, and looking must not create an index.
	if _, err := w.newApp().lookup(); !errors.Is(err, errNoIndex) {
		t.Errorf("lookup before the first sync: %v, want errNoIndex", err)
	}
	if _, err := os.Stat(w.db); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("lookup created sully's index: %v", err)
	}

	w.deliver(mail{subject: "venue deposit", received: lastNovember})
	w.ok("sync")
	a := w.newApp()
	l := w.lookupIn(a)
	if !a.readOnly {
		t.Error("the index was opened for writing")
	}
	if err := l.db.SetMeta(ctx, "made-up", "1"); !errors.Is(err, store.ErrReadOnly) {
		t.Errorf("a write through the lookup's index: %v, want ErrReadOnly", err)
	}
	if _, err := l.db.Reader().ExecContext(ctx, `DELETE FROM message`); err == nil {
		t.Error("the handle the tools use accepted a DELETE")
	}
	if id := w.idOf(l, "venue"); id <= 0 {
		t.Errorf("the message was not found: id %d", id)
	}
	// The read API itself refuses a handle that can write, so a lookup can't be built on one.
	writable, err := sql.Open("sqlite", w.db)
	if err != nil {
		t.Fatal(err)
	}
	defer writable.Close()
	if _, err := query.New(writable, query.Options{}); !errors.Is(err, query.ErrNotReadOnly) {
		t.Errorf("the read API on a handle that can write: %v, want ErrNotReadOnly", err)
	}
	if l.search != nil {
		t.Error("search by meaning is switched off in this world, but a search model was set up")
	}
}

// Every tool the model or an MCP client can be handed comes from the query package's catalogue, is
// marked read-only, and runs on the read-only handle. read_message is never among them: it is served
// by a hook that the caller decides to pass on or not.
func TestToolboxIsTheQueryCatalogue(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	w.deliver(mail{subject: "venue deposit", received: lastNovember})
	w.ok("sync")

	for _, tc := range []struct {
		settings string
		wantSQL  bool
	}{
		{"", false},
		{"[tools]\nsql = true\n", true},
	} {
		w.settings(tc.settings)
		l := w.lookupIn(w.newApp())
		got := map[string]bool{}
		for _, spec := range l.tools().Tools() {
			got[spec.Name] = true
			if !spec.ReadOnly {
				t.Errorf("the tool %q is not marked read-only", spec.Name)
			}
			if spec.Name == "read_message" {
				t.Error("read_message is in the toolbox; it may only be served by the hook")
			}
			if !json.Valid(spec.InputSchema) || spec.Description == "" {
				t.Errorf("the tool %q is not described: %s", spec.Name, spec.InputSchema)
			}
		}
		want := 0
		for _, spec := range l.q.Tools() {
			if spec.NeedsBridge {
				continue
			}
			want++
			if !got[spec.Name] {
				t.Errorf("the catalogue's tool %q is missing from the toolbox", spec.Name)
			}
		}
		if len(got) != want {
			t.Errorf("the toolbox offers %d tools, the catalogue %d: %v", len(got), want, got)
		}
		if got["sql"] != tc.wantSQL {
			t.Errorf("with settings %q the sql tool is offered: %v, want %v", tc.settings, got["sql"], tc.wantSQL)
		}

		result, err := l.tools().Call(ctx, "search", json.RawMessage(`{"query": "venue"}`))
		found, ok := result.([]query.MessageSummary)
		if err != nil || !ok || len(found) != 1 {
			t.Errorf("search through the toolbox: %v, %v", result, err)
		}
		if _, err := l.tools().Call(ctx, "move_message", json.RawMessage(`{}`)); !errors.Is(err, query.ErrUnknownTool) {
			t.Errorf("a tool that does not exist: %v", err)
		}
		if _, err := l.tools().Call(ctx, "read_message", json.RawMessage(`{"id": 1}`)); !errors.Is(err, query.ErrNeedsBridge) {
			t.Errorf("read_message through the toolbox: %v, want it refused", err)
		}
		if _, err := l.tools().Call(ctx, "sql", json.RawMessage(`{"select": "DELETE FROM message"}`)); err == nil {
			t.Error("the sql tool ran a DELETE")
		}
	}
}

func TestSearchFallsBackToWordsWhenTheSearchModelIsDown(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	w.deliver(mail{subject: "venue deposit", received: lastNovember})
	w.ok("sync")

	w.settings("[embed]\nenabled = true\nbase_url = \"" + nowhereServer + "\"\nmodel = \"tiny-embed\"\n")
	guard.askedElsewhere()
	a := w.newApp()
	var said bytes.Buffer
	a.stderr = &said
	l := w.lookupIn(a)
	for range 3 {
		found, err := l.q.Search(ctx, query.SearchRequest{Query: "venue"})
		if err != nil || len(found) != 1 {
			t.Fatalf("a search with the search model down: %v, %v", found, err)
		}
	}
	if !l.wordsOnly() {
		t.Error("the lookup does not know that it searched by words only")
	}
	if n := strings.Count(said.String(), "\n"); n != 1 || !strings.Contains(said.String(), "Searching by words only") || !strings.Contains(said.String(), "sully doctor") {
		t.Errorf("three searches said %d lines, want one plain line:\n%s", n, said.String())
	}
	if asked := guard.askedElsewhere(); len(asked) != 1 {
		t.Errorf("the server that is down was asked %d times, want once: %v", len(asked), asked)
	}

	// With a search model that answers, the question is sent to it and nothing is said.
	m := newModels(t)
	w.settings(m.settings())
	a = w.newApp()
	said.Reset()
	a.stderr = &said
	l = w.lookupIn(a)
	if _, err := l.q.Search(ctx, query.SearchRequest{Query: "venue"}); err != nil {
		t.Fatal(err)
	}
	embedded, _ := m.sent()
	if len(embedded) != 1 || !strings.Contains(embedded[0], "venue") || l.wordsOnly() || said.Len() != 0 {
		t.Errorf("with a search model: sent %q, words only %v, said %q", embedded, l.wordsOnly(), said.String())
	}
}

func TestEmbedClientKeepsTheLocalOnlyPromise(t *testing.T) {
	cfg := config.Default()
	c := embedClient(cfg)
	if c == nil || !c.LocalOnly || c.BaseURL != cfg.Embed.BaseURL || c.Model != cfg.Embed.Model || c.HTTP != modelHTTP {
		t.Errorf("the default settings give the client %+v", c)
	}
	// With local-only on, the client refuses another computer before anything is sent.
	c.BaseURL = "https://embeddings.example.com/v1"
	if _, err := c.Embed(context.Background(), []string{"made-up text"}); !errors.Is(err, embed.ErrNotLocal) {
		t.Errorf("an address on another computer with local-only on: %v", err)
	}

	cfg.Embed.Dims = 256
	if c := embedClient(cfg); c.Dims != 256 {
		t.Errorf("embed.dims was not passed on: %+v", c)
	}
	cfg.Embed.Enabled = false
	if embedClient(cfg) != nil {
		t.Error("search by meaning is switched off, but there is a client")
	}

	// A key goes to the engine's own server and to no other.
	t.Setenv("MADE_UP_KEY", "made-up-key")
	cfg = config.Default()
	cfg.Engine = config.Engine{Preset: config.PresetCustom, BaseURL: "https://models.example.com/v1", APIKeyEnv: "MADE_UP_KEY"}
	cfg.Embed.BaseURL = "https://models.example.com/v1/"
	if c := embedClient(cfg); c.APIKey != "made-up-key" || c.LocalOnly || keyEnvFor(cfg) != "MADE_UP_KEY" {
		t.Errorf("the engine's own server: %+v", c)
	}
	cfg.Embed.BaseURL = "https://elsewhere.example.com/v1"
	if c := embedClient(cfg); c.APIKey != "" || keyEnvFor(cfg) != "" {
		t.Errorf("another server was handed the engine's key: %+v", c)
	}
}

func TestModelIsBuiltFromTheSettings(t *testing.T) {
	a := &app{}
	cfg := config.Default()
	eng, err := a.model(cfg)
	api, ok := eng.(engine.API)
	if err != nil || !ok || !api.LocalOnly || api.HTTP != modelHTTP || api.BaseURL != cfg.Engine.BaseURL {
		t.Errorf("the default settings give %+v, %v", eng, err)
	}

	cfg.Engine = config.Engine{Preset: config.PresetClaudeCode}
	eng, err = a.model(cfg)
	claude, ok := eng.(engine.ClaudeCode)
	if err != nil || !ok || claude.Exec == nil {
		t.Errorf("claude-code gives %+v, %v", eng, err)
	}
	if _, err := eng.Complete(context.Background(), "s", "i", "made-up text"); err == nil || !strings.Contains(err.Error(), "a test tried to start") {
		t.Errorf("the tests could start the real Claude Code program: %v", err)
	}

	// Settings that break local-only never become an engine.
	cfg.Engine = config.Engine{Preset: config.PresetOpenAI, BaseURL: "https://api.openai.com/v1", LocalOnly: true}
	if eng, err := a.model(cfg); err == nil || eng != nil || !strings.Contains(err.Error(), "local_only") {
		t.Errorf("a cloud engine with local-only on: %v, %v", eng, err)
	}
}

// The made-up model server plays a chat model the engine's own client can talk to: it is offered tools,
// asks for one, gets the result and answers. Every later test of ask and mcp stands on this.
func TestTheModelTalksToTheMadeUpServer(t *testing.T) {
	m := newModels(t)
	m.script = func(req chatRequest) reply {
		if len(req.results()) == 0 {
			return call("stats", `{}`)
		}
		return say("You asked: " + req.question())
	}
	cfg := config.Default()
	cfg.Engine.BaseURL, cfg.Engine.Model = m.url, "tiny-model"
	eng, err := (&app{}).model(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	guard.askedElsewhere() // forget what earlier tests were refused
	tools := []engine.ToolDef{{Name: "stats", Description: "made-up tool"}}
	msgs := []engine.Message{{Role: engine.RoleUser, Content: "how much mail is there"}}
	first, err := eng.Chat(ctx, msgs, tools)
	if err != nil || len(first.ToolCalls) != 1 || first.ToolCalls[0].Name != "stats" {
		t.Fatalf("the first turn = %+v, %v; want one call of stats", first, err)
	}
	msgs = append(msgs, first, engine.Message{Role: engine.RoleTool, ToolCallID: first.ToolCalls[0].ID, Content: `{"messages": 3}`})
	second, err := eng.Chat(ctx, msgs, tools)
	if err != nil || second.Content != "You asked: how much mail is there" {
		t.Fatalf("the second turn = %+v, %v", second, err)
	}
	_, chats := m.sent()
	if len(chats) != 2 || strings.Join(chats[0].offered(), ",") != "stats" {
		t.Errorf("the server saw %d chats, the first offering %v", len(chats), chats[0].offered())
	}
	if all := m.everything(); !strings.Contains(all, `{"messages": 3}`) || !strings.Contains(all, "how much mail") {
		t.Errorf("the server's record of what it was sent is missing something:\n%s", all)
	}
	if elsewhere := guard.askedElsewhere(); len(elsewhere) != 0 {
		t.Errorf("requests went to %v", elsewhere)
	}
}

func TestReadMessageReadsFromTheMailAppsCopy(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	w.deliver(mail{subject: "venue deposit", received: lastNovember, body: "The deposit is 500 dollars. See https://venue.example.com/pay"})
	w.deliver(mail{subject: "not downloaded", received: lastNovember, absent: true})
	w.ok("sync")
	before := w.mailFolder()

	l := w.lookupIn(w.newApp())
	read := l.readMessage()
	text, links, err := read(ctx, w.idOf(l, "venue"), 2000)
	if err != nil || !strings.Contains(text, bodySentinel) || !strings.Contains(text, "500 dollars") {
		t.Errorf("the text read = %q, %v", text, err)
	}
	if len(links) != 1 || links[0] != "https://venue.example.com/pay" {
		t.Errorf("the links found = %v", links)
	}
	if short, _, err := read(ctx, w.idOf(l, "venue"), 10); err != nil || len([]rune(short)) > 10 {
		t.Errorf("a read cut to 10 characters gave %q, %v", short, err)
	}
	if _, _, err := read(ctx, 987654, 2000); !errors.Is(err, query.ErrNotFound) {
		t.Errorf("a message that is not in the index: %v", err)
	}
	// A message Mail has not downloaded is read by asking Mail for it. That only reads.
	if text, _, err := read(ctx, w.idOf(l, "not downloaded"), 2000); err != nil || !strings.Contains(text, bodySentinel) {
		t.Errorf("a message that is not downloaded: %q, %v", text, err)
	}
	if n := w.requests()[scripts.Body]; n != 1 {
		t.Errorf("Mail was asked for the text of %d messages, want the one that is not downloaded", n)
	}
	if after := w.mailFolder(); after != before {
		t.Errorf("reading changed the Mail folder.\nbefore:\n%s\nafter:\n%s", before, after)
	}
	if !l.a.readOnly {
		t.Error("reading a message opened the index for writing")
	}
}

func TestPrepareForSearch(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	for i, subject := range []string{"one", "two", "three"} {
		w.deliver(mail{subject: subject, received: lastNovember.Add(time.Duration(i) * time.Hour), body: "kitten " + subject, absent: i == 0})
	}
	w.ok("sync")

	open := func() (*app, *store.DB, config.Config) {
		a := w.newApp()
		cfg, err := a.config()
		if err != nil {
			t.Fatal(err)
		}
		db, err := a.index()
		if err != nil {
			t.Fatal(err)
		}
		return a, db, cfg
	}
	// Switched off: nothing is read and nothing is sent.
	a, db, cfg := open()
	mailApp, err := a.bridge()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := a.prepareForSearch(ctx, db, mailApp, cfg, 0, nil); !errors.Is(err, errSearchOff) || got.Done != 0 {
		t.Errorf("with search by meaning off: %+v, %v", got, err)
	}

	// The server is down: sully finds out without reading a single message.
	w.settings("[embed]\nenabled = true\nbase_url = \"" + nowhereServer + "\"\nmodel = \"tiny-embed\"\n")
	a, db, cfg = open()
	mailApp, _ = a.bridge()
	got, err := a.prepareForSearch(ctx, db, mailApp, cfg, 0, nil)
	if !errors.Is(err, embed.ErrServerDown) || got.Done != 0 || got.Waiting != 3 {
		t.Errorf("with the server down: %+v, %v", got, err)
	}
	if n := w.requests()[scripts.Body]; n != 0 {
		t.Errorf("%d messages were read for a server that is not there", n)
	}
	if line := prepareProblem(err, cfg); !strings.Contains(line, "not answering") || !strings.Contains(line, nowhereServer) || strings.Contains(line, "\n") {
		t.Errorf("the plain line for a server that is down = %q", line)
	}

	// The server answers: two now, the third later, and the text goes to the model and nowhere else.
	m := newModels(t)
	w.settings(m.settings())
	a, db, cfg = open()
	mailApp, _ = a.bridge()
	var steps []int
	got, err = a.prepareForSearch(ctx, db, mailApp, cfg, 2, func(done int) { steps = append(steps, done) })
	if err != nil || got.Done != 2 || got.Waiting != 1 || len(steps) == 0 || steps[len(steps)-1] != 2 {
		t.Errorf("the first two: %+v, %v, steps %v", got, err, steps)
	}
	got, err = a.prepareForSearch(ctx, db, mailApp, cfg, 0, nil)
	if err != nil || got.Done != 1 || got.Waiting != 0 {
		t.Errorf("the rest: %+v, %v", got, err)
	}
	if got, err := a.prepareForSearch(ctx, db, mailApp, cfg, 0, nil); err != nil || got.Done != 0 || got.Waiting != 0 {
		t.Errorf("with nothing waiting: %+v, %v", got, err)
	}
	embedded, _ := m.sent()
	if len(embedded) != 3 {
		t.Fatalf("the model was sent %d texts, want 3", len(embedded))
	}
	// "one" is not downloaded: by default it is prepared from its subject, and Mail is not asked.
	for _, text := range embedded {
		withText := strings.Contains(text, bodySentinel) && strings.Contains(text, "kitten")
		if notLocal := strings.HasSuffix(strings.TrimSpace(text), " one"); withText == notLocal {
			t.Errorf("text sent to the model (not downloaded: %v): %q", notLocal, text)
		}
	}
	if n := w.requests()[scripts.Body]; n != 0 {
		t.Errorf("Mail was asked for %d texts with embed.fetch_from_mail off", n)
	}
	if n, _ := db.SubjectOnlyCount(ctx, cfg.Embed.Model); n != 1 {
		t.Errorf("%d messages are marked as prepared without their text, want 1", n)
	}

	// Rechecking without fetching finds nothing new; with embed.fetch_from_mail on, Mail is asked for
	// the one that is not downloaded, and it is prepared again with its text.
	if again, err := a.recheckForSearch(ctx, db, mailApp, cfg, 0); err != nil || again != 0 {
		t.Errorf("recheck with the text still not downloaded: %d, %v", again, err)
	}
	w.settings(m.settings() + "fetch_from_mail = true\n")
	a, db, cfg = open()
	mailApp, _ = a.bridge()
	if again, err := a.recheckForSearch(ctx, db, mailApp, cfg, 0); err != nil || again != 1 {
		t.Errorf("recheck asking Mail: %d, %v", again, err)
	}
	if n := w.requests()[scripts.Body]; n != 1 {
		t.Errorf("Mail was asked for %d texts, want 1", n)
	}
	if n, _ := db.SubjectOnlyCount(ctx, cfg.Embed.Model); n != 0 {
		t.Errorf("%d messages still marked as prepared without their text", n)
	}
	if embedded, _ := m.sent(); !strings.Contains(embedded[len(embedded)-1], "kitten one") {
		t.Errorf("the text prepared again: %q", embedded[len(embedded)-1])
	}

	// A model the server does not have is said plainly.
	m.mu.Lock()
	m.noEmbedModel = true
	m.mu.Unlock()
	w.deliver(mail{subject: "four", received: lastNovember.Add(5 * time.Hour)})
	w.ok("sync")
	a, db, cfg = open()
	mailApp, _ = a.bridge()
	_, err = a.prepareForSearch(ctx, db, mailApp, cfg, 0, nil)
	if !errors.Is(err, embed.ErrModelMissing) || !strings.Contains(prepareProblem(err, cfg), "ollama pull tiny-embed") {
		t.Errorf("with the model missing: %v", err)
	}
}

func TestSmallRulesOfTheWiring(t *testing.T) {
	// PROVISIONAL rule: message text over MCP needs local-only off and engine.tools on.
	for _, tc := range []struct {
		localOnly, tools, want bool
	}{
		{true, false, false}, {true, true, false}, {false, false, false}, {false, true, true},
	} {
		if got := mcpMayReadBodies(config.Engine{LocalOnly: tc.localOnly, Tools: tc.tools}); got != tc.want {
			t.Errorf("mcpMayReadBodies(local_only=%v, tools=%v) = %v", tc.localOnly, tc.tools, got)
		}
	}

	list := []string{"qwen3.5:9b", "nomic-embed-text:latest"}
	for name, want := range map[string]bool{"qwen3.5:9b": true, "nomic-embed-text": true, "nomic-embed-text:latest": true, "qwen3.5": false, "": false} {
		if got := hasModel(list, name); got != want {
			t.Errorf("hasModel(%q) = %v", name, got)
		}
	}
	if !hasModel([]string{"tiny"}, "tiny:latest") {
		t.Error("a model listed without :latest was not found by its :latest name")
	}

	for _, preset := range config.PresetNames() {
		if hint := startHint(preset); hint == "" || strings.Contains(hint, "\n") {
			t.Errorf("startHint(%s) = %q", preset, hint)
		}
	}
	if !strings.Contains(startHint(config.PresetOllama), "ollama serve") || !strings.Contains(startHint(config.PresetLMStudio), "LM Studio") {
		t.Error("the hints do not say what to start")
	}
	if !sameServer("http://127.0.0.1:11434/v1", "http://127.0.0.1:11434/v1/") || sameServer("http://127.0.0.1:11434/v1", "http://127.0.0.1:1234/v1") || sameServer("", "") {
		t.Error("sameServer does not compare servers")
	}
}
