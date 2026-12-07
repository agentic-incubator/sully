package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge/applemail/applemailtest"
)

// No test may open a real editor. This runs before any test does.
func init() {
	runEditor = func(context.Context, *app, []string, string) error {
		return errors.New("a test tried to open a real editor")
	}
}

func TestConfigCommands(t *testing.T) {
	w := newWorld(t)

	if got := strings.TrimSpace(w.ok("config", "path").stdout); got != w.config {
		t.Errorf("config path = %q, want %q", got, w.config)
	}
	if got := strings.TrimSpace(w.ok("config", "get", "file.delay").stdout); got != "0" {
		t.Errorf("file.delay = %q", got)
	}
	if v := w.object(exitOK, "config", "get", "file.delay", "--json"); path(t, v, "key") != "file.delay" || path(t, v, "value") != "0" {
		t.Errorf("config get --json = %v", v)
	}
	if set := w.ok("config", "set", "file.delay", "4h"); set.stdout != "file.delay = 4h\n" {
		t.Errorf("config set printed %q", set.stdout)
	}
	if got := strings.TrimSpace(w.ok("config", "get", "file.delay").stdout); got != "4h" {
		t.Errorf("after set, file.delay = %q", got)
	}
	if info, err := os.Stat(w.config); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the settings file's permissions: %v", err)
	}

	before, _ := os.ReadFile(w.config)
	for _, args := range [][]string{{"config", "set", "file.delay", "soon"}, {"config", "set", "file.nonsense", "1"}, {"config", "get", "file.nonsense"}} {
		res := w.sully(args...)
		if res.code != exitFailure || !strings.Contains(res.stderr, "sully config show") {
			t.Errorf("sully %v: exit %d, stderr %q", args, res.code, res.stderr)
		}
	}
	if after, _ := os.ReadFile(w.config); string(after) != string(before) {
		t.Errorf("a refused setting changed the settings file")
	}
	for _, args := range [][]string{{"config"}, {"config", "get"}, {"config", "set", "file.delay"}, {"config", "sideways"}, {"config", "rule"}, {"config", "rule", "remove"}} {
		if res := w.sully(args...); res.code != exitUsage {
			t.Errorf("sully %v: exit %d, want %d", args, res.code, exitUsage)
		}
	}

	show := w.ok("config", "show")
	for _, want := range []string{w.config, "file.delay", "4h", "accounts.client", "auto", "No filing rules"} {
		if !strings.Contains(show.stdout, want) {
			t.Errorf("config show does not hold %q:\n%s", want, show.stdout)
		}
	}
	v := w.object(exitOK, "config", "show", "--json")
	if path(t, v, "path") != w.config || path(t, v, "exists") != true || path(t, v, "settings", "file.delay") != "4h" || len(path(t, v, "rules").([]any)) != 0 {
		t.Errorf("config show --json = %v", v)
	}

	// Filing rules.
	add := w.ok("config", "rule", "add", "--from", "boss@example.com", "--from", "*@school.example.org", "--keep")
	if !strings.Contains(add.stdout, "Added rule 1.") || !strings.Contains(add.stdout, "stays in the Inbox") {
		t.Errorf("rule add printed:\n%s", add.stdout)
	}
	w.ok("config", "rule", "add", "--flagged", "--delay", "7d")
	w.ok("config", "rule", "add", "--subject", "*invoice*", "--unread=false", "--delay", "0")
	rules := w.object(exitOK, "config", "rule", "list", "--json")
	list := path(t, rules, "rules").([]any)
	if len(list) != 3 {
		t.Fatalf("rule list --json = %v", rules)
	}
	if r := list[0]; path(t, r, "number") != float64(1) || path(t, r, "does") != "keep" || fmt.Sprint(path(t, r, "from")) != "[boss@example.com *@school.example.org]" || path(t, r, "flagged") != nil {
		t.Errorf("rule 1 = %v", r)
	}
	if r := list[1]; path(t, r, "does") != "delay" || path(t, r, "delay") != "7d" || path(t, r, "flagged") != true || path(t, r, "summary") != "starred" {
		t.Errorf("rule 2 = %v", r)
	}
	if r := list[2]; path(t, r, "delay") != "0" || path(t, r, "unread") != false || fmt.Sprint(path(t, r, "subject")) != "[*invoice*]" {
		t.Errorf("rule 3 = %v", r)
	}
	human := w.ok("config", "rule", "list")
	for _, want := range []string{"RULE", "from boss@example.com, *@school.example.org", "filed after 7d", "filed at once"} {
		if !strings.Contains(human.stdout, want) {
			t.Errorf("rule list does not hold %q:\n%s", want, human.stdout)
		}
	}
	for _, args := range [][]string{
		{"config", "rule", "add", "--keep"},                                             // no condition: it would match everything
		{"config", "rule", "add", "--from", "a@example.com"},                            // nothing said about what happens
		{"config", "rule", "add", "--from", "a@example.com", "--keep", "--delay", "1h"}, // both
		{"config", "rule", "add", "--from", "a@example.com", "--delay", "soon"},
		{"config", "rule", "remove", "two"},
	} {
		if res := w.sully(args...); res.code != exitUsage {
			t.Errorf("sully %v: exit %d, want %d (%s)", args, res.code, exitUsage, res.stderr)
		}
	}
	if res := w.sully("config", "rule", "remove", "9"); res.code != exitFailure || !strings.Contains(res.stderr, "there is no filing rule 9") {
		t.Errorf("rule remove 9: exit %d, stderr %q", res.code, res.stderr)
	}
	w.ok("config", "rule", "remove", "2")
	rules = w.object(exitOK, "config", "rule", "list", "--json")
	if list := path(t, rules, "rules").([]any); len(list) != 2 || path(t, list[1], "delay") != "0" {
		t.Errorf("after removing rule 2: %v", rules)
	}
}

func TestConfigEdit(t *testing.T) {
	w := newWorld(t)
	w.settings("# my own note\n[file]\ndelay = \"0\"\n")
	original, _ := os.ReadFile(w.config)

	noEditor := w.sully("config", "edit")
	if noEditor.code != exitFailure || !strings.Contains(noEditor.stderr, "EDITOR=nano sully config edit") {
		t.Errorf("config edit with no editor: exit %d, stderr %q", noEditor.code, noEditor.stderr)
	}

	t.Setenv("EDITOR", "made-up-editor --wait")
	var sawEditor []string
	typed := ""
	old := runEditor
	runEditor = func(_ context.Context, _ *app, editor []string, file string) error {
		sawEditor = editor
		was, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		if string(was) != string(original) {
			t.Errorf("the editor was given %q, want the settings file as it is", was)
		}
		if typed == "" {
			return nil // closed without changing anything
		}
		return os.WriteFile(file, []byte(typed), 0o600)
	}
	t.Cleanup(func() { runEditor = old })

	if res := w.ok("config", "edit"); !strings.Contains(res.stdout, "Nothing changed") {
		t.Errorf("an edit that changed nothing printed %q", res.stdout)
	}
	if fmt.Sprint(sawEditor) != "[made-up-editor --wait]" {
		t.Errorf("the editor was started as %v", sawEditor)
	}

	// A mistake: nothing is saved and the old file stays.
	typed = "[file]\ndelay = \"soon\"\n"
	bad := w.sully("config", "edit")
	if bad.code != exitFailure || !strings.Contains(bad.stderr, "nothing was saved and your settings are as they were") || !strings.Contains(bad.stderr, "soon") {
		t.Errorf("an edit with a mistake: exit %d, stderr %q", bad.code, bad.stderr)
	}
	typed = "[file]\ndelay = \"1h\"\nspeed = \"fast\"\n" // a setting sully does not know
	if res := w.sully("config", "edit"); res.code != exitFailure {
		t.Errorf("an edit with an unknown setting: exit %d", res.code)
	}
	if now, _ := os.ReadFile(w.config); string(now) != string(original) {
		t.Errorf("a refused edit changed the settings file to %q", now)
	}

	// A good edit is saved as typed, the person's own notes included.
	typed = "# my own note\n[file]\ndelay = \"2h\"\n"
	if res := w.ok("config", "edit"); !strings.Contains(res.stdout, "Saved the settings") {
		t.Errorf("a good edit printed %q", res.stdout)
	}
	if now, _ := os.ReadFile(w.config); string(now) != typed {
		t.Errorf("the settings file is now %q, want %q", now, typed)
	}
	if got := strings.TrimSpace(w.ok("config", "get", "file.delay").stdout); got != "2h" {
		t.Errorf("after the edit, file.delay = %q", got)
	}
	leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(w.config), ".config-edit-*"))
	if len(leftovers) != 0 {
		t.Errorf("config edit left copies behind: %v", leftovers)
	}

	// A broken settings file stops the commands that need it, and says how to fix it.
	w.settings("[file]\ndelay = \"soon\"\n")
	if res := w.sully("sync"); res.code != exitFailure || !strings.Contains(res.stderr, "sully config edit") {
		t.Errorf("sync with broken settings: exit %d, stderr %q", res.code, res.stderr)
	}
}

func TestAKeepRuleKeeps(t *testing.T) {
	w := newWorld(t)
	w.ok("config", "rule", "add", "--from", "*@northwind.example", "--keep")
	oldKept := w.deliver(mail{subject: "old, from the boss", from: senderSentinel + "@northwind.example", received: lastNovember})
	w.ok("sync")
	kept := w.deliver(mail{subject: "from the boss", from: senderSentinel + "@northwind.example", received: start.Add(time.Minute)})
	other := w.deliver(mail{subject: "from someone else", received: start.Add(2 * time.Minute)})

	w.now = start.Add(10 * time.Minute)
	w.ok("watch", "--once")
	w.mailSyncs()
	w.places("after the watcher's check", map[int64]string{kept: "INBOX", other: "2026/12"})

	if res := w.ok("file"); !strings.Contains(res.stdout, "Filed 0 messages.") {
		t.Errorf("a plain run with the rule printed %q", res.stdout)
	}
	// A backfill follows the rule as well.
	plan := w.ok("file", "--backfill", "--yes")
	if !strings.Contains(plan.stdout, "Kept where it is by rule 1 (from *@northwind.example): 2") {
		t.Errorf("the backfill's plan:\n%s", plan.stdout)
	}
	w.places("after a backfill", map[int64]string{kept: "INBOX", oldKept: "INBOX"})

	// Without the rule the new message is filed like any other; the old one is still the backlog.
	w.ok("config", "rule", "remove", "1")
	w.ok("file")
	w.places("after removing the rule", map[int64]string{kept: "2026/12", oldKept: "INBOX"})
}

// A setting that is a list reads back through the command line as the person wrote it.
func TestConfigGetPrintsAListSetting(t *testing.T) {
	w := newWorld(t)
	w.ok("accounts", "use", applemailtest.OutlookAddress)
	if got := strings.TrimSpace(w.ok("config", "get", "accounts.use").stdout); got != applemailtest.OutlookAddress {
		t.Errorf("accounts.use = %q, want %q", got, applemailtest.OutlookAddress)
	}
	if v := w.object(exitOK, "config", "get", "accounts.use", "--json"); path(t, v, "value") != applemailtest.OutlookAddress {
		t.Errorf("config get accounts.use --json = %v", v)
	}
	w.ok("accounts", "use", "--all")
	if got := strings.TrimSpace(w.ok("config", "get", "accounts.use").stdout); got != "" {
		t.Errorf("after --all, accounts.use = %q, want it empty", got)
	}
}

// Changing when the nightly job starts says that it must be set up again; changing when it stops
// does not, since that is read each night.
func TestConfigSetEmbedAtSaysToReinstall(t *testing.T) {
	w := newWorld(t)
	if res := w.ok("config", "set", "embed.at", "01:30"); !strings.Contains(res.stderr, "Run `sully schedule install` again for the nightly job to start at 01:30") {
		t.Errorf("config set embed.at said %q", res.stderr)
	}
	if res := w.ok("config", "set", "embed.until", "05:30"); strings.Contains(res.stderr, "schedule install") {
		t.Errorf("config set embed.until said %q", res.stderr)
	}
}
