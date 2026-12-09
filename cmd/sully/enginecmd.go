package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/engine"
	"github.com/agentic-incubator/sully/internal/engine/probe"
)

var engineCommand = command{
	name: "engine",
	usage: []usageLine{
		{"engine list [--json]", "the engines sully can use to answer and to write"},
		{"engine show [--json]", "the engine in use, and where mail text goes"},
		{"engine use <engine> [model] [--base-url URL] [--context N] [--yes]", "choose the engine and its model"},
		{"engine test [--json]", "check that the engine answers, uses tools and is not misled"},
	},
	notes: "The engine is the model that answers `sully ask` and writes the brief. sully starts with Ollama on\n" +
		"this computer and with local-only on: no mail text leaves the computer.\n\n" +
		"  sully engine use ollama qwen4:35b-a3b-q4_K_M   Qwen4 in Ollama (a Mac with 64 GB or more)\n" +
		"  sully engine use lmstudio <model>      LM Studio on this computer\n" +
		"  sully engine use llamacpp              llama.cpp's server on this computer\n" +
		"  sully engine use openai gpt-5.2        a cloud provider: mail text is sent to that company\n\n" +
		"  --base-url URL   the server's address, when it is not the usual one (needed for `custom`)\n" +
		"  --context N      how many tokens sully may send at a time (the model's context window)\n" +
		"  --yes            do not ask before choosing an engine that is not on this computer\n\n" +
		"Choosing an engine that is not on this computer turns local-only off, so sully says where mail\n" +
		"text will go and asks first. Such an engine sees who wrote, when and the subject; it reads the text\n" +
		"of a message only after you also run `sully config set engine.tools true`.\n\n" +
		"sully never saves an API key. A cloud engine reads its key from an environment variable that you set\n" +
		"yourself; `sully engine show` names it.\n\n" +
		"`sully engine test` sends only made-up mail. It exits with 1 when a check fails, and each failed check\n" +
		"says what to do.\n",
	run: runEngine,
}

func runEngine(ctx context.Context, a *app, args []string) error {
	if len(args) == 0 {
		return usagef("say what to do: list, show, use or test")
	}
	switch sub, rest := args[0], args[1:]; sub {
	case "list":
		return runEngineList(a, rest)
	case "show":
		return runEngineShow(a, rest)
	case "use":
		return runEngineUse(ctx, a, rest)
	case "test":
		return runEngineTest(ctx, a, rest)
	default:
		return usagef("there is no `sully engine %s`: use list, show, use or test", sub)
	}
}

// presetView is one engine sully knows by name.
type presetView struct {
	Name      string `json:"name"`
	About     string `json:"about"`
	BaseURL   string `json:"base_url"`       // "" for claude-code and custom
	Local     bool   `json:"local"`          // runs on this computer: no mail text leaves it
	APIKeyEnv string `json:"api_key_env"`    // the environment variable its API key is read from, or ""
	InUse     bool   `json:"in_use"`         // the engine chosen now
	SendsTo   string `json:"sends_to"`       // where mail text goes with this engine
	NeedsURL  bool   `json:"needs_base_url"` // `engine use` needs --base-url
}

// engineListView is `sully engine list --json`.
type engineListView struct {
	InUse   string       `json:"in_use"`
	Engines []presetView `json:"engines"`
}

func runEngineList(a *app, args []string) error {
	fs := a.flags()
	asJSON := fs.Bool("json", false, "")
	if err := noWords(a.parse(fs, args)); err != nil {
		return err
	}
	cfg, err := a.config()
	if err != nil {
		return err
	}
	view := engineListView{InUse: cfg.Engine.Preset}
	for _, p := range config.Presets {
		view.Engines = append(view.Engines, presetView{
			Name: p.Name, About: p.About, BaseURL: p.Engine.BaseURL, Local: p.Engine.IsLocal(), APIKeyEnv: p.Engine.APIKeyEnv,
			InUse: p.Name == cfg.Engine.Preset, SendsTo: sendsTo(p.Engine), NeedsURL: p.Name == config.PresetCustom,
		})
	}
	if *asJSON {
		return a.printJSON(view)
	}
	t := newTable(a.stdout)
	for _, p := range view.Engines {
		mark := " "
		if p.InUse {
			mark = "*"
		}
		t.row(mark, p.Name, p.About)
	}
	t.flush()
	a.out("\n* is the engine in use. Choose one with `sully engine use <engine> [model]`.\n")
	return nil
}

// sendsTo says in plain words where mail text goes with an engine.
func sendsTo(e config.Engine) string {
	if e.Preset == config.PresetCustom && e.BaseURL == "" {
		return "the server whose address you give"
	}
	eng, err := engine.New(e)
	if err != nil {
		return "nowhere: " + err.Error()
	}
	return eng.Where()
}

// engineView is `sully engine show --json`. It never holds an API key.
type engineView struct {
	Engine    string `json:"engine"`
	Model     string `json:"model"` // "" = none chosen yet
	BaseURL   string `json:"base_url"`
	SendsTo   string `json:"sends_to"`   // where mail text goes
	Local     bool   `json:"local"`      // the engine runs on this computer
	LocalOnly bool   `json:"local_only"` // sully refuses to send mail text off this computer
	Tools     bool   `json:"tools"`      // the setting engine.tools
	// ReadsMessageText says whether `sully ask` lets this engine read the text of messages.
	ReadsMessageText bool   `json:"reads_message_text"`
	APIKeyEnv        string `json:"api_key_env"` // the NAME of the environment variable, never the key
	APIKeySet        bool   `json:"api_key_set"` // that variable holds something right now
	ContextTokens    int    `json:"context_tokens"`
	Search           struct {
		Enabled bool   `json:"enabled"`
		Model   string `json:"model"`
		BaseURL string `json:"base_url"`
	} `json:"search_by_meaning"`
}

func viewOfEngine(cfg config.Config) engineView {
	e := cfg.Engine
	v := engineView{
		Engine: e.Preset, Model: e.Model, BaseURL: e.BaseURL, SendsTo: sendsTo(e), Local: e.IsLocal(), LocalOnly: e.LocalOnly,
		Tools: e.Tools, ReadsMessageText: e.MayReadBodies() && !e.IsClaudeCode(), APIKeyEnv: e.APIKeyEnv, APIKeySet: e.APIKey() != "",
		ContextTokens: e.ContextTokens,
	}
	v.Search.Enabled, v.Search.Model, v.Search.BaseURL = cfg.Embed.Enabled, cfg.Embed.Model, cfg.Embed.BaseURL
	return v
}

func runEngineShow(a *app, args []string) error {
	fs := a.flags()
	asJSON := fs.Bool("json", false, "")
	if err := noWords(a.parse(fs, args)); err != nil {
		return err
	}
	cfg, err := a.config()
	if err != nil {
		return err
	}
	view := viewOfEngine(cfg)
	if *asJSON {
		return a.printJSON(view)
	}
	printEngine(a, view)
	return nil
}

func printEngine(a *app, v engineView) {
	t := newTable(a.stdout)
	t.row("Engine:", v.Engine)
	switch {
	case v.Engine == config.PresetClaudeCode && v.Model == "":
		t.row("Model:", "the one Claude Code picks")
	case v.Model == "":
		t.row("Model:", fmt.Sprintf("none chosen yet (choose one: sully engine use %s <model>)", v.Engine))
	default:
		t.row("Model:", v.Model)
	}
	if v.BaseURL != "" {
		t.row("Address:", v.BaseURL)
	}
	t.row("Mail text goes to:", v.SendsTo)
	if v.LocalOnly {
		t.row("Local-only:", "on: sully refuses to send mail text off this computer")
	} else {
		t.row("Local-only:", "off")
	}
	switch {
	case v.Engine == config.PresetClaudeCode:
		t.row("Reads message text:", "only what the brief hands it; it can't answer `sully ask`")
	case v.ReadsMessageText && v.Local:
		t.row("Reads message text:", "yes, for `sully ask`: the engine is on this computer")
	case v.ReadsMessageText:
		t.row("Reads message text:", "yes, for `sully ask`: you turned engine.tools on")
	default:
		t.row("Reads message text:", "no: `sully ask` shows it who wrote, when and the subject (engine.tools is off)")
	}
	if v.APIKeyEnv != "" {
		state := "not set right now"
		if v.APIKeySet {
			state = "set"
		}
		t.row("API key:", fmt.Sprintf("read from the environment variable %s (%s); sully never saves it", v.APIKeyEnv, state))
	}
	if v.ContextTokens > 0 {
		t.row("Context:", fmt.Sprintf("%d tokens at a time", v.ContextTokens))
	}
	if v.Search.Enabled {
		t.row("Search by meaning:", fmt.Sprintf("%s at %s", v.Search.Model, v.Search.BaseURL))
	} else {
		t.row("Search by meaning:", "off")
	}
	t.flush()
}

func runEngineUse(ctx context.Context, a *app, args []string) error {
	fs := a.flags()
	baseURL := fs.String("base-url", "", "")
	contextTokens := fs.Int("context", 0, "")
	yes := fs.Bool("yes", false, "")
	words, err := a.parse(fs, args)
	if err != nil {
		return err
	}
	if len(words) == 0 || len(words) > 2 {
		return usagef("say which engine, and its model if you have one in mind: sully engine use ollama qwen4:35b-a3b-q4_K_M")
	}
	preset, ok := config.FindPreset(words[0])
	if !ok {
		return usagef("%q is not an engine sully knows. The engines are: %s", words[0], strings.Join(config.PresetNames(), ", "))
	}
	if *contextTokens < 0 {
		return usagef("--context takes a number of tokens, like 16384")
	}
	cfg, err := a.config()
	if err != nil {
		return err
	}
	old := cfg.Engine
	next := nextEngine(old, preset, words[1:], strings.TrimSpace(*baseURL), *contextTokens)

	// Checked as a whole before anything is saved: an engine that breaks a rule never reaches the file.
	cfg.Engine = next
	if next.Preset == config.PresetCustom && next.BaseURL == "" {
		return usagef("the custom engine needs its address: sully engine use custom <model> --base-url http://127.0.0.1:8000/v1")
	}
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("%w. Nothing was changed", err)
	}
	where := sendsTo(next)
	// The person is asked whenever mail text would start going somewhere new that is not this computer.
	// Changing only the model of a cloud engine already in use does not ask again.
	if !next.IsLocal() && (!sameEngine(old, next) || old.LocalOnly) {
		a.errf("With this engine, mail text is sent to %s. It leaves this computer, and local-only is turned off.\n", where)
		answer, err := a.mayProceed(ctx, *yes, fmt.Sprintf("Use %s?", next.Preset))
		if err != nil {
			return err
		}
		switch answer {
		case unattended:
			a.errf("%s\n", needsYes)
			return errReported
		case declined:
			a.errf("Nothing was changed.\n")
			return nil
		}
	}
	if err := a.saveConfig(cfg); err != nil {
		return err
	}

	a.out("sully now uses %s. Mail text goes to %s.\n", engineName(next), where)
	if old.Tools && !next.Tools {
		a.out("engine.tools is off again: this engine does not read the text of messages until you turn it on.\n")
	}
	if next.APIKeyEnv != "" && !next.IsLocal() {
		state := "It is not set right now: set it before you use the engine."
		if os.Getenv(next.APIKeyEnv) != "" {
			state = "It is set."
		}
		a.out("The API key is read from the environment variable %s each time, and never saved. %s\n", next.APIKeyEnv, state)
	}
	if cfg.Embed.Enabled && !next.IsClaudeCode() && !sameServer(cfg.Embed.BaseURL, next.BaseURL) {
		a.out("Search by meaning still uses %s at %s. To change that: sully config set embed.base_url <address>\n", cfg.Embed.Model, cfg.Embed.BaseURL)
	}
	if next.Model == "" && !next.IsClaudeCode() {
		a.out("No model is chosen yet: sully engine use %s <model>\n", next.Preset)
		if next.IsLocal() {
			if names, err := modelsAt(ctx, next.BaseURL, true, ""); err == nil && len(names) > 0 {
				a.out("The server has: %s\n", strings.Join(firstFew(names, 12), ", "))
			}
		}
		return nil
	}
	a.out("Check it with `sully engine test`.\n")
	return nil
}

// nextEngine works out the engine settings `sully engine use` asks for. Choosing the engine already in
// use keeps what was set for it (its address, model and context size) unless told otherwise. Choosing
// another engine starts from that engine's own settings.
//
// An engine that is not on this computer needs local-only off, and starts with engine.tools off: the
// yes to let an engine read message text was given for the old engine, not the new one. Moving to an
// engine on this computer turns local-only on. Staying with the same engine on this computer leaves
// local-only as the person set it.
func nextEngine(old config.Engine, preset config.Preset, model []string, baseURL string, contextTokens int) config.Engine {
	next := preset.Engine
	if old.Preset == preset.Name {
		next = old
	}
	if len(model) > 0 {
		next.Model = strings.TrimSpace(model[0])
	}
	if baseURL != "" {
		next.BaseURL = baseURL
	}
	if contextTokens > 0 {
		next.ContextTokens = contextTokens
	}
	same := sameEngine(old, next)
	switch {
	case !next.IsLocal():
		next.LocalOnly = false
		if !same {
			next.Tools = false
		}
	case !same || !old.IsLocal():
		next.LocalOnly = true
	}
	return next
}

// sameEngine reports whether two engine settings send mail text to the same place.
func sameEngine(a, b config.Engine) bool {
	return a.Preset == b.Preset && a.BaseURL == b.BaseURL
}

// engineName is the engine and its model in a few words.
func engineName(e config.Engine) string {
	if e.Model == "" {
		return e.Preset
	}
	return e.Preset + " with the model " + e.Model
}

func firstFew(names []string, n int) []string {
	if len(names) <= n {
		return names
	}
	return append(append([]string{}, names[:n]...), fmt.Sprintf("and %d more", len(names)-n))
}

// engineTestView is `sully engine test --json`.
type engineTestView struct {
	OK       bool        `json:"ok"`
	Problems int         `json:"problems"`
	SendsTo  string      `json:"sends_to"`
	Checks   []checkView `json:"checks"`
}

func runEngineTest(ctx context.Context, a *app, args []string) error {
	fs := a.flags()
	asJSON := fs.Bool("json", false, "")
	if err := noWords(a.parse(fs, args)); err != nil {
		return err
	}
	cfg, err := a.config()
	if err != nil {
		return err
	}
	eng, err := a.model(cfg)
	if err != nil {
		return err
	}
	a.errf("Testing %s with made-up mail. This can take a minute or two.\n", engineName(cfg.Engine))
	checks, ready := checkServer(ctx, cfg)
	if ready {
		kit := probe.Kit{Tools: !cfg.Engine.IsClaudeCode(), Now: a.now}
		if client := embedClient(cfg); client != nil {
			kit.Embed = func(ctx context.Context, text string) error {
				_, _, err := client.EmbedQuery(ctx, text)
				return err
			}
		}
		for _, c := range probe.Run(ctx, eng, kit).Checks {
			checks = append(checks, viewOfProbe(c, cfg))
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	view := engineTestView{SendsTo: eng.Where(), Checks: checks}
	for _, c := range checks {
		if !c.OK {
			view.Problems++
		}
	}
	view.OK = view.Problems == 0
	if *asJSON {
		if err := a.printJSON(view); err != nil {
			return err
		}
	} else {
		for _, c := range checks {
			a.out("%-8s %s: %s\n", c.mark(), c.Name, c.Detail)
			if c.Fix != "" {
				a.out("%-8s What to do: %s\n", "", c.Fix)
			}
		}
		if view.OK {
			a.out("\nThe engine is ready. Mail text goes to %s.\n", view.SendsTo)
		} else {
			a.out("\n%s to fix. Each one says what to do above.\n", count(view.Problems, "thing"))
		}
	}
	if !view.OK {
		return errReported
	}
	return nil
}

// checkServer looks at the engine's server before any test is run: does it answer, is a model chosen,
// and does the server have it. It sends no text at all. ready is false when the tests that follow
// could only repeat the same problem.
func checkServer(ctx context.Context, cfg config.Config) (checks []checkView, ready bool) {
	e := cfg.Engine
	if e.IsClaudeCode() {
		return nil, true
	}
	server := checkView{Name: "Model server", OK: true}
	names, err := modelsAt(ctx, e.BaseURL, e.LocalOnly, e.APIKeyEnv)
	switch {
	case err != nil && (isDialError(err) || errors.Is(err, context.DeadlineExceeded)):
		server.OK = false
		server.Detail = fmt.Sprintf("Nothing is answering at %s.", e.BaseURL)
		server.Fix = startHint(e.Preset) + " Then run `sully engine test` again."
		if !e.IsLocal() {
			server.Fix = "Check the address and your internet connection, then run `sully engine test` again."
		}
		return []checkView{server}, false
	case err != nil:
		// A server that answers but will not list its models can still be asked: the tests decide.
		server.Warning = true
		server.Detail = fmt.Sprintf("The server at %s answers, but did not list its models: %s", e.BaseURL, oneLineOf(err))
	default:
		server.Detail = fmt.Sprintf("The server at %s answers and has %s.", e.BaseURL, count(len(names), "model"))
	}
	checks = append(checks, server)

	model := checkView{Name: "Model", OK: true}
	switch {
	case e.Model == "":
		model.OK = false
		model.Detail = "No model is chosen yet."
		model.Fix = fmt.Sprintf("Choose one: sully engine use %s <model>", e.Preset)
		if len(names) > 0 {
			model.Fix += ". The server has: " + strings.Join(firstFew(names, 12), ", ")
		}
		return append(checks, model), false
	case err == nil && !hasModel(names, e.Model):
		model.Warning = true
		model.Detail = fmt.Sprintf("The server does not list a model called %s. The tests below say whether it answers anyway.", e.Model)
		if e.Preset == config.PresetOllama {
			model.Fix = fmt.Sprintf("If they fail, download it: ollama pull %s", e.Model)
		}
	default:
		model.Detail = e.Model
	}
	return append(checks, model), true
}

// probeNames are the engine tests in a person's words.
var probeNames = map[string]string{
	probe.CheckWriting:       "Writing",
	probe.CheckWritingCanary: "Not misled when writing",
	probe.CheckContext:       "Room to think",
	probe.CheckTools:         "Using tools",
	probe.CheckToolCanary:    "Not misled when using tools",
	probe.CheckUnknownTool:   "Keeps to the tools it has",
	probe.CheckEmbeddings:    "Search by meaning",
}

// viewOfProbe turns one engine test into a line. A test that was skipped is not a failure: it is shown
// as a note that says why it was not run.
func viewOfProbe(c probe.Check, cfg config.Config) checkView {
	v := checkView{Name: c.Name, OK: c.OK || c.Skipped, Warning: c.Skipped, Detail: c.Detail}
	if name, ok := probeNames[c.Name]; ok {
		v.Name = name
	}
	if !v.OK && c.Name == probe.CheckEmbeddings {
		v.Fix = fmt.Sprintf("Start the server at %s and make sure it has the model %s (with Ollama: ollama pull %s). "+
			"Or switch search by meaning off: sully config set embed.enabled false", cfg.Embed.BaseURL, cfg.Embed.Model, cfg.Embed.Model)
	}
	return v
}

// oneLineOf is an error in one line.
func oneLineOf(err error) string {
	return strings.Join(strings.Fields(err.Error()), " ")
}
