package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// ClaudeCode runs the Claude Code program headless on the person's own Claude sign-in (their
// subscription). It is for plain writing only: every tool is switched off, exactly as in willy.
type ClaudeCode struct {
	Path  string // the claude program; "claude" when empty
	Model string // optional: sonnet, opus, haiku or a full model name
	Exec  func(ctx context.Context, stdin []byte, name string, args ...string) ([]byte, error)
}

// ErrClaudeCodeHasNoTools is what Chat answers when it is offered tools.
var ErrClaudeCodeHasNoTools = errors.New("the claude-code engine only writes: sully runs Claude Code with every tool switched off, so it can't answer `sully ask`. To ask Claude Code about your mail, register `sully mcp` with Claude Code instead (docs/engines.md shows how), or pick an engine on this computer with `sully engine use ollama`")

// Args returns the claude command line, exposed for tests and `sully engine show`. Tools, MCP servers
// and saved sessions are all off: Claude can only read stdin and answer with text.
func (c ClaudeCode) Args(system, instruction string) []string {
	args := []string{
		"-p",
		"--tools", "",
		"--strict-mcp-config",
		"--no-session-persistence",
		"--output-format", "text",
		"--system-prompt", system,
	}
	if c.Model != "" {
		args = append(args, "--model", c.Model)
	}
	return append(args, strings.Replace(instruction, "below", "on stdin", 1))
}

// Complete hands the input to Claude Code on stdin and returns what it wrote.
func (c ClaudeCode) Complete(ctx context.Context, system, instruction, input string) (string, error) {
	ex := c.Exec
	if ex == nil {
		ex = runClaude
	}
	bin := c.Path
	if bin == "" {
		bin = "claude"
	}
	out, err := ex(ctx, []byte(input), bin, c.Args(system, instruction)...)
	if err != nil {
		return "", err
	}
	return StripThinking(string(out)), nil
}

// Chat refuses tools. With none on offer, and a conversation that is only instructions and the
// person's own text, it is the same as Complete.
func (c ClaudeCode) Chat(ctx context.Context, msgs []Message, tools []ToolDef) (Message, error) {
	if len(tools) > 0 {
		return Message{}, ErrClaudeCodeHasNoTools
	}
	var system, user []string
	for _, m := range msgs {
		switch m.Role {
		case RoleSystem:
			system = append(system, m.Content)
		case RoleUser:
			user = append(user, m.Content)
		default:
			return Message{}, ErrClaudeCodeHasNoTools
		}
	}
	if len(user) == 0 {
		return Message{}, errors.New("there is nothing to ask the model")
	}
	text, err := c.Complete(ctx, strings.Join(system, "\n\n"), "Answer the text on stdin.", strings.Join(user, "\n\n"))
	if err != nil {
		return Message{}, err
	}
	return Message{Role: RoleAssistant, Content: text}, nil
}

// Where says where text sent to this engine goes.
func (c ClaudeCode) Where() string {
	return "Anthropic's servers, through Claude Code and your Claude subscription"
}

func runClaude(ctx context.Context, stdin []byte, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = bytes.NewReader(stdin)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, fmt.Errorf("the Claude Code program isn't installed, or sully can't find it (%q): install Claude Code and sign in, or pick another engine with `sully engine use ollama`", name)
		}
		// What Claude Code printed is read to tell a missing sign-in from every other failure, and is
		// never put in the error: the program was handed mail text and may print it back.
		said := strings.ToLower(stderr.String() + string(out))
		if strings.Contains(said, "login") || strings.Contains(said, "401") {
			return nil, fmt.Errorf("the Claude Code program isn't signed in for background runs (%w): run `claude` once and sign in, or see `sully doctor`", err)
		}
		return nil, fmt.Errorf("the Claude Code program stopped without an answer (%w): run `sully doctor` to check it, or try again", err)
	}
	return out, nil
}
