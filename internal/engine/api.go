// Package engine talks to the model the person chose: a server on this computer (Ollama, LM Studio,
// llama.cpp), a cloud provider (OpenAI, xAI, any OpenAI-compatible address) or the Claude Code program.
//
// It has two jobs, kept apart on purpose:
//
//   - Plain writing (Complete), used by the brief and the review. The request carries the instructions
//     and the text, and nothing else: no tools, no functions, no web search. TestAPIRequestHasNoTools
//     guards it.
//   - Tool calling (Chat), used only by `sully ask`. The tools it offers are chosen by internal/agent,
//     which accepts read-only tools and nothing else.
//
// With LocalOnly on, every request is refused before it is sent unless the server is on this computer.
// API keys are read from the environment when a request is made and are never written anywhere.
//
// The engines, the presets and the error wording follow willy (MIT, same owner).
package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/agentic-incubator/sully/internal/config"
)

// API calls an OpenAI-style chat-completions server.
type API struct {
	Preset        string       // the preset's name (ollama, lmstudio, ...), used for plain wording; New fills it in
	BaseURL       string       // ends in /v1, without /chat/completions
	Model         string       // the model name the server knows
	APIKey        string       // a key the caller already holds; usually empty
	KeyEnv        string       // the NAME of the environment variable holding the key, read on every request
	LocalOnly     bool         // refuse any server that is not this computer
	ContextTokens int          // the model's context window as the person set it; 0 = not set
	HTTP          *http.Client // nil = sully's own client
}

// writeMessage is one message of a plain writing request: a role and text, nothing else.
type writeMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// writeRequest is the whole body of a plain writing request. It deliberately has no field for tools,
// functions or a response format, so a brief writer can only read and answer.
type writeRequest struct {
	Model       string         `json:"model"`
	Messages    []writeMessage `json:"messages"`
	Temperature float64        `json:"temperature"`
	Stream      bool           `json:"stream"`
	// The fields below tune how the model writes; none of them gives it anything to call or fetch.
	TopP               float64         `json:"top_p,omitempty"`
	TopK               int             `json:"top_k,omitempty"`
	MaxTokens          int             `json:"max_tokens,omitempty"`
	ReasoningEffort    string          `json:"reasoning_effort,omitempty"`
	ChatTemplateKwargs map[string]bool `json:"chat_template_kwargs,omitempty"`
}

// temperature is low so the same mail gives nearly the same brief (willy uses the same value).
const temperature = 0.3

// maxAnswerTokens caps one answer from a model on this computer. A brief rarely needs a tenth of it,
// thinking included; the cap is there so a model that keeps repeating itself stops within minutes and
// says so, instead of holding the computer for an hour.
const maxAnswerTokens = 65536

// maxPlainAnswerTokens caps an answer written without thinking. On real mail a whole monthly brief
// written that way took under 4000 tokens; a model that is still writing at four times that is
// repeating itself, and stops in a few minutes instead of twenty.
const maxPlainAnswerTokens = 16384

// local reports whether the engine is a model server on this computer, which accepts the sampling
// fields llama.cpp knows (top_k among them).
func (a API) local() bool {
	return a.Preset == config.PresetOllama || a.Preset == config.PresetLMStudio || a.Preset == config.PresetLlamaCpp
}

// gemma4 reports whether the model is Google's Gemma 4, by its name: gemma4:26b-mlx, gemma-4-31b-it ...
func (a API) gemma4() bool {
	m := strings.ToLower(a.Model)
	return strings.Contains(m, "gemma4") || strings.Contains(m, "gemma-4")
}

// newRequest is the writing request for this engine and model, with no answer shape.
//
// Gemma 4 needs its own settings, found on real mail: given room to think it thinks until it runs out
// of room and writes nothing, and with thinking off at sully's low temperature it can repeat the same
// lines without end. So it is asked not to think (on Ollama with reasoning_effort, on llama.cpp with
// the chat template's enable_thinking) and is sampled as Google recommends for every use: temperature
// 1.0, top_p 0.95, top_k 64.
func (a API) newRequest(system, instruction, input string) writeRequest {
	req := writeRequest{
		Model: a.Model,
		Messages: []writeMessage{
			{Role: "system", Content: system},
			{Role: "user", Content: instruction + "\n\n" + input},
		},
		Temperature: temperature,
	}
	if !a.local() {
		return req
	}
	req.MaxTokens = maxAnswerTokens
	if a.gemma4() {
		req.Temperature, req.TopP, req.TopK = 1.0, 0.95, 64
		a.noThinking(&req)
		req.MaxTokens = maxPlainAnswerTokens
	}
	return req
}

// noThinking asks the server to let the model answer without thinking first, where sully knows how.
func (a API) noThinking(req *writeRequest) {
	switch a.Preset {
	case config.PresetOllama:
		req.ReasoningEffort = "none"
	case config.PresetLlamaCpp:
		req.ChatTemplateKwargs = map[string]bool{"enable_thinking": false}
	}
}

// serverError reads the "error" field of an answer, which is an object on OpenAI-style servers and
// plain text on some others. Message is read to tell one kind of failure from another (see refusal) and
// is never printed: a server may repeat what it was sent, and what it was sent is mail.
type serverError struct{ Message string }

func (e *serverError) UnmarshalJSON(b []byte) error {
	var obj struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(b, &obj) == nil && obj.Message != "" {
		e.Message = obj.Message
		return nil
	}
	var s string
	if json.Unmarshal(b, &s) == nil {
		e.Message = s
		return nil
	}
	e.Message = snippet(b)
	return nil
}

type writeResponse struct {
	Choices []struct {
		Message struct {
			Content *string `json:"content"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Error *serverError `json:"error"`
}

// Request returns the exact JSON body Complete sends. It is exported so a test can prove the body
// holds only model, messages, sampling and length settings, and stream.
func (a API) Request(system, instruction, input string) ([]byte, error) {
	return json.Marshal(a.newRequest(system, instruction, input))
}

// Complete sends the instructions and the text, and returns what the model wrote. The model gets no
// tools.
func (a API) Complete(ctx context.Context, system, instruction, input string) (string, error) {
	if err := a.ready(); err != nil {
		return "", err
	}
	body, err := a.Request(system, instruction, input)
	if err != nil {
		return "", err
	}
	return a.post(ctx, body)
}

// post sends a writing request and returns what the model wrote, without its thinking.
func (a API) post(ctx context.Context, body []byte) (string, error) {
	var r writeResponse
	if err := a.do(ctx, http.MethodPost, a.endpoint(chatPath), body, &r); err != nil {
		return "", err
	}
	if r.Error != nil {
		return "", a.refusal(http.StatusOK, r.Error.Message)
	}
	if len(r.Choices) == 0 {
		return "", fmt.Errorf("%s returned no answer", a.host())
	}
	ch := r.Choices[0]
	if ch.FinishReason == "length" {
		return "", a.outOfRoom()
	}
	if ch.Message.Content == nil {
		return "", fmt.Errorf("%s returned no answer", a.host())
	}
	return StripThinking(*ch.Message.Content), nil
}

// jsonRequest is a plain writing request that also asks for an answer in one JSON shape. It has no field
// for tools or functions either: response_format only says what shape the answer takes.
type jsonRequest struct {
	writeRequest
	ResponseFormat responseFormat `json:"response_format"`
}

type responseFormat struct {
	Type       string     `json:"type"` // always "json_schema"
	JSONSchema jsonSchema `json:"json_schema"`
}

type jsonSchema struct {
	Name   string          `json:"name"`
	Strict bool            `json:"strict"`
	Schema json.RawMessage `json:"schema"`
}

// JSONRequest returns the exact JSON body CompleteJSON sends.
func (a API) JSONRequest(system, instruction, input string, schema json.RawMessage) ([]byte, error) {
	req := jsonRequest{
		writeRequest:   a.newRequest(system, instruction, input),
		ResponseFormat: responseFormat{Type: "json_schema", JSONSchema: jsonSchema{Name: "answer", Strict: true, Schema: schema}},
	}
	// A model that thinks before it answers (qwen, deepseek, gpt-oss) spends most of its time on that
	// thinking, which is thrown away. For filling in a fixed shape it is not needed, so Ollama is asked
	// to skip it. Other servers do not all know the field, so it is sent to Ollama only.
	if a.Preset == "ollama" {
		req.ReasoningEffort = "none"
	}
	return json.Marshal(req)
}

// CompleteJSON is Complete for an answer that must fit a JSON schema: the server is held to the schema
// and, on Ollama, the model is asked not to think first. The model gets no tools.
func (a API) CompleteJSON(ctx context.Context, system, instruction, input string, schema json.RawMessage) (string, error) {
	if err := a.ready(); err != nil {
		return "", err
	}
	body, err := a.JSONRequest(system, instruction, input, schema)
	if err != nil {
		return "", err
	}
	return a.post(ctx, body)
}

// Models lists the models the server offers (GET /models).
func (a API) Models(ctx context.Context) ([]string, error) {
	var r struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := a.do(ctx, http.MethodGet, a.endpoint("/models"), nil, &r); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(r.Data))
	for _, m := range r.Data {
		ids = append(ids, strings.TrimPrefix(m.ID, "models/"))
	}
	return ids, nil
}

// Where says in plain words where text sent to this engine goes.
func (a API) Where() string {
	name := serverName(a.Preset)
	switch {
	case config.IsLocalURL(a.BaseURL):
		if name == "" {
			return "a model server on this computer (" + a.BaseURL + ")"
		}
		return name + " on this computer"
	case config.IsPrivateURL(a.BaseURL):
		if name == "" {
			name = "a model server"
		}
		return name + " on another computer on your network (" + a.host() + ")"
	case a.Preset == config.PresetOpenAI || a.Preset == config.PresetXAI:
		return name + "'s servers"
	}
	return a.host() + ", over the internet"
}

// serverName is the everyday name of a preset's server, or "" for a custom address.
func serverName(preset string) string {
	switch preset {
	case config.PresetOllama:
		return "Ollama"
	case config.PresetLMStudio:
		return "LM Studio"
	case config.PresetLlamaCpp:
		return "llama.cpp"
	case config.PresetOpenAI:
		return "OpenAI"
	case config.PresetXAI:
		return "xAI"
	}
	return ""
}

const chatPath = "/chat/completions"

func (a API) endpoint(path string) string { return strings.TrimRight(a.BaseURL, "/") + path }

func (a API) host() string {
	if u, err := url.Parse(a.BaseURL); err == nil && u.Host != "" {
		return u.Host
	}
	return a.BaseURL
}

// ready checks what a chat request needs before anything is sent.
func (a API) ready() error {
	if err := a.allowed(); err != nil {
		return err
	}
	if strings.TrimSpace(a.Model) == "" {
		return errors.New("no model is chosen yet: run `sully engine use <engine> <model>` (`sully engine list` shows the engines)")
	}
	return nil
}

// allowed is the local-only promise, checked before every request: with LocalOnly on, a server that
// is not this computer is refused and no connection is opened. It also refuses plain http across the
// internet, which would send mail text unencrypted.
func (a API) allowed() error {
	u, err := url.Parse(a.BaseURL)
	if a.BaseURL == "" || err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("the engine's address %q is not a web address: run `sully engine use ollama`, or another engine from `sully engine list`", a.BaseURL)
	}
	if a.LocalOnly && !config.IsLocalURL(a.BaseURL) {
		return fmt.Errorf("local-only is on, so mail text must stay on this computer, and %s is somewhere else. Nothing was sent. Use an engine on this computer (`sully engine use ollama`) or turn engine.local_only off", a.BaseURL)
	}
	if u.Scheme == "http" && !config.IsPrivateURL(a.BaseURL) {
		return fmt.Errorf("%s would send mail text over the internet unencrypted. Nothing was sent. Use an address that starts with https://", a.BaseURL)
	}
	return nil
}

// key reads the API key when a request is made. It is never saved, logged or put in an error.
func (a API) key() (string, error) {
	if a.APIKey != "" {
		return a.APIKey, nil
	}
	if a.KeyEnv == "" {
		return "", nil
	}
	k := strings.TrimSpace(os.Getenv(a.KeyEnv))
	if k == "" && !config.IsLocalURL(a.BaseURL) {
		return "", fmt.Errorf("the API key for %s is missing: put it in the environment variable %s and try again (sully never saves keys)", a.host(), a.KeyEnv)
	}
	return k, nil
}

func (a API) do(ctx context.Context, method, target string, body []byte, out any) error {
	if err := a.allowed(); err != nil {
		return err
	}
	key, err := a.key()
	if err != nil {
		return err
	}
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := a.client().Do(req) //nolint:gosec // the address is the engine the person chose, checked by allowed() above
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, errNotLocal) {
			return fmt.Errorf("local-only is on and %s tried to send sully somewhere that is not this computer. Nothing more was sent (%w)", a.host(), err)
		}
		if isDial(err) && config.IsPrivateURL(a.BaseURL) {
			return fmt.Errorf("nothing is answering at %s: is %s running? Start it and try again (%w)", a.BaseURL, a.program(), err)
		}
		return fmt.Errorf("could not reach %s: %w", a.host(), err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return fmt.Errorf("%s stopped answering part-way: %w", a.host(), err)
	}
	// The status as a number: the words after it on the status line are the server's to choose.
	status := fmt.Sprintf("HTTP %d", resp.StatusCode)
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		if a.KeyEnv != "" {
			return fmt.Errorf("%s refused the API key (%s): check the key in the environment variable %s", a.host(), status, a.KeyEnv)
		}
		return fmt.Errorf("%s wants an API key (%s): set engine.api_key_env to the NAME of the environment variable that holds it", a.host(), status)
	case resp.StatusCode == http.StatusNotFound && strings.HasSuffix(target, chatPath):
		return a.noModel(status)
	case resp.StatusCode >= 300 && body == nil:
		// Nothing was sent but the question "which models do you have?", so the server's own words
		// cannot repeat anything of the person's, and they help.
		return fmt.Errorf("%s answered %s: %s", a.host(), status, snippet(data))
	case resp.StatusCode >= 300:
		return a.refusal(resp.StatusCode, string(data))
	}
	if err := json.Unmarshal(data, out); err != nil {
		if body == nil {
			return fmt.Errorf("%s sent something that isn't a model server's answer (is %s the right address?): %w", a.host(), a.BaseURL, err)
		}
		return fmt.Errorf("%s sent something that isn't a model server's answer (is %s the right address?)", a.host(), a.BaseURL)
	}
	return nil
}

// refusal words a failed request that carried mail text: the HTTP status and one of a few fixed
// sentences. The server's reply is read to choose the sentence and for nothing else. It is never put
// in the error, not even shortened, because a server may repeat what it was sent and an error ends up
// in a log.
func (a API) refusal(status int, reply string) error {
	lower := strings.ToLower(reply)
	said := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(lower, w) {
				return true
			}
		}
		return false
	}
	switch {
	case status == http.StatusRequestEntityTooLarge, said("context length", "context window", "context size", "maximum context", "too many tokens", "too long"):
		return fmt.Errorf("%s refused the request (HTTP %d): it was longer than the model takes. Give the model a bigger context window (docs/engines.md says how), or lower engine.context_tokens so sully sends less at a time", a.host(), status)
	case status == http.StatusTooManyRequests, status == http.StatusServiceUnavailable, said("overloaded", "rate limit", "too many requests", "busy"):
		return fmt.Errorf("%s is busy or over its limit (HTTP %d): wait a little and try again", a.host(), status)
	case said("loading"):
		return fmt.Errorf("%s is still loading the model (HTTP %d): try again in a moment", a.host(), status)
	case status >= 500:
		return fmt.Errorf("%s had a problem of its own (HTTP %d): try again, and restart it if this keeps happening", a.host(), status)
	case status >= 300:
		return fmt.Errorf("%s refused the request (HTTP %d)", a.host(), status)
	}
	return fmt.Errorf("%s answered with an error instead of text (HTTP %d)", a.host(), status)
}

// program names what should be running at the address, for the "is it running?" message.
func (a API) program() string {
	if n := serverName(a.Preset); n != "" {
		return n
	}
	return "the model server (Ollama, LM Studio or llama.cpp)"
}

func (a API) noModel(status string) error {
	fix := "pick one it has with `sully engine use " + presetOr(a.Preset) + " <model>`"
	if a.Preset == config.PresetOllama {
		fix = "download it with `ollama pull " + a.Model + "`, or " + fix
	}
	return fmt.Errorf("%s has no model called %q, or the address %s is wrong (%s): %s", a.host(), a.Model, a.BaseURL, status, fix)
}

func presetOr(p string) string {
	if p == "" {
		return config.PresetCustom
	}
	return p
}

func (a API) outOfRoom() error {
	return fmt.Errorf("%s stopped before the answer was finished: %w. Give the model a bigger context window (docs/engines.md says how), or lower engine.context_tokens so sully sends less at a time", a.host(), ErrCutOff)
}

// ErrCutOff is in the error of an answer the server stopped before the model finished it: the model ran
// out of room, or kept writing until the answer cap. Asking again may work: a model that repeated
// itself once often does not the next time.
var ErrCutOff = errors.New("the model ran out of room")

func isDial(err error) bool {
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial"
}

// snippet shortens a server's reply for an error. Only a request that carried no mail text (the list
// of models) may quote its reply: see do and refusal.
func snippet(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 300 {
		s = strings.ToValidUTF8(s[:300], "") + "..."
	}
	return s
}
