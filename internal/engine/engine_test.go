package engine

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/agentic-incubator/sully/internal/config"
)

// The claude command line must switch every tool off (willy's test, kept).
func TestClaudeRunsWithoutTools(t *testing.T) {
	args := strings.Join(ClaudeCode{}.Args("the system prompt", "Write a brief from the mail below."), "\x00")
	for _, want := range []string{"-p", "--tools\x00\x00", "--strict-mcp-config", "--no-session-persistence", "--output-format\x00text"} {
		if !strings.Contains(args, want) {
			t.Errorf("claude args missing %q", want)
		}
	}
	if !strings.HasSuffix(args, "on stdin.") {
		t.Errorf("claude should be told the mail is on stdin: %q", args)
	}
	for _, never := range []string{"--mcp-config", "--allowedTools", "--allowed-tools", "--dangerously-skip-permissions", "--resume", "--continue"} {
		if strings.Contains(args, never) {
			t.Errorf("claude args must never contain %q", never)
		}
	}
	if got := strings.Join(ClaudeCode{Model: "sonnet"}.Args("s", "i"), " "); !strings.Contains(got, "--model sonnet") {
		t.Errorf("model missing from %q", got)
	}
}

func TestClaudeCompleteAndChat(t *testing.T) {
	var gotStdin, gotName string
	var gotArgs []string
	c := ClaudeCode{Exec: func(_ context.Context, stdin []byte, name string, args ...string) ([]byte, error) {
		gotStdin, gotName, gotArgs = string(stdin), name, args
		return []byte("# Mail brief\n"), nil
	}}
	out, err := c.Complete(context.Background(), "sys", "Summarise the mail below.", "made-up mail")
	if err != nil || out != "# Mail brief" {
		t.Errorf("out = %q, err = %v", out, err)
	}
	if gotName != "claude" || gotStdin != "made-up mail" || gotArgs[1] != "--tools" || gotArgs[2] != "" {
		t.Errorf("ran %s %q with stdin %q", gotName, gotArgs, gotStdin)
	}

	// Tools are refused, with the way forward in the message, and nothing is run.
	ran := false
	c.Exec = func(context.Context, []byte, string, ...string) ([]byte, error) { ran = true; return nil, nil }
	_, err = c.Chat(context.Background(), []Message{{Role: RoleUser, Content: "q"}}, []ToolDef{searchTool})
	if !errors.Is(err, ErrClaudeCodeHasNoTools) || !strings.Contains(err.Error(), "sully mcp") || ran {
		t.Errorf("err = %v, ran = %v", err, ran)
	}
	// So is a conversation that already holds tool results.
	_, err = c.Chat(context.Background(), []Message{{Role: RoleUser, Content: "q"}, {Role: RoleTool, Content: "x"}}, nil)
	if !errors.Is(err, ErrClaudeCodeHasNoTools) || ran {
		t.Errorf("err = %v, ran = %v", err, ran)
	}

	// Plain text with no tools is the same as Complete.
	c.Exec = func(_ context.Context, stdin []byte, _ string, args ...string) ([]byte, error) {
		return []byte("answer to: " + string(stdin)), nil
	}
	m, err := c.Chat(context.Background(), []Message{{Role: RoleSystem, Content: "sys"}, {Role: RoleUser, Content: "hello"}}, nil)
	if err != nil || m.Role != RoleAssistant || m.Content != "answer to: hello" {
		t.Errorf("m = %+v, err = %v", m, err)
	}
	if !strings.Contains(c.Where(), "Anthropic") {
		t.Errorf("Where = %q", c.Where())
	}
}

func TestClaudeNotInstalled(t *testing.T) {
	_, err := ClaudeCode{Path: "sully-test-no-such-program"}.Complete(context.Background(), "s", "i", "x")
	if err == nil || !strings.Contains(err.Error(), "isn't installed") {
		t.Errorf("err = %v", err)
	}
}

func TestNewPicksTheEngine(t *testing.T) {
	ollama, _ := config.FindPreset(config.PresetOllama)
	cfg := ollama.Engine
	cfg.Model = "qwen3.5:9b"
	e, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	a, ok := e.(API)
	if !ok || a.Preset != config.PresetOllama || a.BaseURL != "http://127.0.0.1:11434/v1" || !a.LocalOnly || a.Model != "qwen3.5:9b" || a.ContextTokens != 8192 {
		t.Errorf("engine = %#v", e)
	}
	if _, ok := e.(ModelLister); !ok {
		t.Errorf("an API engine lists models")
	}
	if _, ok := e.(ContextChecker); !ok {
		t.Errorf("an API engine checks the context size")
	}

	e, err = New(config.Engine{Preset: config.PresetClaudeCode, Model: "sonnet"})
	if c, ok := e.(ClaudeCode); err != nil || !ok || c.Model != "sonnet" {
		t.Errorf("engine = %#v, err = %v", e, err)
	}

	openai, _ := config.FindPreset(config.PresetOpenAI)
	e, err = New(openai.Engine)
	if a, ok := e.(API); err != nil || !ok || a.KeyEnv != "OPENAI_API_KEY" || a.APIKey != "" || a.LocalOnly {
		t.Errorf("engine = %#v, err = %v", e, err)
	}

	// Settings that break local-only never become an engine.
	bad := ollama.Engine
	bad.BaseURL = "https://api.example.com/v1"
	if _, err := New(bad); err == nil || !strings.Contains(err.Error(), "local_only") {
		t.Errorf("err = %v", err)
	}
	if _, err := New(config.Engine{Preset: config.PresetClaudeCode, LocalOnly: true}); err == nil {
		t.Errorf("claude-code with local-only on must be refused")
	}
	if _, err := New(config.Engine{Preset: "nope"}); err == nil {
		t.Errorf("an unknown preset must be refused")
	}
}

func ollamaServer(t *testing.T, ps string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/ps" {
			fmt.Fprint(w, ps)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestContextCheck(t *testing.T) {
	ps := func(name string, n int) string {
		return fmt.Sprintf(`{"models":[{"name":"other:latest","model":"other:latest","context_length":131072},{"name":%q,"model":%q,"size":6591830464,"context_length":%d}]}`, name, name, n)
	}
	cases := []struct {
		name      string
		ps        string
		model     string
		ctxTokens int
		known, ok bool
		tokens    int
		want, fix string
	}{
		{"Ollama's small default", ps("qwen3.5:9b", 4096), "qwen3.5:9b", 0, true, false, 4096, "too small", "OLLAMA_CONTEXT_LENGTH=16384"},
		{"big enough", ps("qwen3.5:9b", 32768), "qwen3.5:9b", 8192, true, true, 32768, "32768 tokens", ""},
		{"the :latest tag is the same model", ps("qwen3.6:latest", 16384), "qwen3.6", 0, true, true, 16384, "16384", ""},
		{"sully set to send more than fits", ps("qwen3.5:9b", 8192), "qwen3.5:9b", 16384, true, false, 8192, "engine.context_tokens", "sully config set engine.context_tokens 8192"},
		{"not loaded", `{"models":[]}`, "qwen3.5:9b", 0, false, true, 0, "not loaded", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := ollamaServer(t, tc.ps)
			a := API{Preset: config.PresetOllama, BaseURL: srv.URL + "/v1", Model: tc.model, ContextTokens: tc.ctxTokens, LocalOnly: true}
			rep := a.ContextCheck(context.Background())
			if rep.Known != tc.known || rep.OK != tc.ok || rep.Tokens != tc.tokens {
				t.Errorf("report = %+v", rep)
			}
			if !strings.Contains(rep.Message, tc.want) || !strings.Contains(rep.Fix, tc.fix) || (tc.fix == "") != (rep.Fix == "") {
				t.Errorf("message = %q, fix = %q", rep.Message, rep.Fix)
			}
		})
	}

	// Not Ollama: sully can't tell, and says so without calling it a problem.
	srv := ollamaServer(t, `{}`)
	lm := API{Preset: config.PresetLMStudio, BaseURL: srv.URL + "/v1", Model: "m", HTTP: noNetwork(t)}
	if rep := lm.ContextCheck(context.Background()); rep.Known || !rep.OK || !strings.Contains(rep.Message, "LM Studio") {
		t.Errorf("report = %+v", rep)
	}
	notOllama := httptest.NewServer(http.NotFoundHandler())
	defer notOllama.Close()
	custom := API{Preset: config.PresetCustom, BaseURL: notOllama.URL + "/v1", Model: "m"}
	if rep := custom.ContextCheck(context.Background()); rep.Known || !rep.OK {
		t.Errorf("report = %+v", rep)
	}
}
