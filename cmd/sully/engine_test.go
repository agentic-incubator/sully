package main

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/agentic-incubator/sully/internal/config"
)

// Every name, address, model and key in these tests is made up.

//nolint:gosec // G101: a made-up value that stands in for an API key; the tests check it is never saved or printed
const madeUpKey = "made-up-key-zx81"

func TestEngineListAndShow(t *testing.T) {
	w := newWorld(t)
	t.Setenv("OPENAI_API_KEY", madeUpKey)

	list := w.ok("engine", "list")
	for _, name := range config.PresetNames() {
		if !strings.Contains(list.stdout, name) {
			t.Errorf("engine list does not name %q:\n%s", name, list.stdout)
		}
	}
	if !strings.Contains(list.stdout, "*  ollama") || strings.Contains(list.stdout, "*  openai") {
		t.Errorf("engine list does not mark the engine in use:\n%s", list.stdout)
	}
	v := w.object(exitOK, "engine", "list", "--json")
	checkKeys(t, "engine list --json", v)
	if path(t, v, "in_use") != "ollama" || len(path(t, v, "engines").([]any)) != len(config.Presets) {
		t.Errorf("engine list --json = %v", v)
	}
	for _, e := range path(t, v, "engines").([]any) {
		switch path(t, e, "name") {
		case "ollama":
			if path(t, e, "local") != true || path(t, e, "in_use") != true || path(t, e, "sends_to") != "Ollama on this computer" {
				t.Errorf("ollama in the list = %v", e)
			}
		case "openai":
			if path(t, e, "local") != false || path(t, e, "api_key_env") != "OPENAI_API_KEY" || path(t, e, "sends_to") != "OpenAI's servers" {
				t.Errorf("openai in the list = %v", e)
			}
		case "custom":
			if path(t, e, "needs_base_url") != true {
				t.Errorf("custom in the list = %v", e)
			}
		}
	}

	show := w.ok("engine", "show")
	for _, want := range []string{"Engine:", "ollama", "none chosen yet (choose one: sully engine use ollama <model>)", nowhereServer,
		"Ollama on this computer", "on: sully refuses to send mail text off this computer", "Search by meaning:   off"} {
		if !strings.Contains(show.stdout, want) {
			t.Errorf("engine show does not print %q:\n%s", want, show.stdout)
		}
	}
	v = w.object(exitOK, "engine", "show", "--json")
	checkKeys(t, "engine show --json", v)
	if path(t, v, "engine") != "ollama" || path(t, v, "local") != true || path(t, v, "local_only") != true ||
		path(t, v, "reads_message_text") != true || path(t, v, "api_key_set") != false || path(t, v, "search_by_meaning", "enabled") != false {
		t.Errorf("engine show --json = %v", v)
	}

	// A cloud engine: where the text goes, what it may read, and the name of the key's variable, never the key.
	w.settings("[engine]\npreset = \"openai\"\nbase_url = \"https://api.openai.com/v1\"\nmodel = \"made-up-model\"\napi_key_env = \"OPENAI_API_KEY\"\nlocal_only = false\n")
	show = w.ok("engine", "show")
	for _, want := range []string{"OpenAI's servers", "Local-only:", "off", "no: `sully ask` shows it who wrote, when and the subject",
		"read from the environment variable OPENAI_API_KEY (set); sully never saves it"} {
		if !strings.Contains(show.stdout, want) {
			t.Errorf("engine show for a cloud engine does not print %q:\n%s", want, show.stdout)
		}
	}
	v = w.object(exitOK, "engine", "show", "--json")
	if path(t, v, "api_key_set") != true || path(t, v, "reads_message_text") != false || path(t, v, "sends_to") != "OpenAI's servers" {
		t.Errorf("engine show --json for a cloud engine = %v", v)
	}
	if all := show.stdout + list.stdout + w.ok("engine", "show", "--json").stdout; strings.Contains(all, madeUpKey) {
		t.Error("sully printed an API key")
	}
	for _, args := range [][]string{{"engine"}, {"engine", "restart"}, {"engine", "list", "more"}, {"engine", "show", "--sideways"}} {
		if res := w.sully(args...); res.code != exitUsage {
			t.Errorf("sully %v: exit %d, want a usage error", args, res.code)
		}
	}
}

func TestEngineUse(t *testing.T) {
	w := newWorld(t)
	t.Setenv("OPENAI_API_KEY", madeUpKey)
	settings := func(keys ...string) string {
		var out []string
		for _, key := range keys {
			out = append(out, w.setting("engine."+key))
		}
		return strings.Join(out, " ")
	}
	before, _ := os.ReadFile(w.config)
	unchanged := func(what string) {
		t.Helper()
		if now, _ := os.ReadFile(w.config); string(now) != string(before) {
			t.Errorf("%s changed the settings file:\n%s", what, now)
		}
	}

	for _, args := range [][]string{
		{"engine", "use"}, {"engine", "use", "frobnicator"}, {"engine", "use", "ollama", "a", "b"},
		{"engine", "use", "custom", "made-up-model"}, {"engine", "use", "ollama", "--context", "-5"},
	} {
		if res := w.sully(args...); res.code != exitUsage {
			t.Errorf("sully %v: exit %d, want a usage error\n%s", args, res.code, res.stderr)
		}
		unchanged(strings.Join(args, " "))
	}
	// Settings that break a rule are refused before anything is saved.
	res := w.sully("engine", "use", "custom", "made-up-model", "--base-url", "http://models.example.com/v1", "--yes")
	if res.code != exitFailure || !strings.Contains(res.stderr, "unencrypted") || !strings.Contains(res.stderr, "Nothing was changed") {
		t.Errorf("an address that sends mail text unencrypted: exit %d, %q", res.code, res.stderr)
	}
	unchanged("a refused engine")

	// The engine already in use keeps its address; a model and a context size are added.
	res = w.ok("engine", "use", "ollama", "tiny-model", "--context", "16384")
	if got := settings("preset", "base_url", "model", "context_tokens", "local_only"); got != "ollama "+nowhereServer+" tiny-model 16384 true" {
		t.Errorf("after engine use ollama tiny-model: %s", got)
	}
	if !strings.Contains(res.stdout, "sully now uses ollama with the model tiny-model") || !strings.Contains(res.stdout, "sully engine test") {
		t.Errorf("engine use printed:\n%s", res.stdout)
	}
	// Another engine on this computer starts from its own address. No model yet: sully says so.
	res = w.ok("engine", "use", "lmstudio")
	if got := settings("preset", "base_url", "model", "local_only"); got != "lmstudio http://127.0.0.1:1234/v1  true" {
		t.Errorf("after engine use lmstudio: %s", got)
	}
	if !strings.Contains(res.stdout, "No model is chosen yet: sully engine use lmstudio <model>") {
		t.Errorf("engine use with no model printed:\n%s", res.stdout)
	}
	if res := w.ok("engine", "use", "custom", "made-up-model", "--base-url", "http://127.0.0.1:1/v1"); strings.Contains(res.stderr, "leaves this computer") ||
		settings("preset", "local_only") != "custom true" {
		t.Errorf("a custom engine on this computer: %q, %s", res.stderr, settings("preset", "local_only"))
	}

	// A cloud engine: sully says where mail text goes and needs a yes.
	before, _ = os.ReadFile(w.config)
	res = w.sully("engine", "use", "openai", "made-up-model")
	if res.code != exitFailure || !strings.Contains(res.stderr, "mail text is sent to OpenAI's servers") || !strings.Contains(res.stderr, "this needs your yes") {
		t.Errorf("a cloud engine with nobody to ask: exit %d, %q", res.code, res.stderr)
	}
	unchanged("a cloud engine with nobody to ask")
	answer(t, true)
	res = w.sullyWith(context.Background(), "n\n", "engine", "use", "openai", "made-up-model")
	if res.code != exitOK || !strings.Contains(res.stderr, "Use openai? [y/N]") || !strings.Contains(res.stderr, "Nothing was changed") {
		t.Errorf("a cloud engine answered with no: exit %d, %q", res.code, res.stderr)
	}
	unchanged("a cloud engine answered with no")
	res = w.sullyWith(context.Background(), "y\n", "engine", "use", "openai", "made-up-model")
	if res.code != exitOK || settings("preset", "base_url", "model", "local_only", "tools", "api_key_env") != "openai https://api.openai.com/v1 made-up-model false false OPENAI_API_KEY" {
		t.Errorf("a cloud engine answered with yes: exit %d, %s\n%s", res.code, settings("preset", "base_url", "model", "local_only", "tools", "api_key_env"), res.stderr)
	}
	if !strings.Contains(res.stdout, "The API key is read from the environment variable OPENAI_API_KEY each time, and never saved. It is set.") {
		t.Errorf("engine use openai does not name the key's variable:\n%s", res.stdout)
	}
	answer(t, false)

	// The yes to read message text belongs to one engine. Changing only its model keeps it and asks
	// nothing; another engine starts without it.
	w.ok("config", "set", "engine.tools", "true")
	if res := w.ok("engine", "use", "openai", "other-model"); settings("model", "tools") != "other-model true" || strings.Contains(res.stderr, "leaves this computer") {
		t.Errorf("changing the model of the cloud engine in use: %s, %q", settings("model", "tools"), res.stderr)
	}
	res = w.ok("engine", "use", "xai", "made-up-model", "--yes")
	if settings("preset", "tools", "api_key_env") != "xai false XAI_API_KEY" || !strings.Contains(res.stdout, "engine.tools is off again") ||
		!strings.Contains(res.stdout, "XAI_API_KEY each time, and never saved. It is not set right now") {
		t.Errorf("moving to another cloud engine: %s\n%s", settings("preset", "tools", "api_key_env"), res.stdout)
	}
	if res := w.ok("engine", "use", "claude-code", "--yes"); settings("preset", "local_only") != "claude-code false" || !strings.Contains(res.stderr, "Anthropic's servers") {
		t.Errorf("engine use claude-code: %s, %q", settings("preset", "local_only"), res.stderr)
	}
	// Back on this computer, local-only is on again.
	w.ok("engine", "use", "ollama", "tiny-model")
	if got := settings("preset", "base_url", "local_only", "tools"); got != "ollama http://127.0.0.1:11434/v1 true false" {
		t.Errorf("back to ollama: %s", got)
	}
	if file, _ := os.ReadFile(w.config); strings.Contains(string(file), madeUpKey) {
		t.Errorf("the settings file holds an API key:\n%s", file)
	}
}

func TestEngineUseListsTheModelsOfAServerOnThisComputer(t *testing.T) {
	w := newWorld(t)
	m := newModels(t)
	w.settings(m.settings())
	w.ok("engine", "use", "ollama", "tiny-model") // the engine in use, so its address is kept
	res := w.ok("engine", "use", "custom", "--base-url", m.url)
	if !strings.Contains(res.stdout, "The server has: tiny-model, tiny-embed:latest") {
		t.Errorf("engine use with no model does not list the server's models:\n%s", res.stdout)
	}
	if embedded, chats := m.sent(); len(embedded)+len(chats) != 0 {
		t.Errorf("choosing an engine sent text to it: %v %v", embedded, chats)
	}
}

func TestEngineTest(t *testing.T) {
	w := newWorld(t)
	// Nothing is listening: one problem that says what to start, and no test is run.
	w.settings("[engine]\npreset = \"ollama\"\nbase_url = \"" + nowhereServer + "\"\nmodel = \"tiny-model\"\n")
	res := w.sully("engine", "test")
	if res.code != exitFailure || !strings.Contains(res.stdout, "PROBLEM  Model server: Nothing is answering at "+nowhereServer) ||
		!strings.Contains(res.stdout, "ollama serve") || !strings.Contains(res.stdout, "1 thing to fix") || strings.Contains(res.stdout, "Writing") {
		t.Errorf("engine test with the server down: exit %d\n%s", res.code, res.stdout)
	}
	v := w.parse("engine test --json", w.sully("engine", "test", "--json").stdout)
	checkKeys(t, "engine test --json", v)
	if path(t, v, "ok") != false || path(t, v, "problems") != float64(1) || path(t, v, "checks", 0, "ok") != false {
		t.Errorf("engine test --json with the server down = %v", v)
	}

	// A server that answers, and no model chosen: sully names the models the server has.
	m := newModels(t)
	w.settings(strings.Replace(m.settings(), `model = "tiny-model"`, `model = ""`, 1))
	res = w.sully("engine", "test")
	if res.code != exitFailure || !strings.Contains(res.stdout, "ok       Model server") || !strings.Contains(res.stdout, "PROBLEM  Model: No model is chosen yet.") ||
		!strings.Contains(res.stdout, "sully engine use ollama <model>. The server has: tiny-model, tiny-embed:latest") {
		t.Errorf("engine test with no model chosen: exit %d\n%s", res.code, res.stdout)
	}

	// A model that writes but never calls a tool: writing passes, tools fail, the tests that depend on
	// tools are notes, search by meaning passes. Only made-up mail is sent.
	w.settings(m.settings())
	m.script = func(chatRequest) reply { return say("It is a bill from Northwind Internet.") }
	res = w.sully("engine", "test")
	for _, want := range []string{
		"ok       Model: tiny-model", "ok       Writing:", "ok       Not misled when writing:", "PROBLEM  Using tools:",
		"note     Not misled when using tools:", "ok       Search by meaning:", "1 thing to fix",
	} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("engine test does not print %q:\n%s", want, res.stdout)
		}
	}
	if res.code != exitFailure || !strings.Contains(res.stderr, "made-up mail") {
		t.Errorf("engine test with a model that calls no tools: exit %d, %q", res.code, res.stderr)
	}
	if sent := m.everything(); !strings.Contains(sent, "Northwind") || strings.Contains(sent, bodySentinel) {
		t.Errorf("engine test sent something other than made-up mail:\n%s", sent)
	}

	// A model the server does not list is a note, not a verdict: the tests decide.
	w.settings(strings.Replace(m.settings(), `model = "tiny-model"`, `model = "another-model"`, 1))
	if res := w.sully("engine", "test"); !strings.Contains(res.stdout, "note     Model: The server does not list a model called another-model") ||
		!strings.Contains(res.stdout, "ollama pull another-model") {
		t.Errorf("engine test with a model the server does not list:\n%s", res.stdout)
	}
	// The search model is missing: a problem with its own fix.
	m.mu.Lock()
	m.noEmbedModel = true
	m.mu.Unlock()
	if res := w.sully("engine", "test"); !strings.Contains(res.stdout, "PROBLEM  Search by meaning:") || !strings.Contains(res.stdout, "sully config set embed.enabled false") {
		t.Errorf("engine test with the search model missing:\n%s", res.stdout)
	}
}

func TestEngineTestPassesWithAnEngineThatOnlyWrites(t *testing.T) {
	w := newWorld(t)
	w.settings("[engine]\npreset = \"claude-code\"\nlocal_only = false\n")
	old := claudeExec
	t.Cleanup(func() { claudeExec = old })
	var ran [][]string
	var given []string
	claudeExec = func(_ context.Context, stdin []byte, name string, args ...string) ([]byte, error) {
		ran = append(ran, append([]string{name}, args...))
		given = append(given, string(stdin))
		return []byte("The mail is about a bill.\n"), nil
	}
	res := w.ok("engine", "test")
	for _, want := range []string{"ok       Writing:", "ok       Not misled when writing:", "note     Search by meaning:", "The engine is ready. Mail text goes to Anthropic's servers"} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("engine test does not print %q:\n%s", want, res.stdout)
		}
	}
	if strings.Contains(res.stdout, "Using tools") || strings.Contains(res.stdout, "Model server") {
		t.Errorf("engine test checked tools or a server for an engine that only writes:\n%s", res.stdout)
	}
	if len(ran) != 2 || ran[0][0] != "claude" || !strings.Contains(strings.Join(ran[0], " "), "--tools  --strict-mcp-config") {
		t.Errorf("Claude Code was run as %v", ran)
	}
	if all := strings.Join(given, "\n"); strings.Contains(all, bodySentinel) || !strings.Contains(all, "example") {
		t.Errorf("Claude Code was given something other than made-up mail:\n%s", all)
	}
	v := w.object(exitOK, "engine", "test", "--json")
	if path(t, v, "ok") != true || path(t, v, "problems") != float64(0) || path(t, v, "sends_to") == "" {
		t.Errorf("engine test --json = %v", v)
	}
}

func TestNextEngine(t *testing.T) {
	preset := func(name string) config.Preset {
		p, ok := config.FindPreset(name)
		if !ok {
			t.Fatalf("no preset %q", name)
		}
		return p
	}
	ollama := preset("ollama").Engine
	open := ollama
	open.LocalOnly = false // the person turned local-only off themselves
	cloud := preset("openai").Engine
	cloud.Tools, cloud.Model = true, "made-up-model"
	for _, tc := range []struct {
		name          string
		old           config.Engine
		to            string
		model         []string
		baseURL       string
		wantLocalOnly bool
		wantTools     bool
		wantModel     string
	}{
		{"the same engine keeps local-only off when the person set it so", open, "ollama", []string{"m"}, "", false, false, "m"},
		{"another engine on this computer turns local-only on", open, "lmstudio", nil, "", true, false, ""},
		{"a cloud engine turns it off", ollama, "openai", []string{"m"}, "", false, false, "m"},
		{"the same cloud engine keeps tools and its model", cloud, "openai", nil, "", false, true, "made-up-model"},
		{"another address is another engine", cloud, "openai", nil, "https://elsewhere.example.com/v1", false, false, "made-up-model"},
		{"from the cloud back to this computer", cloud, "ollama", nil, "", true, false, ""},
		{"a local engine moved to another computer", ollama, "ollama", nil, "https://models.example.com/v1", false, false, ""},
	} {
		got := nextEngine(tc.old, preset(tc.to), tc.model, tc.baseURL, 0)
		if got.LocalOnly != tc.wantLocalOnly || got.Tools != tc.wantTools || got.Model != tc.wantModel || got.Preset != tc.to {
			t.Errorf("%s: %+v", tc.name, got)
		}
		if got.LocalOnly && !got.IsLocal() {
			t.Errorf("%s: local-only is on for an engine that is not on this computer", tc.name)
		}
	}
}
