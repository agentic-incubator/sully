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
	"github.com/agentic-incubator/sully/internal/bridge/thunderbird/thunderbirdtest"
	"github.com/agentic-incubator/sully/internal/bridge/thunderbird/wire"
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
		// Thunderbird's helper is looked for here and nowhere else: never at a real one's socket.
		// (A socket's path must be short, so this one sits at the top of the tests' folder.)
		"SULLY_TB_SOCKET": filepath.Join(root, "no-tb.sock"),
		"XDG_RUNTIME_DIR": filepath.Join(nowhere, "run"),
		"HOME":            home,
		"XDG_CONFIG_HOME": filepath.Join(home, ".config"),
		"XDG_DATA_HOME":   filepath.Join(home, ".local", "share"),
		"XDG_STATE_HOME":  filepath.Join(home, ".local", "state"),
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
	systemLocale = func() string { return "" } // no test depends on the region the computer is set to
	time.Local = time.UTC                      // month folders and printed times do not depend on where the tests run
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
	// showsMail is set while a test runs a command whose job is to show mail (find, subs, open, ask):
	// such a command may print subjects and senders. No command may ever print the text of a message.
	showsMail bool
	// ran holds the command of every run of sully in this world, for the test of the whole day.
	ran []string
	// tb is the made-up Thunderbird, in the worlds that have one (see thunderbird in clients_test.go).
	tb *thunderbirdtest.FakeAddon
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

// settings writes the settings file. Unless the test names a model server of its own, the file points
// the engine at an address where nothing listens and switches search by meaning off, so that neither a
// test in this process nor the built program can ever talk to a model server that happens to run on
// the computer the tests run on.
func (w *world) settings(toml string) {
	w.t.Helper()
	if !strings.Contains(toml, "[engine]") {
		toml += "\n[engine]\nbase_url = \"" + nowhereServer + "\"\n"
	}
	if !strings.Contains(toml, "[embed]") {
		toml += "\n[embed]\nenabled = false\n"
	}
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
	changesBefore, textsBefore := w.asked()
	reqsBefore := w.requests()
	archivesBefore, looksBefore := reqsBefore[scripts.Archive]+reqsBefore[scripts.ArchiveBatch], reqsBefore[scripts.ArchiveCheck]
	if len(args) > 0 {
		w.ran = append(w.ran, args[0])
	}
	var stdout, stderr bytes.Buffer
	code := run(ctx, append([]string{"--config", w.config, "--db", w.db}, args...), strings.NewReader(typed), &stdout, &stderr)
	res := result{code: code, stdout: stdout.String(), stderr: stderr.String()}
	changes, texts := w.asked()
	reqsAfter := w.requests()
	archives := reqsAfter[scripts.Archive] + reqsAfter[scripts.ArchiveBatch] - archivesBefore
	if looks := reqsAfter[scripts.ArchiveCheck] - looksBefore; looks > 0 && (len(args) == 0 || args[0] != "doctor") {
		w.t.Errorf("sully %s asked System Events about Mail's Archive menu %d time(s); only `sully doctor` may", strings.Join(args, " "), looks)
	}
	if after := w.mailFolder(); after != before {
		// The made-up Mail writes its own index and moves message files when sully asks it for a change,
		// as the real Mail does. Only then, and only in files it wrote, is a change not counted against
		// sully.
		if changes > changesBefore || archives > 0 {
			own := w.mailApp().Wrote
			before, after = withoutFiles(before, own), withoutFiles(after, own)
		}
		if after != before {
			w.t.Errorf("sully %s changed the Mail folder itself.\nbefore:\n%s\nafter:\n%s", strings.Join(args, " "), before, after)
		}
	}
	// The archive pass is the one other change, and only `sully archive` may ask for it; it never asks
	// for a folder or a move.
	if archives > 0 && (len(args) == 0 || args[0] != "archive") {
		w.t.Errorf("sully %s asked Mail to archive %d message(s); only `sully archive` may", strings.Join(args, " "), archives)
	}
	if n := changes - changesBefore; n > 0 && (len(args) == 0 || !filesMail[args[0]]) {
		w.t.Errorf("sully %s asked a mail app for %d change(s) (a folder or a move); only %v may", strings.Join(args, " "), n, filesMail)
	}
	if n := texts - textsBefore; n > 0 && (len(args) == 0 || !readsText[args[0]]) {
		w.t.Errorf("sully %s asked a mail app for the text of %d message(s); only %v may read message text", strings.Join(args, " "), n, readsText)
	}
	w.noMailText(strings.Join(args, " "), res.stdout+res.stderr)
	return res
}

// asked counts what the made-up mail apps were asked for so far: changes (a folder to make sure of, a
// move) and the text of a message. The made-up Thunderbird counts once a test has added it.
func (w *world) asked() (changes, texts int) {
	w.t.Helper()
	apple := w.requests()
	changes, texts = apple[scripts.EnsureMailbox]+apple[scripts.NewMailbox]+apple[scripts.Move], apple[scripts.Body]
	if w.tb != nil {
		changes += w.tb.Count(wire.OpEnsureFolder) + w.tb.Count(wire.OpMove)
		texts += w.tb.Count(wire.OpBody)
	}
	return changes, texts
}

// filesMail names the commands that file mail or move it back. No other command may ask a mail app to
// change anything, whatever its options and whatever a model or a message says.
var filesMail = map[string]bool{"file": true, "unfile": true, "watch": true}

// readsText names the commands that may read the text of a message: the ones that prepare mail for
// search by meaning, and the two that let a model read a message it found. Every other command works
// from sully's index alone.
var readsText = map[string]bool{"sync": true, "watch": true, "embed": true, "ask": true, "mcp": true, "brief": true, "extract": true}

// noMailText fails the test when output holds anything from a message. The text of a message may never
// be printed; its subject and sender only by the commands that show mail (see showsMail).
func (w *world) noMailText(what, output string) {
	w.t.Helper()
	banned := []string{bodySentinel, subjectSentinel, senderSentinel}
	if w.showsMail {
		banned = banned[:1]
	}
	for _, word := range banned {
		if strings.Contains(output, word) {
			w.t.Errorf("sully %s printed %q, which comes from a message:\n%s", what, word, output)
		}
	}
}

// showing runs sully for a command whose job is to show mail: its output may name subjects and senders,
// and still never the text of a message.
func (w *world) showing(wantCode int, args ...string) result {
	w.t.Helper()
	w.showsMail = true
	defer func() { w.showsMail = false }()
	res := w.sully(args...)
	if res.code != wantCode {
		w.t.Fatalf("sully %s: exit %d, want %d\nstdout:\n%s\nstderr:\n%s", strings.Join(args, " "), res.code, wantCode, res.stdout, res.stderr)
	}
	return res
}

// showingObject is showing for a --json command: its output must be one JSON object and nothing else.
func (w *world) showingObject(wantCode int, args ...string) map[string]any {
	w.t.Helper()
	return w.parse(strings.Join(args, " "), w.showing(wantCode, args...).stdout)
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

// withoutFiles leaves the lines of the named files out of a mailFolder listing.
func withoutFiles(listing string, paths []string) string {
	skip := map[string]bool{}
	for _, p := range paths {
		skip[p] = true
	}
	var kept []string
	for _, line := range strings.Split(listing, "\n") {
		path := line
		if i := strings.LastIndex(line, " "); i > 0 {
			if j := strings.LastIndex(line[:i], " "); j > 0 {
				path = line[:j]
			}
		}
		if !skip[path] {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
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
// than "make sure this folder exists", "move these messages" and, from `sully archive` only (checked on
// every run), "archive this message". Which commands may read the text of a message is checked on
// every run (see readsText).
func (w *world) onlyEnsureAndMove() {
	w.t.Helper()
	for script, n := range w.requests() {
		switch script {
		case scripts.Ping, scripts.Accounts, scripts.Body, scripts.ArchiveCheck: // these only ask
		case scripts.EnsureMailbox, scripts.NewMailbox, scripts.Move, scripts.Archive, scripts.ArchiveBatch: // the only changes sully may ask for: a folder (by script, or through the menu on Exchange), a move, and Mail's Archive command for filed Gmail mail
		default:
			w.t.Errorf("sully ran the script %q %d time(s); it may only run %s, %s, %s, %s, %s, %s, %s, %s and %s",
				script, n, scripts.Ping, scripts.Accounts, scripts.Body, scripts.ArchiveCheck, scripts.EnsureMailbox, scripts.NewMailbox, scripts.Move, scripts.Archive, scripts.ArchiveBatch)
		}
	}
}
