package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/schedule"
)

// The tests in the other files call run in this process. The ones here build the sully program and
// start it the way a person or launchd does, to cover what only the real program has: main, the real
// clock, standard input that is not a terminal, and the signals that stop the watcher.

var builtSully struct {
	once sync.Once
	path string
	err  error
}

// sullyProgramForTest builds cmd/sully once for the whole run.
func sullyProgramForTest(t *testing.T) string {
	t.Helper()
	builtSully.once.Do(func() {
		builtSully.path = filepath.Join(testRoot, "bin", "sully-under-test")
		build := exec.Command("go", "build", "-o", builtSully.path, ".")
		build.Env = buildEnv // the go command's own environment, from before the tests changed it
		if out, err := build.CombinedOutput(); err != nil {
			builtSully.err = fmt.Errorf("building cmd/sully: %w\n%s", err, out)
		}
	})
	if builtSully.err != nil {
		t.Fatal(builtSully.err)
	}
	return builtSully.path
}

// command prepares the built program with this world's settings, index and made-up Mail. Its standard
// input is not a terminal, as under launchd or in a script.
func (w *world) command(args ...string) *exec.Cmd {
	w.t.Helper()
	cmd := exec.Command(sullyProgramForTest(w.t), append([]string{"--config", w.config, "--db", w.db}, args...)...)
	cmd.Env = append(os.Environ(), "TZ=UTC")
	return cmd
}

// program runs the built program to its end.
func (w *world) program(args ...string) result {
	w.t.Helper()
	cmd := w.command(args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if err != nil && cmd.ProcessState == nil {
		w.t.Fatalf("sully %s did not start: %v", strings.Join(args, " "), err)
	}
	res := result{code: cmd.ProcessState.ExitCode(), stdout: stdout.String(), stderr: stderr.String()}
	w.noMailText(strings.Join(args, " "), res.stdout+res.stderr)
	return res
}

func TestTheBuiltProgram(t *testing.T) {
	w := newWorld(t)
	old := w.deliver(mail{subject: "old", received: time.Now().Add(-40 * 24 * time.Hour)})
	mailFolder := w.mailFolder()

	if res := w.program("version"); res.code != exitOK || res.stdout != "sully "+version+"\n" {
		t.Errorf("version: exit %d, %q", res.code, res.stdout)
	}
	if res := w.program(); res.code != exitUsage || !strings.Contains(res.stderr, "Usage:") {
		t.Errorf("no command: exit %d, stderr %q", res.code, res.stderr)
	}
	if res := w.program("help"); res.code != exitOK || !strings.Contains(res.stdout, "sully watch [--once]") {
		t.Errorf("help: exit %d, %q", res.code, res.stdout)
	}
	first := w.program("sync", "--json")
	if v := w.parse("sync --json", first.stdout); first.code != exitOK || path(t, v, "first_sync") != true || path(t, v, "new") != float64(1) {
		t.Errorf("sync --json: exit %d, %v\n%s", first.code, v, first.stderr)
	}

	// Standard input is /dev/null here: nobody can be asked, so a backfill moves nothing.
	unattended := w.program("file", "--backfill")
	if unattended.code != exitFailure || !strings.Contains(unattended.stderr, needsYes) || strings.Contains(unattended.stderr, "[y/N]") {
		t.Errorf("backfill with nobody to ask: exit %d, stderr %q", unattended.code, unattended.stderr)
	}
	w.places("after a backfill with nobody to ask", map[int64]string{old: "INBOX"})

	// The watcher files new mail, and stops cleanly on the signals launchd, systemd and Ctrl-C send.
	for _, sig := range []os.Signal{syscall.SIGTERM, os.Interrupt} {
		arrived := time.Now()
		fresh := w.deliver(mail{subject: "fresh", received: arrived})
		cmd := w.command("watch")
		var stdout, stderr lockedBuffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		exited := make(chan error, 1)
		go func() { exited <- cmd.Wait() }()
		running := true
		waitFor(t, "the watcher's first check", func() bool {
			select {
			case err := <-exited:
				running = false
				t.Errorf("the watcher stopped by itself: %v\n%s", err, stderr.String())
				return true
			default:
				return strings.Contains(stderr.String(), "checking for new mail every")
			}
		})
		if !running {
			return
		}
		w.places("after the watcher's first check", map[int64]string{fresh: arrived.UTC().Format("2006/01"), old: "INBOX"})

		if err := cmd.Process.Signal(sig); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-exited:
			if err != nil {
				t.Errorf("the watcher after %v: %v, want a clean exit\n%s", sig, err, stderr.String())
			}
		case <-time.After(30 * time.Second):
			_ = cmd.Process.Kill()
			t.Fatalf("the watcher did not stop after %v", sig)
		}
		if got := stderr.String(); !strings.Contains(got, "sully stopped watching") || !strings.Contains(got, "filed 1 message: INBOX -> ") || stdout.String() != "" {
			t.Errorf("the watcher's log after %v:\n%s\nstdout: %q", sig, got, stdout.String())
		}
		w.noMailText("watch", stderr.String())
		w.mailSyncs()
		mailFolder = w.mailFolder() // the test itself just changed the made-up Mail folder
	}

	if res := w.program("watch", "--once"); res.code != exitOK {
		t.Errorf("watch --once after the watcher stopped: exit %d, stderr %q", res.code, res.stderr)
	}
	if after := w.mailFolder(); after != mailFolder {
		t.Errorf("the program changed the Mail folder itself.\nbefore:\n%s\nafter:\n%s", mailFolder, after)
	}
}

// The tests must not be able to reach anything real, whatever a test forgets to set up.
func TestTheTestsCannotReachRealMail(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	places := map[string]string{"the home folder": home}
	for _, key := range []string{"SULLY_MAIL_DIR", "SULLY_ACCOUNTS_DB", "SULLY_OSASCRIPT", "SULLY_CONFIG", "SULLY_DB", "FAKE_MAIL_STATE", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "SULLY_TB_SOCKET", "XDG_RUNTIME_DIR"} {
		places[key] = os.Getenv(key)
	}
	for name, place := range places {
		if !strings.HasPrefix(place, testRoot+string(filepath.Separator)) {
			t.Errorf("%s is %q, which is outside the tests' own temporary folder %s", name, place, testRoot)
		}
	}
	// With nothing set up, sully finds no Mail folder and no osascript: it fails and has asked for nothing.
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"sync"}, strings.NewReader(""), &stdout, &stderr); code != exitFailure {
		t.Errorf("sync with nothing set up: exit %d\n%s\n%s", code, stdout.String(), stderr.String())
	}
	if err := scheduleInstall(schedulePlanForTest()); err == nil {
		t.Error("the tests could install a real background job")
	}
	if err := scheduleRemove(); err == nil {
		t.Error("the tests could remove a real background job")
	}
}

// schedulePlanForTest is a plan no test may ever get installed.
func schedulePlanForTest() schedule.Plan {
	return schedule.Plan{Sully: filepath.Join(testRoot, "bin", "sully"), Watch: true}
}
