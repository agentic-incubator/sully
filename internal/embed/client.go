// Package embed turns mail text into vectors and searches them.
//
// A vector ("embedding") is a list of numbers a small model makes from a piece of text. Texts that mean
// similar things get similar numbers, which is how sully finds mail by topic and not only by exact words.
// The model runs behind an OpenAI-compatible address (Ollama, LM Studio, llama.cpp). sully keeps each
// vector as one byte per number and never keeps the text it was made from.
package embed

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"

	"github.com/agentic-incubator/sully/internal/config"
)

// Errors callers can test for with errors.Is.
var (
	// ErrNotLocal means local-only is on and the address is not on this computer. Nothing was sent.
	ErrNotLocal = errors.New("local-only is on and the embedding address is not on this computer")
	// ErrServerDown means nothing answered at the address.
	ErrServerDown = errors.New("the embedding server did not answer")
	// ErrModelMissing means the server answered but does not have the model.
	ErrModelMissing = errors.New("the embedding model is not installed")
)

// maxBatch is how many texts go into one request. Longer lists are sent as several requests.
const maxBatch = 64

// maxResponseBytes caps how much of an answer is read: 64 vectors of a few thousand numbers fit many times over.
const maxResponseBytes = 64 << 20

// Client calls POST {BaseURL}/embeddings on an OpenAI-compatible server.
type Client struct {
	BaseURL string       // for example http://localhost:11434/v1
	Model   string       // for example nomic-embed-text
	Dims    int          // keep only the first Dims numbers of each vector (Matryoshka models); 0 keeps all
	APIKey  string       // sent as a Bearer token when not empty; local servers need none
	HTTP    *http.Client // nil uses a client with a five-minute limit per request
	// LocalOnly refuses, before anything is sent, an address that is not this computer (localhost,
	// 127.0.0.0/8 or ::1). Mail text then cannot leave the computer through this client.
	LocalOnly bool
}

// Embed returns one vector per text, in the same order. Texts are sent as they are: add the model's
// prefixes first with DocumentText or QueryText. It keeps no copy of the texts.
func (c *Client) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	endpoint, err := c.endpoint()
	if err != nil {
		return nil, err
	}
	hc := c.httpClient()
	out := make([][]float32, 0, len(texts))
	for start := 0; start < len(texts); start += maxBatch {
		end := min(start+maxBatch, len(texts))
		vecs, err := c.embedBatch(ctx, hc, endpoint, texts[start:end])
		if err != nil {
			return nil, err
		}
		out = append(out, vecs...)
	}
	return out, nil
}

// EmbedQuery embeds one search query, with the model's query prefix, and returns it in the form the
// index stores: an int8 vector and its length. Package query calls this.
func (c *Client) EmbedQuery(ctx context.Context, text string) ([]int8, float64, error) {
	vecs, err := c.Embed(ctx, []string{QueryText(c.Model, text)})
	if err != nil {
		return nil, 0, err
	}
	q, norm := Quantize(vecs[0])
	return q, norm, nil
}

// endpoint checks the address and returns where to POST. With LocalOnly on it refuses anything that is
// not this computer, so no connection is ever attempted.
func (c *Client) endpoint() (string, error) {
	base := strings.TrimSpace(c.BaseURL)
	if base == "" {
		return "", errors.New("no embedding address is set; choose an engine with `sully engine use ollama`")
	}
	if strings.TrimSpace(c.Model) == "" {
		return "", errors.New("no embedding model is set; choose one with `sully engine use`")
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("the embedding address %q is not a web address like http://localhost:11434/v1", base)
	}
	if c.LocalOnly && !IsLoopback(base) {
		return "", fmt.Errorf("%w: %s. sully sent nothing. Use a model on this computer (for example Ollama at http://localhost:11434/v1), or turn local-only off if you accept that mail text leaves this computer", ErrNotLocal, base)
	}
	return strings.TrimRight(base, "/") + "/embeddings", nil
}

// IsLoopback reports whether a web address points at this computer: the name localhost, or an address
// in 127.0.0.0/8 or ::1. Anything else, including a name that merely starts with "localhost", is not.
// The rule itself is config.IsLocalURL, the one the settings check and the chat engine use: there is
// one answer to "is this address on this computer".
func IsLoopback(rawURL string) bool {
	return config.IsLocalURL(strings.TrimSpace(rawURL))
}

// loopbackTransport refuses, at the moment of connecting, any address that is not this computer. It
// backs up the address check: a "localhost" that a hosts file points elsewhere still goes nowhere.
var loopbackTransport = func() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil // a proxy is another computer
	t.DialContext = (&net.Dialer{
		Timeout: 10 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			if !config.IsLoopbackAddress(address) {
				return fmt.Errorf("%w: refused to connect to %s", ErrNotLocal, address)
			}
			return nil
		},
	}).DialContext
	return t
}()

const requestLimit = 5 * time.Minute

func (c *Client) httpClient() *http.Client {
	if !c.LocalOnly {
		if c.HTTP != nil {
			return c.HTTP
		}
		return &http.Client{Timeout: requestLimit}
	}
	hc := &http.Client{Timeout: requestLimit, Transport: loopbackTransport}
	if c.HTTP != nil {
		copied := *c.HTTP
		hc = &copied
	}
	// A server on this computer must not be able to forward the text to another one.
	hc.CheckRedirect = func(req *http.Request, _ []*http.Request) error {
		if !config.IsLocalURL(req.URL.String()) {
			return fmt.Errorf("%w: the server tried to pass the request on to %s", ErrNotLocal, req.URL.Host)
		}
		return nil
	}
	return hc
}

type embedRequest struct {
	Model          string   `json:"model"`
	Input          []string `json:"input"`
	EncodingFormat string   `json:"encoding_format"`
}

type embedResponse struct {
	Data []struct {
		Embedding []float32 `json:"embedding"`
		Index     *int      `json:"index"`
	} `json:"data"`
	Error json.RawMessage `json:"error"`
}

func (c *Client) embedBatch(ctx context.Context, hc *http.Client, endpoint string, texts []string) ([][]float32, error) {
	payload, err := json.Marshal(embedRequest{Model: c.Model, Input: texts, EncodingFormat: "float"})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	resp, err := hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, ErrNotLocal) {
			return nil, err
		}
		return nil, fmt.Errorf("%w at %s. Start it and try again: open the Ollama app (or run `ollama serve`), or turn on the local server in LM Studio. `sully doctor` checks it for you. (%v)",
			ErrServerDown, c.BaseURL, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%w at %s: the answer stopped part-way (%v)", ErrServerDown, c.BaseURL, err)
	}
	var parsed embedResponse
	parseErr := json.Unmarshal(raw, &parsed)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, c.statusError(resp.StatusCode, serverMessage(parsed.Error, raw))
	}
	if parseErr != nil {
		return nil, fmt.Errorf("the embedding server at %s sent an answer sully could not read; check that the address ends in /v1 and that %q is an embedding model", c.BaseURL, c.Model)
	}
	return c.vectors(parsed, len(texts))
}

// statusError turns a refusal into words a person can act on: the HTTP status and a fixed sentence.
//
// The server's own words are read only to tell a missing model from every other failure. They are
// never put in the error, not even shortened: a server may repeat what it was sent, the request held
// mail text, and an error ends up in a log. The same goes for the text that was sent.
func (c *Client) statusError(status int, message string) error {
	lower := strings.ToLower(message)
	// Ollama answers 404 with `model "x" not found, try pulling it first`.
	// UNVERIFIED: the wording LM Studio and llama.cpp use for a missing model was not observed; these
	// patterns are a best guess for them.
	missing := strings.Contains(lower, "model") &&
		(strings.Contains(lower, "not found") || strings.Contains(lower, "not loaded") || strings.Contains(lower, "no models loaded") || strings.Contains(lower, "does not exist"))
	switch {
	case missing:
		return fmt.Errorf("%w: %q. Run `ollama pull %s` (or download it in LM Studio), then try again", ErrModelMissing, c.Model, c.Model)
	case status == http.StatusNotFound:
		return fmt.Errorf("the server at %s has no embeddings page (HTTP %d); check that the address ends in /v1", c.BaseURL, status)
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return fmt.Errorf("the embedding server at %s refused the request because it wants a key (HTTP %d)", c.BaseURL, status)
	case status == http.StatusBadRequest || status == http.StatusRequestEntityTooLarge || status == http.StatusUnprocessableEntity:
		return fmt.Errorf("the embedding server at %s refused what it was sent (HTTP %d); the text may be longer than the model %q takes", c.BaseURL, status, c.Model)
	case status == http.StatusNotImplemented:
		return fmt.Errorf("the embedding server at %s does not offer embeddings (HTTP %d); if it is llama.cpp, start it with --embeddings", c.BaseURL, status)
	default:
		return fmt.Errorf("the embedding server at %s answered with an error (HTTP %d)", c.BaseURL, status)
	}
}

// serverMessage pulls the error text out of an answer: OpenAI's {"error":{"message":...}}, Ollama's
// {"error":"..."}, or the raw answer when it is neither. It is for statusError to read, never to print.
func serverMessage(errField json.RawMessage, raw []byte) string {
	if len(errField) > 0 {
		var obj struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(errField, &obj) == nil && obj.Message != "" {
			return obj.Message
		}
		var s string
		if json.Unmarshal(errField, &s) == nil && s != "" {
			return s
		}
	}
	return string(raw)
}

// vectors checks the answer and puts the vectors in the order the texts were sent.
func (c *Client) vectors(parsed embedResponse, want int) ([][]float32, error) {
	if len(parsed.Data) != want {
		return nil, fmt.Errorf("the embedding server at %s returned %d vectors for %d texts", c.BaseURL, len(parsed.Data), want)
	}
	out := make([][]float32, want)
	byIndex := true
	for _, d := range parsed.Data {
		if d.Index == nil || *d.Index < 0 || *d.Index >= want || out[*d.Index] != nil {
			byIndex = false
			break
		}
		out[*d.Index] = d.Embedding
	}
	if !byIndex { // no usable index field: trust the order of the answer
		for i, d := range parsed.Data {
			out[i] = d.Embedding
		}
	}
	size := len(out[0])
	for i, v := range out {
		if len(v) == 0 {
			return nil, fmt.Errorf("the embedding server at %s returned an empty vector; is %q an embedding model?", c.BaseURL, c.Model)
		}
		if len(v) != size {
			return nil, fmt.Errorf("the embedding server at %s returned vectors of different sizes", c.BaseURL)
		}
		if c.Dims > 0 {
			if len(v) < c.Dims {
				return nil, fmt.Errorf("the model %q gives %d numbers per text, fewer than the %d asked for; set the embedding size to %d or less, or to 0 for the model's own",
					c.Model, len(v), c.Dims, len(v))
			}
			out[i] = truncate(v, c.Dims)
		}
	}
	return out, nil
}

// truncate keeps the first dims numbers and scales them back to length 1 (Matryoshka truncation). It
// is done here and not by the server because only Ollama documents a `dimensions` field.
//
// UNVERIFIED: the nomic-embed-text v1.5 model card applies a layer-norm step before slicing. sully does
// the plain slice-then-normalise that the other Matryoshka models document; how much that costs nomic
// at smaller sizes was not measured.
func truncate(v []float32, dims int) []float32 {
	out := make([]float32, dims)
	copy(out, v[:dims])
	var sum float64
	for _, x := range out {
		sum += float64(x) * float64(x)
	}
	if sum == 0 {
		return out
	}
	scale := float32(1 / math.Sqrt(sum))
	for i := range out {
		out[i] *= scale
	}
	return out
}
