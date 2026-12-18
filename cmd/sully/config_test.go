package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	if got := strings.TrimSpace(w.ok("config", "get", "brief.at").stdout); got != "06:00" {
		t.Errorf("brief.at = %q", got)
	}
	if v := w.object(exitOK, "config", "get", "brief.at", "--json"); path(t, v, "key") != "brief.at" || path(t, v, "value") != "06:00" {
		t.Errorf("config get --json = %v", v)
	}
	if set := w.ok("config", "set", "brief.at", "07:30"); set.stdout != "brief.at = 07:30\n" {
		t.Errorf("config set printed %q", set.stdout)
	}
	if got := strings.TrimSpace(w.ok("config", "get", "brief.at").stdout); got != "07:30" {
		t.Errorf("after set, brief.at = %q", got)
	}
	if info, err := os.Stat(w.config); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the settings file's permissions: %v", err)
	}

	before, _ := os.ReadFile(w.config)
	for _, args := range [][]string{{"config", "set", "brief.at", "soon"}, {"config", "set", "brief.nonsense", "1"}, {"config", "get", "brief.nonsense"}} {
		res := w.sully(args...)
		if res.code != exitFailure || !strings.Contains(res.stderr, "sully config show") {
			t.Errorf("sully %v: exit %d, stderr %q", args, res.code, res.stderr)
		}
	}
	if after, _ := os.ReadFile(w.config); string(after) != string(before) {
		t.Errorf("a refused setting changed the settings file")
	}
	for _, args := range [][]string{{"config"}, {"config", "get"}, {"config", "set", "brief.at"}, {"config", "sideways"}, {"config", "rule"}, {"config", "rule", "list"}} {
		if res := w.sully(args...); res.code != exitUsage {
			t.Errorf("sully %v: exit %d, want %d", args, res.code, exitUsage)
		}
	}

	show := w.ok("config", "show")
	for _, want := range []string{w.config, "brief.at", "07:30", "accounts.client", "auto"} {
		if !strings.Contains(show.stdout, want) {
			t.Errorf("config show does not hold %q:\n%s", want, show.stdout)
		}
	}
	if strings.Contains(show.stdout, "file.") || strings.Contains(show.stdout, "archive.") || strings.Contains(show.stdout, "rule") {
		t.Errorf("config show still lists filing or archive settings:\n%s", show.stdout)
	}
	v := w.object(exitOK, "config", "show", "--json")
	if path(t, v, "path") != w.config || path(t, v, "exists") != true || path(t, v, "settings", "brief.at") != "07:30" {
		t.Errorf("config show --json = %v", v)
	}
}

func TestConfigEdit(t *testing.T) {
	w := newWorld(t)
	w.settings("# my own note\n[brief]\nat = \"06:00\"\n")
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
	typed = "[brief]\nat = \"soon\"\n"
	bad := w.sully("config", "edit")
	if bad.code != exitFailure || !strings.Contains(bad.stderr, "nothing was saved and your settings are as they were") || !strings.Contains(bad.stderr, "soon") {
		t.Errorf("an edit with a mistake: exit %d, stderr %q", bad.code, bad.stderr)
	}
	typed = "[brief]\nat = \"07:00\"\nspeed = \"fast\"\n" // a setting sully does not know
	if res := w.sully("config", "edit"); res.code != exitFailure {
		t.Errorf("an edit with an unknown setting: exit %d", res.code)
	}
	if now, _ := os.ReadFile(w.config); string(now) != string(original) {
		t.Errorf("a refused edit changed the settings file to %q", now)
	}

	// A good edit is saved as typed, the person's own notes included.
	typed = "# my own note\n[brief]\nat = \"07:00\"\n"
	if res := w.ok("config", "edit"); !strings.Contains(res.stdout, "Saved the settings") {
		t.Errorf("a good edit printed %q", res.stdout)
	}
	if now, _ := os.ReadFile(w.config); string(now) != typed {
		t.Errorf("the settings file is now %q, want %q", now, typed)
	}
	if got := strings.TrimSpace(w.ok("config", "get", "brief.at").stdout); got != "07:00" {
		t.Errorf("after the edit, brief.at = %q", got)
	}
	leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(w.config), ".config-edit-*"))
	if len(leftovers) != 0 {
		t.Errorf("config edit left copies behind: %v", leftovers)
	}

	// A broken settings file stops the commands that need it, and says how to fix it.
	w.settings("[brief]\nat = \"soon\"\n")
	if res := w.sully("sync"); res.code != exitFailure || !strings.Contains(res.stderr, "sully config edit") {
		t.Errorf("sync with broken settings: exit %d, stderr %q", res.code, res.stderr)
	}
}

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
