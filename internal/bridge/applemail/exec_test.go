package applemail

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/applemail/applemailtest"
)

// These tests go the whole way a real run goes: the bridge starts a separate program, hands it the
// script on standard input and the JSON as the argument after "-", and reads one line back. The
// program is tools/fakeosascript, never the real osascript.

var (
	fakeOnce sync.Once
	fakePath string
)

// fakeOsascript builds the stand-in once for the whole test run.
func fakeOsascript(t *testing.T) string {
	t.Helper()
	fakeOnce.Do(func() {
		dir, err := os.MkdirTemp("", "sully-fakeosascript-")
		if err != nil {
			t.Fatal(err)
		}
		leftovers = append(leftovers, dir)
		fakePath = applemailtest.BuildFakeOsascriptIn(t, dir)
	})
	if fakePath == "" {
		t.Fatal("the stand-in for osascript could not be built")
	}
	return fakePath
}

// execFixture is a bridge that runs the stand-in program against a state file.
func execFixture(t *testing.T, timeout time.Duration, fill func(md *applemailtest.MailDir)) (*Bridge, *applemailtest.MailDir, string) {
	t.Helper()
	md := applemailtest.NewMailDir(t, applemailtest.VariantMacOS26)
	if fill != nil {
		fill(md)
	}
	statePath := applemailtest.WriteState(t, md.FakeMail())
	t.Setenv("FAKE_MAIL_STATE", statePath)
	b, err := New(Options{MailDir: md.Dir, AccountsDB: md.AccountsDB, Osascript: fakeOsascript(t), ScriptTimeout: timeout})
	if err != nil {
		t.Fatal(err)
	}
	b.osVersion = func(context.Context) (string, error) { return "27.2", nil }
	t.Cleanup(func() { _ = b.Close() })
	return b, md, statePath
}

// askAccounts runs the accounts script, the read most often asked of Mail.
func askAccounts(b *Bridge, ctx context.Context) error {
	var out json.RawMessage
	return b.runScript(ctx, scripts.Accounts, struct{}{}, &out)
}

func TestThroughTheOsascriptStandIn(t *testing.T) {
	b, _, statePath := execFixture(t, 30*time.Second, nil)

	var accounts struct {
		Accounts []json.RawMessage `json:"accounts"`
	}
	if err := b.runScript(ctx, scripts.Accounts, struct{}{}, &accounts); err != nil {
		t.Fatal(err)
	}
	if len(accounts.Accounts) == 0 {
		t.Fatal("no accounts through the stand-in")
	}

	// The health check goes through the same program.
	checks := checksByName(t, b)
	if bad := failed(checks); len(bad) != 0 {
		t.Errorf("failed checks: %v", bad)
	}
	if got := checks[CheckOsascript].Detail; got != "Found." {
		t.Errorf("osascript check %q", got)
	}

	// Only the read scripts ran: since 0.2.0 there are no others.
	state := applemailtest.ReadState(t, statePath)
	for _, c := range state.Calls {
		if c.Script != scripts.Ping && c.Script != scripts.Accounts && c.Script != scripts.Body {
			t.Errorf("the %q script ran", c.Script)
		}
	}
	if len(state.Calls) == 0 {
		t.Error("no script ran through the stand-in")
	}
}

func TestBodyThroughTheOsascriptStandIn(t *testing.T) {
	var id int64
	b, md, _ := execFixture(t, 30*time.Second, func(md *applemailtest.MailDir) {
		id = md.AddMessage(applemailtest.Message{Labels: []string{"INBOX"}, NoFile: true, Body: "Kept by Mail only: \"quotes\", a\ttab and ünïcode.\nSecond line."})
	})
	body, err := b.Body(ctx, bridge.MessageRef{AccountRef: gmail, FolderRef: md.MailboxURL(gmail, "INBOX"), Ref: itoa(id)}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if want := "Kept by Mail only: \"quotes\", a\ttab and ünïcode.\nSecond line."; body.Text != want {
		t.Errorf("got %q, want %q", body.Text, want)
	}
}

func TestAppleErrorsThroughTheOsascriptStandIn(t *testing.T) {
	cases := []struct {
		code string
		want error
	}{
		{"-1743", bridge.ErrPermission},
		{"-1744", bridge.ErrPermission},
		{"-600", bridge.ErrClientNotRunning},
		{"-1712", ErrTooSlow},
	}
	for _, c := range cases {
		t.Run(c.code, func(t *testing.T) {
			b, _, statePath := execFixture(t, 30*time.Second, nil)
			t.Setenv("FAKE_MAIL_ERROR", c.code)
			t.Setenv("FAKE_MAIL_ERROR_SCRIPTS", scripts.Accounts)
			if err := askAccounts(b, ctx); !errors.Is(err, c.want) {
				t.Errorf("accounts script: %v, want %v", err, c.want)
			}
			if state := applemailtest.ReadState(t, statePath); len(state.Calls) != 0 {
				t.Errorf("a failed run was recorded: %+v", state.Calls)
			}
		})
	}

	t.Run("only the accounts script is refused", func(t *testing.T) {
		b, _, _ := execFixture(t, 30*time.Second, nil)
		t.Setenv("FAKE_MAIL_ERROR", "-1743")
		t.Setenv("FAKE_MAIL_ERROR_SCRIPTS", scripts.Accounts)
		if err := askAccounts(b, ctx); !errors.Is(err, bridge.ErrPermission) {
			t.Errorf("accounts script: %v", err)
		}
		if bad := failed(checksByName(t, b)); len(bad) != 0 {
			t.Errorf("the ping was not refused, so the checks should pass: %v", bad)
		}
	})
}

func TestASlowMailIsCutOff(t *testing.T) {
	b, _, statePath := execFixture(t, 400*time.Millisecond, nil)
	t.Setenv("FAKE_MAIL_DELAY", "20s")

	start := time.Now()
	err := askAccounts(b, ctx)
	if !errors.Is(err, ErrTooSlow) {
		t.Fatalf("accounts script: %v, want ErrTooSlow", err)
	}
	if !strings.Contains(err.Error(), "400ms") {
		t.Errorf("the message should say how long was waited: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Errorf("took %s: the slow program was not stopped", elapsed)
	}
	if state := applemailtest.ReadState(t, statePath); len(state.Calls) != 0 {
		t.Errorf("the stopped run was recorded: %+v", state.Calls)
	}

	// The caller stopping is reported as a stop, not as a slow Mail.
	stopCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	if err := askAccounts(b, stopCtx); !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrTooSlow) {
		t.Errorf("caller's deadline: %v", err)
	}
}

func TestTheStandInRefusesAnythingElse(t *testing.T) {
	b, _, statePath := execFixture(t, 30*time.Second, nil)
	run := osascriptRunner{path: b.osascript}
	// A script that is not one of sully's, and one of sully's with a line added.
	ping := scripts.MustSource(scripts.Ping)
	for name, source := range map[string]string{
		"a stranger":     "function run(argv) { return 'hello'; }",
		"a changed ping": ping + "\n// one more line\n",
		"empty":          "",
	} {
		out, err := run.Run(ctx, source, "{}")
		var runErr *RunError
		if !errors.As(err, &runErr) || !strings.Contains(runErr.Stderr, "fakeosascript") {
			t.Errorf("%s: out %q, err %v", name, out, err)
		}
	}
	if _, err := run.Run(ctx, ping, "not json"); err == nil {
		t.Error("an argument that is not JSON was accepted")
	}
	out, err := run.Run(ctx, ping, "{}")
	if err != nil || !strings.Contains(string(out), `"running":true`) {
		t.Errorf("the real ping script: %q %v", out, err)
	}
	if state := applemailtest.ReadState(t, statePath); len(state.Calls) != 1 {
		t.Errorf("only the one good run should be recorded: %+v", state.Calls)
	}
}
