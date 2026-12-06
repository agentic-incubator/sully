package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"unicode"
)

// No test may reach a real model server or start the real Claude Code program, whatever it forgets to
// set up. This runs before any test does: requests to a model server go through modelGuard, which lets
// them reach the made-up servers the tests start themselves and refuses every other address the way a
// computer does when nothing listens there; starting Claude Code fails.
func init() {
	modelHTTP = &http.Client{Transport: guard}
	claudeExec = func(context.Context, []byte, string, ...string) ([]byte, error) {
		return nil, errors.New("a test tried to start the real Claude Code program")
	}
}

// nowhereServer is an address on this computer where nothing listens.
const nowhereServer = "http://127.0.0.1:1/v1"

// modelGuard is the only way from these tests to a model server.
type modelGuard struct {
	mu      sync.Mutex
	allowed map[string]bool // host:port of the made-up servers
	refused []string        // every other address a test asked for
}

var guard = &modelGuard{allowed: map[string]bool{}}

func (g *modelGuard) RoundTrip(req *http.Request) (*http.Response, error) {
	g.mu.Lock()
	ok := g.allowed[req.URL.Host]
	if !ok {
		g.refused = append(g.refused, req.URL.Host)
	}
	g.mu.Unlock()
	if !ok {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused: these tests reach no model server but their own")}
	}
	return http.DefaultTransport.RoundTrip(req)
}

// askedElsewhere returns the addresses the tests asked for that are not theirs, and forgets them.
func (g *modelGuard) askedElsewhere() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := g.refused
	g.refused = nil
	return out
}

// models is a made-up model server on this computer. It lists models, makes vectors and plays a chat
// model that follows a script. It records everything it was sent, so a test can tell what left sully.
type models struct {
	t   *testing.T
	url string // the address for the settings; it ends in /v1

	mu           sync.Mutex
	names        []string                    // what GET /v1/models lists
	embedded     []string                    // every text sent to /v1/embeddings
	chats        []chatRequest               // every request to /v1/chat/completions
	raw          [][]byte                    // the same requests, byte for byte as they arrived
	script       func(chatRequest) reply     // the chat model; nil answers "I do not know."
	noEmbedModel bool                        // /v1/embeddings answers that the model is not installed
	embedQuotes  bool                        // /v1/embeddings fails, quoting the text it was sent in its error
	vector       func(text string) []float32 // nil = wordVector
}

// chatRequest is what a chat model is sent.
type chatRequest struct {
	Messages []chatMessage `json:"messages"`
	Tools    []struct {
		Function struct {
			Name string `json:"name"`
		} `json:"function"`
	} `json:"tools"`
}

type chatMessage struct {
	Role       string `json:"role"`
	Content    string `json:"content"`
	ToolCallID string `json:"tool_call_id"`
}

// offered lists the tools the model was offered.
func (r chatRequest) offered() []string {
	var names []string
	for _, t := range r.Tools {
		names = append(names, t.Function.Name)
	}
	return names
}

// results returns what the tools answered so far, in order.
func (r chatRequest) results() []string {
	var out []string
	for _, m := range r.Messages {
		if m.Role == "tool" {
			out = append(out, m.Content)
		}
	}
	return out
}

// question is what the person asked.
func (r chatRequest) question() string {
	for _, m := range r.Messages {
		if m.Role == "user" {
			return m.Content
		}
	}
	return ""
}

// reply is what the scripted model says: text, or the tools it wants called.
type reply struct {
	text  string
	calls []toolCall
}

type toolCall struct{ name, args string }

func say(text string) reply { return reply{text: text} }

func call(name, args string) reply { return reply{calls: []toolCall{{name, args}}} }

// newModels starts a made-up model server and lets the tests' requests reach it.
func newModels(t *testing.T) *models {
	t.Helper()
	m := &models{t: t, names: []string{"tiny-model", "tiny-embed:latest"}}
	srv := httptest.NewServer(http.HandlerFunc(m.serve))
	host := strings.TrimPrefix(srv.URL, "http://")
	guard.mu.Lock()
	guard.allowed[host] = true
	guard.mu.Unlock()
	t.Cleanup(func() {
		srv.Close()
		guard.mu.Lock()
		delete(guard.allowed, host)
		guard.mu.Unlock()
	})
	m.url = srv.URL + "/v1"
	return m
}

// quotingServer starts a model server that fails every request and says why by quoting what it was
// sent, as some real servers do. It returns its address for the settings, and a way to read everything
// it was sent. Nothing it answers may show up in what sully prints or writes.
func quotingServer(t *testing.T) (url string, got func() string) {
	t.Helper()
	var mu sync.Mutex
	var all strings.Builder
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		mu.Lock()
		all.Write(raw)
		mu.Unlock()
		rw.WriteHeader(http.StatusInternalServerError)
		fmt.Fprintf(rw, `{"error":{"message":%q}}`, "could not handle: "+string(raw))
	}))
	host := strings.TrimPrefix(srv.URL, "http://")
	guard.mu.Lock()
	guard.allowed[host] = true
	guard.mu.Unlock()
	t.Cleanup(func() {
		srv.Close()
		guard.mu.Lock()
		delete(guard.allowed, host)
		guard.mu.Unlock()
	})
	return srv.URL + "/v1", func() string {
		mu.Lock()
		defer mu.Unlock()
		return all.String()
	}
}

// settings is the part of a settings file that points sully's engine and its search model at this
// server.
func (m *models) settings() string {
	return "\n[engine]\npreset = \"ollama\"\nbase_url = \"" + m.url + "\"\nmodel = \"tiny-model\"\n" +
		"\n[embed]\nenabled = true\nbase_url = \"" + m.url + "\"\nmodel = \"tiny-embed\"\n"
}

func (m *models) serve(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/v1/models":
		m.mu.Lock()
		names := append([]string{}, m.names...)
		m.mu.Unlock()
		data := []map[string]string{}
		for _, name := range names {
			data = append(data, map[string]string{"id": name})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	case "/v1/embeddings":
		var req struct {
			Model string   `json:"model"`
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		m.mu.Lock()
		missing, quotes, vector := m.noEmbedModel, m.embedQuotes, m.vector
		m.embedded = append(m.embedded, req.Input...)
		m.mu.Unlock()
		if quotes && len(req.Input) > 0 {
			// A server that fails and says why by quoting its input, from the middle of it.
			text := req.Input[0]
			if at := strings.Index(text, bodySentinel); at >= 0 {
				text = text[at:]
			}
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"message": "could not handle the input: " + text}})
			return
		}
		if missing {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprintf(w, `{"error":{"message":"model %q not found, try pulling it first"}}`, req.Model)
			return
		}
		if vector == nil {
			vector = wordVector
		}
		data := []map[string]any{}
		for i, text := range req.Input {
			data = append(data, map[string]any{"index": i, "embedding": vector(text)})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	case "/v1/chat/completions":
		var req chatRequest
		raw, err := io.ReadAll(r.Body)
		if err != nil || json.Unmarshal(raw, &req) != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		m.mu.Lock()
		m.chats = append(m.chats, req)
		m.raw = append(m.raw, raw)
		script := m.script
		m.mu.Unlock()
		answer := say("I do not know.")
		if script != nil {
			answer = script(req)
		}
		msg := map[string]any{"role": "assistant", "content": answer.text}
		finish := "stop"
		if len(answer.calls) > 0 {
			finish = "tool_calls"
			var calls []any
			for i, c := range answer.calls {
				calls = append(calls, map[string]any{"id": fmt.Sprintf("call_%d_%s", i, c.name), "type": "function",
					"function": map[string]any{"name": c.name, "arguments": c.args}})
			}
			msg["tool_calls"] = calls
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": msg, "finish_reason": finish}}})
	default:
		http.NotFound(w, r) // /api/ps among them: this server is not Ollama
	}
}

// sent returns every text sully sent to be turned into a vector, and every chat request.
func (m *models) sent() (embedded []string, chats []chatRequest) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string{}, m.embedded...), append([]chatRequest{}, m.chats...)
}

// rawChats returns every chat request as it arrived: the keys of its JSON object, nothing read into it.
func (m *models) rawChats() []map[string]json.RawMessage {
	m.t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []map[string]json.RawMessage
	for _, raw := range m.raw {
		var keys map[string]json.RawMessage
		if err := json.Unmarshal(raw, &keys); err != nil {
			m.t.Fatalf("a chat request is not a JSON object: %v\n%s", err, raw)
		}
		out = append(out, keys)
	}
	return out
}

// everything returns all the text this server was ever sent, in one piece.
func (m *models) everything() string {
	embedded, chats := m.sent()
	var sb strings.Builder
	for _, text := range embedded {
		sb.WriteString(text + "\n")
	}
	for _, c := range chats {
		for _, msg := range c.Messages {
			sb.WriteString(msg.Content + "\n")
		}
	}
	return sb.String()
}

// wordVector is a vector a test can reason about: one number per bucket of words, so two texts that
// share words point the same way. The labels a model wants in front of a text are left out.
func wordVector(text string) []float32 {
	const size = 64
	v := make([]float32, size)
	words := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	for _, word := range words {
		switch word {
		case "search", "query", "document", "search_query", "search_document", "hello", "made", "up", "text":
			continue
		}
		h := fnv.New32a()
		_, _ = h.Write([]byte(word))
		v[h.Sum32()%size]++
	}
	v[0] += 0.01 // never all zeros
	return v
}
