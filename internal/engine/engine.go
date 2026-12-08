package engine

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/agentic-incubator/sully/internal/config"
)

// Engine is a model sully can ask. API and ClaudeCode implement it.
type Engine interface {
	// Complete is plain writing: the model reads and answers, and gets no tools.
	Complete(ctx context.Context, system, instruction, input string) (string, error)
	// Chat is one turn of a conversation in which the model may ask for the tools on offer.
	Chat(ctx context.Context, msgs []Message, tools []ToolDef) (Message, error)
	// Where says in plain words where text sent to this engine goes.
	Where() string
}

// JSONWriter is an engine that can be held to a JSON schema for its answer. Plain writing still: the
// model gets no tools.
type JSONWriter interface {
	CompleteJSON(ctx context.Context, system, instruction, input string, schema json.RawMessage) (string, error)
}

// ModelLister is an engine that can list the models its server offers.
type ModelLister interface {
	Models(ctx context.Context) ([]string, error)
}

// ContextChecker is an engine that can say how much room the server really gave the model.
type ContextChecker interface {
	ContextCheck(ctx context.Context) ContextReport
}

// Roles of a Message.
const (
	RoleSystem    = "system"
	RoleUser      = "user"
	RoleAssistant = "assistant"
	RoleTool      = "tool"
)

// Message is one turn of a conversation.
type Message struct {
	Role       string     // system, user, assistant or tool
	Content    string     // the text; for a tool message, the tool's result
	ToolCalls  []ToolCall // assistant only: the tools the model asked for
	ToolCallID string     // tool only: which call this answers
}

// ToolCall is the model asking for one tool.
type ToolCall struct {
	ID        string // made up by sully when the server sends none
	Name      string
	Arguments string // the arguments as the model wrote them: JSON text, not yet checked
}

// ToolDef describes one tool on offer.
type ToolDef struct {
	Name        string
	Description string
	Parameters  json.RawMessage // a JSON Schema object; empty means "no arguments"
}

// New builds the engine the settings ask for: the Claude Code program for the claude-code preset, and
// an OpenAI-compatible server for every other one. The settings are checked first, so an address that
// breaks local-only never becomes an engine.
func New(cfg config.Engine) (Engine, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if cfg.IsClaudeCode() {
		return ClaudeCode{Model: cfg.Model}, nil
	}
	return API{
		Preset:        cfg.Preset,
		BaseURL:       strings.TrimRight(cfg.BaseURL, "/"),
		Model:         cfg.Model,
		KeyEnv:        cfg.APIKeyEnv,
		LocalOnly:     cfg.LocalOnly,
		ContextTokens: cfg.ContextTokens,
	}, nil
}
