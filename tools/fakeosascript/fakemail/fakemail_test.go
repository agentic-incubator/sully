package fakemail

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
)

const account = "11111111-2222-4333-8444-555555555555"

func newState() *State {
	return &State{
		Running:   true,
		Version:   "16.0",
		Accounts:  []Account{{ID: account, Name: "Made-up", Emails: []string{"dana@example.com"}, Type: "imap", Server: "imap.example.com"}},
		Mailboxes: []Mailbox{{Account: account, Path: "INBOX"}, {Account: account, Path: "2026"}},
		Messages: []Message{
			{ID: 1, Account: account, Mailbox: "INBOX", Content: "First made-up message."},
			{ID: 2, Account: account, Mailbox: "INBOX", Content: "Second made-up message."},
		},
	}
}

// answer runs a script and decodes the envelope it printed.
func answer(t *testing.T, s *State, script string, arg any) (ok bool, data map[string]any, code string) {
	t.Helper()
	argJSON, err := json.Marshal(arg)
	if err != nil {
		t.Fatal(err)
	}
	out, err := Run(s, scripts.MustSource(script), string(argJSON))
	if err != nil {
		t.Fatalf("%s: %v", script, err)
	}
	var env struct {
		OK    bool           `json:"ok"`
		Data  map[string]any `json:"data"`
		Error *struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("%s printed something that is not the envelope: %q", script, out)
	}
	if env.Error != nil {
		code = env.Error.Code
	}
	return env.OK, env.Data, code
}

func TestOnlySullysOwnScriptsRun(t *testing.T) {
	s := newState()
	ping := scripts.MustSource(scripts.Ping)
	for name, source := range map[string]string{
		"a stranger":         "function run(argv) { return 'hello'; }",
		"a changed script":   ping + "\n// one more line\n",
		"a borrowed marker":  scripts.MarkerPrefix + scripts.Body + "\nfunction run(argv) { return 'hello'; }",
		"an unknown name":    scripts.MarkerPrefix + "send\n",
		"a retired script":   scripts.MarkerPrefix + "move\n",
		"nothing at all":     "",
		"only the first row": strings.SplitN(ping, "\n", 2)[0],
	} {
		if out, err := Run(s, source, "{}"); err == nil {
			t.Errorf("%s was run and printed %q", name, out)
		}
	}
	if _, err := Run(s, ping, "not json"); err == nil {
		t.Error("an argument that is not JSON was accepted")
	}
	if len(s.Calls) != 0 {
		t.Errorf("refused runs were recorded: %+v", s.Calls)
	}
	// Every embedded script is one it knows how to play.
	all := scripts.Names()
	for _, name := range all {
		if _, err := Run(s, scripts.MustSource(name), "{}"); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(s.Calls) != len(all) {
		t.Errorf("%d runs recorded, want %d", len(s.Calls), len(all))
	}
}

func TestPingAndAccounts(t *testing.T) {
	s := newState()
	ok, data, _ := answer(t, s, scripts.Ping, struct{}{})
	if !ok || data["running"] != true || data["version"] != "16.0" {
		t.Errorf("ping: %v %v", ok, data)
	}
	ok, data, _ = answer(t, s, scripts.Accounts, struct{}{})
	if list, _ := data["accounts"].([]any); !ok || len(list) != 1 {
		t.Errorf("accounts: %v %v", ok, data)
	}

	s.Running = false
	ok, data, _ = answer(t, s, scripts.Ping, struct{}{})
	if !ok || data["running"] != false {
		t.Errorf("ping with Mail closed: %v %v", ok, data)
	}
	for _, script := range []string{scripts.Accounts, scripts.Body} {
		arg := map[string]any{"accountId": account, "mailbox": "INBOX", "id": 1}
		if ok, _, code := answer(t, s, script, arg); ok || code != "MAIL_NOT_RUNNING" {
			t.Errorf("%s with Mail closed: ok %v, code %q", script, ok, code)
		}
	}
}

func TestBody(t *testing.T) {
	s := newState()
	ok, data, _ := answer(t, s, scripts.Body, map[string]any{"accountId": account, "mailbox": "INBOX", "id": 1, "maxChars": 0})
	if !ok || data["content"] != "First made-up message." || data["truncated"] != false {
		t.Errorf("body: %v %v", ok, data)
	}
	ok, data, _ = answer(t, s, scripts.Body, map[string]any{"accountId": account, "mailbox": "INBOX", "id": 1, "maxChars": 5})
	if !ok || data["content"] != "First" || data["truncated"] != true {
		t.Errorf("cut body: %v %v", ok, data)
	}
	if ok, _, code := answer(t, s, scripts.Body, map[string]any{"accountId": account, "mailbox": "2026", "id": 1}); ok || code != "NOT_FOUND" {
		t.Errorf("wrong folder: %v %q", ok, code)
	}
}

func TestStateFile(t *testing.T) {
	s := newState()
	answer(t, s, scripts.Ping, struct{}{})
	path := filepath.Join(t.TempDir(), "state.json")
	if err := s.Save(path); err != nil {
		t.Fatal(err)
	}
	back, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(back.Messages) != 2 || !back.HasMailbox(account, "INBOX") || len(back.CallsOf(scripts.Ping)) != 1 {
		t.Errorf("state after a round trip: %+v", back)
	}
	if _, err := Load(filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Error("a missing state file was accepted")
	}
}
