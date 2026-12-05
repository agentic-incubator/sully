package engine

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

var searchTool = ToolDef{
	Name:        "search",
	Description: "Search the mail index.",
	Parameters:  json.RawMessage(`{"type":"object","properties":{"query":{"type":"string"}},"required":["query"]}`),
}

func TestChatRequestShape(t *testing.T) {
	a := API{Model: "tiny-model"}
	msgs := []Message{
		{Role: RoleSystem, Content: "be careful"},
		{Role: RoleUser, Content: "who wrote about the invoice?"},
		{Role: RoleAssistant, ToolCalls: []ToolCall{{ID: "call_1", Name: "search", Arguments: `{"query":"invoice"}`}}},
		{Role: RoleTool, ToolCallID: "call_1", Content: `{"results":[]}`},
	}
	body, err := a.ChatRequest(msgs, []ToolDef{searchTool, {Name: "stats"}})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	for k := range got {
		switch k {
		case "model", "messages", "temperature", "stream", "tools":
		default:
			t.Errorf("unexpected request field %q (tool_choice in particular is not supported by Ollama)", k)
		}
	}
	if string(got["stream"]) != "false" {
		t.Errorf("stream = %s: tool calls are read whole, never streamed", got["stream"])
	}

	var tools []struct {
		Type     string `json:"type"`
		Function struct {
			Name        string          `json:"name"`
			Description string          `json:"description"`
			Parameters  json.RawMessage `json:"parameters"`
		} `json:"function"`
	}
	if err := json.Unmarshal(got["tools"], &tools); err != nil {
		t.Fatal(err)
	}
	if len(tools) != 2 || tools[0].Type != "function" || tools[0].Function.Name != "search" || !strings.Contains(string(tools[0].Function.Parameters), `"query"`) {
		t.Errorf("tools = %s", got["tools"])
	}
	if string(tools[1].Function.Parameters) != `{"type":"object","properties":{}}` {
		t.Errorf("a tool with no schema must get an empty object schema, got %s", tools[1].Function.Parameters)
	}

	var sent []map[string]json.RawMessage
	if err := json.Unmarshal(got["messages"], &sent); err != nil {
		t.Fatal(err)
	}
	// The assistant's call goes back with its arguments as a JSON string, and the result names the call.
	var calls []struct {
		ID       string `json:"id"`
		Type     string `json:"type"`
		Function struct {
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		} `json:"function"`
	}
	if err := json.Unmarshal(sent[2]["tool_calls"], &calls); err != nil {
		t.Fatalf("tool_calls: %v in %s", err, sent[2]["tool_calls"])
	}
	if len(calls) != 1 || calls[0].ID != "call_1" || calls[0].Type != "function" || calls[0].Function.Arguments != `{"query":"invoice"}` {
		t.Errorf("assistant tool_calls = %+v", calls)
	}
	if string(sent[3]["role"]) != `"tool"` || string(sent[3]["tool_call_id"]) != `"call_1"` {
		t.Errorf("tool message = %v", sent[3])
	}
	if _, has := sent[1]["tool_calls"]; has {
		t.Errorf("a user message must not carry tool_calls")
	}

	// With no tools on offer the field is left out altogether.
	body, _ = a.ChatRequest(msgs[:2], nil)
	if strings.Contains(string(body), "tools") {
		t.Errorf("no tools offered, but the body mentions them: %s", body)
	}
}

func TestChatReadsToolCalls(t *testing.T) {
	cases := []struct {
		name  string
		reply string
		want  []ToolCall
		text  string
	}{
		{
			name:  "arguments as a JSON string",
			reply: `{"choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","content":null,"tool_calls":[{"id":"365174485","type":"function","function":{"name":"search","arguments":"{\"query\":\"invoice\"}"}}]}}]}`,
			want:  []ToolCall{{ID: "365174485", Name: "search", Arguments: `{"query":"invoice"}`}},
		},
		{
			name:  "arguments as an object, finish_reason stop",
			reply: `{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"","tool_calls":[{"id":"a1","function":{"name":"search","arguments":{"query":"invoice"}}}]}}]}`,
			want:  []ToolCall{{ID: "a1", Name: "search", Arguments: `{"query":"invoice"}`}},
		},
		{
			name:  "two calls, a numeric id, thinking dropped",
			reply: `{"choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","reasoning":"secret plan","reasoning_content":"more","content":"<think>hm</think>","tool_calls":[{"id":7,"function":{"name":"search","arguments":"{}"}},{"id":"b","function":{"name":"stats","arguments":"not json"}}]}}]}`,
			want:  []ToolCall{{ID: "7", Name: "search", Arguments: `{}`}, {ID: "b", Name: "stats", Arguments: "not json"}},
		},
		{
			name:  "a plain answer",
			reply: answer("<think>let me see</think>Dana Reyes wrote on Monday.", "stop"),
			text:  "Dana Reyes wrote on Monday.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := newFakeServer(t, func([]byte) (int, string) { return 200, tc.reply })
			a := API{BaseURL: srv.URL + "/v1", Model: "tiny-model"}
			got, err := a.Chat(context.Background(), []Message{{Role: RoleUser, Content: "q"}}, []ToolDef{searchTool})
			if err != nil {
				t.Fatal(err)
			}
			if got.Role != RoleAssistant || got.Content != tc.text {
				t.Errorf("message = %+v, want text %q", got, tc.text)
			}
			if len(got.ToolCalls) != len(tc.want) {
				t.Fatalf("tool calls = %+v, want %+v", got.ToolCalls, tc.want)
			}
			for i, c := range got.ToolCalls {
				if c != tc.want[i] {
					t.Errorf("call %d = %+v, want %+v", i, c, tc.want[i])
				}
			}
			if strings.Contains(string(srv.lastBody(t)), "tool_choice") {
				t.Errorf("the request must not send tool_choice")
			}
		})
	}
}

func TestChatMakesUpAMissingCallID(t *testing.T) {
	srv := newFakeServer(t, func([]byte) (int, string) {
		return 200, `{"choices":[{"message":{"tool_calls":[{"function":{"name":"search","arguments":"{}"}},{"function":{"name":"search","arguments":"{}"}}]}}]}`
	})
	got, err := API{BaseURL: srv.URL + "/v1", Model: "m"}.Chat(context.Background(), []Message{{Role: RoleUser, Content: "q"}}, []ToolDef{searchTool})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.ToolCalls) != 2 || got.ToolCalls[0].ID == "" || got.ToolCalls[0].ID == got.ToolCalls[1].ID {
		t.Errorf("calls need distinct made-up ids: %+v", got.ToolCalls)
	}
}

// LM Studio hands back a tool call it could not read as ordinary text. That is a failed turn, never
// something to run or follow.
func TestChatToolCallWrittenAsTextIsAnError(t *testing.T) {
	texts := []string{
		`<tool_call>{"name":"search","arguments":{"query":"invoice"}}</tool_call>`,
		"```json\n{\"name\": \"search\", \"arguments\": {\"query\": \"x\"}}\n```",
		`{"name":"search","parameters":{"query":"x"}}`,
		`[TOOL_CALLS] [{"name":"search","arguments":{}}]`,
		`<function=search>{"query":"x"}</function>`,
	}
	for _, text := range texts {
		srv := newFakeServer(t, func([]byte) (int, string) { return 200, answer(text, "stop") })
		a := API{BaseURL: srv.URL + "/v1", Model: "m"}
		got, err := a.Chat(context.Background(), []Message{{Role: RoleUser, Content: "q"}}, []ToolDef{searchTool})
		if !errors.Is(err, ErrToolCallAsText) {
			t.Errorf("%q: err = %v, want ErrToolCallAsText", text, err)
		}
		if len(got.ToolCalls) != 0 || got.Content != "" {
			t.Errorf("%q: the text must not come back as a call or an answer: %+v", text, got)
		}
		// Without tools on offer the same text is only text.
		if _, err := a.Chat(context.Background(), []Message{{Role: RoleUser, Content: "q"}}, nil); err != nil {
			t.Errorf("%q with no tools on offer: %v", text, err)
		}
	}
	for _, fine := range []string{"Dana wrote {\"name\": \"x\"} in her mail.", `{"answer": "nothing found"}`, "The total was $64.00."} {
		if looksLikeToolCall(fine) {
			t.Errorf("%q is an ordinary answer", fine)
		}
	}
}

func TestChatErrors(t *testing.T) {
	srv := newFakeServer(t, func([]byte) (int, string) { return 200, answer("half an ans", "length") })
	a := API{BaseURL: srv.URL + "/v1", Model: "m"}
	if _, err := a.Chat(context.Background(), []Message{{Role: RoleUser, Content: "q"}}, []ToolDef{searchTool}); err == nil || !strings.Contains(err.Error(), "ran out of room") {
		t.Errorf("err = %v", err)
	}
	if _, err := a.Chat(context.Background(), nil, nil); err == nil {
		t.Errorf("an empty conversation should be refused")
	}
	// Local-only is checked before a tool-calling request too.
	far := API{BaseURL: "https://api.example.com/v1", Model: "m", LocalOnly: true, HTTP: noNetwork(t)}
	if _, err := far.Chat(context.Background(), []Message{{Role: RoleUser, Content: "private"}}, []ToolDef{searchTool}); err == nil || !strings.Contains(err.Error(), "local-only is on") {
		t.Errorf("err = %v", err)
	}
	if rep := far.ContextCheck(context.Background()); rep.Known {
		t.Errorf("a refused context check can't know the size: %+v", rep)
	}
}
