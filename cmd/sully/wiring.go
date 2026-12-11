package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/agentic-incubator/sully/internal/agent"
	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/embed"
	"github.com/agentic-incubator/sully/internal/engine"
	"github.com/agentic-incubator/sully/internal/query"
	"github.com/agentic-incubator/sully/internal/store"
)

// This file is the wiring every command that reads mail shares: find, subs, open, ask, mcp, embed and
// the engine checks, and later the brief and the review. It turns the settings into the four things
// those commands work with:
//
//   - a.lookup: sully's index opened for reading only, and the one read API over it (internal/query);
//   - a.model: the engine that answers and writes;
//   - toolbox and lookup.readMessage: the read-only tools, for the agent loop and the MCP server alike;
//   - embedClient and a.prepareForSearch: the embedding model, for search by meaning.
//
// Nothing here can change mail. The index handle is read-only, the tools are the query package's own,
// and message text is read from the mail app's copy into memory only.

// The two ways out of this program to a model. They are variables so that no test can reach a real
// model server or start the real Claude Code program. nil means the real thing.
var (
	// modelHTTP carries every request to a model server: the engine's and the embedding model's.
	modelHTTP *http.Client
	// claudeExec runs the Claude Code program.
	claudeExec func(ctx context.Context, stdin []byte, name string, args ...string) ([]byte, error)
)

// lookup is what a command that reads mail works with.
type lookup struct {
	a   *app
	cfg config.Config
	db  *store.DB     // opened for reading only
	q   *query.Engine // the one read API; it refuses a handle that can write
	// search is the embedding model as searches use it; nil when search by meaning is switched off.
	search *searchModel
}

// lookup opens sully's index for reading only and builds the read API over it. Search uses the
// embedding model when one is set up; when that model does not answer, the search still works, by
// words alone, and one line on standard error says so.
func (a *app) lookup() (*lookup, error) {
	cfg, err := a.config()
	if err != nil {
		return nil, err
	}
	db, err := a.readIndex()
	if err != nil {
		return nil, err
	}
	l := &lookup{a: a, cfg: cfg, db: db}
	opts := query.Options{
		Now:         func() time.Time { return a.now().In(a.zone) },
		ResultLimit: cfg.Tools.ResultLimit,
		AllowSQL:    cfg.Tools.SQL,
		Calendar:    calendarOf(cfg),
		Views:       viewSet(cfg),
	}
	if client := embedClient(cfg); client != nil {
		l.search = &searchModel{client: client, say: a.errf}
		opts.Embedder, opts.EmbedModel = l.search, cfg.Embed.Model
	}
	q, err := query.New(db.Reader(), opts)
	if err != nil {
		return nil, fmt.Errorf("could not set up search over sully's index: %w", err)
	}
	l.q = q
	return l, nil
}

// wordsOnly reports whether a search in this run fell back to words alone because the embedding model
// did not answer.
func (l *lookup) wordsOnly() bool { return l.search != nil && l.search.down() }

// searchModel is the embedding model as a search uses it. The first failure is said once, in one plain
// line, and remembered: later searches in the same run go straight to words alone instead of waiting
// for a server that is not there.
type searchModel struct {
	client *embed.Client
	say    func(format string, args ...any)

	mu     sync.Mutex
	failed bool
}

// queryWait is how long a search waits for the embedding model before it goes on with words alone.
const queryWait = 20 * time.Second

var errSearchModelDown = errors.New("the search model did not answer earlier in this run")

func (s *searchModel) EmbedQuery(ctx context.Context, text string) ([]int8, float64, error) {
	if s.down() {
		return nil, 0, errSearchModelDown
	}
	ctx, cancel := context.WithTimeout(ctx, queryWait)
	defer cancel()
	vector, norm, err := s.client.EmbedQuery(ctx, text)
	if err != nil {
		s.mu.Lock()
		first := !s.failed
		s.failed = true
		s.mu.Unlock()
		if first {
			s.say("Searching by words only: %s. `sully doctor` checks it.\n", searchProblem(err, s.client))
		}
		return nil, 0, err
	}
	return vector, norm, nil
}

func (s *searchModel) down() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.failed
}

// searchProblem says in a few plain words why the embedding model could not be used. It never repeats
// the text that was sent.
func searchProblem(err error, c *embed.Client) string {
	switch {
	case errors.Is(err, embed.ErrServerDown), errors.Is(err, context.DeadlineExceeded), isDialError(err):
		return fmt.Sprintf("the model for search by meaning is not answering at %s (start Ollama, or the server you chose)", c.BaseURL)
	case errors.Is(err, embed.ErrModelMissing):
		return fmt.Sprintf("the model for search by meaning, %s, is not installed (`ollama pull %s`)", c.Model, c.Model)
	case errors.Is(err, embed.ErrNotLocal):
		return "the model for search by meaning is not on this computer, and local-only is on"
	}
	return "the model for search by meaning gave an answer sully could not use"
}

// embedClient returns the client for the embedding model, or nil when search by meaning is switched
// off. The local-only promise covers it too: with engine.local_only on, the client refuses any address
// that is not this computer before it sends anything.
func embedClient(cfg config.Config) *embed.Client {
	if !cfg.Embed.Enabled {
		return nil
	}
	c := &embed.Client{
		BaseURL: cfg.Embed.BaseURL, Model: cfg.Embed.Model, Dims: cfg.Embed.Dims,
		LocalOnly: cfg.Engine.LocalOnly, HTTP: modelHTTP,
	}
	// A key goes to the engine's own server and nowhere else.
	if sameServer(cfg.Embed.BaseURL, cfg.Engine.BaseURL) {
		c.APIKey = cfg.Engine.APIKey()
	}
	return c
}

// sameServer reports whether two addresses name the same server.
func sameServer(a, b string) bool {
	ua, errA := url.Parse(a)
	ub, errB := url.Parse(b)
	return errA == nil && errB == nil && ua.Host != "" && ua.Scheme == ub.Scheme && strings.EqualFold(ua.Host, ub.Host)
}

// model builds the engine the settings ask for. The settings are checked first, so an engine that
// would break local-only is never built.
func (a *app) model(cfg config.Config) (engine.Engine, error) {
	eng, err := engine.New(cfg.Engine)
	if err != nil {
		return nil, err
	}
	switch e := eng.(type) {
	case engine.API:
		e.HTTP = modelHTTP
		return e, nil
	case engine.ClaudeCode:
		e.Exec = claudeExec
		return e, nil
	}
	return eng, nil
}

// writer is the engine as the brief, the review and the reading of receipts use it: plain writing, with
// no way to offer the model a tool. Those three are shown mail, so what the engine says when it fails
// is never passed on: a model server may quote what it was sent, and that is mail. A failure is told
// in sully's own words instead (`sully engine test` tries the engine with made-up mail and says more).
type writer struct {
	eng engine.Engine
	cfg config.Config
}

func (w writer) Complete(ctx context.Context, system, instruction, input string) (string, error) {
	text, err := w.eng.Complete(ctx, system, instruction, input)
	if err != nil {
		return "", &engineFailure{said: engineProblem(err, w.cfg), cause: err}
	}
	return text, nil
}

// CompleteJSON asks for an answer in one JSON shape when the engine can be held to one, and is plain
// Complete otherwise: the answer is checked against the shape by its reader either way.
func (w writer) CompleteJSON(ctx context.Context, system, instruction, input string, schema json.RawMessage) (string, error) {
	j, ok := w.eng.(engine.JSONWriter)
	if !ok {
		return w.Complete(ctx, system, instruction, input)
	}
	text, err := j.CompleteJSON(ctx, system, instruction, input, schema)
	if err != nil {
		return "", &engineFailure{said: engineProblem(err, w.cfg), cause: err}
	}
	return text, nil
}

// engineFailure is a failure of the engine, told in sully's own words. The engine's own error stays
// reachable for errors.Is and errors.As, and is never printed.
type engineFailure struct {
	said  string
	cause error
}

func (e *engineFailure) Error() string { return e.said }
func (e *engineFailure) Unwrap() error { return e.cause }

// engineProblem says in one plain line why the engine could not be used. It never repeats what the
// engine answered.
func engineProblem(err error, cfg config.Config) string {
	e := cfg.Engine
	switch {
	case errors.Is(err, context.Canceled):
		return "stopped before the engine had answered"
	case isDialError(err) && e.IsLocal():
		return fmt.Sprintf("the engine is not answering at %s. %s `sully engine test` checks it", e.BaseURL, startHint(e.Preset))
	case isDialError(err):
		return "sully could not reach the engine you chose. Check that this computer is online; `sully engine test` checks the engine"
	case errors.Is(err, context.DeadlineExceeded):
		return "the engine took too long to answer. `sully engine test` checks it"
	}
	return "the engine did not give an answer sully could use. `sully engine test` tries it with made-up mail and says what is wrong"
}

// writingModel returns the engine for plain writing. Everything that can be checked without sending
// anything is checked first, and said in full: the settings (an engine that would break local-only is
// never built), whether an engine was chosen at all, and whether its API key is there.
func (a *app) writingModel(cfg config.Config) (writer, error) {
	eng, err := a.model(cfg)
	if err != nil {
		return writer{}, err
	}
	e := cfg.Engine
	switch {
	case !engineChosen(e):
		return writer{}, errors.New("no engine is chosen yet, and this needs one to write. `sully engine list` shows the choices, and `sully engine use ollama <model>` picks a model on this computer")
	case !e.IsClaudeCode() && !e.IsLocal() && e.APIKeyEnv != "" && e.APIKey() == "":
		return writer{}, fmt.Errorf("the API key for your engine is missing: put it in the environment variable %s and try again (sully never saves keys)", e.APIKeyEnv)
	}
	return writer{eng: eng, cfg: cfg}, nil
}

// modelsWait is how long sully waits for a model server to say which models it has.
const modelsWait = 5 * time.Second

// modelsAt asks a model server which models it has. No mail text is sent: it is how sully finds out
// that a server answers before it reads a single message for it. keyEnv names the environment variable
// that holds the server's API key, or is "".
func modelsAt(ctx context.Context, baseURL string, localOnly bool, keyEnv string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, modelsWait)
	defer cancel()
	return engine.API{BaseURL: strings.TrimRight(baseURL, "/"), LocalOnly: localOnly, KeyEnv: keyEnv, HTTP: modelHTTP}.Models(ctx)
}

// hasModel reports whether a server's list holds the model. Ollama lists "name:latest" for a model
// asked for as "name".
//
// UNVERIFIED: the ":latest" form is from Ollama's documentation and was not checked against a running
// server; LM Studio and llama.cpp were not checked either.
func hasModel(list []string, name string) bool {
	for _, have := range list {
		if have == name || have == name+":latest" || have+":latest" == name {
			return true
		}
	}
	return false
}

// isDialError reports whether err means nothing is listening at the address.
func isDialError(err error) bool {
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial"
}

// startHint says what to start when nothing answers at a local model server's address.
func startHint(preset string) string {
	switch preset {
	case config.PresetOllama:
		return "Open the Ollama app, or run `ollama serve` in a terminal."
	case config.PresetLMStudio:
		return "Open LM Studio, load a model and turn on its local server (the Developer tab)."
	case config.PresetLlamaCpp:
		return "Start llama.cpp's server: `llama-server -m <model.gguf> -c 16384`."
	}
	return "Start the model server at that address, or pick another engine with `sully engine use`."
}

// toolbox offers the query package's tools to the agent loop and to the MCP server. It is the one
// place where the tool catalogue is handed on, so the two cannot offer different tools, and nothing in
// this program writes a tool of its own.
//
// read_message is left out here on purpose. It is the one tool that returns message text, and both the
// loop and the server serve it through a hook (lookup.readMessage) that is only set when the settings
// allow it.
type toolbox struct{ q *query.Engine }

func (t toolbox) Tools() []agent.ToolSpec {
	specs := t.q.Tools()
	out := make([]agent.ToolSpec, 0, len(specs))
	for _, s := range specs {
		if s.NeedsBridge {
			continue
		}
		out = append(out, agent.ToolSpec{Name: s.Name, Description: s.Description, InputSchema: s.InputSchema, ReadOnly: s.ReadOnly})
	}
	return out
}

func (t toolbox) Call(ctx context.Context, name string, args json.RawMessage) (any, error) {
	return t.q.Call(ctx, name, args)
}

// tools returns the read-only tools over this lookup's index.
func (l *lookup) tools() agent.Toolbox { return toolbox{l.q} }

// readMessage returns the hook that reads one message's text from the mail app's own copy, into
// memory only. The message is found through the read-only index; the mail app's files are opened on
// the first read, so a question answered from the index alone never needs the mail app.
//
// Whoever builds a loop or a server decides whether to pass this hook on. `sully ask` passes it only
// when the engine may read message text (config.Engine.MayReadBodies), `sully mcp` only when
// mcpMayReadBodies says so.
func (l *lookup) readMessage() agent.ReadFunc {
	var mu sync.Mutex
	return func(ctx context.Context, id int64, maxChars int) (string, []string, error) {
		ref, err := l.q.Ref(ctx, id)
		if err != nil {
			return "", nil, err
		}
		mu.Lock()
		src, err := l.a.bridge()
		mu.Unlock()
		if err != nil {
			return "", nil, errors.New("sully can't reach the mail app's copy of your mail on this computer; `sully doctor` says why")
		}
		body, err := src.Body(ctx, ref, maxChars)
		switch {
		case errors.Is(err, bridge.ErrBodyNotLocal):
			return "", nil, errors.New("the mail app has not downloaded this message's text")
		case errors.Is(err, bridge.ErrNotFound):
			return "", nil, errors.New("the mail app no longer has this message")
		case err != nil:
			return "", nil, err
		}
		return body.Text, body.Links, nil
	}
}

// mcpMayReadBodies decides whether `sully mcp` offers read_message, the tool that hands over the text
// of a message.
//
// PROVISIONAL: the person has not decided this rule yet. Until they do, sully takes the careful
// reading: the agent on the other end of `sully mcp` may run at a cloud provider, so message text is
// offered only when local-only is off AND the person turned engine.tools on, which is the same yes a
// cloud engine needs for `sully ask`. When the rule is decided, change this function and nothing else.
func mcpMayReadBodies(e config.Engine) bool {
	return !e.LocalOnly && e.Tools
}

// prepared is what one round of preparing mail for search by meaning did.
type prepared struct {
	Done    int // messages made searchable in this round
	Waiting int // messages still waiting afterwards
	// StartedOver is true when the search model or its settings had changed, so that what was prepared
	// the earlier way was dropped and all mail waits again.
	StartedOver bool
	// Stats says where the time went and how many messages were prepared without their text.
	Stats embed.Stats
}

// startedOverNote is what a person is told when StartedOver is true.
const startedOverNote = "the model for search by meaning, or its settings, changed: what was prepared the earlier way was dropped, and all your mail is prepared again"

// errSearchOff means search by meaning is switched off in the settings.
var errSearchOff = errors.New("search by meaning is switched off (embed.enabled is false)")

// prepareForSearch makes up to limit waiting messages searchable by meaning (0 = all of them): it reads
// each one's text from the mail app's copy, asks the embedding model for its vector, stores the vector
// and drops the text. It first asks the server which models it has, which sends no text, so that no
// message is read for a server that is not there.
//
// each is called after every stored batch with how many messages are done so far; it may be nil.
func (a *app) prepareForSearch(ctx context.Context, db *store.DB, src embed.BodyReader, cfg config.Config, limit int, each func(done int)) (prepared, error) {
	client := embedClient(cfg)
	if client == nil {
		return prepared{}, errSearchOff
	}
	waiting, err := db.EmbedWaiting(ctx, cfg.Embed.Model)
	if err != nil {
		return prepared{}, fmt.Errorf("could not count the mail waiting to be prepared for search: %w", err)
	}
	out := prepared{Waiting: waiting}
	// The index says how its numbers were made. When the settings now ask for another model, other
	// labels or another size, the first step below drops them all (embed.Indexer does), and every
	// message waits again: also when nothing was waiting a moment ago.
	made, recorded, err := embed.ReadScheme(ctx, db.Reader())
	stale := err == nil && recorded && !made.MadeFor(cfg.Embed.Model, cfg.Embed.Dims)
	if out.Waiting == 0 && !stale {
		return out, nil
	}
	if _, err := modelsAt(ctx, cfg.Embed.BaseURL, cfg.Engine.LocalOnly, keyEnvFor(cfg)); err != nil && (isDialError(err) || errors.Is(err, context.DeadlineExceeded)) {
		return out, fmt.Errorf("%w at %s", embed.ErrServerDown, cfg.Embed.BaseURL)
	}
	ix := a.indexer(db, src, client, cfg, &out.Stats)
	want := out.Waiting
	if stale {
		// The old numbers go with the first batch; how much waits is known only after it.
		n, err := ix.Run(ctx, max(cfg.Embed.Batch, 1))
		out.Done, out.StartedOver = n, true
		if err != nil {
			return out, err
		}
		if out.Waiting, err = db.EmbedWaiting(ctx, cfg.Embed.Model); err != nil {
			return out, fmt.Errorf("could not count the mail waiting to be prepared for search: %w", err)
		}
		want = out.Done + out.Waiting
		if each != nil && n > 0 {
			each(out.Done)
		}
	}
	if limit > 0 && limit < want {
		want = limit
	}
	first := out.Done
	ix.Progress = func(done int) {
		if each != nil {
			each(first + done)
		}
	}
	n, err := ix.Run(ctx, want-out.Done)
	out.Done += n
	out.Waiting = max(out.Waiting-n, 0)
	return out, err
}

// indexer sets up the embedding pipeline from the settings. stats, when not nil, adds up how it went.
func (a *app) indexer(db *store.DB, src embed.BodyReader, client *embed.Client, cfg config.Config, stats *embed.Stats) *embed.Indexer {
	return &embed.Indexer{
		Store: db, Source: src, Client: client, Model: cfg.Embed.Model,
		MaxChars: cfg.Embed.MaxChars, Batch: cfg.Embed.Batch, Now: a.now,
		FetchMissing: cfg.Embed.FetchFromMail, Stats: stats,
	}
}

// recheckForSearch prepares again, with their text, up to limit messages that were prepared from their
// subject alone and whose text the mail app has since downloaded to this computer.
func (a *app) recheckForSearch(ctx context.Context, db *store.DB, src embed.BodyReader, cfg config.Config, limit int) (int, error) {
	client := embedClient(cfg)
	if client == nil {
		return 0, errSearchOff
	}
	return a.indexer(db, src, client, cfg, nil).Recheck(ctx, limit)
}

// keyEnvFor names the environment variable whose key the embedding server gets: the engine's, when
// both are the same server, and none otherwise.
func keyEnvFor(cfg config.Config) string {
	if sameServer(cfg.Embed.BaseURL, cfg.Engine.BaseURL) {
		return cfg.Engine.APIKeyEnv
	}
	return ""
}

// prepareProblem says in one plain line why mail could not be prepared for search by meaning. The line
// goes to the watcher's log, to standard error and into --json output, so it is made of sully's own
// words only. What a model server wrote back is never repeated: a server may quote the text it was
// sent, and that text is mail.
func prepareProblem(err error, cfg config.Config) string {
	switch {
	case errors.Is(err, errSearchOff):
		return "search by meaning is switched off in the settings (embed.enabled)"
	case errors.Is(err, embed.ErrServerDown), errors.Is(err, context.DeadlineExceeded), isDialError(err):
		return fmt.Sprintf("the model for search by meaning is not answering at %s. Start Ollama, or the server you chose; until then sully searches by words only", cfg.Embed.BaseURL)
	case errors.Is(err, embed.ErrModelMissing):
		return fmt.Sprintf("the model for search by meaning, %s, is not installed. Get it with `ollama pull %s`, or download it in LM Studio", cfg.Embed.Model, cfg.Embed.Model)
	case errors.Is(err, embed.ErrNotLocal):
		return "the model for search by meaning is not on this computer, and local-only is on, so nothing was sent"
	case errors.Is(err, bridge.ErrPermission):
		return "sully may not read your mail app's files, so it could not read the mail (`sully doctor` says which permission is missing)"
	case errors.Is(err, bridge.ErrClientNotRunning):
		return "your mail app is not open, and some of this mail is not on the computer yet"
	}
	return "preparing mail for search by meaning did not work this time. `sully engine test` tries the model with made-up mail and says more, and `sully doctor` checks the rest"
}
