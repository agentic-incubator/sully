package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// proxy forwards sully's requests to the model server, replaces the fields a run overrides, and notes
// for each answer how it ended and how many tokens it took. It notes counts and settings, never text.
type proxy struct {
	upstream string
	client   *http.Client
	log      io.Writer

	mu       sync.Mutex
	tag      callTag
	override map[string]any
	n        int // the chat calls since the last set
}

type callTag struct {
	Run  string `json:"run"`
	Step string `json:"step"`
}

// call is one line of calls.jsonl.
type call struct {
	callTag
	Path   string  `json:"path"`
	Code   int     `json:"code"`
	Secs   float64 `json:"secs"`
	Finish string  `json:"finish,omitempty"` // "stop", or "length" when the answer was cut at the limit
	// Sent are the fields that shape the answer, as they were sent after the overrides.
	Sent             map[string]any `json:"sent,omitempty"`
	PromptTokens     int            `json:"prompt_tokens"`
	CompletionTokens int            `json:"completion_tokens"`
	AnswerChars      int            `json:"answer_chars"`
	ReasoningChars   int            `json:"reasoning_chars"`
	Problem          string         `json:"problem,omitempty"`
}

// shaping are the request fields the log records.
var shaping = []string{"model", "temperature", "top_p", "top_k", "seed", "reasoning_effort", "max_tokens", "chat_template_kwargs", "stream"}

// seedStep spaces the seeds of one run's calls: a run with seed 2 sends 2000, 2001, 2002 ... so that a
// request sully sends again (after a cut-off answer) is sampled afresh, as it would be without a seed,
// and the run still repeats exactly.
const seedStep = 1000

// logTo sends the notes of the calls from now on to w: each run keeps its own.
func (p *proxy) logTo(w io.Writer) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.log = w
}

func (p *proxy) set(tag callTag, override map[string]any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tag, p.override, p.n = tag, override, 0
}

func (p *proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	c := call{callTag: p.tag, Path: r.URL.Path}
	override := p.override
	chat := r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/chat/completions")
	n := p.n
	if chat {
		p.n++
	}
	p.mu.Unlock()
	start := time.Now()
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if chat {
		var req map[string]any
		if err := json.Unmarshal(body, &req); err == nil {
			for k, v := range override {
				if v == nil {
					delete(req, k)
				} else {
					req[k] = v
				}
			}
			if seed, ok := override["seed"].(float64); ok { // a number read from the plan
				req["seed"] = int64(seed)*seedStep + int64(n)
			}
			c.Sent = map[string]any{}
			for _, k := range shaping {
				if v, ok := req[k]; ok {
					c.Sent[k] = v
				}
			}
			if body, err = json.Marshal(req); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		}
	}
	// The host is always the plan's model server; only the path and query come from sully.
	out, err := http.NewRequestWithContext(r.Context(), r.Method, strings.TrimRight(p.upstream, "/")+r.URL.RequestURI(), bytes.NewReader(body)) //nolint:gosec // G704: the host is the plan's own server

	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	out.Header = r.Header.Clone()
	out.Header.Del("Content-Length")
	resp, err := p.client.Do(out) //nolint:gosec // G704: the host is the plan's own server
	if err != nil {
		c.Code, c.Problem, c.Secs = http.StatusBadGateway, err.Error(), time.Since(start).Seconds()
		p.write(c)
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	c.Code, c.Secs = resp.StatusCode, time.Since(start).Seconds()
	if err != nil {
		c.Problem = err.Error()
	}
	if chat {
		readAnswer(data, &c)
		p.write(c)
	}
	for k, v := range resp.Header {
		if k != "Content-Length" {
			w.Header()[k] = v
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(data)
}

// readAnswer notes how an answer ended and its size, without keeping any of its text.
func readAnswer(data []byte, c *call) {
	var a struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content          string `json:"content"`
				Reasoning        string `json:"reasoning"`
				ReasoningContent string `json:"reasoning_content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal(data, &a) != nil {
		return
	}
	c.PromptTokens, c.CompletionTokens = a.Usage.PromptTokens, a.Usage.CompletionTokens
	if len(a.Choices) > 0 {
		m := a.Choices[0].Message
		c.Finish = a.Choices[0].FinishReason
		c.AnswerChars = len([]rune(m.Content))
		c.ReasoningChars = len([]rune(m.Reasoning)) + len([]rune(m.ReasoningContent))
	}
}

func (p *proxy) write(c call) {
	b, err := json.Marshal(c)
	if err != nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	_, _ = p.log.Write(append(b, '\n'))
}
