package main

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
	"github.com/agentic-incubator/sully/internal/bridge/applemail/applemailtest"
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

// One long day with sully, start to finish, through every command. At the end the made-up Mail must
// show that sully only ever asked it for two changes: "make sure this folder exists" and "move these
// messages". Along the way every --json output must be one object with snake_case keys, and nothing
// sully prints may hold a word from a message (the harness checks that on every run).
func TestCLIChangesOnlyEnsureAndMove(t *testing.T) {
	w := newWorld(t)
	w.settings("[file]\ndelay = \"0\"\nbatch = 2\n")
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
		w.mailSyncs()
	}

	step("accounts")
	object(exitOK, "accounts", "--json")
	step("accounts", "use", applemailtest.GmailAddress)
	object(exitOK, "accounts", "use", "--all", "--json")
	step("bridge", "probe", "--out", w.config+".probe.txt")
	step("bridge", "install")
	step("sync")
	object(exitOK, "sync", "--json")
	object(exitOK, "sync", "--full", "--json")
	object(exitOK, "file", "--dry-run", "--json")
	object(exitOK, "file", "--dry-run", "--backfill", "--json")
	step("config", "rule", "add", "--from", "*@northwind.example", "--keep")
	object(exitOK, "config", "rule", "list", "--json")
	object(exitOK, "config", "show", "--json")
	object(exitOK, "config", "get", "file.batch", "--json")
	object(exitOK, "schedule", "show", "--json")

	// New mail arrives and the watcher files it.
	w.now = start.Add(10 * time.Minute)
	w.deliver(mail{subject: "new", received: start.Add(5 * time.Minute)})
	w.deliver(mail{account: outlook, subject: "new", received: start.Add(5 * time.Minute)})
	w.deliver(mail{subject: "kept", from: senderSentinel + "@northwind.example", received: start.Add(6 * time.Minute)})
	w.deliver(mail{account: outlook, sent: true, subject: "new sent", to: []string{"pat@fabrikam.example"}, received: start.Add(7 * time.Minute)})
	step("watch", "--once")
	step("watch", "--once")
	object(exitFailure, "file", "--backfill", "--json") // nobody to ask
	object(exitOK, "file", "--backfill", "--yes", "--json")
	step("file")
	object(exitFailure, "unfile", "--since", "1h", "--json") // nobody to ask
	object(exitOK, "unfile", "--since", "1h", "--yes", "--json")
	w.mailSyncs()
	step("watch", "--once")
	object(exitOK, "file", "--refile", "--json")
	w.mailSyncs()
	step("unfile", "--folder", "2026/11", "--yes")
	step("unfile", "--all", "--yes")
	step("file", "--backfill", "--refile", "--yes")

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
	if jsonRuns < 15 {
		t.Errorf("only %d --json outputs were checked", jsonRuns)
	}

	// What the made-up Mail was asked for, all day long.
	state := w.mailApp()
	asked := map[string]int{}
	for _, call := range state.Calls {
		asked[call.Script]++
		switch call.Script {
		case scripts.Ping, scripts.Accounts: // these only ask
		case scripts.EnsureMailbox, scripts.Move: // the only two changes sully may ask for
		default:
			t.Errorf("sully ran the script %q with %s", call.Script, call.Arg)
		}
	}
	if asked[scripts.EnsureMailbox] == 0 || asked[scripts.Move] == 0 {
		t.Fatalf("the day asked for no folder or no move, so this test proves nothing: %v", asked)
	}
	if asked[scripts.Body] != 0 {
		t.Errorf("sully read the text of %d messages", asked[scripts.Body])
	}
	// Nothing was deleted, added or rewritten: the same messages, each with the same text, and the
	// same accounts. The only new folders are month folders.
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
	month := regexp.MustCompile(`^2026(/(10|11|12))?$`)
	for _, box := range state.Mailboxes {
		if !known[box.Account+" "+box.Path] && !month.MatchString(box.Path) {
			t.Errorf("sully created the folder %q", box.Path)
		}
	}
}
