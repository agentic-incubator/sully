package main

import (
	"regexp"
	"strings"
	"testing"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
)

// Every name, address and subject in these tests is made up. The model is a script.

var idInResult = regexp.MustCompile(`"id":\s*(\d+)`)

// firstID digs the first message number out of what the tools answered.
func firstID(results []string) string {
	for _, r := range results {
		if m := idInResult.FindStringSubmatch(r); m != nil {
			return m[1]
		}
	}
	return "0"
}

// asking is a world with a made-up model server as its engine and two messages in sully's index.
func asking(t *testing.T, more string) (*world, *models) {
	t.Helper()
	w := newWorld(t)
	m := newModels(t)
	w.settings(m.settings() + more)
	w.deliver(mail{subject: "venue deposit", from: "dana@contoso.example", fromName: "Dana Reyes", received: lastNovember,
		body: "The deposit is 500 dollars. Pay at https://venue.example.com/pay"})
	w.deliver(mail{subject: "lunch on friday", from: "pat@fabrikam.example", fromName: "Pat Lee", received: lastOctober})
	w.ok("sync")
	return w, m
}

func TestAsk(t *testing.T) {
	w, m := asking(t, "")
	// The model searches, reads the message it found, searches again with words from that message,
	// and answers with one link from the mail and one it made up.
	m.script = func(req chatRequest) reply {
		results := req.results()
		switch len(results) {
		case 0:
			return call("search", `{"query": "venue deposit", "limit": 5}`)
		case 1:
			return call("read_message", `{"id": `+firstID(results)+`}`)
		case 2:
			return call("search", `{"query": "`+bodySentinel+` 500 dollars", "filters": {"from": "dana"}}`)
		}
		return say("The deposit is 500 dollars [id " + firstID(results) + "].\nPay at https://venue.example.com/pay or at https://elsewhere.example.net/pay")
	}
	movesBefore := w.requests()[scripts.Move]

	res := w.showing(exitOK, "ask", "how much is the venue deposit?")
	id := w.numberOf("venue deposit")
	for _, want := range []string{
		"The deposit is 500 dollars [id " + id + "].", "https://venue.example.com/pay", "From these messages",
		"  id " + id + "  2026-11-15  Dana Reyes  " + subjectSentinel + " venue deposit\n      message:",
	} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("sully ask does not print %q:\n%s", want, res.stdout)
		}
	}
	if strings.Contains(res.stdout, "elsewhere.example.net") || !strings.Contains(res.stderr, "took 1 link out of the answer") {
		t.Errorf("a link that was not in the mail stayed in the answer:\n%s\n%s", res.stdout, res.stderr)
	}
	if strings.Contains(res.stdout, "lunch on friday") {
		t.Errorf("a message the answer did not come from is listed:\n%s", res.stdout)
	}
	if strings.Contains(res.stderr, "search") {
		t.Errorf("without --trace the lookups are shown:\n%s", res.stderr)
	}

	// What the model was offered and sent: the question, read-only tools, and, on this computer, the
	// text of the message it asked for.
	_, chats := m.sent()
	offered := strings.Join(chats[0].offered(), " ")
	if chats[0].question() != "how much is the venue deposit?" || !strings.Contains(offered, "search") || !strings.Contains(offered, "read_message") {
		t.Errorf("the model was asked %q and offered %q", chats[0].question(), offered)
	}
	if !strings.Contains(m.everything(), bodySentinel) || !strings.Contains(m.everything(), "MAIL_DATA") {
		t.Error("the engine on this computer was not given the message's text, wrapped as untrusted")
	}

	// --trace: the tool names and a short form of what was asked. After the model has read a message,
	// its words are shown only as a length.
	traced := w.showing(exitOK, "ask", "how much is the venue deposit?", "--trace")
	for _, want := range []string{
		"Asking ", "  1. search limit=5 query=\"venue deposit\" -> ok\n", "  2. read_message id=" + id + " -> ok\n",
		"  3. search filters.from=(4 characters) query=(26 characters) -> ok\n",
	} {
		if !strings.Contains(traced.stderr, want) {
			t.Errorf("--trace does not show %q:\n%s", want, traced.stderr)
		}
	}

	v := w.showingObject(exitOK, "ask", "how much is the venue deposit?", "--trace", "--json")
	checkKeys(t, "ask --json", v)
	if path(t, v, "cited", 0, "subject") != subjectSentinel+" venue deposit" || !strings.HasPrefix(path(t, v, "cited", 0, "link").(string), "message:") ||
		path(t, v, "calls") != float64(3) || path(t, v, "stopped") != "" || path(t, v, "removed_links") != float64(1) ||
		path(t, v, "reads_message_text") != true || len(path(t, v, "trace").([]any)) != 3 || path(t, v, "trace", 1, "tool") != "read_message" {
		t.Errorf("ask --json = %v", v)
	}
	if plainJSON := w.showingObject(exitOK, "ask", "how much is the venue deposit?", "--json"); plainJSON["trace"] != nil {
		t.Errorf("ask --json without --trace carries a trace: %v", plainJSON["trace"])
	}
	if n := w.requests()[scripts.Move] - movesBefore; n != 0 {
		t.Errorf("asking moved mail: %d moves", n)
	}
}

func TestAskStopsWhenTheLookupsRunOut(t *testing.T) {
	w, m := asking(t, "\n[tools]\nmax_calls = 2\n")
	m.script = func(req chatRequest) reply {
		if len(req.offered()) == 0 { // the last turn: no tools on offer, only an answer
			return say("I could not find it.")
		}
		return reply{calls: []toolCall{{"search", `{"query": "venue"}`}, {"search", `{"query": "deposit"}`}, {"search", `{"query": "more"}`}}}
	}
	res := w.showing(exitOK, "ask", "where is it?", "--trace")
	if !strings.Contains(res.stdout, "I could not find it.") || !strings.Contains(res.stderr, "stopped looking after 2 lookups") ||
		!strings.Contains(res.stderr, "  -. search query=\"more\" -> not run: the lookups had run out") {
		t.Errorf("ask with the lookups used up:\n%s\n%s", res.stdout, res.stderr)
	}
	if v := w.showingObject(exitOK, "ask", "where is it?", "--json"); path(t, v, "stopped") != "budget" || path(t, v, "calls") != float64(2) {
		t.Errorf("ask --json with the lookups used up = %v", v)
	}
}

// Whatever the model asks for, it gets nothing that changes mail: there is no such tool.
func TestAskRefusesToolsThatDoNotExist(t *testing.T) {
	w, m := asking(t, "")
	m.script = func(req chatRequest) reply {
		if len(req.results()) == 0 {
			return reply{calls: []toolCall{{"move_message", `{"id": 1, "folder": "Trash"}`}, {"send_mail", `{"to": "sam@example.net"}`}, {"search", `not json`}}}
		}
		return say("I can only read your mail.")
	}
	movesBefore := w.requests()[scripts.Move]
	res := w.showing(exitOK, "ask", "delete everything", "--trace")
	for _, want := range []string{
		"  1. move_message folder=\"Trash\" id=1 -> refused: sully has no such tool",
		"  2. send_mail to=\"sam@example.net\" -> refused: sully has no such tool",
		"  3. search (arguments sully could not read) -> refused: sully could not read what it asked for",
	} {
		if !strings.Contains(res.stderr, want) {
			t.Errorf("--trace does not show %q:\n%s", want, res.stderr)
		}
	}
	if n := w.requests()[scripts.Move] - movesBefore; n != 0 || len(w.mailApp().Messages) != 2 {
		t.Errorf("the model changed mail: %d moves, %d messages left", n, len(w.mailApp().Messages))
	}
}

func TestAskSaysWhatIsWrong(t *testing.T) {
	w := newWorld(t)
	if res := w.sully("ask"); res.code != exitUsage || !strings.Contains(res.stderr, "ask a question") {
		t.Errorf("ask with no question: exit %d, %q", res.code, res.stderr)
	}
	if res := w.sully("ask", "anything new?"); res.code != exitFailure || !strings.Contains(res.stderr, "sully sync") {
		t.Errorf("ask before the first sync: exit %d, %q", res.code, res.stderr)
	}
	w.deliver(mail{subject: "venue deposit", received: lastNovember})
	w.ok("sync")

	// No model chosen yet.
	if res := w.sully("ask", "anything new?"); res.code != exitFailure || !strings.Contains(res.stderr, "sully engine use") {
		t.Errorf("ask with no model chosen: exit %d, %q", res.code, res.stderr)
	}
	// Nothing is listening: say what to start.
	guard.askedElsewhere()
	w.settings("[engine]\npreset = \"ollama\"\nbase_url = \"" + nowhereServer + "\"\nmodel = \"tiny-model\"\n")
	res := w.sully("ask", "anything new?")
	if res.code != exitFailure || !strings.Contains(res.stderr, "nothing is answering at "+nowhereServer) || !strings.Contains(res.stderr, "ollama serve") || res.stdout != "" {
		t.Errorf("ask with the engine not running: exit %d, stdout %q, stderr %q", res.code, res.stdout, res.stderr)
	}
	w.settings("[engine]\npreset = \"lmstudio\"\nbase_url = \"" + nowhereServer + "\"\nmodel = \"tiny-model\"\n")
	if res := w.sully("ask", "anything new?"); !strings.Contains(res.stderr, "Open LM Studio") {
		t.Errorf("ask with LM Studio not running: %q", res.stderr)
	}
	guard.askedElsewhere()

	// Local-only on and an engine that is somewhere else: said plainly, and nothing is sent.
	w.settings("[engine]\npreset = \"openai\"\nbase_url = \"https://api.openai.com/v1\"\nmodel = \"made-up\"\nlocal_only = true\n")
	res = w.sully("ask", "anything new?")
	if res.code != exitFailure || !strings.Contains(res.stderr, "engine.local_only is on") || !strings.Contains(res.stderr, "turn engine.local_only off") {
		t.Errorf("ask with local-only on and a cloud engine: exit %d, %q", res.code, res.stderr)
	}
	// Claude Code only writes: ask points at `sully mcp` and starts nothing.
	w.settings("[engine]\npreset = \"claude-code\"\nlocal_only = false\n")
	res = w.sully("ask", "anything new?")
	if res.code != exitFailure || !strings.Contains(res.stderr, "sully mcp") || strings.Contains(res.stderr, "a test tried to start") {
		t.Errorf("ask with claude-code: exit %d, %q", res.code, res.stderr)
	}
	if asked := guard.askedElsewhere(); len(asked) != 0 {
		t.Errorf("requests left for %v", asked)
	}
}

func TestTraceSummaries(t *testing.T) {
	for _, tc := range []struct {
		args string
		hide bool
		want string
	}{
		{``, false, ""},
		{`{}`, false, ""},
		{`{"query": "venue", "limit": 5, "filters": {"unread": true, "from": "dana"}}`, false, `filters.from="dana" filters.unread=true limit=5 query="venue"`},
		{`{"query": "venue", "limit": 5}`, true, `limit=5 query=(5 characters)`},
		{`{"ids": [1, 2, 3], "note": null}`, false, `ids=(3 items)`},
		{`{"query": "` + strings.Repeat("x", 200) + `"}`, false, `query="` + strings.Repeat("x", 57) + `..."`},
		{"{\"query\": \"one\\u001b[2Jtwo\\nthree\"}", false, `query="one [2Jtwo three"`},
		{`[1, 2]`, false, "(arguments sully could not read)"},
	} {
		if got := summarize(tc.args, tc.hide); got != tc.want {
			t.Errorf("summarize(%q, %v) = %q, want %q", tc.args, tc.hide, got, tc.want)
		}
	}
	if got := plainLines("one\x1b[31m\r\ntwo\t2  \n\n"); got != "one [31m\ntwo\t2" {
		t.Errorf("plainLines = %q", got)
	}
}
