package engine

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// ErrToolCallAsText means the model wrote a tool call as ordinary text instead of making one. LM
// Studio does this when it cannot read the model's attempt. The text is never run and never followed:
// the turn simply fails.
var ErrToolCallAsText = errors.New("the model wrote a tool call as ordinary text instead of making one, so sully did not run it. This model does not use tools reliably on this server: pick a model made for tool calling (docs/engines.md lists some) and check it with `sully engine test`")

// The wire shapes of a chat request with tools, as Ollama, LM Studio, llama.cpp and OpenAI all take
// them. tool_choice is left out on purpose: Ollama's /v1 does not support it.
type toolRequest struct {
	Model       string        `json:"model"`
	Messages    []wireMessage `json:"messages"`
	Temperature float64       `json:"temperature"`
	Stream      bool          `json:"stream"`
	Tools       []wireTool    `json:"tools,omitempty"`
}

type wireMessage struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	ToolCalls  []wireCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

type wireCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function wireFunction `json:"function"`
}

type wireFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"` // always a JSON string on the way out
}

type wireTool struct {
	Type     string      `json:"type"`
	Function wireToolDef `json:"function"`
}

type wireToolDef struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

// noArguments is the schema of a tool that takes nothing. A schema is never sent as null.
var noArguments = json.RawMessage(`{"type":"object","properties":{}}`)

// loose reads a value that should be text but that some servers send as something else: tool-call
// arguments as an object instead of a JSON string, or an id as a number.
type loose string

func (l *loose) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" {
		*l = ""
		return nil
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*l = loose(s)
		return nil
	}
	*l = loose(b)
	return nil
}

type toolResponse struct {
	Choices []struct {
		Message struct {
			Content   loose `json:"content"`
			ToolCalls []struct {
				ID       loose `json:"id"`
				Function struct {
					Name      string `json:"name"`
					Arguments loose  `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Error *serverError `json:"error"`
}

// ChatRequest returns the exact JSON body Chat sends, exposed for tests.
func (a API) ChatRequest(msgs []Message, tools []ToolDef) ([]byte, error) {
	req := toolRequest{Model: a.Model, Temperature: temperature}
	for _, m := range msgs {
		w := wireMessage{Role: m.Role, Content: m.Content, ToolCallID: m.ToolCallID}
		for _, c := range m.ToolCalls {
			w.ToolCalls = append(w.ToolCalls, wireCall{ID: c.ID, Type: "function", Function: wireFunction{Name: c.Name, Arguments: c.Arguments}})
		}
		req.Messages = append(req.Messages, w)
	}
	for _, t := range tools {
		params := t.Parameters
		if p := bytes.TrimSpace(params); len(p) == 0 || string(p) == "null" || !json.Valid(p) {
			params = noArguments
		}
		req.Tools = append(req.Tools, wireTool{Type: "function", Function: wireToolDef{Name: t.Name, Description: t.Description, Parameters: params}})
	}
	return json.Marshal(req)
}

// Chat sends the conversation and the tools on offer, and returns the model's next message: either
// text, or the tools it wants called. It does not stream. Used only by `sully ask`.
func (a API) Chat(ctx context.Context, msgs []Message, tools []ToolDef) (Message, error) {
	if err := a.ready(); err != nil {
		return Message{}, err
	}
	if len(msgs) == 0 {
		return Message{}, errors.New("there is nothing to ask the model")
	}
	body, err := a.ChatRequest(msgs, tools)
	if err != nil {
		return Message{}, err
	}
	var r toolResponse
	if err := a.do(ctx, http.MethodPost, a.endpoint(chatPath), body, &r); err != nil {
		return Message{}, err
	}
	if r.Error != nil {
		return Message{}, fmt.Errorf("%s: %s", a.host(), r.Error.Message)
	}
	if len(r.Choices) == 0 {
		return Message{}, fmt.Errorf("%s returned no answer", a.host())
	}
	ch := r.Choices[0]
	out := Message{Role: RoleAssistant, Content: StripThinking(string(ch.Message.Content))}
	// A reply counts as tool calls whenever it carries some, whatever finish_reason says: servers
	// disagree on that word.
	for _, c := range ch.Message.ToolCalls {
		id := string(c.ID)
		if id == "" {
			id = newCallID() // older llama.cpp builds send none
		}
		out.ToolCalls = append(out.ToolCalls, ToolCall{ID: id, Name: c.Function.Name, Arguments: string(c.Function.Arguments)})
	}
	if len(out.ToolCalls) == 0 {
		if ch.FinishReason == "length" {
			return Message{}, a.outOfRoom()
		}
		if len(tools) > 0 && looksLikeToolCall(out.Content) {
			return Message{}, ErrToolCallAsText
		}
	}
	return out, nil
}

func newCallID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "call_" + hex.EncodeToString(b[:])
}

// toolCallMarkers are the tags models write around a tool call when the server did not turn it into
// a real one.
var toolCallMarkers = []string{"<tool_call>", "<|tool_call|>", "<tool_call|>", "[TOOL_CALLS]", "<function=", "<|python_tag|>", "<function_call>"}

// looksLikeToolCall reports whether an answer is a tool call written out as text. It only looks; the
// text is never turned into a call.
func looksLikeToolCall(content string) bool {
	for _, m := range toolCallMarkers {
		if strings.Contains(content, m) {
			return true
		}
	}
	s := strings.TrimSpace(content)
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSpace(strings.TrimSuffix(s, "```"))
	if !strings.HasPrefix(s, "{") {
		return false
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal([]byte(s), &obj) != nil {
		return false
	}
	_, hasName := obj["name"]
	_, hasArgs := obj["arguments"]
	_, hasParams := obj["parameters"]
	return hasName && (hasArgs || hasParams)
}
