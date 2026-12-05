package applemail

import (
	"context"
	"errors"
	"os"
	"strconv"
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
	if b.launch != nil {
		t.Fatal("a bridge with its own osascript must not be able to open the real Mail")
	}
	return b, md, statePath
}

func TestThroughTheOsascriptStandIn(t *testing.T) {
	var refs []bridge.MessageRef
	b, md, statePath := execFixture(t, 30*time.Second, func(md *applemailtest.MailDir) { refs = inboxRefs(md, 4) })

	folder, err := b.EnsureFolder(ctx, gmail, "2026/12")
	if err != nil {
		t.Fatal(err)
	}
	if folder.Path != "2026/12" || folder.Ref != md.MailboxURL(gmail, "2026/12") {
		t.Errorf("folder %+v", folder)
	}
	results, err := b.Move(ctx, refs, folder)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 4 {
		t.Fatalf("%d results", len(results))
	}
	for i, r := range results {
		if r.Err != nil {
			t.Errorf("message %d: %v", i, r.Err)
		}
	}

	state := applemailtest.ReadState(t, statePath)
	if !state.HasMailbox(gmail, "2026") || !state.HasMailbox(gmail, "2026/12") {
		t.Errorf("folders after the run: %+v", state.Mailboxes)
	}
	for _, r := range refs {
		id, _ := strconv.ParseInt(r.Ref, 10, 64)
		if where := state.Where(id); where != "2026/12" {
			t.Errorf("message %d is in %q", id, where)
		}
	}
	if len(state.CallsOf(scripts.EnsureMailbox)) != 1 || len(state.CallsOf(scripts.Move)) != 1 {
		t.Errorf("runs recorded: %+v", state.Calls)
	}

	// The health check goes through the same program.
	checks := checksByName(t, b)
	if bad := failed(checks); len(bad) != 0 {
		t.Errorf("failed checks: %v", bad)
	}
	if got := checks[CheckOsascript].Detail; got != "Found." {
		t.Errorf("osascript check %q", got)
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
		{"-1728", bridge.ErrNotFound},
		{"-1712", ErrTooSlow},
	}
	for _, c := range cases {
		t.Run(c.code, func(t *testing.T) {
			var refs []bridge.MessageRef
			b, _, statePath := execFixture(t, 30*time.Second, func(md *applemailtest.MailDir) { refs = inboxRefs(md, 2) })
			t.Setenv("FAKE_MAIL_ERROR", c.code)

			if _, err := b.EnsureFolder(ctx, gmail, "2026/12"); !errors.Is(err, c.want) {
				t.Errorf("EnsureFolder: %v, want %v", err, c.want)
			}
			results, err := b.Move(ctx, refs, bridge.Folder{AccountRef: gmail, Path: "2026/11"})
			switch c.want {
			case bridge.ErrPermission, bridge.ErrClientNotRunning:
				if !errors.Is(err, c.want) || results != nil {
					t.Errorf("Move: %d results, err %v; want no results and %v", len(results), err, c.want)
				}
			default:
				if err != nil || len(results) != 2 || !errors.Is(results[0].Err, c.want) || !errors.Is(results[1].Err, c.want) {
					t.Errorf("Move: %+v %v", results, err)
				}
			}
			state := applemailtest.ReadState(t, statePath)
			if len(state.Calls) != 0 || state.HasMailbox(gmail, "2026/12") {
				t.Errorf("the made-up Mail changed although every run failed: %+v", state.Calls)
			}
		})
	}

	t.Run("only the change is refused", func(t *testing.T) {
		b, _, _ := execFixture(t, 30*time.Second, nil)
		t.Setenv("FAKE_MAIL_ERROR", "-1743")
		t.Setenv("FAKE_MAIL_ERROR_SCRIPTS", scripts.EnsureMailbox+","+scripts.Move)
		if _, err := b.EnsureFolder(ctx, gmail, "2026/12"); !errors.Is(err, bridge.ErrPermission) {
			t.Errorf("EnsureFolder: %v", err)
		}
		if bad := failed(checksByName(t, b)); len(bad) != 0 {
			t.Errorf("the ping was not refused, so the checks should pass: %v", bad)
		}
	})
}

func TestASlowMailIsCutOff(t *testing.T) {
	var refs []bridge.MessageRef
	b, _, statePath := execFixture(t, 400*time.Millisecond, func(md *applemailtest.MailDir) { refs = inboxRefs(md, 30) })
	t.Setenv("FAKE_MAIL_DELAY", "20s")

	start := time.Now()
	_, err := b.EnsureFolder(ctx, gmail, "2026/12")
	if !errors.Is(err, ErrTooSlow) {
		t.Fatalf("EnsureFolder: %v, want ErrTooSlow", err)
	}
	if !strings.Contains(err.Error(), "400ms") {
		t.Errorf("the message should say how long was waited: %v", err)
	}

	results, err := b.Move(ctx, refs, bridge.Folder{AccountRef: gmail, Path: "2026/11"})
	if err != nil || len(results) != 30 {
		t.Fatalf("Move: %d results, %v", len(results), err)
	}
	for i, r := range results {
		if !errors.Is(r.Err, ErrTooSlow) {
			t.Fatalf("message %d: %v", i, r.Err)
		}
	}
	if !strings.Contains(results[29].Err.Error(), "not tried") {
		t.Errorf("the second batch should not have been tried: %v", results[29].Err)
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Errorf("took %s: the slow program was not stopped", elapsed)
	}
	if state := applemailtest.ReadState(t, statePath); len(state.Calls) != 0 {
		t.Errorf("the stopped runs still changed the made-up Mail: %+v", state.Calls)
	}

	// The caller stopping is reported as a stop, not as a slow Mail.
	stopCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	if _, err := b.EnsureFolder(stopCtx, gmail, "2026/12"); !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrTooSlow) {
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
