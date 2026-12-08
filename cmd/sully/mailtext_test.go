package main

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Two of sully's rules, held at the command line, where everything is wired together:
//
//   - The text of a message is never written anywhere. It is read from the mail app's copy into memory,
//     shown to the model, and gone. A brief and a review hold what the model wrote and what sully counted.
//   - The model that writes a brief, reads a receipt or writes a review is offered no tools at all.
//
// Every name, address, order and amount here is made up.

// writerScript is the scripted model of these two tests. It writes a brief when it is shown the mail
// about the venue deposit, and otherwise reads receipts and writes a review's remarks. It never repeats
// what it was shown, so whatever of a mail's text turns up later was put there by sully.
func writerScript(t *testing.T) func(chatRequest) reply {
	receipts := receiptReader(t) // fails the test when a tool is offered
	return func(req chatRequest) reply {
		var shown strings.Builder
		for _, msg := range req.Messages {
			shown.WriteString(msg.Content + "\n")
		}
		if text := shown.String(); strings.Contains(text, "venue deposit") && !strings.Contains(text, "Write the remarks") {
			if len(req.offered()) != 0 {
				t.Errorf("the writer of a brief was offered the tools %v", req.offered())
			}
			return say(briefText)
		}
		return receipts(req)
	}
}

// mailTextIn returns the files under the given folders that hold a word from the text of a made-up
// message, and how many files it read.
func mailTextIn(t *testing.T, folders ...string) (holding []string, read int) {
	t.Helper()
	for _, folder := range folders {
		err := filepath.WalkDir(folder, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			data, err := os.ReadFile(path) //nolint:gosec // G304: a file in this test's own temporary folders
			if err != nil {
				return err
			}
			read++
			if bytes.Contains(data, []byte(canary)) || bytes.Contains(data, []byte(bodySentinel)) {
				holding = append(holding, path)
			}
			return nil
		})
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	return holding, read
}

func TestBriefAndReviewNeverWriteMailText(t *testing.T) {
	w, m, out := reviewing(t) // last year's receipts and a personal mail: each one's text holds the canary
	home := t.TempDir()
	t.Setenv("HOME", home)
	other := filepath.Join(t.TempDir(), "elsewhere")
	sheet := filepath.Join(out, "purchases-2025.csv")
	m.script = writerScript(t)

	var said strings.Builder // everything sully printed, all test long
	run := func(wantCode int, args ...string) result {
		t.Helper()
		w.showsMail = true // a brief and a review name senders and subjects; the text of a mail they never hold
		defer func() { w.showsMail = false }()
		res := w.sully(args...)
		if res.code != wantCode {
			t.Fatalf("sully %s: exit %d, want %d\nstdout:\n%s\nstderr:\n%s", strings.Join(args, " "), res.code, wantCode, res.stdout, res.stderr)
		}
		said.WriteString(res.stdout + res.stderr)
		return res
	}

	run(exitOK, "sync")
	w.fromRiley("venue deposit", start.Add(-2*time.Hour))
	w.newReceipt("NW-3", start.Add(-time.Hour))
	w.now = start.Add(time.Minute)

	// First with an engine that fails and quotes what it was sent in its answer. sully says so in its
	// own words: the engine's answer, with the mail in it, is printed nowhere and written nowhere.
	quoting, quoted := quotingServer(t)
	local := func(url string) string {
		return briefSettings(out, "") + "\n[engine]\npreset = \"ollama\"\nbase_url = \"" + url + "\"\nmodel = \"tiny-model\"\n"
	}
	w.settings(local(quoting))
	failed := run(exitFailure, "brief", "--now")
	if !strings.Contains(failed.stderr, "sully") || len(filesIn(t, out)) != 0 {
		t.Errorf("a brief with a failing engine: %q, and %d files written", failed.stderr, len(filesIn(t, out)))
	}
	run(exitFailure, "extract", "--year", "2025")
	run(exitOK, "extract", "--year", "2026", "--json") // one receipt the engine could not read: counted, and tried again later
	run(exitOK, "review", "--year", "2025")
	if !strings.Contains(quoted(), canary) {
		t.Fatal("the failing engine was never shown the text of a mail, so this part proves nothing")
	}

	// Then with an engine that works.
	w.settings(local(m.url))
	run(exitOK, "brief", "--now", "--json")
	w.now = start.Add(2 * time.Minute)
	run(exitOK, "brief", "--since", "7d", "--dry-run", "--print")
	run(exitOK, "brief", "--since", "2026-12-01", "--print", "--json")
	run(exitOK, "brief", "preview")
	run(exitOK, "extract", "--year", "2025")
	run(exitOK, "extract", "--year", "2026", "--json")
	run(exitOK, "review", "--year", "2025", "--csv", sheet, "--json")
	run(exitOK, "review", "--year", "2025", "--no-model", "--out", other)
	run(exitOK, "review", "--year", "2026")
	run(exitOK, "watch", "--once")

	// The model was shown the text: of the personal mail for the briefs, of each receipt for the rows.
	_, chats := m.sent()
	withText := 0
	for _, c := range chats {
		for _, msg := range c.Messages {
			if strings.Contains(msg.Content, canary) {
				withText++
				break
			}
		}
	}
	if withText < 6 { // three briefs at least, and four receipts
		t.Fatalf("only %d of the model's %d requests held the text of a mail, so this test proves little", withText, len(chats))
	}

	// And that is the only place it went. Not into what sully printed:
	if text := said.String(); strings.Contains(text, canary) || strings.Contains(text, bodySentinel) {
		t.Errorf("sully printed the text of a mail:\n%s", text)
	}
	// not into the index, the files SQLite keeps beside it, the settings, the briefs, the reviews, the
	// spreadsheet, or anything else in the folders sully may write to (both made-up home folders among them):
	holding, read := mailTextIn(t, filepath.Dir(w.db), filepath.Dir(w.config), out, other, home, filepath.Join(testRoot, "home"))
	for _, file := range holding {
		t.Errorf("%s holds the text of a mail", file)
	}
	// (The same search does find the text where it belongs: in the mail app's own copy.)
	if inMail, _ := mailTextIn(t, w.md.Dir); len(inMail) < len(lastYearsReceipts) {
		t.Fatalf("the search found the text of only %d mails in the made-up Mail folder, so it would miss it elsewhere too", len(inMail))
	}
	written := filesIn(t, out)
	for _, name := range []string{"review-2025.md", "review-2025.html", "review-2026.md", "purchases-2025.csv"} {
		if written[name] == "" {
			t.Errorf("%s was not written, so it was not checked: %d files in %s", name, len(written), out)
		}
	}
	if len(written) < 9 || read < len(written)+3 { // three briefs and a preview at least, two reviews, a spreadsheet; the index and the settings
		t.Errorf("only %d files were written and %d read, so this test proves little", len(written), read)
	}
	// The rows sully kept hold the merchant and the amount, as the model filled them in.
	if rows := written["purchases-2025.csv"]; !strings.Contains(rows, "Northwind Market") || !strings.Contains(rows, "42.00") {
		t.Errorf("the spreadsheet:\n%s", rows)
	}
}

// toolKeys are the ways a chat request can offer tools to a model, old and new.
var toolKeys = []string{"tools", "tool_choice", "parallel_tool_calls", "functions", "function_call"}

func TestBriefWriterGetsNoTools(t *testing.T) {
	w, m, out := reviewing(t)
	m.script = writerScript(t)
	// Everything that gives `sully ask` more tools is switched on. None of it reaches the writer.
	settings := func(engine string) {
		w.settings(briefSettings(out, "") + "\n[tools]\nsql = true\n" + engine)
	}
	settings("\n[engine]\npreset = \"ollama\"\nbase_url = \"" + m.url + "\"\nmodel = \"tiny-model\"\ntools = true\n")
	w.ok("sync")
	w.fromRiley("venue deposit", start.Add(-2*time.Hour))
	w.newReceipt("NW-3", start.Add(-time.Hour))
	w.now = start.Add(time.Minute)

	// writes runs a command that has the model write or read, and checks every request it made.
	checked := 0
	writes := func(args ...string) {
		t.Helper()
		before := len(m.rawChats())
		w.showing(exitOK, args...)
		requests := m.rawChats()[before:]
		if len(requests) == 0 {
			t.Errorf("sully %s asked the model nothing, so it proves nothing here", strings.Join(args, " "))
		}
		for _, req := range requests {
			checked++
			for _, key := range toolKeys {
				if _, has := req[key]; has {
					t.Errorf("sully %s: the model's request has %q: %s", strings.Join(args, " "), key, req[key])
				}
			}
			var messages []struct {
				Role      string          `json:"role"`
				ToolCalls json.RawMessage `json:"tool_calls"`
			}
			if err := json.Unmarshal(req["messages"], &messages); err != nil || len(messages) == 0 {
				t.Fatalf("sully %s: the request's messages: %v\n%s", strings.Join(args, " "), err, req["messages"])
			}
			for _, msg := range messages {
				if msg.Role == "tool" || len(msg.ToolCalls) != 0 {
					t.Errorf("sully %s: the request holds a tool's turn: %s", strings.Join(args, " "), req["messages"])
				}
			}
		}
	}

	writes("brief", "--scheduled")
	w.fromRiley("venue deposit, once more", start.Add(90*time.Second))
	w.now = start.Add(2 * time.Minute)
	writes("brief", "--now")
	writes("brief", "--since", "7d", "--dry-run", "--print")
	writes("brief", "preview")
	writes("extract", "--year", "2025")
	writes("review", "--year", "2025")

	// The same with an engine that is not on this computer and may read mail in full.
	settings(m.elsewhere(t) + "tools = true\n")
	writes("brief", "--since", "7d", "--dry-run")
	// The brief read the window's receipts already: a new one gives extract something to read.
	w.newReceipt("NW-4", start.Add(-30*time.Minute))
	w.ok("sync")
	writes("extract", "--year", "2026")
	writes("review", "--year", "2025")
	if checked < 12 {
		t.Errorf("only %d requests were checked", checked)
	}

	// `sully ask` is the one command whose model gets tools, and this server sees them when it does:
	// so their absence above is not something this test is blind to.
	m.mu.Lock()
	m.script = func(chatRequest) reply { return say("Nothing much.") }
	m.mu.Unlock()
	before := len(m.rawChats())
	w.showing(exitOK, "ask", "what is new?")
	asked := m.rawChats()[before:]
	if len(asked) == 0 || len(asked[0]["tools"]) == 0 {
		t.Fatalf("sully ask sent %d requests, the first without tools: this test could not tell", len(asked))
	}
}
