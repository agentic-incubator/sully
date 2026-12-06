// Package agent is the tool-calling loop behind `sully ask`: a model answers a question about the
// person's mail by calling read-only tools, within a fixed budget.
//
// The safety case rests on what the loop will not do, not on the model behaving:
//
//   - Only tools marked read-only are offered, and a call to any other tool is refused without being
//     run. Filing, sending and deleting are not tools at all.
//   - Tool results and message text reach the model wrapped as untrusted data (see Fence), cut to a
//     size limit. Message text is read through a hook, held in memory, and never written or logged.
//   - The loop stops after MaxCalls tool calls and asks for an answer with what was found.
//   - A link stays in the answer only if it was in a tool result or a message read in this session.
//
// The tools come from a Toolbox, which internal/query implements. This package only needs the small
// interface below.
package agent

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/engine"
	"github.com/agentic-incubator/sully/internal/textcut"
)

// ToolSpec describes one tool.
type ToolSpec struct {
	Name        string
	Description string
	InputSchema json.RawMessage // a JSON Schema object; empty means the tool takes nothing
	ReadOnly    bool            // false: the tool can change something, and no model may call it
}

// Toolbox is a set of tools and the way to run them. The result of Call is turned into JSON by the
// caller.
type Toolbox interface {
	Tools() []ToolSpec
	Call(ctx context.Context, name string, args json.RawMessage) (any, error)
}

// ChatModel is the part of an engine the loop needs.
type ChatModel interface {
	Chat(ctx context.Context, msgs []engine.Message, tools []engine.ToolDef) (engine.Message, error)
}

// Why a loop stopped, in Answer.Stopped. The empty string means the model simply answered.
const (
	StoppedBudget = "budget" // the tool calls ran out; the answer uses what was found by then
	StoppedError  = "error"  // the model or the run failed; see the error
)

// What happened to one tool call, in Step.Outcome.
const (
	OutcomeOK           = "ok"
	OutcomeError        = "error"         // the tool ran and failed
	OutcomeUnknownTool  = "unknown_tool"  // no tool has that name
	OutcomeBadArguments = "bad_arguments" // the arguments were not a JSON object
	OutcomeRefused      = "refused"       // the tool is not read-only
	OutcomeOverBudget   = "over_budget"   // asked for after the calls ran out; not run
)

// Step is one tool call as the Trace hook sees it: the tool's name and the arguments the model
// wrote. It never holds a tool's result or any message text.
type Step struct {
	Call    int    // 1 for the first call the loop counted; 0 for a call past the budget
	Tool    string // the name the model asked for, even when no such tool exists
	Args    string // the argument JSON as the model wrote it
	Outcome string // one of the Outcome constants
}

// Answer is what Ask returns.
type Answer struct {
	Text         string   // the answer, after the link rule
	Cited        []int64  // message ids the answer names that the tools really returned; when it names none, the messages it read
	Calls        int      // tool calls made
	Stopped      string   // "", StoppedBudget or StoppedError
	RemovedLinks []string // links the model wrote that were in no tool result, removed from Text
}

// Loop answers questions with a model and a set of read-only tools.
type Loop struct {
	Model ChatModel
	Tools Toolbox
	// ReadMessage reads one message's text from the mail client's copy. Nil means read_message is
	// not offered: that is how an engine that is not on this computer is kept away from message text.
	ReadMessage ReadFunc

	MaxCalls       int // tool calls allowed for one question; 0 = 12
	ReadMaxChars   int // how much of one message read_message returns; 0 = 8000
	ResultMaxBytes int // the most one tool result may take; 0 = 8000
	ResultMaxItems int // the most entries a list in a tool result keeps; 0 = 20

	Now   func() time.Time // nil = time.Now; tells the model today's date
	Trace func(Step)       // nil = no trace; called once per tool call, never with results or message text

	fence *Fence // tests pin the marker id; nil = a fresh random one per question
}

const (
	defaultMaxCalls       = 12
	defaultResultMaxBytes = 8000
	defaultResultMaxItems = 20
	traceArgsMax          = 2000
	toolErrorMax          = 400
)

//go:embed prompt.md
var promptMD string

const budgetNudge = "You have used all your tool calls. Answer the question now, in plain words, with what you have found. If you did not find the answer, say so."

// errNoAnswer is returned when the model's last message is empty.
var errNoAnswer = errors.New("the model gave no answer. Ask again in other words, or check the engine with `sully engine test`")

// session is the state of one question.
type session struct {
	loop   *Loop
	fence  Fence
	reader *Reader
	specs  map[string]ToolSpec // every tool the toolbox lists, read-only or not
	names  []string            // the tools on offer, for the "no such tool" message
	defs   []engine.ToolDef
	links  linkSet
	seen   map[int64]bool // message ids the tools returned
	read   []int64        // message ids read with read_message, in order
}

// Ask answers one question. The Answer is filled in as far as the loop got even when an error is
// returned.
func (l *Loop) Ask(ctx context.Context, question string) (Answer, error) {
	var ans Answer
	if l.Model == nil {
		ans.Stopped = StoppedError
		return ans, errors.New("no model is set up to answer: run `sully engine use ollama`")
	}
	if strings.TrimSpace(question) == "" {
		ans.Stopped = StoppedError
		return ans, errors.New("there is no question to answer")
	}
	s := l.newSession()
	maxCalls := orDefault(l.MaxCalls, defaultMaxCalls)
	msgs := []engine.Message{
		{Role: engine.RoleSystem, Content: l.systemPrompt(s.fence, maxCalls)},
		{Role: engine.RoleUser, Content: question},
	}

	var final string
	for {
		if err := ctx.Err(); err != nil {
			ans.Stopped = StoppedError
			return ans, err
		}
		reply, err := l.Model.Chat(ctx, msgs, s.defs)
		if err != nil {
			ans.Stopped = StoppedError
			return ans, err
		}
		if len(reply.ToolCalls) == 0 {
			final = reply.Content
			break
		}
		reply.Role = engine.RoleAssistant
		msgs = append(msgs, reply)
		// Every call gets an answer, the ones past the budget too: a server refuses a conversation in
		// which a tool call was left hanging.
		for _, call := range reply.ToolCalls {
			step := Step{Tool: call.Name, Args: traceArgs(call.Arguments)}
			var content string
			if ans.Calls >= maxCalls {
				content, step.Outcome = "error: not run. You have used all your tool calls.", OutcomeOverBudget
			} else {
				ans.Calls++
				step.Call = ans.Calls
				content, step.Outcome = s.run(ctx, call)
			}
			if l.Trace != nil {
				l.Trace(step)
			}
			if err := ctx.Err(); err != nil {
				ans.Stopped = StoppedError
				return ans, err
			}
			msgs = append(msgs, engine.Message{Role: engine.RoleTool, ToolCallID: call.ID, Content: content})
		}
		if ans.Calls >= maxCalls {
			// The budget is spent. One last turn, with no tools on offer, so the model can only answer.
			msgs = append(msgs, engine.Message{Role: engine.RoleUser, Content: budgetNudge})
			reply, err := l.Model.Chat(ctx, msgs, nil)
			if err != nil {
				ans.Stopped = StoppedError
				return ans, err
			}
			final = reply.Content
			ans.Stopped = StoppedBudget
			break
		}
	}

	final = strings.TrimSpace(strings.ReplaceAll(final, "\x00", ""))
	if final == "" {
		ans.Stopped = StoppedError
		return ans, errNoAnswer
	}
	ans.Text, ans.RemovedLinks = keepKnownLinks(final, s.links)
	ans.Cited = s.cited(ans.Text)
	return ans, nil
}

func (l *Loop) newSession() *session {
	s := &session{loop: l, specs: map[string]ToolSpec{}, links: linkSet{}, seen: map[int64]bool{}}
	if l.fence != nil {
		s.fence = *l.fence
	} else {
		s.fence = NewFence()
	}
	if l.Tools != nil {
		for _, spec := range l.Tools.Tools() {
			if spec.Name == "" || spec.Name == ReadMessageName {
				// read_message is only ever served by the hook below, so leaving the hook unset
				// really does keep message text away from the model.
				continue
			}
			if _, dup := s.specs[spec.Name]; dup {
				continue
			}
			s.specs[spec.Name] = spec
			if spec.ReadOnly {
				s.offer(spec)
			}
		}
	}
	if l.ReadMessage != nil {
		s.reader = &Reader{Read: l.ReadMessage, MaxChars: orDefault(l.ReadMaxChars, DefaultReadMaxChars), Fence: s.fence}
		s.offer(s.reader.Spec())
	}
	return s
}

func (s *session) offer(spec ToolSpec) {
	s.names = append(s.names, spec.Name)
	s.defs = append(s.defs, engine.ToolDef{Name: spec.Name, Description: spec.Description, Parameters: spec.InputSchema})
}

func (l *Loop) systemPrompt(f Fence, maxCalls int) string {
	now := time.Now
	if l.Now != nil {
		now = l.Now
	}
	return strings.NewReplacer(
		"{{id}}", f.ID(),
		"{{max_calls}}", strconv.Itoa(maxCalls),
		"{{today}}", now().Format("Monday 2 January 2006"),
	).Replace(strings.TrimSpace(promptMD))
}

// run carries out one tool call and returns the text the model gets back. Whatever goes wrong, the
// model gets a plain error it can act on; nothing here can stop the loop.
func (s *session) run(ctx context.Context, call engine.ToolCall) (content, outcome string) {
	defer func() {
		if r := recover(); r != nil {
			content, outcome = "error: the tool "+call.Name+" broke while running. Try another way.", OutcomeError
		}
	}()
	spec, listed := s.specs[call.Name]
	isRead := call.Name == ReadMessageName && s.reader != nil
	switch {
	case isRead:
	case !listed:
		return fmt.Sprintf("error: there is no tool called %q. The tools are: %s.", cutName(call.Name), strings.Join(s.names, ", ")), OutcomeUnknownTool
	case !spec.ReadOnly:
		return fmt.Sprintf("error: %q was not run. It can change things, and you can only read. The tools are: %s.", call.Name, strings.Join(s.names, ", ")), OutcomeRefused
	}
	args := bytes.TrimSpace([]byte(call.Arguments))
	if len(args) == 0 {
		args = []byte("{}")
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(args, &obj); err != nil {
		return fmt.Sprintf(`error: the arguments for %s were not a JSON object. Send them again as one JSON object, like {"name": "value"}.`, call.Name), OutcomeBadArguments
	}

	if isRead {
		wrapped, id, links, err := s.reader.Call(ctx, args)
		if err != nil {
			return "error: " + short(err.Error()), OutcomeError
		}
		s.seen[id] = true
		s.read = append(s.read, id)
		s.links.add(links...)
		s.links.addFrom(wrapped)
		return wrapped, OutcomeOK
	}

	result, err := s.loop.Tools.Call(ctx, call.Name, args)
	if err != nil {
		return "error: " + short(err.Error()), OutcomeError
	}
	out, err := shape(result, orDefault(s.loop.ResultMaxItems, defaultResultMaxItems), orDefault(s.loop.ResultMaxBytes, defaultResultMaxBytes))
	if err != nil {
		return "error: " + short(err.Error()), OutcomeError
	}
	for _, id := range out.ids {
		s.seen[id] = true
	}
	s.links.add(out.links...)
	return s.fence.Wrap(out.text), OutcomeOK
}

var (
	bracketRE = regexp.MustCompile(`\[([^\[\]]{1,200})\]`)
	wordIDRE  = regexp.MustCompile(`(?i)(?:\b(?:ids?|messages?|msgs?)\s*[:#]?\s*|#)(\d{1,18})\b`)
	numberRE  = regexp.MustCompile(`\d{1,18}`)
	citeWords = regexp.MustCompile(`(?i)\b(?:ids?|messages?|msgs?|and)\b|[\s,;:#]`)
)

// cited lists the message ids the answer names, keeping only ids the tools really returned, so an id
// the model made up is never offered as a source. When the answer names none, the messages the model
// read stand in: they are what the answer was written from.
func (s *session) cited(text string) []int64 {
	var out []int64
	done := map[int64]bool{}
	add := func(num string) {
		n, err := strconv.ParseInt(num, 10, 64)
		if err == nil && s.seen[n] && !done[n] {
			done[n] = true
			out = append(out, n)
		}
	}
	type hit struct {
		at  int
		num string
	}
	var hits []hit
	for _, m := range bracketRE.FindAllStringSubmatchIndex(text, -1) {
		inner := text[m[2]:m[3]]
		// A citation in brackets holds only numbers and the words around them: [id 12], [12, 15].
		if citeWords.ReplaceAllString(numberRE.ReplaceAllString(inner, ""), "") != "" {
			continue
		}
		for _, n := range numberRE.FindAllStringIndex(inner, -1) {
			hits = append(hits, hit{m[2] + n[0], inner[n[0]:n[1]]})
		}
	}
	for _, m := range wordIDRE.FindAllStringSubmatchIndex(text, -1) {
		hits = append(hits, hit{m[2], text[m[2]:m[3]]})
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].at < hits[j].at })
	for _, h := range hits {
		add(h.num)
	}
	if len(out) == 0 {
		for _, id := range s.read {
			if !done[id] {
				done[id] = true
				out = append(out, id)
			}
		}
	}
	return out
}

func orDefault(n, def int) int {
	if n > 0 {
		return n
	}
	return def
}

// traceArgs is the argument text for the Trace hook, cut so a runaway model cannot flood a log.
func traceArgs(args string) string {
	s, cut := textcut.Bytes(strings.ToValidUTF8(args, ""), traceArgsMax)
	if cut {
		s += "..."
	}
	return s
}

// short keeps an error to one line of sensible length before a model sees it.
func short(msg string) string {
	msg = strings.Join(strings.Fields(msg), " ")
	if s, cut := textcut.Bytes(msg, toolErrorMax); cut {
		return s + "..."
	}
	return msg
}

func cutName(name string) string {
	s, _ := textcut.Bytes(strings.ToValidUTF8(name, ""), 80)
	return s
}
