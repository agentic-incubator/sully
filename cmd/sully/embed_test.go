package main

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"time"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
)

// Every name, address and subject in these tests is made up. The only model servers are the made-up
// ones these tests start themselves, and an address on this computer where nothing listens.

// searchAt is a settings file that files at once and looks for the model for search by meaning at url.
func searchAt(url string) string {
	return "[file]\ndelay = \"0\"\n\n[embed]\nenabled = true\nbase_url = \"" + url + "\"\nmodel = \"tiny-embed\"\n"
}

// threeMessages delivers three old messages, each with a line of made-up text.
func (w *world) threeMessages() {
	w.t.Helper()
	for _, subject := range []string{"venue deposit", "team offsite", "invoice 1041"} {
		w.deliver(mail{subject: subject, received: lastNovember, body: "Made-up text about the " + subject + "."})
	}
}

// noTextInTheIndex fails the test when sully's index, or the files SQLite keeps beside it, hold the
// text of a message.
func (w *world) noTextInTheIndex() {
	w.t.Helper()
	for _, file := range []string{w.db, w.db + "-wal", w.db + "-shm"} {
		data, err := os.ReadFile(file) //nolint:gosec // G304: a file in this test's own temporary folder
		if err != nil {
			continue
		}
		if bytes.Contains(data, []byte(bodySentinel)) {
			w.t.Errorf("%s holds the text of a message", file)
		}
	}
}

func TestEmbed(t *testing.T) {
	w := newWorld(t)
	// Switched off, as these made-up computers start out: there is nothing to do, and sully says so.
	if res := w.sully("embed"); res.code != exitFailure || !strings.Contains(res.stderr, "switched off") || !strings.Contains(res.stderr, "sully config set embed.enabled true") {
		t.Errorf("embed with search by meaning off: exit %d, stderr %q", res.code, res.stderr)
	}
	for _, args := range [][]string{{"embed", "now"}, {"embed", "--limit", "-1"}, {"embed", "--limit", "many"}} {
		if res := w.sully(args...); res.code != exitUsage {
			t.Errorf("sully %v: exit %d, want a usage error", args, res.code)
		}
	}
	w.settings(searchAt(nowhereServer))
	if res := w.sully("embed"); res.code != exitFailure || !strings.Contains(res.stderr, "sully sync") {
		t.Errorf("embed before the first sync: exit %d, stderr %q", res.code, res.stderr)
	}

	// A sync only records: it says how much waits for search by meaning, and never asks the model,
	// so a model that does not answer changes nothing about it.
	w.threeMessages()
	res := w.ok("sync", "--json")
	v := w.parse("sync --json", res.stdout)
	if path(t, v, "prepared_for_search") != float64(0) || path(t, v, "waiting_for_search") != float64(3) || path(t, v, "new") != float64(3) {
		t.Errorf("sync --json with the model down = %v", v)
	}
	if strings.Contains(res.stderr, "Search by meaning:") || strings.Contains(res.stderr, "not answering") {
		t.Errorf("sync with the model down said: %q", res.stderr)
	}
	if res := w.ok("sync"); !strings.Contains(res.stdout, syncWaitingLine(3)) {
		t.Errorf("sync with the model down printed:\n%s", res.stdout)
	}
	res = w.sully("embed")
	if res.code != exitFailure || !strings.Contains(res.stdout, "Prepared 0 messages for search by meaning. 3 messages are still waiting.") ||
		!strings.Contains(res.stderr, "sully: stopped early: the model for search by meaning is not answering at "+nowhereServer) {
		t.Errorf("embed with the model down: exit %d\nstdout: %s\nstderr: %s", res.code, res.stdout, res.stderr)
	}
	v = w.object(exitFailure, "embed", "--json")
	checkKeys(t, "embed --json", v)
	if path(t, v, "prepared") != float64(0) || path(t, v, "waiting") != float64(3) || !strings.Contains(path(t, v, "problem").(string), "not answering") {
		t.Errorf("embed --json with the model down = %v", v)
	}
	if n := w.requests()[scripts.Body]; n != 0 {
		t.Errorf("%d messages were read for a server that is not there", n)
	}

	// The model answers. Two now, with how far it is on standard error; the rest after.
	m := newModels(t)
	w.settings(searchAt(m.url))
	guard.askedElsewhere()
	res = w.ok("embed", "--limit", "2", "--json")
	v = w.parse("embed --limit 2 --json", res.stdout)
	if path(t, v, "prepared") != float64(2) || path(t, v, "waiting") != float64(1) || path(t, v, "model") != "tiny-embed" || path(t, v, "problem") != "" {
		t.Errorf("embed --limit 2 --json = %v", v)
	}
	if !strings.Contains(res.stderr, "prepared 2 of 2") {
		t.Errorf("embed --limit 2 did not say how far it was: %q", res.stderr)
	}
	if res := w.ok("embed"); !strings.Contains(res.stdout, "Prepared 1 message for search by meaning. Nothing is waiting.") || !strings.Contains(res.stderr, "prepared 1 of 1") {
		t.Errorf("embed for the rest: stdout %q, stderr %q", res.stdout, res.stderr)
	}
	if res := w.ok("embed"); !strings.Contains(res.stdout, "All your mail is already prepared for search by meaning.") {
		t.Errorf("embed with nothing waiting: %q", res.stdout)
	}
	// The text went to the made-up model and nowhere else, and none of it is in sully's index.
	embedded, chats := m.sent()
	if len(embedded) != 3 || len(chats) != 0 || !strings.Contains(m.everything(), bodySentinel) || !strings.Contains(m.everything(), "Made-up text about the venue deposit") {
		t.Errorf("the model was sent %d texts and %d chats:\n%s", len(embedded), len(chats), m.everything())
	}
	if elsewhere := guard.askedElsewhere(); len(elsewhere) != 0 {
		t.Errorf("requests went to %v", elsewhere)
	}
	w.noTextInTheIndex()
	// Now a search finds mail by what it is about.
	if got := w.found("venue deposit", "--limit", "1"); !same(got, "venue deposit") {
		t.Errorf("find after embed = %v", got)
	}

	// A new message, and a sync with the model there: recorded, and left for the background.
	w.deliver(mail{subject: "parking permit", received: start.Add(time.Minute)})
	w.now = start.Add(2 * time.Minute)
	sentBefore, _ := m.sent()
	res = w.ok("sync")
	if !strings.Contains(res.stdout, syncWaitingLine(1)) || strings.Contains(res.stderr, "Search by meaning:") {
		t.Errorf("sync with the model there: stdout %q, stderr %q", res.stdout, res.stderr)
	}
	if embedded, _ := m.sent(); len(embedded) != len(sentBefore) {
		t.Errorf("a sync sent the model %d texts", len(embedded)-len(sentBefore))
	}

	// The server answers but does not have the model: one plain line that says how to get it.
	m.mu.Lock()
	m.noEmbedModel = true
	m.mu.Unlock()
	w.deliver(mail{subject: "library card", received: start.Add(3 * time.Minute)})
	w.now = start.Add(4 * time.Minute)
	res = w.ok("sync", "--json")
	if v := w.parse("sync --json", res.stdout); path(t, v, "prepared_for_search") != float64(0) || path(t, v, "waiting_for_search") != float64(2) {
		t.Errorf("sync --json without the model = %v", v)
	}
	if res := w.sully("embed"); res.code != exitFailure || !strings.Contains(res.stderr, "is not installed") || !strings.Contains(res.stderr, "ollama pull tiny-embed") {
		t.Errorf("embed without the model: exit %d, stderr %q", res.code, res.stderr)
	}

	// The server fails and quotes the text it was sent in its error. sully says in its own words that
	// it did not work, and repeats nothing the server wrote: that text is mail. (Every run in these
	// tests is checked for words from a message, so a quote that got through would fail right here.)
	m.mu.Lock()
	m.noEmbedModel, m.embedQuotes = false, true
	m.mu.Unlock()
	for _, args := range [][]string{{"embed"}, {"embed", "--json"}, {"watch", "--once"}} {
		res := w.sully(args...)
		if !strings.Contains(res.stdout+res.stderr, "did not work this time") || !strings.Contains(res.stdout+res.stderr, "sully engine test") {
			t.Errorf("sully %v with a server that quotes its input: exit %d\nstdout: %s\nstderr: %s", args, res.code, res.stdout, res.stderr)
		}
		if strings.Contains(res.stdout+res.stderr, "could not handle the input") {
			t.Errorf("sully %v repeated what the server wrote:\n%s%s", args, res.stdout, res.stderr)
		}
	}
	if embedded, _ := m.sent(); !strings.Contains(strings.Join(embedded, "\n"), bodySentinel) {
		t.Error("the server was never sent the text of a message, so this proves nothing")
	}
	w.noTextInTheIndex()
}

// The watcher that runs all day goes on recording and filing when the model for search by meaning is
// not there: one line in its log, and no end to the watching.
func TestTheWatcherKeepsGoingWithoutTheSearchModel(t *testing.T) {
	w := newWorld(t)
	w.settings(searchAt(nowhereServer))
	w.ok("sync")
	fresh := w.deliver(mail{subject: "parking permit", received: start.Add(time.Minute)})
	w.now = start.Add(10 * time.Minute)

	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	stderr, done := w.begin(ctx, "watch")
	waitFor(t, "the watcher's first check", func() bool { return strings.Contains(stderr.String(), "checking for new mail every") })
	w.places("after the watcher's first check", map[int64]string{fresh: "2026/12"})
	waitFor(t, "the line about search by meaning", func() bool { return strings.Contains(stderr.String(), "could not prepare new mail for search") })

	stop()
	var res result
	select {
	case res = <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("the watcher did not stop")
	}
	if res.code != exitOK {
		t.Errorf("the watcher ended with exit %d:\n%s", res.code, res.stderr)
	}
	// One line about the model, from the watch loop, which keeps that step apart: recording and filing
	// did not fail, and a failed one of those is what makes the watcher check less often.
	if strings.Count(res.stderr, "could not prepare new mail for search") != 1 || !strings.Contains(res.stderr, "not answering at "+nowhereServer) ||
		!strings.Contains(res.stderr, "Mail is still checked and filed as usual") ||
		strings.Contains(res.stderr, "sully will keep trying") || !strings.Contains(res.stderr, "filed 1 message: INBOX -> 2026/12") {
		t.Errorf("the watcher's log with the model down:\n%s", res.stderr)
	}
	w.noMailText("watch", res.stderr)
}

// syncWaitingLine is what a sync prints when n messages wait for search by meaning.
func syncWaitingLine(n int) string {
	return countAre(n, "message") + " waiting for search by meaning:"
}

// A sync records and stops there, even with the model up and mail waiting: it reads no message text
// and sends nothing to the model. The background does that.
func TestSyncOnlyRecords(t *testing.T) {
	w := newWorld(t)
	m := newModels(t)
	w.settings(searchAt(m.url))
	w.threeMessages()
	res := w.ok("sync")
	if !strings.Contains(res.stdout, syncWaitingLine(3)) || !strings.Contains(res.stdout, "`sully embed` does them all now") {
		t.Errorf("a sync with mail waiting:\n%s", res.stdout)
	}
	if strings.Count(res.stdout, "search by meaning") != 1 {
		t.Errorf("a sync should say one line about search by meaning:\n%s", res.stdout)
	}
	if embedded, _ := m.sent(); len(embedded) != 0 {
		t.Errorf("a sync sent the model %d texts", len(embedded))
	}
	if n := w.requests()[scripts.Body]; n != 0 {
		t.Errorf("a sync read %d message bodies", n)
	}
	if v := w.object(exitOK, "sync", "--json"); path(t, v, "prepared_for_search") != float64(0) || path(t, v, "waiting_for_search") != float64(3) {
		t.Errorf("sync --json = %v", v)
	}
	// Switched off: not a word about it.
	w.settings("")
	if res := w.ok("sync"); strings.Contains(res.stdout, "search by meaning") {
		t.Errorf("a sync with search by meaning off:\n%s", res.stdout)
	}
}

// With local-only on, an embedding model somewhere else is refused by the settings themselves: no
// command gets as far as sending anything.
func TestEmbedKeepsTheLocalOnlyPromise(t *testing.T) {
	w := newWorld(t)
	w.threeMessages()
	w.ok("sync")
	w.settings("[engine]\nlocal_only = true\nbase_url = \"" + nowhereServer + "\"\n\n[embed]\nenabled = true\nbase_url = \"https://models.example.com/v1\"\nmodel = \"tiny-embed\"\n")
	guard.askedElsewhere()
	for _, args := range [][]string{{"embed"}, {"embed", "--scheduled"}, {"sync"}, {"watch", "--once"}} {
		res := w.sully(args...)
		if res.code != exitFailure || !strings.Contains(res.stderr, "local_only") {
			t.Errorf("sully %v with an embedding model elsewhere and local-only on: exit %d, stderr %q", args, res.code, res.stderr)
		}
	}
	if asked := guard.askedElsewhere(); len(asked) != 0 {
		t.Errorf("with local-only on, sully asked %v", asked)
	}
	if n := w.requests()[scripts.Body]; n != 0 {
		t.Errorf("%d messages were read", n)
	}
}

func TestTheWatcherFilesThenPreparesForSearch(t *testing.T) {
	w := newWorld(t)
	m := newModels(t)
	w.settings(searchAt(m.url))
	w.ok("sync")
	fresh := w.deliver(mail{subject: "parking permit", received: start.Add(time.Minute), body: "Made-up text about parking."})
	w.now = start.Add(10 * time.Minute)
	res := w.ok("watch", "--once")
	w.places("after one check", map[int64]string{fresh: "2026/12"})
	filed := strings.Index(res.stderr, "filed 1 message: INBOX -> 2026/12")
	prepared := strings.Index(res.stderr, "prepared 1 message for search by meaning")
	if filed < 0 || prepared < 0 || prepared < filed {
		t.Errorf("the watcher should file first and prepare for search after:\n%s", res.stderr)
	}
	if embedded, _ := m.sent(); len(embedded) != 1 || !strings.Contains(embedded[0], "parking") {
		t.Errorf("the model was sent %q", embedded)
	}
	w.noTextInTheIndex()
	// Who writes how often is worked out by the watcher too, once a day.
	if at, err := w.index().Meta(context.Background(), metaSenderStats); err != nil || at == "" {
		t.Errorf("the watcher did not note when it worked out who writes how often: %q, %v", at, err)
	}

	// The model stops answering. The watcher says so in one line, files all the same, and ends well.
	w.mailSyncs()
	w.settings(searchAt(nowhereServer))
	later := w.deliver(mail{subject: "library card", received: start.Add(11 * time.Minute)})
	w.now = start.Add(20 * time.Minute)
	res = w.ok("watch", "--once")
	w.places("with the model down", map[int64]string{later: "2026/12"})
	if strings.Count(res.stderr, "search by meaning:") != 1 || !strings.Contains(res.stderr, "not answering at "+nowhereServer) ||
		!strings.Contains(res.stderr, "sully goes on recording and filing") || !strings.Contains(res.stderr, "filed 1 message") {
		t.Errorf("the watcher with the model down said:\n%s", res.stderr)
	}
}

func TestDoctorChecksTheModels(t *testing.T) {
	w := newWorld(t)
	w.ok("sync")
	doctor := func() (map[string]map[string]any, int) {
		t.Helper()
		res := w.sully("doctor", "--json")
		out := map[string]map[string]any{}
		for _, c := range path(t, w.parse("doctor --json", res.stdout), "checks").([]any) {
			check := c.(map[string]any)
			out[check["name"].(string)] = check
		}
		for _, name := range []string{"Engine", "Search by meaning", "Agents (sully mcp)"} {
			if out[name] == nil {
				t.Fatalf("doctor has no line called %q: %v", name, out)
			}
		}
		return out, res.code
	}
	is := func(c map[string]any, ok, warning bool, words ...string) bool {
		if c["ok"] != ok || c["warning"] != warning {
			return false
		}
		for _, word := range words {
			if !strings.Contains(c["detail"].(string)+"\n"+c["fix"].(string), word) {
				return false
			}
		}
		return true
	}
	// The other checks of this made-up computer (no background service) fail whatever the models do,
	// so the lines are looked at one by one.

	// Nothing chosen yet, search by meaning off: two things to know, no problem.
	got, _ := doctor()
	if c := got["Engine"]; !is(c, true, true, "No engine is chosen yet", "sully engine use ollama <model>") {
		t.Errorf("with no engine chosen, Engine = %v", c)
	}
	if c := got["Search by meaning"]; !is(c, true, false, "Switched off") {
		t.Errorf("with search by meaning off, Search by meaning = %v", c)
	}
	if c := got["Agents (sully mcp)"]; !is(c, true, false, "read_message is off", "sully help mcp") {
		t.Errorf("Agents = %v", c)
	}

	// Nothing chosen yet and no model server: still only something to know.
	w.settings(searchAt(nowhereServer))
	got, _ = doctor()
	if c := got["Search by meaning"]; !is(c, true, true, "not answering at "+nowhereServer, "ollama pull tiny-embed", "sully config set embed.enabled false") {
		t.Errorf("with no engine chosen and no model server, Search by meaning = %v", c)
	}
	human := w.sully("doctor")
	if !strings.Contains(human.stdout, "note     Engine") || !strings.Contains(human.stdout, "note     Search by meaning") || !strings.Contains(human.stdout, "What to do: Pick one") {
		t.Errorf("doctor for people, with nothing chosen yet:\n%s", human.stdout)
	}

	// An engine was chosen and its server is not there: now these are problems, with a way out.
	w.settings("[engine]\npreset = \"ollama\"\nbase_url = \"" + nowhereServer + "\"\nmodel = \"tiny-model\"\n\n" +
		"[embed]\nenabled = true\nbase_url = \"" + nowhereServer + "\"\nmodel = \"tiny-embed\"\n")
	got, code := doctor()
	if c := got["Engine"]; !is(c, false, false, "Nothing is answering at "+nowhereServer, "Ollama") {
		t.Errorf("with the engine's server down, Engine = %v", c)
	}
	if c := got["Search by meaning"]; !is(c, false, false, "not answering", "sully config set embed.enabled false") {
		t.Errorf("with an engine chosen and no model server, Search by meaning = %v", c)
	}
	if code != exitFailure {
		t.Errorf("doctor with the engine's server down: exit %d", code)
	}

	// Both answer and have their models.
	m := newModels(t)
	w.settings(m.settings())
	guard.askedElsewhere()
	got, _ = doctor()
	if c := got["Engine"]; !is(c, true, false, "tiny-model", "on this computer") {
		t.Errorf("with the engine there, Engine = %v", c)
	}
	if c := got["Search by meaning"]; !is(c, true, false, "tiny-embed", "sully embed") {
		t.Errorf("with the search model there, Search by meaning = %v", c)
	}
	// The server answers but has neither model.
	m.mu.Lock()
	m.names = []string{"another-model"}
	m.mu.Unlock()
	got, _ = doctor()
	if c := got["Engine"]; !is(c, true, true, "does not list a model called tiny-model", "ollama pull tiny-model") {
		t.Errorf("without the engine's model, Engine = %v", c)
	}
	if c := got["Search by meaning"]; !is(c, false, false, "does not have the model tiny-embed", "ollama pull tiny-embed") {
		t.Errorf("without the search model, Search by meaning = %v", c)
	}
	// doctor asked which models there are, and sent nothing else: no text, no question.
	if embedded, chats := m.sent(); len(embedded) != 0 || len(chats) != 0 {
		t.Errorf("doctor sent the model server %d texts and %d chats", len(embedded), len(chats))
	}
	if asked := guard.askedElsewhere(); len(asked) != 0 {
		t.Errorf("doctor asked %v", asked)
	}

	// An engine somewhere else is not contacted. Without its key it is a problem; with it, fine.
	cloud := "[engine]\npreset = \"openai\"\nbase_url = \"https://api.openai.com/v1\"\nmodel = \"made-up-model\"\napi_key_env = \"OPENAI_API_KEY\"\nlocal_only = false\n"
	w.settings(cloud)
	t.Setenv("OPENAI_API_KEY", "")
	got, _ = doctor()
	if c := got["Engine"]; !is(c, false, false, "OPENAI_API_KEY is not set", "sully never stores the key") {
		t.Errorf("a cloud engine without its key, Engine = %v", c)
	}
	t.Setenv("OPENAI_API_KEY", "made-up-key")
	got, _ = doctor()
	if c := got["Engine"]; !is(c, true, false, "made-up-model", "doctor does not contact it") || strings.Contains(c["detail"].(string), "made-up-key") {
		t.Errorf("a cloud engine with its key, Engine = %v", c)
	}
	if asked := guard.askedElsewhere(); len(asked) != 0 {
		t.Errorf("doctor contacted %v", asked)
	}
	// With local-only off and engine.tools on, an agent may read message text, and doctor says so.
	w.settings(cloud + "tools = true\n")
	got, _ = doctor()
	if c := got["Agents (sully mcp)"]; !is(c, true, false, "read_message is on", "It can't change anything") {
		t.Errorf("Agents with reading on = %v", c)
	}
	w.settings("[engine]\npreset = \"claude-code\"\nlocal_only = false\n")
	got, _ = doctor()
	if c := got["Engine"]; !is(c, true, false, "Claude Code") {
		t.Errorf("with Claude Code chosen, Engine = %v", c)
	}
	if n := w.requests()[scripts.Body]; n != 0 {
		t.Errorf("doctor read the text of %d messages", n)
	}
}
