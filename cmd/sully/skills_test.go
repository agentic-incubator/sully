package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentic-incubator/sully/internal/skills"
)

// The home folder and the project folder in these tests are temporary folders.

func folders(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestSkills(t *testing.T) {
	w := newWorld(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	claude := filepath.Join(home, ".claude", "skills")
	shared := filepath.Join(home, ".agents", "skills")

	// Nothing installed yet, and looking writes nothing.
	list := w.ok("skills", "list")
	if n := strings.Count(list.stdout, "not installed in"); n != len(skills.Agents()) || !strings.Contains(list.stdout, "Claude Code (claude): not installed in "+claude) {
		t.Errorf("skills list on a fresh computer:\n%s", list.stdout)
	}
	dry := w.ok("skills", "install", "--agent", "claude", "--dry-run")
	if !strings.Contains(dry.stdout, "Claude Code: would write ") || !strings.Contains(dry.stdout, "Nothing was written") || len(folders(t, home)) != 0 {
		t.Errorf("a dry run printed %q and left %v in the home folder", dry.stdout, folders(t, home))
	}

	// The person's own skills, and a folder that only looks like one of sully's, are theirs.
	for _, own := range []string{"my-own-skill", "sully-by-hand"} {
		if err := os.MkdirAll(filepath.Join(claude, own), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(claude, own, "SKILL.md"), []byte("made-up skill\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	res := w.ok("skills", "install", "--agent", "claude")
	installed := folders(t, claude)
	if len(installed) < 9 || !strings.Contains(res.stdout, "Claude Code: wrote ") || !strings.Contains(res.stdout, claude) || !strings.Contains(res.stdout, `ask it to "set up sully"`) {
		t.Fatalf("skills install --agent claude printed %q and wrote %v", res.stdout, installed)
	}
	for _, name := range []string{"sully-setup", "sully-find", "sully-doctor"} {
		for _, file := range []string{"SKILL.md", skills.Marker} {
			if _, err := os.Stat(filepath.Join(claude, name, file)); err != nil {
				t.Errorf("after installing, %s/%s: %v", name, file, err)
			}
		}
	}
	if len(folders(t, shared)) != 0 {
		t.Errorf("installing for claude wrote into %s", shared)
	}

	// Several agents at once; three of them read the same folder and get one copy.
	v := w.object(exitOK, "skills", "install", "--agent", "codex,grok", "--json")
	checkKeys(t, "skills install --json", v)
	agents := path(t, v, "agents").([]any)
	if len(agents) != 2 || path(t, agents[0], "agent") != "codex" || path(t, agents[0], "folder") != shared || path(t, agents[1], "folder") != shared ||
		len(path(t, agents[0], "skills").([]any)) != len(installed)-2 || path(t, agents[1], "note") == "" || path(t, v, "dry_run") != false {
		t.Errorf("skills install --agent codex,grok --json = %v", v)
	}
	all := w.object(exitOK, "skills", "list", "--json")
	have := map[string]int{}
	for _, a := range path(t, all, "agents").([]any) {
		have[path(t, a, "agent").(string)] = len(path(t, a, "skills").([]any))
		if path(t, a, "skipped") != "" {
			t.Errorf("skills list --json carries a reason for doing nothing: %v", a)
		}
	}
	want := len(installed) - 2
	if len(have) != len(skills.Agents()) || have["claude"] != want || have["codex"] != want || have["opencode"] != want || have["antigravity"] != 0 || have["hermes"] != 0 {
		t.Errorf("skills list --json = %v", have)
	}

	// Uninstalling removes what sully wrote and nothing else.
	if dry := w.ok("skills", "uninstall", "--agent", "claude", "--dry-run"); !strings.Contains(dry.stdout, "would remove") || len(folders(t, claude)) != len(installed) {
		t.Errorf("a dry run of uninstall printed %q and left %v", dry.stdout, folders(t, claude))
	}
	res = w.ok("skills", "uninstall", "--agent", "claude")
	if left := folders(t, claude); strings.Join(left, " ") != "my-own-skill sully-by-hand" || !strings.Contains(res.stdout, "Claude Code: removed ") {
		t.Errorf("after uninstalling, the folder holds %v; sully printed %q", left, res.stdout)
	}
	if again := w.ok("skills", "uninstall", "--agent", "claude"); !strings.Contains(again.stdout, "nothing to remove") {
		t.Errorf("uninstalling twice printed %q", again.stdout)
	}
	if res := w.ok("skills", "install", "--agent", "all"); strings.Count(res.stdout, ": wrote ") != len(skills.Agents()) {
		t.Errorf("skills install --agent all printed:\n%s", res.stdout)
	}

	for _, args := range [][]string{
		{"skills"}, {"skills", "upgrade"}, {"skills", "install"}, {"skills", "install", "--agent", "nobody"}, {"skills", "install", "claude"},
		{"skills", "uninstall"}, {"skills", "list", "--agent", "claude"}, {"skills", "list", "--dry-run"},
	} {
		if res := w.sully(args...); res.code != exitUsage || !strings.Contains(res.stderr, "Usage:") {
			t.Errorf("sully %v: exit %d, want a usage error\n%s", args, res.code, res.stderr)
		}
	}
	// None of this needed the mail app or sully's index.
	if _, err := os.Stat(w.db); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("sully skills created sully's index: %v", err)
	}
	if n := len(w.mailApp().Calls); n != 0 {
		t.Errorf("sully skills ran %d scripts", n)
	}
}

func TestSkillsForOneProject(t *testing.T) {
	w := newWorld(t)
	home, project := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	old := projectRoot
	projectRoot = func() (string, error) { return project, nil }
	t.Cleanup(func() { projectRoot = old })

	res := w.ok("skills", "install", "--agent", "claude", "--project")
	in := filepath.Join(project, ".claude", "skills")
	if !strings.Contains(res.stdout, in) || len(folders(t, in)) == 0 || len(folders(t, home)) != 0 {
		t.Errorf("skills install --project printed %q; the project holds %v, the home folder %v", res.stdout, folders(t, in), folders(t, home))
	}
	if list := w.ok("skills", "list", "--project"); !strings.Contains(list.stdout, "Claude Code (claude): ") || strings.Contains(list.stdout, "Claude Code (claude): not installed") {
		t.Errorf("skills list --project:\n%s", list.stdout)
	}
	if list := w.ok("skills", "list"); !strings.Contains(list.stdout, "Claude Code (claude): not installed") {
		t.Errorf("skills list without --project sees the project's skills:\n%s", list.stdout)
	}
	w.ok("skills", "uninstall", "--agent", "claude", "--project")
	if left := folders(t, in); len(left) != 0 {
		t.Errorf("after uninstalling from the project it still holds %v", left)
	}
}
