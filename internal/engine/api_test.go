package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/agentic-incubator/sully/internal/config"
)

// fakeServer is a made-up OpenAI-compatible server. It records every request body it was sent.
type fakeServer struct {
	*httptest.Server
	mu     sync.Mutex
	bodies [][]byte
	auth   []string
}

func (f *fakeServer) lastBody(t *testing.T) []byte {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.bodies) == 0 {
		t.Fatal("the server was never called")
	}
	return f.bodies[len(f.bodies)-1]
}

// newFakeServer answers /v1/chat/completions with whatever handle returns, and /v1/models with two models.
func newFakeServer(t *testing.T, handle func(body []byte) (int, string)) *fakeServer {
	t.Helper()
	f := &fakeServer{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			fmt.Fprint(w, `{"data":[{"id":"tiny-model"},{"id":"models/other"}]}`)
		case "/v1/chat/completions":
			body, _ := io.ReadAll(r.Body)
			f.mu.Lock()
			f.bodies = append(f.bodies, body)
			f.auth = append(f.auth, r.Header.Get("Authorization"))
			f.mu.Unlock()
			code, out := handle(body)
			w.WriteHeader(code)
			fmt.Fprint(w, out)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func answer(content, finish string) string {
	b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{
		"message":       map[string]any{"role": "assistant", "content": content},
		"finish_reason": finish,
	}}})
	return string(b)
}

// noNetwork is an HTTP client that fails the test if anything tries to use it.
func noNetwork(t *testing.T) *http.Client {
	t.Helper()
	return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Errorf("a request was sent to %s: nothing may leave", r.URL)
		return nil, fmt.Errorf("no network in this test")
	})}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

var writingFields = map[string]bool{"model": true, "messages": true, "temperature": true, "stream": true}

func checkWritingBody(t *testing.T, body []byte) {
	t.Helper()
	var got map[string]json.RawMessage
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	for k := range got {
		if !writingFields[k] {
			t.Errorf("unexpected request field %q: the writer must only read and answer", k)
		}
	}
	for k := range writingFields {
		if _, ok := got[k]; !ok {
			t.Errorf("request field %q is missing", k)
		}
	}
	if string(got["stream"]) != "false" {
		t.Errorf("stream = %s, want false", got["stream"])
	}
	var msgs []map[string]json.RawMessage
	if err := json.Unmarshal(got["messages"], &msgs); err != nil {
		t.Fatal(err)
	}
	for i, m := range msgs {
		for k := range m {
			if k != "role" && k != "content" {
				t.Errorf("message %d has unexpected field %q", i, k)
			}
		}
	}
}

// The brief writer's request must never offer the model anything to call (willy's test, kept).
func TestAPIRequestHasNoTools(t *testing.T) {
	a := API{Model: "m"}
	body, err := a.Request("sys", "do it", "{}")
	if err != nil {
		t.Fatal(err)
	}
	checkWritingBody(t, body)

	// And what Complete really posts is that same body, byte for byte.
	srv := newFakeServer(t, func([]byte) (int, string) { return 200, answer("ok", "stop") })
	a.BaseURL = srv.URL + "/v1"
	if _, err := a.Complete(context.Background(), "sys", "do it", "{}"); err != nil {
		t.Fatal(err)
	}
	sent := srv.lastBody(t)
	checkWritingBody(t, sent)
	if string(sent) != string(body) {
		t.Errorf("Complete sent a different body than Request returns:\n sent %s\n want %s", sent, body)
	}
}

func TestCompleteWritesAndDropsThinking(t *testing.T) {
	srv := newFakeServer(t, func(body []byte) (int, string) {
		var req writeRequest
		if err := json.Unmarshal(body, &req); err != nil {
			t.Errorf("bad request: %v", err)
		}
		if req.Model != "tiny-model" || len(req.Messages) != 2 || req.Messages[0].Role != "system" || req.Messages[1].Role != "user" {
			t.Errorf("request = %+v", req)
		}
		if !strings.Contains(req.Messages[1].Content, "the mail text") {
			t.Errorf("the input is missing from the user message")
		}
		return 200, answer("<think>planning...</think>\n# Mail brief\n", "stop")
	})
	t.Setenv("SULLY_TEST_KEY", "made-up-key")
	a := API{BaseURL: srv.URL + "/v1", Model: "tiny-model", KeyEnv: "SULLY_TEST_KEY"}
	got, err := a.Complete(context.Background(), "be brief", "summarise", "the mail text")
	if err != nil || got != "# Mail brief" {
		t.Errorf("got %q, err %v", got, err)
	}
	if srv.auth[0] != "Bearer made-up-key" {
		t.Errorf("Authorization = %q: the key should come from the environment variable", srv.auth[0])
	}
	ids, err := a.Models(context.Background())
	if err != nil || strings.Join(ids, ",") != "tiny-model,other" {
		t.Errorf("models = %v, %v", ids, err)
	}
}

func TestAPIErrorsSayWhatToDo(t *testing.T) {
	cases := []struct {
		name string
		code int
		body string
		want string
	}{
		{"bad key", 401, `{"error":{"message":"bad key"}}`, "environment variable SULLY_TEST_KEY"},
		{"no such model", 404, `{"error":{"message":"model not found"}}`, "ollama pull m"},
		{"out of room", 200, answer("# half a bri", "length"), "ran out of room"},
		{"no choices", 200, `{"choices":[]}`, "no answer"},
		{"server error", 500, `boom`, "HTTP 500"},
		{"too long", 400, `{"error":{"message":"this model's maximum context length is 4096 tokens"}}`, "longer than the model takes"},
		{"error object", 200, `{"error":{"message":"overloaded"}}`, "busy"},
		{"error text", 200, `{"error":"model is loading"}`, "still loading the model"},
		{"not json", 200, `<html>hello</html>`, "right address"},
	}
	t.Setenv("SULLY_TEST_KEY", "made-up-secret-value")
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := newFakeServer(t, func([]byte) (int, string) { return tc.code, tc.body })
			a := API{Preset: config.PresetOllama, BaseURL: srv.URL + "/v1", Model: "m", KeyEnv: "SULLY_TEST_KEY"}
			_, err := a.Complete(context.Background(), "s", "i", "x")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want it to mention %q", err, tc.want)
			}
			if cut := errors.Is(err, ErrCutOff); cut != (tc.name == "out of room") {
				t.Errorf("errors.Is(err, ErrCutOff) = %v for %q", cut, tc.name)
			}
			if err != nil && strings.Contains(err.Error(), "made-up-secret-value") {
				t.Errorf("the API key leaked into an error: %v", err)
			}
		})
	}
}

func TestServerNotRunningIsSaidPlainly(t *testing.T) {
	// A port on this computer where nothing listens: the server was closed before the call.
	srv := httptest.NewServer(http.NotFoundHandler())
	addr := srv.URL
	srv.Close()
	_, err := API{Preset: config.PresetLMStudio, BaseURL: addr + "/v1", Model: "m"}.Complete(context.Background(), "s", "i", "x")
	if err == nil || !strings.Contains(err.Error(), "is LM Studio running?") {
		t.Errorf("err = %v", err)
	}
}

func TestNoModelChosen(t *testing.T) {
	_, err := API{BaseURL: "http://127.0.0.1:11434/v1", HTTP: noNetwork(t)}.Complete(context.Background(), "s", "i", "x")
	if err == nil || !strings.Contains(err.Error(), "sully engine use") {
		t.Errorf("err = %v", err)
	}
}

// With local-only on, a server that is not this computer is refused before any connection is opened.
func TestLocalOnlyRefusesBeforeAnyRequest(t *testing.T) {
	for _, addr := range []string{"https://api.example.com/v1", "http://192.168.1.20:1234/v1", "https://localhost.example.com/v1"} {
		a := API{BaseURL: addr, Model: "m", LocalOnly: true, HTTP: noNetwork(t)}
		if _, err := a.Complete(context.Background(), "s", "i", "private mail text"); err == nil || !strings.Contains(err.Error(), "local-only is on") {
			t.Errorf("Complete to %s: err = %v", addr, err)
		}
		if _, err := a.Models(context.Background()); err == nil || !strings.Contains(err.Error(), "local-only is on") {
			t.Errorf("Models at %s: err = %v", addr, err)
		}
	}
}

// A server on this computer must not be able to bounce the request, mail text included, somewhere else.
func TestLocalOnlyRefusesRedirectsAway(t *testing.T) {
	for _, custom := range []bool{false, true} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://elsewhere.example.com/v1/chat/completions", http.StatusTemporaryRedirect)
		}))
		a := API{BaseURL: srv.URL + "/v1", Model: "m", LocalOnly: true}
		if custom {
			a.HTTP = &http.Client{Transport: &http.Transport{DialContext: loopbackDialer.DialContext}}
		}
		_, err := a.Complete(context.Background(), "s", "i", "private mail text")
		srv.Close()
		if err == nil || !strings.Contains(err.Error(), "not this computer") {
			t.Errorf("custom client %v: err = %v", custom, err)
		}
	}
}

func TestLoopbackClientOnlyDialsThisComputer(t *testing.T) {
	cases := map[string]bool{
		"127.0.0.1:11434":   true,
		"[::1]:11434":       true,
		"203.0.113.7:443":   false,
		"192.168.1.20:1234": false,
		"not-an-address":    false,
	}
	for addr, want := range cases {
		if err := loopbackOnly("tcp", addr, nil); (err == nil) != want {
			t.Errorf("loopbackOnly(%s) = %v, want allowed %v", addr, err, want)
		}
	}
}

// The rule and its cases live in config (TestIsLoopbackAddress there); this name is the same rule.
func TestIsLoopbackAddress(t *testing.T) {
	for addr, want := range map[string]bool{"127.0.0.1:11434": true, "[::1]:11434": true, "203.0.113.7:443": false, "localhost:11434": false} {
		if got := IsLoopbackAddress(addr); got != want {
			t.Errorf("IsLoopbackAddress(%q) = %v, want %v", addr, got, want)
		}
	}
}

func TestPlainHTTPAcrossTheInternetIsRefused(t *testing.T) {
	a := API{BaseURL: "http://models.example.com/v1", Model: "m", HTTP: noNetwork(t)}
	if _, err := a.Complete(context.Background(), "s", "i", "x"); err == nil || !strings.Contains(err.Error(), "unencrypted") {
		t.Errorf("err = %v", err)
	}
}

func TestCloudKeyComesFromTheEnvironmentAtCallTime(t *testing.T) {
	a := API{Preset: config.PresetOpenAI, BaseURL: "https://api.example.com/v1", Model: "m", KeyEnv: "SULLY_TEST_KEY", HTTP: noNetwork(t)}
	t.Setenv("SULLY_TEST_KEY", "")
	if _, err := a.Complete(context.Background(), "s", "i", "x"); err == nil || !strings.Contains(err.Error(), "SULLY_TEST_KEY") {
		t.Errorf("a missing key should name the variable and send nothing: %v", err)
	}

	// The same engine value picks up a key set later: it is read when the request is made.
	var auth string
	a.HTTP = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		auth = r.Header.Get("Authorization")
		return &http.Response{StatusCode: 200, Status: "200 OK", Header: http.Header{}, Body: io.NopCloser(strings.NewReader(answer("ok", "stop")))}, nil
	})}
	t.Setenv("SULLY_TEST_KEY", "made-up-later-key")
	if _, err := a.Complete(context.Background(), "s", "i", "x"); err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer made-up-later-key" {
		t.Errorf("Authorization = %q", auth)
	}
}

func TestWhere(t *testing.T) {
	cases := []struct {
		a    API
		want string
	}{
		{API{Preset: config.PresetOllama, BaseURL: "http://127.0.0.1:11434/v1"}, "Ollama on this computer"},
		{API{Preset: config.PresetLMStudio, BaseURL: "http://localhost:1234/v1"}, "LM Studio on this computer"},
		{API{Preset: config.PresetLlamaCpp, BaseURL: "http://127.0.0.1:9931/v1"}, "llama.cpp on this computer"},
		{API{Preset: config.PresetOpenAI, BaseURL: "https://api.openai.com/v1"}, "OpenAI's servers"},
		{API{Preset: config.PresetXAI, BaseURL: "https://api.x.ai/v1"}, "xAI's servers"},
		{API{Preset: config.PresetCustom, BaseURL: "http://127.0.0.1:8000/v1"}, "a model server on this computer (http://127.0.0.1:8000/v1)"},
		{API{Preset: config.PresetOllama, BaseURL: "http://192.168.1.20:11434/v1"}, "Ollama on another computer on your network (192.168.1.20:11434)"},
		{API{Preset: config.PresetCustom, BaseURL: "https://models.example.com/v1"}, "models.example.com, over the internet"},
	}
	for _, tc := range cases {
		if got := tc.a.Where(); got != tc.want {
			t.Errorf("Where() = %q, want %q", got, tc.want)
		}
	}
}

func TestStripThinking(t *testing.T) {
	cases := map[string]string{
		"plain":                                 "plain",
		"<think>a\nb</think>\n\nanswer":         "answer",
		"reasoning cut short</think>the answer": "the answer",
		"<think>one</think>x<think>two</think>": "x",
		"  spaced  ":                            "spaced",
	}
	for in, want := range cases {
		if got := StripThinking(in); got != want {
			t.Errorf("StripThinking(%q) = %q, want %q", in, got, want)
		}
	}
}

// An answer held to a JSON shape is still plain writing: the body adds the shape, and on Ollama the
// request to skip thinking, and nothing that could hand the model a tool.
func TestJSONRequestHasNoTools(t *testing.T) {
	schema := json.RawMessage(`{"type":"object"}`)
	for _, preset := range []string{"ollama", "openai"} {
		srv := newFakeServer(t, func([]byte) (int, string) { return 200, answer(`<think>x</think>{"a":1}`, "stop") })
		a := API{Preset: preset, BaseURL: srv.URL + "/v1", Model: "m"}
		got, err := a.CompleteJSON(context.Background(), "sys", "do it", "{}", schema)
		if err != nil || got != `{"a":1}` {
			t.Fatalf("%s: got %q, err %v", preset, got, err)
		}
		var body map[string]json.RawMessage
		if err := json.Unmarshal(srv.lastBody(t), &body); err != nil {
			t.Fatal(err)
		}
		allowed := map[string]bool{"model": true, "messages": true, "temperature": true, "stream": true, "response_format": true, "reasoning_effort": true, "max_tokens": true}
		for k := range body {
			if !allowed[k] {
				t.Errorf("%s: unexpected request field %q", preset, k)
			}
		}
		if want := `{"type":"json_schema","json_schema":{"name":"answer","strict":true,"schema":{"type":"object"}}}`; string(body["response_format"]) != want {
			t.Errorf("%s: response_format = %s", preset, body["response_format"])
		}
		_, thinks := body["reasoning_effort"]
		if want := preset == "ollama"; thinks != want || (want && string(body["reasoning_effort"]) != `"none"`) {
			t.Errorf("%s: reasoning_effort = %s, sent %v, want sent %v", preset, body["reasoning_effort"], thinks, want)
		}
	}
}

func TestGemma4Writes(t *testing.T) {
	// tuning is the only thing a writing request may carry beside model, messages, temperature and stream.
	tuning := map[string]bool{"top_p": true, "top_k": true, "max_tokens": true, "reasoning_effort": true, "chat_template_kwargs": true}
	for _, c := range []struct {
		preset, model string
		want          map[string]string
	}{
		{"ollama", "gemma4:26b-mlx", map[string]string{"temperature": "1", "top_p": "0.95", "top_k": "64", "max_tokens": "16384", "reasoning_effort": `"none"`}},
		{"llamacpp", "gemma-4-31B-it-UD-Q4_K_XL", map[string]string{"temperature": "1", "top_p": "0.95", "top_k": "64", "max_tokens": "16384", "chat_template_kwargs": `{"enable_thinking":false}`}},
		{"lmstudio", "google/gemma-4-12b", map[string]string{"temperature": "1", "top_p": "0.95", "top_k": "64", "max_tokens": "16384"}},
		{"ollama", "qwen4-128k", map[string]string{"temperature": "0.3", "max_tokens": "65536"}},
		{"openai", "gemma4-hosted", map[string]string{"temperature": "0.3"}},
	} {
		// A Gemma 4 answer is written without thinking, so its cap is the smaller one.
		body, err := API{Preset: c.preset, Model: c.model}.Request("sys", "do it", "{}")
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]json.RawMessage
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatal(err)
		}
		for k, v := range got {
			if !writingFields[k] && !tuning[k] {
				t.Errorf("%s %s: unexpected request field %q", c.preset, c.model, k)
			}
			if tuning[k] && c.want[k] == "" {
				t.Errorf("%s %s: %s = %s, want it left out", c.preset, c.model, k, v)
			}
		}
		for k, want := range c.want {
			if string(got[k]) != want {
				t.Errorf("%s %s: %s = %s, want %s", c.preset, c.model, k, got[k], want)
			}
		}
	}
}
