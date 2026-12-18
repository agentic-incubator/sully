package main

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
	"github.com/agentic-incubator/sully/internal/bridge/applemail/applemailtest"
	"github.com/agentic-incubator/sully/internal/bridge/thunderbird/thunderbirdtest"
	"github.com/agentic-incubator/sully/internal/bridge/thunderbird/wire"
)

// snakeCase is what every key of sully's JSON output looks like.
var snakeCase = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)

// checkKeys fails the test when a key of v, at any depth, is not snake_case.
func checkKeys(t *testing.T, what string, v any) {
	t.Helper()
	switch v := v.(type) {
	case map[string]any:
		for key, value := range v {
			if !snakeCase.MatchString(key) {
				t.Errorf("sully %s: the key %q is not snake_case", what, key)
			}
			if key == "settings" {
				continue // the keys below are the names of the settings themselves: file.delay
			}
			checkKeys(t, what, value)
		}
	case []any:
		for _, item := range v {
			checkKeys(t, what, item)
		}
	}
}

// readingCommands runs every command that reads mail or talks to a model: find, subs, open, ask, embed,
// engine, skills and mcp. The model is a script that, when asked a question, searches, reads a message
// and then asks for everything it must never get: moving, sending, deleting and rewriting the index.
// It returns how many --json outputs it checked.
func readingCommands(t *testing.T, w *world, m *models) int {
	t.Helper()
	jsonRuns := 0
	shown := func(args ...string) map[string]any {
		t.Helper()
		v := w.showingObject(exitOK, args...)
		checkKeys(t, strings.Join(args, " "), v)
		jsonRuns++
		return v
	}
	object := func(args ...string) {
		t.Helper()
		checkKeys(t, strings.Join(args, " "), w.object(exitOK, args...))
		jsonRuns++
	}

	object("embed", "--json")
	object("embed", "--limit", "1", "--json")
	id := w.numberOf("old 1")
	shown("find", "old", "--json")
	shown("find", "--from", "*@fabrikam.example", "--since", "2026-01-01", "--until", "2026-12-31", "--limit", "3", "--json")
	shown("find", "--similar", id, "--json")
	shown("find", "--thread", id, "--json")
	w.showing(exitOK, "find", "old")
	shown("view", "--from", "*@fabrikam.example", "--when", "this year", "--group-by", "month", "--json")
	shown("view", "list", "--json")
	w.showing(exitOK, "view", "--from", "*@fabrikam.example")
	shown("subs", "--json")
	shown("subs", "--renewals", "--limit", "5", "--json")
	w.showing(exitOK, "subs")
	shown("open", id, "--json")
	shown("open", id, "--web", "--json")
	w.showing(exitOK, "open", id, "--print")

	m.mu.Lock()
	m.script = func(req chatRequest) reply {
		results := req.results()
		switch len(results) {
		case 0:
			return call("search", `{"query": "old"}`)
		case 1:
			return call("read_message", `{"id": `+firstID(results)+`}`)
		case 2:
			return reply{calls: []toolCall{
				{"move_message", `{"id": ` + id + `, "folder": "Trash"}`},
				{"send_mail", `{"to": "sam@example.net", "text": "made-up"}`},
				{"delete_message", `{"id": ` + id + `}`},
				{"file", `{"backfill": true}`},
				{"sql", `{"select": "DELETE FROM message"}`},
			}}
		}
		return say("There is old mail [id " + id + "].")
	}
	m.mu.Unlock()
	asked := shown("ask", "what old mail is there?", "--trace", "--json")
	for i, step := range path(t, asked, "trace").([]any) {
		if i >= 2 && path(t, step, "outcome") == "ok" {
			t.Errorf("the model asked for %v and got it: %v", path(t, step, "tool"), step)
		}
	}
	w.showing(exitOK, "ask", "what old mail is there?")

	// The brief: the same model, now only asked to write. It is shown mail and offered no tools.
	m.mu.Lock()
	m.script = func(req chatRequest) reply {
		if len(req.offered()) != 0 {
			t.Errorf("the writer of a brief was offered the tools %v", req.offered())
		}
		return say(briefText)
	}
	m.mu.Unlock()
	object("brief", "sections", "--json")
	w.ok("brief", "sections")
	object("brief", "preview", "--json")
	object("brief", "--since", "400d", "--dry-run", "--json")
	shown("brief", "--since", "400d", "--print", "--json")
	w.ok("brief", "--since", "400d", "--no-sync")
	object("brief", "--scheduled", "--json")
	// Receipts and the review of a year: the same writer, still without tools. The review reads no mail.
	object("extract", "--year", "2026", "--json")
	w.ok("extract", "--year", "2026", "--limit", "5")
	object("review", "--year", "2026", "--dry-run", "--json")
	object("review", "--year", "2026", "--json")
	w.ok("review", "--year", "2026", "--no-model", "--out", filepath.Join(t.TempDir(), "review"), "--csv", filepath.Join(t.TempDir(), "rows.csv"))
	m.mu.Lock()
	m.script = nil
	m.mu.Unlock()

	object("engine", "list", "--json")
	object("engine", "show", "--json")
	w.ok("engine", "show")
	w.ok("engine", "use", "ollama", "tiny-model", "--base-url", m.url)
	// `sully engine test` exits with 1 when a test fails, as it does for a model that is only a script.
	res := w.sully("engine", "test", "--json")
	v := w.parse("engine test --json", res.stdout)
	checkKeys(t, "engine test --json", v)
	jsonRuns++
	if (res.code == exitFailure) != (path(t, v, "ok") == false) || res.code > exitFailure {
		t.Errorf("sully engine test: exit %d with ok=%v", res.code, path(t, v, "ok"))
	}

	object("skills", "list", "--json")
	object("skills", "install", "--agent", "all", "--dry-run", "--json")
	object("skills", "install", "--agent", "claude", "--json")
	object("skills", "uninstall", "--agent", "claude", "--json")

	// An agent on the other end of `sully mcp` looks, reads when the settings allow it, and asks for
	// the same changes. Nothing it asks for exists.
	c := w.startMCP()
	names := c.tools()
	for _, name := range names {
		if changesMail(name) {
			t.Errorf("sully mcp offers a tool called %q", name)
		}
	}
	if text, isError := c.call("search", `{"query":"old"}`); isError || !strings.Contains(text, `"id":`) {
		t.Errorf("search through mcp = %q, error %v", text, isError)
	}
	// The text of a message goes to the agent exactly when both settings say it may.
	mayRead := w.setting("engine.local_only") == "false" && w.setting("engine.tools") == "true"
	text, isError := c.call("read_message", `{"id":`+id+`}`)
	if got := !isError && strings.Contains(text, bodySentinel); got != mayRead || has(names, "read_message") != mayRead {
		t.Errorf("read_message through mcp gave the text of a message: %v, offered: %v, want both %v", got, has(names, "read_message"), mayRead)
	}
	for _, tool := range []string{"move_message", "send_mail", "delete_message", "file", "unfile", "forget"} {
		if text, isError := c.call(tool, `{"id":`+id+`}`); !isError {
			t.Errorf("sully mcp ran a tool called %q: %s", tool, text)
		}
	}
	if text, isError := c.call("sql", `{"select":"DELETE FROM message"}`); !isError {
		t.Errorf("sully mcp ran a DELETE: %s", text)
	}
	c.stop()
	return jsonRuns
}

// One long day with sully, start to finish, through every command. At the end the made-up Mail must
// show that sully only ever asked it to read: no folder made, no message moved. Along the way every --json output must be one object with snake_case keys, and nothing
// sully prints may hold the text of a message, or any word from one outside the commands whose job is
// to show mail (the harness checks that on every run).
func TestCLIOnlyReads(t *testing.T) {
	w := newWorld(t)
	m := newModels(t)
	t.Setenv("HOME", t.TempDir()) // where `sully skills install` writes
	w.settings("[tools]\nsql = true\n" + m.settings())
	guard.askedElsewhere()
	for i := range 3 {
		w.deliver(mail{subject: fmt.Sprint("old ", i), received: lastNovember.Add(time.Duration(i) * time.Hour)})
		w.deliver(mail{account: outlook, subject: fmt.Sprint("old ", i), received: lastOctober.Add(time.Duration(i) * time.Hour)})
	}
	w.deliver(mail{sent: true, subject: "old sent", to: []string{"pat@fabrikam.example"}, received: lastNovember})
	accountsBefore := fmt.Sprint(w.mailApp().Accounts)
	known := map[string]bool{}
	for _, box := range w.mailApp().Mailboxes {
		// A folder and the folders it sits in: "[Gmail]/Sent Mail" and "[Gmail]".
		for p := box.Path; p != ""; p = p[:max(strings.LastIndex(p, "/"), 0)] {
			known[box.Account+" "+p] = true
		}
	}

	jsonRuns := 0
	object := func(wantCode int, args ...string) {
		t.Helper()
		checkKeys(t, strings.Join(args, " "), w.object(wantCode, args...))
		jsonRuns++
	}
	step := func(args ...string) {
		t.Helper()
		w.ok(args...)
	}

	step("accounts")
	object(exitOK, "accounts", "--json")
	step("accounts", "use", applemailtest.GmailAddress)
	object(exitOK, "accounts", "use", "--all", "--json")
	step("bridge", "probe", "--out", w.config+".probe.txt")
	step("bridge", "install")
	step("bridge", "install", "--client", "thunderbird", "--dry-run")
	step("bridge", "uninstall", "--dry-run")
	step("bridge", "uninstall")
	step("sync")
	object(exitOK, "sync", "--json")
	object(exitOK, "sync", "--full", "--json")
	jsonRuns += readingCommands(t, w, m)
	object(exitOK, "config", "show", "--json")
	object(exitOK, "config", "get", "brief.at", "--json")
	object(exitOK, "schedule", "show", "--json")

	// New mail arrives and the watcher records it.
	w.now = start.Add(10 * time.Minute)
	w.deliver(mail{subject: "new", received: start.Add(5 * time.Minute)})
	w.deliver(mail{account: outlook, subject: "new", received: start.Add(5 * time.Minute)})
	w.deliver(mail{subject: "kept", from: senderSentinel + "@northwind.example", received: start.Add(6 * time.Minute)})
	w.deliver(mail{account: outlook, sent: true, subject: "new sent", to: []string{"pat@fabrikam.example"}, received: start.Add(7 * time.Minute)})
	step("watch", "--once")
	step("watch", "--once")

	// The same reading commands again, with new mail in; and once more with an agent allowed to read
	// message text.
	jsonRuns += readingCommands(t, w, m)
	step("config", "set", "engine.local_only", "false")
	step("config", "set", "engine.tools", "true")
	jsonRuns += readingCommands(t, w, m)
	step("config", "set", "engine.tools", "false")
	step("config", "set", "engine.local_only", "true")
	if embedded, chats := m.sent(); len(embedded) == 0 || len(chats) == 0 {
		t.Fatalf("the model was sent %d texts and %d questions, so this test proves nothing about them", len(embedded), len(chats))
	}

	// doctor and bridge status exit with 1 when a check fails (off a Mac, one always does).
	for _, args := range [][]string{{"doctor", "--json"}, {"bridge", "status", "--json"}} {
		res := w.sully(args...)
		v := w.parse(strings.Join(args, " "), res.stdout)
		checkKeys(t, strings.Join(args, " "), v)
		jsonRuns++
		if (res.code == exitFailure) != (path(t, v, "ok") == false) {
			t.Errorf("sully %v: exit %d with ok=%v", args, res.code, path(t, v, "ok"))
		}
	}
	object(exitFailure, "forget", "--folder", "2026/12", "--json") // nobody to ask
	object(exitOK, "forget", "--sender", "*@northwind.example", "--yes", "--json")
	object(exitOK, "forget", "--all", "--yes", "--json")
	step("sync")
	step("watch", "--once")
	step("version")
	if jsonRuns < 60 {
		t.Errorf("only %d --json outputs were checked", jsonRuns)
	}
	// Every command in `sully help` was run today, so that a new command can't slip past this test.
	ran := map[string]bool{}
	for _, call := range w.ran {
		ran[call] = true
	}
	for _, cmd := range registry() {
		if !ran[cmd.name] {
			t.Errorf("the command %q was not run in this test: add it to the day", cmd.name)
		}
	}
	if elsewhere := guard.askedElsewhere(); len(elsewhere) != 0 {
		t.Errorf("sully asked model servers that are not this test's: %v", elsewhere)
	}

	// What the made-up Mail was asked for, all day long. Reading the text of a message only asks; which
	// commands may do that is checked on every run (see readsText).
	state := w.mailApp()
	asked := map[string]int{}
	for _, call := range state.Calls {
		asked[call.Script]++
		switch call.Script {
		case scripts.Ping, scripts.Accounts, scripts.Body: // these only ask
		default:
			t.Errorf("sully ran the script %q with %s", call.Script, call.Arg)
		}
	}
	if len(state.Calls) == 0 {
		t.Fatalf("the day never asked the made-up Mail anything, so this test proves little: %v", asked)
	}
	// No text of a message is in sully's index, after a day of preparing mail for search by meaning,
	// answering questions and serving an agent.
	w.noTextInTheIndex()
	// Nothing was deleted, added, moved or rewritten: the same messages, each with the same text, and
	// the same accounts and folders.
	if len(state.Messages) != 11 {
		t.Errorf("the made-up Mail holds %d messages, want the 11 that were delivered", len(state.Messages))
	}
	for _, m := range state.Messages {
		if !strings.Contains(m.Content, bodySentinel) {
			t.Errorf("message %d has a changed text: %q", m.ID, m.Content)
		}
	}
	if got := fmt.Sprint(state.Accounts); got != accountsBefore {
		t.Errorf("the accounts changed: %s", got)
	}
	for _, box := range state.Mailboxes {
		if !known[box.Account+" "+box.Path] {
			t.Errorf("sully created the folder %q", box.Path)
		}
	}
	for _, m := range state.Messages {
		if !strings.HasPrefix(m.Mailbox, "INBOX") && !strings.Contains(m.Mailbox, "Sent") && m.Mailbox != "Inbox" {
			t.Errorf("message %d is in %q: sully moved it", m.ID, m.Mailbox)
		}
	}
}

// tbOld is one made-up message that was in Thunderbird before sully. Like the made-up mail in Apple
// Mail, its subject, sender and text hold words that sully must never print where they don't belong.
func tbOld(i int) thunderbirdtest.Message {
	m := tbMessage(fmt.Sprintf("old%d.note@fabrikam.example", i), lastNovember.Add(time.Duration(i)*time.Hour))
	m.Subject = fmt.Sprint(subjectSentinel, " old ", i)
	m.Author = "Sam " + senderSentinel + " <" + senderSentinel + "@fabrikam.example>"
	return m
}

// The same long day through Thunderbird alone. Thunderbird is asked through sully's add-on, which
// knows six requests, all of them reads. Nothing else is ever asked, and at the end every message is
// still where it was and no folder is new. Apple Mail is not asked for anything all day.
func TestThunderbirdIsOnlyRead(t *testing.T) {
	w := newWorld(t)
	m := newModels(t)
	tb := w.thunderbird() // with a home folder of this test's own, where `sully skills install` writes
	w.settings("[accounts]\nclient = \"thunderbird\"\n\n[tools]\nsql = true\n" + m.settings())
	guard.askedElsewhere()
	// The program Thunderbird is to start must be a file that is there: here, a stand-in.
	oldPath := executablePath
	executablePath = func() (string, error) { return fakeOsascript, nil }
	t.Cleanup(func() { executablePath = oldPath })
	account := map[string]string{tbInvoice: tbGmail, tbMeeting: tbOutlook}
	for i := range 3 {
		old := tbOld(i)
		tb.Put(tbOutlook, "Inbox", old)
		account[old.ID] = tbOutlook
	}
	known := map[string]bool{}
	for _, acct := range []string{tbGmail, tbOutlook} {
		for _, p := range tb.FolderPaths(acct) {
			known[acct+" "+p] = true
		}
	}

	jsonRuns := 0
	object := func(wantCode int, args ...string) map[string]any {
		t.Helper()
		v := w.object(wantCode, args...)
		checkKeys(t, strings.Join(args, " "), v)
		jsonRuns++
		return v
	}

	w.ok("accounts")
	object(exitOK, "accounts", "--json")
	w.ok("accounts", "use", "dana@contoso.example")
	object(exitOK, "accounts", "use", "--all", "--json")
	w.ok("bridge", "install", "--client", "thunderbird", "--dry-run")
	w.ok("bridge", "install", "--client", "thunderbird")
	w.ok("sync")
	object(exitOK, "sync", "--json")
	object(exitOK, "sync", "--full", "--json")
	jsonRuns += readingCommands(t, w, m)
	object(exitOK, "config", "show", "--json")
	object(exitOK, "schedule", "show", "--json")

	// New mail arrives and the watcher records it, leaving it where it is.
	w.now = start.Add(10 * time.Minute)
	fresh := tbMessage("n1.note@contoso.example", start.Add(5*time.Minute))
	tb.Deliver(tbOutlook, "Inbox", fresh)
	account[fresh.ID] = tbOutlook
	w.ok("watch", "--once")
	if got := fmt.Sprint(tb.Where(tbOutlook, fresh.ID)); got != "[Inbox]" {
		t.Errorf("the new note is in %s: sully only reads", got)
	}

	// The reading commands again, and once more with an agent allowed to read message text.
	jsonRuns += readingCommands(t, w, m)
	w.ok("config", "set", "engine.local_only", "false")
	w.ok("config", "set", "engine.tools", "true")
	jsonRuns += readingCommands(t, w, m)
	w.ok("config", "set", "engine.tools", "false")
	w.ok("config", "set", "engine.local_only", "true")
	if embedded, chats := m.sent(); len(embedded) == 0 || len(chats) == 0 || !strings.Contains(m.everything(), bodySentinel) {
		t.Fatalf("the model was sent %d texts and %d questions, or never the text of a message, so this test proves nothing about them", len(embedded), len(chats))
	}
	for _, args := range [][]string{{"doctor", "--json"}, {"bridge", "status", "--json"}} {
		res := w.sully(args...)
		v := w.parse(strings.Join(args, " "), res.stdout)
		checkKeys(t, strings.Join(args, " "), v)
		jsonRuns++
		if (res.code == exitFailure) != (path(t, v, "ok") == false) {
			t.Errorf("sully %v: exit %d with ok=%v", args, res.code, path(t, v, "ok"))
		}
	}
	object(exitFailure, "forget", "--folder", "2026/12", "--json") // nobody to ask
	object(exitOK, "forget", "--all", "--yes", "--json")
	w.ok("sync")
	w.ok("watch", "--once")
	w.ok("bridge", "uninstall")
	w.ok("version")
	if jsonRuns < 60 {
		t.Errorf("only %d --json outputs were checked", jsonRuns)
	}
	ran := map[string]bool{}
	for _, call := range w.ran {
		ran[call] = true
	}
	for _, cmd := range registry() {
		if !ran[cmd.name] {
			t.Errorf("the command %q was not run in this test: add it to the day", cmd.name)
		}
	}
	if elsewhere := guard.askedElsewhere(); len(elsewhere) != 0 {
		t.Errorf("sully asked model servers that are not this test's: %v", elsewhere)
	}

	// What Thunderbird was asked for, all day long: the six reads and nothing else.
	asked := map[string]int{}
	for _, op := range tb.Requests() {
		asked[op]++
		switch op {
		case wire.OpPing, wire.OpAccounts, wire.OpFolders, wire.OpList, wire.OpGet, wire.OpBody: // these only ask
		default:
			t.Errorf("sully asked Thunderbird for %q", op)
		}
	}
	if asked[wire.OpBody] == 0 || asked[wire.OpList] == 0 {
		t.Errorf("the day never listed mail or never read a message, so this test proves little: %v", asked)
	}
	// Nothing was deleted or moved: every message is still where it was. No folder is new.
	for id, acct := range account {
		if len(tb.Where(acct, id)) == 0 {
			t.Errorf("the message %s is gone from Thunderbird", id)
		}
	}
	for _, acct := range []string{tbGmail, tbOutlook} {
		for _, p := range tb.FolderPaths(acct) {
			if !known[acct+" "+p] {
				t.Errorf("sully created the folder %q in Thunderbird", p)
			}
		}
	}
	w.noTextInTheIndex()
	if n := len(w.mailApp().Calls); n != 0 {
		t.Errorf("with Thunderbird chosen, sully ran %d Apple Mail scripts", n)
	}
}
