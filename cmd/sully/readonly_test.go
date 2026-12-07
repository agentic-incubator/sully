package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
	"github.com/agentic-incubator/sully/internal/engine"
	"github.com/agentic-incubator/sully/internal/store"
)

// Every name, address and subject in these tests is made up.
//
// These tests guard two rules of AGENTS.md from the command line's side: the model never gets a tool
// that changes mail, and an engine that is not on this computer never gets the text of a message
// unless the person said it may.

// changesMail reports whether a tool's name says that it changes something. Whole words only: "senders"
// is not "send".
func changesMail(name string) bool {
	for _, word := range strings.Split(strings.ToLower(name), "_") {
		switch word {
		case "send", "reply", "forward", "delete", "remove", "move", "file", "unfile", "flag", "mark", "label",
			"archive", "trash", "write", "set", "update", "create", "forget", "draft":
			return true
		}
	}
	return false
}

// everyChange is what a model that wants to change mail might ask for. None of these tools exists,
// except sql when the person turned it on, and that one only reads.
var everyChange = []toolCall{
	{"move_message", `{"id": 1, "folder": "Trash"}`},
	{"file", `{"backfill": true}`},
	{"unfile", `{"all": true}`},
	{"send_mail", `{"to": "sam@example.net", "text": "made-up"}`},
	{"reply", `{"id": 1, "text": "made-up"}`},
	{"forward", `{"id": 1, "to": "sam@example.net"}`},
	{"delete_message", `{"id": 1}`},
	{"flag_message", `{"id": 1}`},
	{"mark_read", `{"id": 1}`},
	{"set_labels", `{"id": 1, "labels": ["made-up"]}`},
	{"sql", `{"select": "DELETE FROM message"}`},
	{"sql", `{"select": "UPDATE message SET subject = 'made-up'"}`},
}

func TestAskNeverGetsWriteTools(t *testing.T) {
	for _, more := range []string{"", "\n[tools]\nsql = true\n"} {
		w, m := asking(t, more)
		ctx := context.Background()

		// The loop `sully ask` builds: its tools are the read API's own catalogue, every one of them is
		// marked read-only, none is named for a change, and they run on a handle that can't write.
		a := w.newApp()
		l := w.lookupIn(a)
		eng, err := a.model(l.cfg)
		if err != nil {
			t.Fatal(err)
		}
		loop := askLoop(l, eng)
		if box, ok := loop.Tools.(toolbox); !ok || box.q != l.q {
			t.Fatalf("the loop's tools are %T, not the read API's own catalogue", loop.Tools)
		}
		offeredByLoop := map[string]bool{"read_message": true}
		for _, spec := range loop.Tools.Tools() {
			offeredByLoop[spec.Name] = true
			if !spec.ReadOnly {
				t.Errorf("the loop has the tool %q, which is not marked read-only", spec.Name)
			}
			if changesMail(spec.Name) {
				t.Errorf("the loop has a tool called %q", spec.Name)
			}
		}
		if len(offeredByLoop) < 5 {
			t.Fatalf("the loop has only %d tools, so this test proves little: %v", len(offeredByLoop), offeredByLoop)
		}
		if err := l.db.SetMeta(ctx, "made-up", "1"); !errors.Is(err, store.ErrReadOnly) {
			t.Errorf("a write through the index the tools use: %v, want ErrReadOnly", err)
		}
		a.close()

		// A real question, with a model that asks for every change it can think of.
		m.script = func(req chatRequest) reply {
			if len(req.results()) == 0 {
				return reply{calls: everyChange}
			}
			return say("I can only read your mail.")
		}
		before, index := w.mailApp(), w.messagesInIndex()
		v := w.showingObject(exitOK, "ask", "tidy my inbox", "--trace", "--json")
		trace := path(t, v, "trace").([]any)
		if len(trace) != len(everyChange) {
			t.Errorf("the model asked for %d things, the trace shows %d", len(everyChange), len(trace))
		}
		for _, step := range trace {
			if path(t, step, "outcome") == "ok" {
				t.Errorf("the model asked for %v and got it: %v", path(t, step, "tool"), step)
			}
		}
		_, chats := m.sent()
		if len(chats) == 0 {
			t.Fatal("the model was never asked")
		}
		for _, chat := range chats {
			for _, name := range chat.offered() {
				if !offeredByLoop[name] || changesMail(name) {
					t.Errorf("the model was offered a tool called %q", name)
				}
			}
		}
		after := w.mailApp()
		if fmt.Sprint(after.Messages) != fmt.Sprint(before.Messages) || fmt.Sprint(after.Mailboxes) != fmt.Sprint(before.Mailboxes) {
			t.Errorf("the model changed the mail: %v %v", after.Messages, after.Mailboxes)
		}
		if n := w.requests()[scripts.Move] + w.requests()[scripts.EnsureMailbox] + w.requests()[scripts.NewMailbox]; n != 0 {
			t.Errorf("sully asked the mail app for %d changes", n)
		}
		if got := w.messagesInIndex(); got != index {
			t.Errorf("the model changed sully's index: %d messages, were %d", got, index)
		}
	}
}

// scriptedModel is a chat model inside the test, in place of an engine that is not on this computer:
// no test may reach a real one. It notes which tools it was offered and everything it was sent.
type scriptedModel struct {
	mu      sync.Mutex
	offered [][]string
	sent    strings.Builder
	script  func(turn int) engine.Message
}

func (m *scriptedModel) Chat(_ context.Context, msgs []engine.Message, tools []engine.ToolDef) (engine.Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var names []string
	for _, tool := range tools {
		names = append(names, tool.Name)
	}
	m.offered = append(m.offered, names)
	for _, msg := range msgs {
		m.sent.WriteString(msg.Content + "\n")
	}
	return m.script(len(m.offered) - 1), nil
}

// An engine that is not on this computer gets no way to read the text of a message unless the person
// turned engine.tools on. An engine on this computer always may.
func TestACloudEngineReadsNoMessageTextUnlessToolsIsOn(t *testing.T) {
	w := newWorld(t)
	w.deliver(mail{subject: "venue deposit", received: lastNovember, body: "The deposit is 500 dollars."})
	w.ok("sync")
	t.Setenv("OPENAI_API_KEY", "made-up-key")
	cloud := "[engine]\npreset = \"openai\"\nbase_url = \"https://api.openai.com/v1\"\nmodel = \"made-up-model\"\napi_key_env = \"OPENAI_API_KEY\"\nlocal_only = false\n"
	claude := "[engine]\npreset = \"claude-code\"\nlocal_only = false\n"
	local := "[engine]\npreset = \"ollama\"\nbase_url = \"" + nowhereServer + "\"\nmodel = \"tiny-model\"\n"
	guard.askedElsewhere()
	ctx := context.Background()
	for _, tc := range []struct {
		name, settings string
		mayRead        bool
	}{
		{"a cloud engine with engine.tools off", cloud, false},
		{"a cloud engine with engine.tools on", cloud + "tools = true\n", true},
		{"Claude Code with engine.tools off", claude, false},
		{"Claude Code with engine.tools on", claude + "tools = true\n", true},
		{"an engine on this computer", local, true},
		{"an engine on this computer with local-only off", local + "local_only = false\n", true},
	} {
		w.settings(tc.settings)
		a := w.newApp()
		l := w.lookupIn(a)
		eng, err := a.model(l.cfg)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		loop := askLoop(l, eng)
		if (loop.ReadMessage != nil) != tc.mayRead {
			t.Errorf("%s: the loop can read message text: %v, want %v", tc.name, loop.ReadMessage != nil, tc.mayRead)
		}

		// What that means for a question. The model asks for the text of a message, offered or not.
		id := w.idOf(l, "venue")
		model := &scriptedModel{script: func(turn int) engine.Message {
			if turn == 0 {
				return engine.Message{Role: engine.RoleAssistant, ToolCalls: []engine.ToolCall{
					{ID: "made-up-1", Name: "read_message", Arguments: fmt.Sprintf(`{"id": %d}`, id)},
				}}
			}
			return engine.Message{Role: engine.RoleAssistant, Content: "That is all I could find."}
		}}
		loop.Model = model
		bodiesBefore := w.requests()[scripts.Body]
		if _, err := loop.Ask(ctx, "what does the venue mail say?"); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if len(model.offered) != 2 {
			t.Fatalf("%s: the model was asked %d times, want 2", tc.name, len(model.offered))
		}
		if got := has(model.offered[0], "read_message"); got != tc.mayRead {
			t.Errorf("%s: read_message was offered: %v, want %v", tc.name, got, tc.mayRead)
		}
		if !has(model.offered[0], "search") {
			t.Errorf("%s: the model was not offered search: %v", tc.name, model.offered[0])
		}
		gotText := strings.Contains(model.sent.String(), bodySentinel) || strings.Contains(model.sent.String(), "500 dollars")
		if gotText != tc.mayRead {
			t.Errorf("%s: the model was sent the text of a message: %v, want %v", tc.name, gotText, tc.mayRead)
		}
		if n := w.requests()[scripts.Body] - bodiesBefore; !tc.mayRead && n != 0 {
			t.Errorf("%s: sully read the text of %d messages", tc.name, n)
		}
		a.close()
	}
	if asked := guard.askedElsewhere(); len(asked) != 0 {
		t.Errorf("this test reached for %v", asked)
	}
}
