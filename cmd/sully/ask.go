package main

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/agentic-incubator/sully/internal/agent"
	"github.com/agentic-incubator/sully/internal/engine"
)

var askCommand = command{
	name: "ask",
	usage: []usageLine{
		{`ask "question" [--trace] [--json]`, "ask about your mail in your own words"},
	},
	notes: "The engine you chose (`sully engine show`) answers, by looking things up in sully's index: it can\n" +
		"search, list conversations, senders, subscriptions and attached files, and count. It can only\n" +
		"read. It cannot send, move, file or delete anything, whatever a message tells it to do.\n\n" +
		"Under the answer sully lists the messages it came from, each with its number and a link that\n" +
		"opens it. A link stays in the answer only if it was in your mail.\n\n" +
		"  --trace   also show, on standard error, each lookup the engine made: the tool's name and a\n" +
		"            short form of what it asked for, never the text of a message\n\n" +
		"An engine on this computer may read the text of the messages it finds. An engine that is not on\n" +
		"this computer only sees who wrote, when, the subject and the folder, unless you turn\n" +
		"`engine.tools` on (`sully config set engine.tools true`).\n\n" +
		"The claude-code engine can't answer `sully ask`: it only writes. To ask Claude Code about your\n" +
		"mail, register `sully mcp` with it instead (see `sully help mcp`).\n\n" +
		"  sully ask \"what did the accountant say about the Q3 return?\"\n",
	run: runAsk,
}

// askView is `sully ask --json`.
type askView struct {
	Question string      `json:"question"`
	Answer   string      `json:"answer"`
	Cited    []citedView `json:"cited"`   // the messages the answer came from
	Calls    int         `json:"calls"`   // lookups the engine made
	Stopped  string      `json:"stopped"` // "" = it simply answered; "budget" = the lookups ran out
	// RemovedLinks counts links the engine wrote that were in none of your mail; sully took them out.
	RemovedLinks int `json:"removed_links"`
	// ReadsMessageText says whether the engine was allowed to read the text of messages.
	ReadsMessageText bool        `json:"reads_message_text"`
	Trace            []traceView `json:"trace,omitempty"` // with --trace
}

// citedView is one message an answer came from.
type citedView struct {
	ID      int64     `json:"id"`
	Date    time.Time `json:"date"`
	From    string    `json:"from"`
	Subject string    `json:"subject"`
	Link    string    `json:"link"`     // opens the message in the mail app
	WebLink string    `json:"web_link"` // opens it in the browser
}

// traceView is one lookup the engine made.
type traceView struct {
	Call    int    `json:"call"` // 0: asked for after the lookups ran out, and not run
	Tool    string `json:"tool"`
	Asked   string `json:"asked"` // a short form of the arguments; never message text
	Outcome string `json:"outcome"`
}

func runAsk(ctx context.Context, a *app, args []string) error {
	fs := a.flags()
	trace := fs.Bool("trace", false, "")
	asJSON := fs.Bool("json", false, "")
	words, err := a.parse(fs, args)
	if err != nil {
		return err
	}
	question := strings.TrimSpace(strings.Join(words, " "))
	if question == "" {
		return usagef("ask a question, in quotes: sully ask \"what did the accountant say?\"")
	}
	cfg, err := a.config()
	if err != nil {
		return err
	}
	// The settings are checked before anything is opened or sent: an engine that would break
	// local-only never gets a question.
	eng, err := a.model(cfg)
	if err != nil {
		return err
	}
	if cfg.Engine.IsClaudeCode() {
		return engine.ErrClaudeCodeHasNoTools
	}
	l, err := a.lookup()
	if err != nil {
		return err
	}

	var steps []traceView
	loop := askLoop(l, eng)
	summary := traceSummary{}
	loop.Trace = func(s agent.Step) {
		step := traceView{Call: s.Call, Tool: plain(s.Tool), Asked: summary.of(s), Outcome: s.Outcome}
		steps = append(steps, step)
		if *trace && !*asJSON {
			a.errf("%s\n", traceLine(step))
		}
	}
	if *trace && !*asJSON {
		a.errf("Asking %s\n", eng.Where())
	}
	answer, err := loop.Ask(ctx, question)
	if err != nil {
		if isDialError(err) && cfg.Engine.IsLocal() {
			return fmt.Errorf("%w\n  What to do: %s Then ask again. `sully engine test` checks the engine", err, startHint(cfg.Engine.Preset))
		}
		return err
	}

	view := askView{
		Question: question, Answer: answer.Text, Cited: []citedView{}, Calls: answer.Calls, Stopped: answer.Stopped,
		RemovedLinks: len(answer.RemovedLinks), ReadsMessageText: loop.ReadMessage != nil,
	}
	for _, id := range answer.Cited {
		m, err := l.q.Message(ctx, id)
		if err != nil {
			continue // forgotten since, or of an account that was turned off
		}
		view.Cited = append(view.Cited, citedView{ID: m.ID, Date: m.Date, From: senderOf(m.From), Subject: m.Subject, Link: m.ClientLink, WebLink: m.WebLink})
	}
	if *asJSON {
		if *trace {
			view.Trace = steps
		}
		return a.printJSON(view)
	}

	a.out("%s\n", plainLines(view.Answer))
	if len(view.Cited) > 0 {
		a.out("\nFrom these messages (open one with `sully open <id>`):\n")
		for _, c := range view.Cited {
			a.out("  id %d  %s  %s  %s\n", c.ID, c.Date.In(a.zone).Format("2006-01-02"), clip(plain(c.From), senderWidth), plain(c.Subject))
			if link := plain(c.Link); link != "" {
				a.out("      %s\n", link)
			}
		}
	}
	if view.Stopped == agent.StoppedBudget {
		a.errf("sully stopped looking after %s (the setting tools.max_calls); the answer uses what it found by then.\n", count(view.Calls, "lookup"))
	}
	if view.RemovedLinks > 0 {
		a.errf("sully took %s out of the answer: the engine wrote %s, and %s not in your mail.\n",
			count(view.RemovedLinks, "link"), itOrThem(view.RemovedLinks), wasOrWere(view.RemovedLinks))
	}
	return nil
}

// askLoop builds the loop that answers one question: the engine, the read-only tools of the lookup,
// and the limits from the settings. The loop may read the text of a message only when the settings
// allow this engine to (config.Engine.MayReadBodies): an engine on this computer always may, any other
// engine only after the person turned engine.tools on. Without that, the loop has no way to reach
// message text at all.
func askLoop(l *lookup, eng engine.Engine) *agent.Loop {
	loop := &agent.Loop{
		Model: eng, Tools: l.tools(),
		MaxCalls: l.cfg.Tools.MaxCalls, ReadMaxChars: l.cfg.Tools.ReadMaxChars, ResultMaxItems: l.cfg.Tools.ResultLimit,
		Now: func() time.Time { return l.a.now().In(l.a.zone) },
	}
	if l.cfg.Engine.MayReadBodies() {
		loop.ReadMessage = l.readMessage()
	}
	return loop
}

// traceSummary makes the short form of a lookup's arguments for --trace. The arguments are written by
// the engine. Once the engine has read the text of a message, what it writes next may repeat that
// text, so from then on words in the arguments are shown only as a length; numbers and yes/no values
// are always shown.
type traceSummary struct{ hasRead bool }

func (t *traceSummary) of(s agent.Step) string {
	out := summarize(s.Args, t.hasRead)
	if s.Tool == agent.ReadMessageName && s.Outcome == agent.OutcomeOK {
		t.hasRead = true
	}
	return out
}

// askedMax is how many characters of one argument --trace shows.
const askedMax = 60

func summarize(args string, hideWords bool) string {
	var obj map[string]any
	dec := json.NewDecoder(strings.NewReader(args))
	dec.UseNumber()
	if strings.TrimSpace(args) == "" {
		return ""
	}
	if err := dec.Decode(&obj); err != nil {
		return "(arguments sully could not read)"
	}
	var parts []string
	flatten("", obj, hideWords, &parts)
	sort.Strings(parts)
	return strings.Join(parts, " ")
}

func flatten(prefix string, obj map[string]any, hideWords bool, parts *[]string) {
	for key, value := range obj {
		name := prefix + clip(plain(key), 30)
		switch v := value.(type) {
		case map[string]any:
			flatten(name+".", v, hideWords, parts)
		case []any:
			*parts = append(*parts, fmt.Sprintf("%s=(%s)", name, count(len(v), "item")))
		case string:
			if hideWords {
				*parts = append(*parts, fmt.Sprintf("%s=(%s)", name, count(len([]rune(v)), "character")))
			} else {
				*parts = append(*parts, name+"="+strconv.Quote(clip(plain(v), askedMax)))
			}
		case json.Number:
			*parts = append(*parts, name+"="+clip(v.String(), 20))
		case bool:
			*parts = append(*parts, name+"="+strconv.FormatBool(v))
		case nil:
		}
	}
}

func traceLine(s traceView) string {
	number := "  -"
	if s.Call > 0 {
		number = fmt.Sprintf("%3d", s.Call)
	}
	line := fmt.Sprintf("%s. %s", number, s.Tool)
	if s.Asked != "" {
		line += " " + s.Asked
	}
	return line + " -> " + outcomeWords(s.Outcome)
}

func outcomeWords(outcome string) string {
	switch outcome {
	case agent.OutcomeOK:
		return "ok"
	case agent.OutcomeError:
		return "the lookup failed"
	case agent.OutcomeUnknownTool:
		return "refused: sully has no such tool"
	case agent.OutcomeBadArguments:
		return "refused: sully could not read what it asked for"
	case agent.OutcomeRefused:
		return "refused: the engine can only read"
	case agent.OutcomeOverBudget:
		return "not run: the lookups had run out"
	}
	return outcome
}

// plainLines is plain for text of several lines, such as an answer: the line breaks stay, and whatever
// else could repaint a terminal goes.
func plainLines(text string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRightFunc(strings.Map(func(r rune) rune {
			if r == '\t' {
				return r
			}
			if unicode.IsControl(r) || r == 0x2028 || r == 0x2029 || (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) {
				return ' '
			}
			return r
		}, line), unicode.IsSpace)
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func itOrThem(n int) string {
	if n == 1 {
		return "it"
	}
	return "them"
}

func wasOrWere(n int) string {
	if n == 1 {
		return "it was"
	}
	return "they were"
}
