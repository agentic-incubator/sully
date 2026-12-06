package embed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"math"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/agentic-incubator/sully/internal/config"
)

// fakeServer is a made-up embeddings server. It answers the OpenAI way and remembers, in memory only,
// what it was sent.
type fakeServer struct {
	*httptest.Server
	mu       sync.Mutex
	requests [][]string // the input of each request
	auth     []string
	dims     int
	shuffle  bool                             // return data out of order, with the right index
	fail     func(inputs []string) (int, any) // non-nil: answer with this status and body when status != 0
}

func newFakeServer(t *testing.T, dims int) *fakeServer {
	t.Helper()
	f := &fakeServer{dims: dims}
	f.Server = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeServer) handle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.URL.Path != "/v1/embeddings" {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`404 page not found`))
		return
	}
	var req embedRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	f.requests = append(f.requests, req.Input)
	f.auth = append(f.auth, r.Header.Get("Authorization"))
	fail := f.fail
	f.mu.Unlock()
	if fail != nil {
		if status, body := fail(req.Input); status != 0 {
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(body)
			return
		}
	}
	type item struct {
		Object    string    `json:"object"`
		Embedding []float32 `json:"embedding"`
		Index     int       `json:"index"`
	}
	data := make([]item, len(req.Input))
	for i, text := range req.Input {
		data[i] = item{Object: "embedding", Embedding: fakeVector(text, f.dims), Index: i}
	}
	if f.shuffle {
		for i, j := 0, len(data)-1; i < j; i, j = i+1, j-1 {
			data[i], data[j] = data[j], data[i]
		}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": data, "model": req.Model})
}

func (f *fakeServer) seen() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][]string(nil), f.requests...)
}

// fakeVector is a unit vector that depends only on the text, so the same text always embeds the same way.
func fakeVector(text string, dims int) []float32 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(text))
	rng := rand.New(rand.NewPCG(h.Sum64(), 7)) //nolint:gosec // seeded on purpose: the same text must always give the same made-up vector
	v := make([]float32, dims)
	var sum float64
	for i := range v {
		v[i] = float32(rng.NormFloat64())
		sum += float64(v[i]) * float64(v[i])
	}
	for i := range v {
		v[i] /= float32(math.Sqrt(sum))
	}
	return v
}

func TestEmbedBatchesAndKeepsOrder(t *testing.T) {
	srv := newFakeServer(t, 16)
	srv.shuffle = true
	c := &Client{BaseURL: srv.URL + "/v1/", Model: "nomic-embed-text", APIKey: "made-up-key"}
	texts := make([]string, 150)
	for i := range texts {
		texts[i] = fmt.Sprintf("made-up text %d", i)
	}
	got, err := c.Embed(context.Background(), texts)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(texts) {
		t.Fatalf("got %d vectors for %d texts", len(got), len(texts))
	}
	for i, text := range texts {
		want := fakeVector(text, 16)
		for j := range want {
			if got[i][j] != want[j] {
				t.Fatalf("vector %d is not the one for its text: the order was lost", i)
			}
		}
	}
	reqs := srv.seen()
	if len(reqs) != 3 || len(reqs[0]) != 64 || len(reqs[1]) != 64 || len(reqs[2]) != 22 {
		t.Errorf("150 texts should go out as requests of 64, 64 and 22; got %d requests", len(reqs))
	}
	if srv.auth[0] != "Bearer made-up-key" {
		t.Errorf("Authorization = %q", srv.auth[0])
	}
}

func TestEmbedNothingSendsNothing(t *testing.T) {
	srv := newFakeServer(t, 4)
	c := &Client{BaseURL: srv.URL + "/v1", Model: "m"}
	got, err := c.Embed(context.Background(), nil)
	if err != nil || got != nil || len(srv.seen()) != 0 {
		t.Fatalf("Embed(nil) = %v, %v with %d requests", got, err, len(srv.seen()))
	}
}

func TestEmbedTruncatesToDims(t *testing.T) {
	srv := newFakeServer(t, 32)
	c := &Client{BaseURL: srv.URL + "/v1", Model: "nomic-embed-text", Dims: 8}
	got, err := c.Embed(context.Background(), []string{"alpha", "beta"})
	if err != nil {
		t.Fatal(err)
	}
	for i, v := range got {
		if len(v) != 8 {
			t.Fatalf("vector %d has %d numbers, want 8", i, len(v))
		}
		var sum float64
		for _, x := range v {
			sum += float64(x) * float64(x)
		}
		if math.Abs(sum-1) > 1e-5 {
			t.Errorf("vector %d has length %.6f after truncation, want 1", i, math.Sqrt(sum))
		}
		// Same direction as the first 8 numbers of the full vector.
		full := fakeVector([]string{"alpha", "beta"}[i], 32)
		ratio := v[0] / full[0]
		for j := range v {
			if math.Abs(float64(v[j]-full[j]*ratio)) > 1e-5 {
				t.Fatalf("vector %d is not the start of the full vector", i)
			}
		}
	}

	c.Dims = 64
	_, err = c.Embed(context.Background(), []string{"alpha"})
	if err == nil || !strings.Contains(err.Error(), "32 numbers") {
		t.Errorf("asking for more numbers than the model gives should say so, got %v", err)
	}
}

func TestEmbedErrorsSayWhatToDo(t *testing.T) {
	ctx := context.Background()
	t.Run("server not running", func(t *testing.T) {
		srv := newFakeServer(t, 4)
		url := srv.URL + "/v1"
		srv.Close()
		_, err := (&Client{BaseURL: url, Model: "nomic-embed-text"}).Embed(ctx, []string{"x"})
		if !errors.Is(err, ErrServerDown) {
			t.Fatalf("want ErrServerDown, got %v", err)
		}
		for _, want := range []string{"ollama serve", "LM Studio", url} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q does not mention %q", err, want)
			}
		}
	})
	t.Run("model missing", func(t *testing.T) {
		srv := newFakeServer(t, 4)
		srv.fail = func([]string) (int, any) {
			return http.StatusNotFound, map[string]any{"error": map[string]any{
				"message": `model "nomic-embed-text" not found, try pulling it first`, "type": "api_error"}}
		}
		_, err := (&Client{BaseURL: srv.URL + "/v1", Model: "nomic-embed-text"}).Embed(ctx, []string{"x"})
		if !errors.Is(err, ErrModelMissing) {
			t.Fatalf("want ErrModelMissing, got %v", err)
		}
		if !strings.Contains(err.Error(), "ollama pull nomic-embed-text") {
			t.Errorf("error %q does not say how to get the model", err)
		}
	})
	t.Run("model missing, plain string error", func(t *testing.T) {
		srv := newFakeServer(t, 4)
		srv.fail = func([]string) (int, any) {
			return http.StatusNotFound, map[string]any{"error": `model "bge-m3" not found`}
		}
		_, err := (&Client{BaseURL: srv.URL + "/v1", Model: "bge-m3"}).Embed(ctx, []string{"x"})
		if !errors.Is(err, ErrModelMissing) {
			t.Fatalf("want ErrModelMissing, got %v", err)
		}
	})
	t.Run("address without /v1", func(t *testing.T) {
		srv := newFakeServer(t, 4)
		_, err := (&Client{BaseURL: srv.URL, Model: "m"}).Embed(ctx, []string{"x"})
		if err == nil || !strings.Contains(err.Error(), "/v1") {
			t.Fatalf("a wrong path should point at /v1, got %v", err)
		}
		if errors.Is(err, ErrModelMissing) || errors.Is(err, ErrServerDown) {
			t.Errorf("a wrong path is neither a missing model nor a stopped server: %v", err)
		}
	})
	t.Run("a server that does not offer embeddings", func(t *testing.T) {
		srv := newFakeServer(t, 4)
		srv.fail = func([]string) (int, any) {
			return http.StatusNotImplemented, map[string]any{"error": map[string]any{"message": "This server does not support embeddings."}}
		}
		_, err := (&Client{BaseURL: srv.URL + "/v1", Model: "m"}).Embed(ctx, []string{"x"})
		if err == nil || !strings.Contains(err.Error(), "--embeddings") || !strings.Contains(err.Error(), "HTTP 501") {
			t.Fatalf("the error should say how to turn embeddings on, got %v", err)
		}
	})
	t.Run("wrong count", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"data":[{"embedding":[1,0],"index":0}]}`))
		}))
		defer srv.Close()
		_, err := (&Client{BaseURL: srv.URL + "/v1", Model: "m"}).Embed(ctx, []string{"a", "b"})
		if err == nil || !strings.Contains(err.Error(), "1 vectors for 2 texts") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("not JSON", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`<html>hello</html>`))
		}))
		defer srv.Close()
		_, err := (&Client{BaseURL: srv.URL + "/v1", Model: "m"}).Embed(ctx, []string{"a"})
		if err == nil || !strings.Contains(err.Error(), "could not read") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("nothing set", func(t *testing.T) {
		for _, c := range []*Client{{Model: "m"}, {BaseURL: "http://localhost:11434/v1"}, {BaseURL: "localhost:11434", Model: "m"}, {BaseURL: "ftp://localhost/v1", Model: "m"}} {
			if _, err := c.Embed(ctx, []string{"a"}); err == nil {
				t.Errorf("Client%+v should be refused", *c)
			}
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		srv := newFakeServer(t, 4)
		cctx, cancel := context.WithCancel(ctx)
		cancel()
		_, err := (&Client{BaseURL: srv.URL + "/v1", Model: "m"}).Embed(cctx, []string{"a"})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("want context.Canceled, got %v", err)
		}
	})
}

func TestIsLoopback(t *testing.T) {
	tests := []struct {
		url  string
		want bool
	}{
		{"http://localhost:11434/v1", true},
		{"http://LOCALHOST:1234/v1", true},
		{"http://127.0.0.1:11434/v1", true},
		{"http://127.8.9.10/v1", true},
		{"http://[::1]:9931/v1", true},
		{"https://localhost/v1", true},
		{"http://localhost.example.com/v1", false},
		{"http://127.0.0.1@remote.example/v1", false},
		{"http://127.0.0.1.example.org/v1", false},
		{"http://0.0.0.0:11434/v1", false},
		{"http://192.168.1.20:11434/v1", false},
		{"http://10.0.0.5/v1", false},
		{"http://[2001:db8::1]/v1", false},
		{"http://embeddings.example.com/v1", false},
		{"http:///v1", false},
		{"", false},
		{"localhost:11434", false},
		{"://bad", false},
	}
	for _, tt := range tests {
		if got := IsLoopback(tt.url); got != tt.want {
			t.Errorf("IsLoopback(%q) = %v, want %v", tt.url, got, tt.want)
		}
		// The settings check and the chat engine ask config; all three must give one answer.
		if got := config.IsLocalURL(tt.url); got != tt.want {
			t.Errorf("config.IsLocalURL(%q) = %v, want %v", tt.url, got, tt.want)
		}
	}
	// An address typed with spaces around it is still the same address.
	if !IsLoopback("  http://localhost:11434/v1\n") {
		t.Error("spaces around a local address must not make it look remote")
	}
}

// With local-only on, mail text must not leave the computer (AGENTS.md: never weaken local-only). The
// transport below counts every connection attempt and would lead any host name to a stand-in server,
// so the test notices a single attempt without touching the network.
func TestLocalOnlyNeverLeavesTheComputer(t *testing.T) {
	ctx := context.Background()
	remote := newFakeServer(t, 8) // stands in for a computer somewhere else
	var dials atomic.Int64
	var dialed sync.Map
	transport := &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		dials.Add(1)
		dialed.Store(addr, true)
		return (&net.Dialer{}).DialContext(ctx, network, remote.Listener.Addr().String())
	}}
	defer transport.CloseIdleConnections()
	hc := &http.Client{Transport: transport}

	remoteURLs := []string{
		"http://embeddings.example.com/v1",
		"https://api.example.org/v1",
		"http://localhost.example.com/v1",
		"http://127.0.0.1@remote.example/v1",
		"http://192.168.1.20:11434/v1",
		"http://10.0.0.5:1234/v1",
		"http://[2001:db8::1]:11434/v1",
		"http://0.0.0.0:11434/v1",
	}
	for _, u := range remoteURLs {
		c := &Client{BaseURL: u, Model: "nomic-embed-text", HTTP: hc, LocalOnly: true}
		if _, err := c.Embed(ctx, []string{"made-up mail text"}); !errors.Is(err, ErrNotLocal) {
			t.Errorf("Embed to %s with local-only on: want ErrNotLocal, got %v", u, err)
		}
		if _, _, err := c.EmbedQuery(ctx, "made-up question"); !errors.Is(err, ErrNotLocal) {
			t.Errorf("EmbedQuery to %s with local-only on: want ErrNotLocal, got %v", u, err)
		}
	}
	if n := dials.Load(); n != 0 {
		t.Fatalf("local-only is on, yet %d connections were attempted", n)
	}
	if n := len(remote.seen()); n != 0 {
		t.Fatalf("local-only is on, yet the remote server received %d requests", n)
	}

	// The check above only means something if this transport does see connections. Same client, same
	// address, local-only off: one attempt, one request.
	c := &Client{BaseURL: remoteURLs[0], Model: "nomic-embed-text", HTTP: hc}
	if _, err := c.Embed(ctx, []string{"made-up mail text"}); err != nil {
		t.Fatalf("with local-only off the stand-in should answer: %v", err)
	}
	if dials.Load() != 1 || len(remote.seen()) != 1 {
		t.Fatalf("control: want 1 connection and 1 request, got %d and %d", dials.Load(), len(remote.seen()))
	}

	// A server on this computer is fine with local-only on.
	local := newFakeServer(t, 8)
	c = &Client{BaseURL: local.URL + "/v1", Model: "nomic-embed-text", LocalOnly: true}
	if _, err := c.Embed(ctx, []string{"made-up mail text"}); err != nil {
		t.Fatalf("a server on this computer should be allowed: %v", err)
	}
	if len(local.seen()) != 1 {
		t.Fatalf("the local server received %d requests, want 1", len(local.seen()))
	}
}

// A server on this computer must not be able to hand the text on to another one.
func TestLocalOnlyRefusesRedirectAway(t *testing.T) {
	remote := newFakeServer(t, 8)
	before := len(remote.seen())
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://embeddings.example.com/v1/embeddings", http.StatusTemporaryRedirect)
	}))
	defer redirector.Close()
	var away atomic.Int64
	transport := &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		if strings.HasPrefix(addr, "embeddings.example.com") {
			away.Add(1)
			addr = remote.Listener.Addr().String()
		}
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}}
	defer transport.CloseIdleConnections()
	hc := &http.Client{Transport: transport}

	c := &Client{BaseURL: redirector.URL + "/v1", Model: "m", HTTP: hc, LocalOnly: true}
	_, err := c.Embed(context.Background(), []string{"made-up mail text"})
	if !errors.Is(err, ErrNotLocal) {
		t.Fatalf("want ErrNotLocal for a redirect to another computer, got %v", err)
	}
	if away.Load() != 0 || len(remote.seen()) != before {
		t.Fatalf("the redirect was followed: %d connections, %d requests", away.Load(), len(remote.seen())-before)
	}
	if hc.CheckRedirect != nil {
		t.Error("the caller's own http.Client was changed")
	}

	// Control: with local-only off the same redirect is followed, so the test can see one.
	c.LocalOnly = false
	if _, err := c.Embed(context.Background(), []string{"made-up mail text"}); err != nil {
		t.Fatalf("control: %v", err)
	}
	if away.Load() != 1 || len(remote.seen()) != before+1 {
		t.Fatalf("control: want the redirect followed once, got %d connections", away.Load())
	}
}

// The default local-only transport refuses, at the moment of connecting, anything that is not this
// computer. 192.0.2.1 is a documentation address (RFC 5737); the refusal comes before any packet.
func TestLoopbackTransportRefusesOtherComputers(t *testing.T) {
	ctx := context.Background()
	for _, addr := range []string{"192.0.2.1:80", "[2001:db8::1]:443", "10.0.0.5:11434"} {
		conn, err := loopbackTransport.DialContext(ctx, "tcp", addr)
		if conn != nil {
			_ = conn.Close()
		}
		if !errors.Is(err, ErrNotLocal) {
			t.Errorf("dial %s: want ErrNotLocal, got %v", addr, err)
		}
	}
	local := newFakeServer(t, 4)
	conn, err := loopbackTransport.DialContext(ctx, "tcp", local.Listener.Addr().String())
	if err != nil {
		t.Fatalf("dial this computer: %v", err)
	}
	_ = conn.Close()
	if loopbackTransport.Proxy != nil {
		t.Error("the local-only transport must not use a proxy")
	}
}

func TestPrefixes(t *testing.T) {
	tests := []struct {
		model, scheme, doc, query string
	}{
		{"nomic-embed-text", "nomic", "search_document: Lease renewal\n\nPlease sign by Friday.", "search_query: lease"},
		{"nomic-embed-text:v1.5", "nomic", "search_document: Lease renewal\n\nPlease sign by Friday.", "search_query: lease"},
		{"text-embedding-nomic-embed-text-v1.5", "nomic", "search_document: Lease renewal\n\nPlease sign by Friday.", "search_query: lease"},
		{"nomic-embed-text-v2-moe", "nomic", "search_document: Lease renewal\n\nPlease sign by Friday.", "search_query: lease"},
		{"embeddinggemma", "embeddinggemma", "title: Lease renewal | text: Please sign by Friday.", "task: search result | query: lease"},
		{"embeddinggemma:300m-qat-q8_0", "embeddinggemma", "title: Lease renewal | text: Please sign by Friday.", "task: search result | query: lease"},
		{"embeddinggemma-2:270m-q8_0-text", "none", "Lease renewal\n\nPlease sign by Friday.", "lease"},
		{"qwen3-embedding:0.6b", "qwen3", "Lease renewal\n\nPlease sign by Friday.", "Instruct: Given a search query, retrieve the emails that answer it\nQuery:lease"},
		{"mxbai-embed-large", "mxbai", "Lease renewal\n\nPlease sign by Friday.", "Represent this sentence for searching relevant passages: lease"},
		{"bge-m3", "none", "Lease renewal\n\nPlease sign by Friday.", "lease"},
		{"", "none", "Lease renewal\n\nPlease sign by Friday.", "lease"},
	}
	for _, tt := range tests {
		if got := PrefixScheme(tt.model); got != tt.scheme {
			t.Errorf("PrefixScheme(%q) = %q, want %q", tt.model, got, tt.scheme)
		}
		if got := DocumentText(tt.model, " Lease renewal ", "Please sign by Friday.\n"); got != tt.doc {
			t.Errorf("DocumentText(%q) = %q, want %q", tt.model, got, tt.doc)
		}
		if got := QueryText(tt.model, " lease "); got != tt.query {
			t.Errorf("QueryText(%q) = %q, want %q", tt.model, got, tt.query)
		}
	}
	// A message whose body is not downloaded is embedded from its subject alone.
	if got := DocumentText("nomic-embed-text", "Lease renewal", ""); got != "search_document: Lease renewal" {
		t.Errorf("subject only = %q", got)
	}
	if got := DocumentText("embeddinggemma", "Lease renewal", ""); got != "title: Lease renewal | text: Lease renewal" {
		t.Errorf("subject only = %q", got)
	}
	if got := DocumentText("embeddinggemma", "", "Hello"); got != "title: none | text: Hello" {
		t.Errorf("no subject = %q", got)
	}
	if got := DocumentText("bge-m3", "", "Hello"); got != "Hello" {
		t.Errorf("no subject = %q", got)
	}
}

// An error from the embedding server ends up in a log. It must hold the HTTP status and sully's own
// fixed words, and never a word of what the server answered or of the text that was sent: a server may
// repeat its input, in whole, in part, or changed, and the input is mail.
func TestEmbedErrorsNeverCarryTheReplyOrTheText(t *testing.T) {
	ctx := context.Background()
	const sent = "The heron lands on the frozen pond at midnight."
	const reply = "canary-7f3a"
	echo := func(in []string) string { return reply + " " + strings.ToUpper(in[0]) + " " + in[0] }
	shapes := map[string]func(in []string) any{
		"an error object": func(in []string) any {
			return map[string]any{"error": map[string]any{"message": "input too long: " + echo(in)}}
		},
		"an error string":   func(in []string) any { return map[string]any{"error": echo(in)} },
		"some other object": func(in []string) any { return map[string]any{"detail": echo(in), "input": in} },
		"a bare string":     func(in []string) any { return echo(in) },
		"a short reply":     func([]string) any { return map[string]any{"error": reply} }, // too short to be told from the text by comparing
	}
	statuses := []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusRequestEntityTooLarge,
		http.StatusUnprocessableEntity, http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusNotImplemented, http.StatusServiceUnavailable}
	check := func(t *testing.T, err error, wantStatus int) {
		t.Helper()
		if err == nil {
			t.Fatal("want an error")
		}
		msg := err.Error()
		for _, leak := range []string{reply, "heron", "HERON", "frozen pond", "midnight"} {
			if strings.Contains(msg, leak) {
				t.Errorf("the error carries %q: %v", leak, err)
			}
		}
		if wantStatus != 0 && !strings.Contains(msg, fmt.Sprintf("HTTP %d", wantStatus)) {
			t.Errorf("the error does not give the status %d: %v", wantStatus, err)
		}
	}
	for name, shape := range shapes {
		for _, status := range statuses {
			t.Run(fmt.Sprintf("%s, %d", name, status), func(t *testing.T) {
				srv := newFakeServer(t, 4)
				srv.fail = func(in []string) (int, any) { return status, shape(in) }
				c := &Client{BaseURL: srv.URL + "/v1", Model: "m"}
				_, err := c.Embed(ctx, []string{sent})
				check(t, err, status)
				_, _, err = c.EmbedQuery(ctx, sent)
				check(t, err, status)
			})
		}
	}
	t.Run("an answer that is not JSON", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			_, _ = w.Write(append([]byte(reply+" "), body...))
		}))
		defer srv.Close()
		_, err := (&Client{BaseURL: srv.URL + "/v1", Model: "m"}).Embed(ctx, []string{sent})
		check(t, err, 0)
	})
	t.Run("an answer with the wrong shape", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{}, "note": reply + " " + sent})
		}))
		defer srv.Close()
		_, err := (&Client{BaseURL: srv.URL + "/v1", Model: "m"}).Embed(ctx, []string{sent})
		check(t, err, 0)
	})
}
