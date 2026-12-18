package thunderbirdtest

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge/thunderbird/wire"
)

type transcript struct {
	Steps []struct {
		Name    string `json:"name"`
		Request struct {
			Op   string         `json:"op"`
			Args map[string]any `json:"args"`
		} `json:"request"`
		Reply any `json:"reply"`
	} `json:"steps"`
}

func loadTranscript(t *testing.T) transcript {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(Root(t), "testdata", "thunderbird", "transcript.json"))
	if err != nil {
		t.Fatal(err)
	}
	var tr transcript
	if err := json.Unmarshal(raw, &tr); err != nil {
		t.Fatal(err)
	}
	if len(tr.Steps) < 30 {
		t.Fatalf("transcript.json looks cut short: %d steps", len(tr.Steps))
	}
	return tr
}

// tidy makes two answers comparable, exactly as bridges/thunderbird/test/transcript.js does:
// wording is left out and listing tokens are blanked.
func tidy(v any) any {
	switch x := v.(type) {
	case []any:
		out := make([]any, len(x))
		for i, inner := range x {
			out[i] = tidy(inner)
		}
		return out
	case map[string]any:
		out := map[string]any{}
		for key, inner := range x {
			if _, wording := inner.(string); key == "message" && wording {
				continue
			}
			if key == "snap" {
				out[key] = "*"
				continue
			}
			out[key] = tidy(inner)
		}
		return out
	}
	return v
}

// replay plays the recorded conversation through ask and checks every answer.
func replay(t *testing.T, ask func(op string, args json.RawMessage) wire.Reply) {
	t.Helper()
	var next map[string]any
	for _, step := range loadTranscript(t).Steps {
		args := map[string]any{}
		for k, v := range step.Request.Args {
			args[k] = v
		}
		if args["after"] == "$after" {
			args["after"] = nil
			if next != nil {
				args["after"] = map[string]any{"date": next["date"], "id": next["id"]}
			}
		}
		if args["snap"] == "$snap" {
			args["snap"] = ""
			if next != nil {
				args["snap"] = next["snap"]
			}
		}
		rawArgs, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		reply := ask(step.Request.Op, rawArgs)

		var got map[string]any
		if reply.OK {
			var result any
			if err := json.Unmarshal(reply.Result, &result); err != nil {
				t.Fatalf("%s: the answer is not valid JSON: %v", step.Name, err)
			}
			got = map[string]any{"ok": true, "result": result}
			if r, ok := result.(map[string]any); ok {
				if n, has := r["next"]; has {
					next, _ = n.(map[string]any)
				}
			}
		} else {
			if reply.Error == nil {
				t.Fatalf("%s: a failed answer without an error", step.Name)
			}
			got = map[string]any{"ok": false, "error": map[string]any{"code": reply.Error.Code, "message": reply.Error.Message}}
		}
		if want := tidy(step.Reply); !reflect.DeepEqual(tidy(got), want) {
			gotJSON, _ := json.MarshalIndent(tidy(got), "", "  ")
			wantJSON, _ := json.MarshalIndent(want, "", "  ")
			t.Errorf("%s: the stand-in answers\n%s\nthe real add-on answered\n%s", step.Name, gotJSON, wantJSON)
		}
	}
}

// TestStandInAnswersLikeTheRealAddon plays the conversation recorded from the real add-on
// (bridges/thunderbird/test/transcript.test.js checks the add-on against the same file).
func TestStandInAnswersLikeTheRealAddon(t *testing.T) {
	a := NewFakeAddon(t)
	replay(t, a.Answer)
}

// TestConversationThroughTheHost plays the same conversation over the socket, through the real
// host. The host refuses some of the requests itself; it must refuse them with the same error
// code the add-on would.
func TestConversationThroughTheHost(t *testing.T) {
	a := NewFakeAddon(t)
	conn, err := net.Dial("unix", a.Socket())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	id, events := uint64(0), 0 // the conversation only reads, so nothing in it is announced
	replay(t, func(op string, args json.RawMessage) wire.Reply {
		id++
		frame, err := json.Marshal(wire.Request{ID: id, Op: op, Args: args})
		if err != nil {
			t.Fatal(err)
		}
		if err := wire.WriteFrame(conn, frame); err != nil {
			t.Fatal(err)
		}
		for {
			_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
			payload, err := wire.ReadFrame(conn)
			if err != nil {
				t.Fatalf("%s: %v", op, err)
			}
			var env wire.Envelope
			if err := json.Unmarshal(payload, &env); err != nil {
				t.Fatal(err)
			}
			if env.Event != "" {
				events++
				continue
			}
			if env.ID == nil || *env.ID != id {
				t.Fatalf("an answer that does not belong to request %d: %s", id, payload)
			}
			return wire.Reply{ID: id, OK: env.OK, Result: env.Result, Error: env.Error}
		}
	})
	if events != 0 {
		t.Errorf("%d events during a conversation that only reads: something in it changed mail", events)
	}
}

func TestStandInKnobs(t *testing.T) {
	a := NewFakeAddon(t)
	if got := a.Where("account1", "g1.invoice@mail.acme.example"); !reflect.DeepEqual(got, []string{"INBOX", "[Gmail]/All Mail"}) {
		t.Errorf("Where = %v", got)
	}
	a.Put("account2", "Inbox", Message{ID: "new@contoso.example", Date: time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC), Subject: "Hello"})
	if got := a.Where("account2", "new@contoso.example"); !reflect.DeepEqual(got, []string{"Inbox"}) {
		t.Errorf("Where = %v", got)
	}
	a.Remove("account2", "Inbox", "new@contoso.example")
	if got := a.Where("account2", "new@contoso.example"); got != nil {
		t.Errorf("after Remove, Where = %v", got)
	}
	if got := a.FolderPaths("account3"); !reflect.DeepEqual(got, []string{"INBOX", "Saved Search", "Sent", "Templates", "Trash"}) {
		t.Errorf("FolderPaths = %v", got)
	}
	a.Answer(wire.OpPing, nil)
	a.Answer("delete", nil)
	if a.Count(wire.OpPing) != 1 || !reflect.DeepEqual(a.Requests(), []string{"ping", "delete"}) {
		t.Errorf("Requests = %v", a.Requests())
	}

	// Stopping and starting again, as when Thunderbird is closed and opened.
	a.Stop()
	if _, err := net.Dial("unix", a.Socket()); err == nil {
		t.Error("the socket still answers after Stop")
	}
	a.Stop() // twice is fine
	a.Start()
	a.Start()
	conn, err := net.Dial("unix", a.Socket())
	if err != nil {
		t.Fatalf("after Start: %v", err)
	}
	_ = conn.Close()
}

// The made-up mailbox is found from the folder the test runs in, so a test program built in one
// place still works when the repository is somewhere else.
func TestRootIsFoundFromWhereTheTestRuns(t *testing.T) {
	repo := t.TempDir()
	deep := filepath.Join(repo, "internal", "bridge", "thunderbird", "thunderbirdtest")
	nested := filepath.Join(repo, "tools")
	for _, dir := range []string{deep, nested, filepath.Join(repo, "testdata", "thunderbird")} {
		if err := os.MkdirAll(dir, 0o755); err != nil { // #nosec G301 -- test folder
			t.Fatal(err)
		}
	}
	for _, file := range []string{filepath.Join(repo, "go.mod"), filepath.Join(nested, "go.mod"), filepath.Join(repo, mailboxFile)} {
		if err := os.WriteFile(file, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, from := range map[string]string{"the top folder": repo, "a package folder": deep, "a folder with a go.mod of its own": nested} {
		if got, ok := rootAbove(from); !ok || got != repo {
			t.Errorf("from %s: %q, %v; want %q", name, got, ok, repo)
		}
	}
	if got, ok := rootAbove(t.TempDir()); ok {
		t.Errorf("a folder outside any repository gave %q", got)
	}

	// Here and now: this package's own folder leads to the real repository.
	here, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	want, ok := rootAbove(here)
	if !ok {
		t.Fatalf("no repository above %s", here)
	}
	if got := Root(t); got != want {
		t.Errorf("Root = %q, want %q", got, want)
	}
	if _, err := os.Stat(filepath.Join(Root(t), mailboxFile)); err != nil {
		t.Errorf("the made-up mailbox is not where Root says: %v", err)
	}
}
