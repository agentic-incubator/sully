package main

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
	"github.com/agentic-incubator/sully/internal/bridge/applemail/applemailtest"
	"github.com/agentic-incubator/sully/tools/fakeosascript/fakemail"
)

// fakeOsascript is the stand-in for osascript, built once for the whole run.
var fakeOsascript string

// testRoot is the temporary folder everything in these tests lives in. buildEnv is the environment the
// tests were started with, which the go command needs to build the programs under test.
var (
	testRoot string
	buildEnv []string
)

// TestMain makes these tests fail closed. Whatever a test forgets to set up, sully can never reach the
// real Mail folder, the real accounts file, the real osascript, the person's own settings or index, or
// their home folder. launchd, systemd and the editor are shut off beside their own tests, in
// schedule_test.go and config_test.go.
func TestMain(m *testing.M) {
	os.Exit(testMain(m))
}

func testMain(m *testing.M) int {
	root, err := os.MkdirTemp("", "sully-cli-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer os.RemoveAll(root)
	testRoot, buildEnv = root, os.Environ()

	// Build the stand-in first, while the go command still has the environment it needs.
	fakeOsascript = filepath.Join(root, "bin", "osascript")
	build := exec.Command("go", "build", "-o", fakeOsascript, "github.com/agentic-incubator/sully/tools/fakeosascript")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "building tools/fakeosascript: %v\n%s", err, out)
		return 1
	}

	nowhere := filepath.Join(root, "nowhere")
	home := filepath.Join(root, "home")
	for key, value := range map[string]string{
		"SULLY_MAIL_DIR":    filepath.Join(nowhere, "no-mail-here"),
		"SULLY_ACCOUNTS_DB": filepath.Join(nowhere, "no-accounts-here.sqlite"),
		"SULLY_OSASCRIPT":   filepath.Join(nowhere, "no-osascript-here"),
		"FAKE_MAIL_STATE":   filepath.Join(nowhere, "no-state-here.json"),
		"SULLY_CONFIG":      filepath.Join(nowhere, "config.toml"),
		"SULLY_DB":          filepath.Join(nowhere, "sully.db"),
		"HOME":              home,
		"XDG_CONFIG_HOME":   filepath.Join(home, ".config"),
		"XDG_DATA_HOME":     filepath.Join(home, ".local", "share"),
		"XDG_STATE_HOME":    filepath.Join(home, ".local", "state"),
	} {
		if err := os.Setenv(key, value); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	for _, key := range []string{"EDITOR", "VISUAL", "FAKE_MAIL_ERROR", "FAKE_MAIL_ERROR_SCRIPTS", "FAKE_MAIL_DELAY"} {
		_ = os.Unsetenv(key)
	}
	time.Local = time.UTC // month folders and printed times do not depend on where the tests run
	return m.Run()
}

// Words planted in every made-up message. They must never show up in anything sully prints: sully
// 0.1 prints counts, folder names and the person's own account addresses, and nothing from a message.
const (
	bodySentinel    = "BODY-TEXT-zx81"
	subjectSentinel = "Subject-zx81"
	senderSentinel  = "sender-zx81"
)

// start is when sully's first sync begins in these tests.
var start = time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)

// world is one made-up computer: a Mail folder with a Gmail and an Outlook account, a made-up Mail
// behind the stand-in for osascript, a settings file, a place for sully's index, and a clock.
type world struct {
	t       *testing.T
	md      *applemailtest.MailDir
	state   string // the made-up Mail's state file
	config  string
	db      string
	now     time.Time
	shown   map[int64]string // where the Mail folder's index last had each message
	labeled map[int64]bool   // Gmail mail kept in All Mail and shown by label
}

func newWorld(t *testing.T) *world {
	t.Helper()
	md := applemailtest.NewMailDir(t, applemailtest.VariantMacOS26)
	dir := t.TempDir()
	w := &world{
		t: t, md: md, state: applemailtest.WriteState(t, md.FakeMail()),
		config: filepath.Join(dir, "settings", "config.toml"), db: filepath.Join(dir, "index", "sully.db"),
		now: start, shown: map[int64]string{}, labeled: map[int64]bool{},
	}
	t.Setenv("SULLY_MAIL_DIR", md.Dir)
	t.Setenv("SULLY_ACCOUNTS_DB", md.AccountsDB)
	t.Setenv("SULLY_OSASCRIPT", fakeOsascript)
	t.Setenv("FAKE_MAIL_STATE", w.state)
	w.settings("[file]\ndelay = \"0\"\n")
	old := clock
	clock = func() time.Time { return w.now }
	t.Cleanup(func() { clock = old })
	t.Cleanup(w.onlyEnsureAndMove) // whatever a test does, sully asks the mail app for nothing else
	return w
}

// settings writes the settings file.
func (w *world) settings(toml string) {
	w.t.Helper()
	if err := os.MkdirAll(filepath.Dir(w.config), 0o700); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(w.config, []byte(toml), 0o600); err != nil {
		w.t.Fatal(err)
	}
}

// result is what one run of sully printed and returned.
type result struct {
	code   int
	stdout string
	stderr string
}

// sully runs the command line in this process, the way main does.
func (w *world) sully(args ...string) result {
	w.t.Helper()
	return w.sullyWith(context.Background(), "", args...)
}

// sullyWith is sully with a context and something typed on standard input.
func (w *world) sullyWith(ctx context.Context, typed string, args ...string) result {
	w.t.Helper()
	before := w.mailFolder()
	var stdout, stderr bytes.Buffer
	code := run(ctx, append([]string{"--config", w.config, "--db", w.db}, args...), strings.NewReader(typed), &stdout, &stderr)
	res := result{code: code, stdout: stdout.String(), stderr: stderr.String()}
	if after := w.mailFolder(); after != before {
		w.t.Errorf("sully %s changed the Mail folder itself.\nbefore:\n%s\nafter:\n%s", strings.Join(args, " "), before, after)
	}
	w.noMailText(strings.Join(args, " "), res.stdout+res.stderr)
	return res
}

// noMailText fails the test when output holds anything from a message.
func (w *world) noMailText(what, output string) {
	w.t.Helper()
	for _, word := range []string{bodySentinel, subjectSentinel, senderSentinel} {
		if strings.Contains(output, word) {
			w.t.Errorf("sully %s printed %q, which comes from a message:\n%s", what, word, output)
		}
	}
}

// mailFolder lists every file of the made-up Mail folder and accounts file with its size and time, so
// a test can tell that sully only ever reads them.
func (w *world) mailFolder() string {
	w.t.Helper()
	var sb strings.Builder
	err := filepath.WalkDir(filepath.Dir(w.md.Dir), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if strings.HasSuffix(path, "-shm") || strings.HasSuffix(path, "-wal") {
			return nil // SQLite's own side files: reading an index in WAL mode makes them
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		fmt.Fprintf(&sb, "%s %d %s\n", path, info.Size(), info.ModTime().Format(time.RFC3339Nano))
		return nil
	})
	if err != nil {
		w.t.Fatal(err)
	}
	return sb.String()
}

// ok runs sully and fails the test unless it exits with 0.
func (w *world) ok(args ...string) result {
	w.t.Helper()
	res := w.sully(args...)
	if res.code != exitOK {
		w.t.Fatalf("sully %s: exit %d\nstdout:\n%s\nstderr:\n%s", strings.Join(args, " "), res.code, res.stdout, res.stderr)
	}
	return res
}

// mailApp reads the made-up Mail as it is now.
func (w *world) mailApp() *fakemail.State {
	w.t.Helper()
	return applemailtest.ReadState(w.t, w.state)
}

// requests returns how often each script was run against the made-up Mail so far.
func (w *world) requests() map[string]int {
	w.t.Helper()
	counts := map[string]int{}
	for _, call := range w.mailApp().Calls {
		counts[call.Script]++
	}
	return counts
}

// onlyEnsureAndMove fails the test when sully asked the made-up Mail for anything that changes it other
// than "make sure this folder exists" and "move these messages", or when it read the text of a message.
func (w *world) onlyEnsureAndMove() {
	w.t.Helper()
	for script, n := range w.requests() {
		switch script {
		case scripts.Ping, scripts.Accounts: // these only ask
		case scripts.EnsureMailbox, scripts.Move: // the only two changes sully may ask for
		default:
			w.t.Errorf("sully ran the script %q %d time(s); it may only run %s, %s, %s and %s",
				script, n, scripts.Ping, scripts.Accounts, scripts.EnsureMailbox, scripts.Move)
		}
	}
}
