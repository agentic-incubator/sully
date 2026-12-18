package skills

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"

	bundled "github.com/agentic-incubator/sully/skills"
)

// madeUp is a small set of skills for the tests: two skills, one with a script and a nested folder, and
// two things at the root that are not skills.
func madeUp() fstest.MapFS {
	return fstest.MapFS{
		"sully-a/SKILL.md":            {Data: []byte("---\nname: sully-a\ndescription: A.\n---\nnew a\n")},
		"sully-a/scripts/check.sh":    {Data: []byte("#!/bin/sh\necho ok\n")},
		"sully-a/references/notes.md": {Data: []byte("notes\n")},
		"sully-b/SKILL.md":            {Data: []byte("---\nname: sully-b\ndescription: B.\n---\nnew b\n")},
		"README.md":                   {Data: []byte("not a skill\n")},
		"drafts/idea.txt":             {Data: []byte("a folder with no SKILL.md is not a skill\n")},
	}
}

// counting counts how often one file is read, to show how many copies were written.
type counting struct {
	fs.FS
	name  string
	opens int
}

func (c *counting) Open(name string) (fs.File, error) {
	if name == c.name {
		c.opens++
	}
	return c.FS.Open(name)
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func mode(t *testing.T, path string) fs.FileMode {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode()
}

// tree lists everything under root, links included, as slash paths. Links are marked with " ->".
func tree(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		if rel == "." {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if d.Type()&fs.ModeSymlink != 0 {
			rel += " ->"
		}
		out = append(out, rel)
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

func mustInstall(t *testing.T, o Options) []Result {
	t.Helper()
	if o.FS == nil {
		o.FS = madeUp()
	}
	results, err := Install(o)
	if err != nil {
		t.Fatal(err)
	}
	return results
}

// The folders, agent by agent. This pins the table in agents.go to what each agent's documentation says.
var wantFolders = []struct{ name, user, project string }{
	{"claude", ".claude/skills", ".claude/skills"},
	{"codex", ".agents/skills", ".agents/skills"},
	{"opencode", ".agents/skills", ".agents/skills"},
	{"grok", ".agents/skills", ".agents/skills"},
	{"antigravity", ".gemini/config/skills", ".agents/skills"},
	{"hermes", ".hermes/skills", ".agents/skills"},
}

func TestAgentsTable(t *testing.T) {
	got := Agents()
	if len(got) != len(wantFolders) {
		t.Fatalf("got %d agents, want %d", len(got), len(wantFolders))
	}
	for i, w := range wantFolders {
		a := got[i]
		if a.Name != w.name || a.UserDir != "~/"+w.user || a.ProjectDir != w.project || a.Title == "" {
			t.Errorf("agent %d = %+v, want %s with ~/%s and %s", i, a, w.name, w.user, w.project)
		}
		if found, ok := Find(strings.ToUpper(w.name)); !ok || found.Name != w.name {
			t.Errorf("Find(%q) = %+v, %v", strings.ToUpper(w.name), found, ok)
		}
	}
	if !reflect.DeepEqual(AgentNames(), []string{"claude", "codex", "opencode", "grok", "antigravity", "hermes"}) {
		t.Errorf("AgentNames() = %v", AgentNames())
	}
	if _, ok := Find("cursor"); ok {
		t.Error("Find accepted an agent sully does not install for")
	}
	got[0].Name = "changed"
	if Agents()[0].Name != "claude" {
		t.Error("changing the list Agents returned changed the table")
	}
}

func TestInstallForEveryAgent(t *testing.T) {
	for _, w := range wantFolders {
		for _, project := range []bool{false, true} {
			name := w.name + "/home"
			if project {
				name = w.name + "/project"
			}
			t.Run(name, func(t *testing.T) {
				home, root := t.TempDir(), t.TempDir()
				results := mustInstall(t, Options{Agents: []string{w.name}, Project: project, ProjectRoot: root, Home: home})

				dir, empty := filepath.Join(home, filepath.FromSlash(w.user)), root
				if project {
					dir, empty = filepath.Join(root, filepath.FromSlash(w.project)), home
				}
				want := []Result{{Agent: w.name, Dir: dir, Skills: []string{"sully-a", "sully-b"}}}
				if !reflect.DeepEqual(results, want) {
					t.Errorf("results = %+v, want %+v", results, want)
				}
				wantTree := []string{
					"sully-a", "sully-a/" + Marker, "sully-a/SKILL.md", "sully-a/references", "sully-a/references/notes.md",
					"sully-a/scripts", "sully-a/scripts/check.sh", "sully-b", "sully-b/" + Marker, "sully-b/SKILL.md",
				}
				if got := tree(t, dir); !reflect.DeepEqual(got, wantTree) {
					t.Errorf("the skills folder holds %v, want %v", got, wantTree)
				}
				if got := tree(t, empty); len(got) != 0 {
					t.Errorf("the other place was written to: %v", got)
				}
				if got := read(t, filepath.Join(dir, "sully-a", "SKILL.md")); !strings.HasSuffix(got, "new a\n") {
					t.Errorf("SKILL.md = %q", got)
				}
				modes := map[string]fs.FileMode{
					"sully-a":                     fs.ModeDir | 0o755,
					"sully-a/SKILL.md":            0o644,
					"sully-a/" + Marker:           0o644,
					"sully-a/references":          fs.ModeDir | 0o755,
					"sully-a/references/notes.md": 0o644,
					"sully-a/scripts":             fs.ModeDir | 0o755,
					"sully-a/scripts/check.sh":    0o755,
				}
				for rel, wantMode := range modes {
					if got := mode(t, filepath.Join(dir, filepath.FromSlash(rel))); got != wantMode {
						t.Errorf("%s has mode %v, want %v", rel, got, wantMode)
					}
				}
			})
		}
	}
}

// TestInstallTheBuiltInSkills uses the skills that are built into sully, as `sully skills install` does.
func TestInstallTheBuiltInSkills(t *testing.T) {
	home := t.TempDir()
	results, err := Install(Options{Agents: []string{"claude"}, Home: home})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"sully-brief", "sully-config", "sully-doctor", "sully-find", "sully-setup", "sully-subs", "sully-views"}
	if len(results) != 1 || !reflect.DeepEqual(results[0].Skills, want) {
		t.Fatalf("results = %+v, want the built-in skills", results)
	}
	dir := filepath.Join(home, ".claude", "skills")
	err = fs.WalkDir(bundled.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		builtIn, err := fs.ReadFile(bundled.FS(), p)
		if err != nil {
			return err
		}
		if got := read(t, filepath.Join(dir, filepath.FromSlash(p))); got != string(builtIn) {
			t.Errorf("%s was not copied byte for byte", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := mode(t, filepath.Join(dir, "sully-setup", "scripts", "detect.sh")); got != 0o755 {
		t.Errorf("detect.sh has mode %v, want it runnable (0755)", got)
	}
	if got := mode(t, filepath.Join(dir, "sully-setup", "agents", "openai.yaml")); got != 0o644 {
		t.Errorf("openai.yaml has mode %v, want 0644", got)
	}
}

func TestSharedFolderIsWrittenOnce(t *testing.T) {
	home := t.TempDir()
	skills := &counting{FS: madeUp(), name: "sully-b/SKILL.md"}
	results := mustInstall(t, Options{Agents: []string{All}, Home: home, FS: skills})

	var got []string
	for _, r := range results {
		rel, _ := filepath.Rel(home, r.Dir)
		got = append(got, r.Agent+" "+filepath.ToSlash(rel))
		if r.Skipped != "" || !reflect.DeepEqual(r.Skills, []string{"sully-a", "sully-b"}) {
			t.Errorf("%s: %+v", r.Agent, r)
		}
	}
	want := []string{"claude .claude/skills", "codex .agents/skills", "opencode .agents/skills", "grok .agents/skills",
		"antigravity .gemini/config/skills", "hermes .hermes/skills"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("reported %v, want %v", got, want)
	}
	// Six agents, four folders, so four copies. (One more read is skillNames looking for SKILL.md.)
	if skills.opens != 4+1 {
		t.Errorf("sully-b/SKILL.md was opened %d times, want 5: one look and one copy per folder", skills.opens)
	}

	// In a project, five of the six share .agents/skills.
	root := t.TempDir()
	skills = &counting{FS: madeUp(), name: "sully-b/SKILL.md"}
	results = mustInstall(t, Options{Agents: []string{All}, Project: true, ProjectRoot: root, Home: t.TempDir(), FS: skills})
	if len(results) != 6 || skills.opens != 2+1 {
		t.Errorf("project install: %d results and %d opens, want 6 and 3", len(results), skills.opens)
	}
	wantTop := []string{".agents", ".claude"}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	var top []string
	for _, e := range entries {
		top = append(top, e.Name())
	}
	if !reflect.DeepEqual(top, wantTop) {
		t.Errorf("the project root holds %v, want %v", top, wantTop)
	}
}

func TestAgentsAreReportedInTheOrderAsked(t *testing.T) {
	results := mustInstall(t, Options{Agents: []string{"grok", " Claude ", "codex", "grok", ""}, Home: t.TempDir()})
	var got []string
	for _, r := range results {
		got = append(got, r.Agent)
	}
	if want := []string{"grok", "claude", "codex"}; !reflect.DeepEqual(got, want) {
		t.Errorf("agents = %v, want %v", got, want)
	}
}

func TestInstallReplacesOnlySullysSkills(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".claude", "skills")
	write(t, filepath.Join(dir, "sully-a", "SKILL.md"), "old a\n")
	write(t, filepath.Join(dir, "sully-a", "left-over.md"), "from an older sully\n")
	write(t, filepath.Join(dir, "my-skill", "SKILL.md"), "mine\n")
	write(t, filepath.Join(dir, "sully-mine", "SKILL.md"), "also mine: sully does not ship this one\n")
	write(t, filepath.Join(dir, "notes.txt"), "keep\n")
	before := map[string]os.FileInfo{}
	for _, rel := range []string{"my-skill/SKILL.md", "sully-mine/SKILL.md", "notes.txt"} {
		info, err := os.Stat(filepath.Join(dir, rel))
		if err != nil {
			t.Fatal(err)
		}
		before[rel] = info
	}

	for range 2 { // a second run changes nothing
		mustInstall(t, Options{Agents: []string{"claude"}, Home: home})
		want := []string{
			"my-skill", "my-skill/SKILL.md", "notes.txt",
			"sully-a", "sully-a/" + Marker, "sully-a/SKILL.md", "sully-a/references", "sully-a/references/notes.md",
			"sully-a/scripts", "sully-a/scripts/check.sh", "sully-b", "sully-b/" + Marker, "sully-b/SKILL.md",
			"sully-mine", "sully-mine/SKILL.md",
		}
		if got := tree(t, dir); !reflect.DeepEqual(got, want) {
			t.Fatalf("the skills folder holds %v, want %v (no left-over file, no hidden work folders)", got, want)
		}
	}
	if got := read(t, filepath.Join(dir, "sully-a", "SKILL.md")); !strings.HasSuffix(got, "new a\n") {
		t.Errorf("sully-a was not replaced: %q", got)
	}
	for rel, was := range before {
		now, err := os.Stat(filepath.Join(dir, rel))
		if err != nil {
			t.Fatal(err)
		}
		if !now.ModTime().Equal(was.ModTime()) || now.Size() != was.Size() || now.Mode() != was.Mode() {
			t.Errorf("%s was touched", rel)
		}
	}
}

// An upgrade from 0.1.1 takes away the filing skill sully installed then, and keeps a sully-file
// that the person wrote themselves (no marker).
func TestInstallTakesAwayARetiredSkill(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".claude", "skills")
	write(t, filepath.Join(dir, "sully-file", "SKILL.md"), "files mail\n")
	write(t, filepath.Join(dir, "sully-file", Marker), markerText)
	mustInstall(t, Options{Agents: []string{"claude"}, Home: home})
	if _, err := os.Stat(filepath.Join(dir, "sully-file")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the old sully-file skill is still there: %v", err)
	}

	write(t, filepath.Join(dir, "sully-file", "SKILL.md"), "mine\n")
	mustInstall(t, Options{Agents: []string{"claude"}, Home: home})
	if got := read(t, filepath.Join(dir, "sully-file", "SKILL.md")); got != "mine\n" {
		t.Errorf("a sully-file of the person's own was touched: %q", got)
	}
}

// TestLinksAreNeverFollowedOut plants links inside the skills folder that point at folders elsewhere.
// Install and Uninstall may remove a link that is in their way. They never write to, or remove, what a
// link points at.
func TestLinksAreNeverFollowedOut(t *testing.T) {
	home, outside := t.TempDir(), t.TempDir()
	dir := filepath.Join(home, ".claude", "skills")
	// 1. A skill name that is a link to a folder elsewhere, which even looks installed.
	write(t, filepath.Join(outside, "linked-skill", "SKILL.md"), "someone's working copy\n")
	write(t, filepath.Join(outside, "linked-skill", Marker), "copied from somewhere\n")
	// 2. A real skill folder with a link inside it.
	write(t, filepath.Join(outside, "linked-scripts", "precious.sh"), "do not lose\n")
	write(t, filepath.Join(dir, "sully-b", "SKILL.md"), "old b\n")
	// 3. A link that sully does not ship a skill for.
	write(t, filepath.Join(outside, "linked-other", "SKILL.md"), "another working copy\n")
	write(t, filepath.Join(outside, "linked-other", Marker), "copied from somewhere\n")
	for link, target := range map[string]string{
		filepath.Join(dir, "sully-a"):            filepath.Join(outside, "linked-skill"),
		filepath.Join(dir, "sully-b", "scripts"): filepath.Join(outside, "linked-scripts"),
		filepath.Join(dir, "sully-other"):        filepath.Join(outside, "linked-other"),
	} {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	outsideBefore := tree(t, outside)
	check := func(when string) {
		t.Helper()
		if got := tree(t, outside); !reflect.DeepEqual(got, outsideBefore) {
			t.Errorf("%s: the folders the links point at changed: %v, want %v", when, got, outsideBefore)
		}
		if got := read(t, filepath.Join(outside, "linked-skill", "SKILL.md")); got != "someone's working copy\n" {
			t.Errorf("%s: a file behind a link was rewritten: %q", when, got)
		}
		if got := read(t, filepath.Join(outside, "linked-scripts", "precious.sh")); got != "do not lose\n" {
			t.Errorf("%s: a file behind a link was rewritten: %q", when, got)
		}
		if m := mode(t, filepath.Join(dir, "sully-other")); m&fs.ModeSymlink == 0 {
			t.Errorf("%s: the link sully has no skill for was replaced", when)
		}
	}

	mustInstall(t, Options{Agents: []string{"claude"}, Home: home})
	check("after install")
	for _, name := range []string{"sully-a", "sully-b"} {
		if m := mode(t, filepath.Join(dir, name)); m != fs.ModeDir|0o755 {
			t.Errorf("%s is %v after install, want a real folder", name, m)
		}
	}
	if m := mode(t, filepath.Join(dir, "sully-a", "scripts")); m != fs.ModeDir|0o755 {
		t.Errorf("sully-a/scripts is %v, want a real folder", m)
	}

	results, err := Uninstall(Options{Agents: []string{"claude"}, Home: home})
	if err != nil {
		t.Fatal(err)
	}
	check("after uninstall")
	if !reflect.DeepEqual(results[0].Skills, []string{"sully-a", "sully-b"}) {
		t.Errorf("uninstall removed %v, want only what install wrote", results[0].Skills)
	}
	if got, want := tree(t, dir), []string{"sully-other ->"}; !reflect.DeepEqual(got, want) {
		t.Errorf("after uninstall the skills folder holds %v, want %v", got, want)
	}
}

// TestALinkedSkillsFolderIsFollowed covers a skills folder that is itself a link, which people set up on
// purpose: it is used, and two agents whose folders are really one folder get one copy.
func TestALinkedSkillsFolderIsFollowed(t *testing.T) {
	home := t.TempDir()
	shared := filepath.Join(home, ".agents", "skills")
	if err := os.MkdirAll(shared, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(shared, filepath.Join(home, ".claude", "skills")); err != nil {
		t.Fatal(err)
	}
	skills := &counting{FS: madeUp(), name: "sully-b/SKILL.md"}
	results := mustInstall(t, Options{Agents: []string{"claude", "codex"}, Home: home, FS: skills})
	if skills.opens != 1+1 {
		t.Errorf("sully-b/SKILL.md was opened %d times, want 2: one look and one copy", skills.opens)
	}
	want := []Result{
		{Agent: "claude", Dir: filepath.Join(home, ".claude", "skills"), Skills: []string{"sully-a", "sully-b"}},
		{Agent: "codex", Dir: shared, Skills: []string{"sully-a", "sully-b"}},
	}
	if !reflect.DeepEqual(results, want) {
		t.Errorf("results = %+v, want each agent reported with the folder it reads: %+v", results, want)
	}
	if got := read(t, filepath.Join(shared, "sully-a", "SKILL.md")); !strings.HasSuffix(got, "new a\n") {
		t.Errorf("the skill did not land in the folder the link points at: %q", got)
	}
	if m := mode(t, filepath.Join(home, ".claude", "skills")); m&fs.ModeSymlink == 0 {
		t.Error("the person's link was replaced by a folder")
	}
}

func TestUninstallLeavesOtherSkillsAlone(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".agents", "skills")
	write(t, filepath.Join(dir, "my-skill", "SKILL.md"), "mine\n")
	write(t, filepath.Join(dir, "my-skill", Marker), "a marker in a folder that is not sully's by name\n")
	write(t, filepath.Join(dir, "sully-mine", "SKILL.md"), "hand-made, no marker\n")
	write(t, filepath.Join(dir, "sully-notes.txt"), "a file, not a folder\n")
	if err := os.MkdirAll(filepath.Join(dir, "sully-odd", Marker), 0o750); err != nil { // the marker must be a file
		t.Fatal(err)
	}
	mustInstall(t, Options{Agents: []string{"codex"}, Home: home})
	write(t, filepath.Join(dir, "sully-old", "SKILL.md"), "from an older sully\n")
	write(t, filepath.Join(dir, "sully-old", Marker), markerText)

	opts := Options{Agents: []string{"codex", "grok"}, Home: home}
	dry, err := Uninstall(Options{Agents: opts.Agents, Home: home, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	removed := []string{"sully-a", "sully-b", "sully-old"}
	if len(dry) != 2 || !reflect.DeepEqual(dry[0].Skills, removed) || !strings.Contains(dry[0].Skipped, "dry run") {
		t.Errorf("dry run = %+v", dry)
	}
	if _, err := os.Stat(filepath.Join(dir, "sully-a", "SKILL.md")); err != nil {
		t.Fatalf("the dry run removed something: %v", err)
	}

	results, err := Uninstall(opts)
	if err != nil {
		t.Fatal(err)
	}
	want := []Result{{Agent: "codex", Dir: dir, Skills: removed}, {Agent: "grok", Dir: dir, Skills: removed}}
	if !reflect.DeepEqual(results, want) {
		t.Errorf("results = %+v, want %+v", results, want)
	}
	left := []string{"my-skill", "my-skill/" + Marker, "my-skill/SKILL.md", "sully-mine", "sully-mine/SKILL.md",
		"sully-notes.txt", "sully-odd", "sully-odd/" + Marker}
	if got := tree(t, dir); !reflect.DeepEqual(got, left) {
		t.Errorf("after uninstall the folder holds %v, want %v", got, left)
	}

	// Again, and for an agent whose folder was never made: nothing to do is not an error.
	results, err = Uninstall(Options{Agents: []string{"codex", "hermes"}, Home: home})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range results {
		if r.Skipped == "" || len(r.Skills) != 0 {
			t.Errorf("%s: %+v, want it skipped with a reason", r.Agent, r)
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".hermes")); !os.IsNotExist(err) {
		t.Error("uninstall created a folder")
	}
}

func TestDryRunWritesNothing(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	for _, project := range []bool{false, true} {
		results, err := Install(Options{Agents: []string{All}, Project: project, ProjectRoot: root, Home: home, DryRun: true, FS: madeUp()})
		if err != nil {
			t.Fatal(err)
		}
		if len(results) != 6 {
			t.Fatalf("got %d results, want 6", len(results))
		}
		for _, r := range results {
			if !strings.Contains(r.Skipped, "dry run") || !reflect.DeepEqual(r.Skills, []string{"sully-a", "sully-b"}) || r.Dir == "" {
				t.Errorf("%s: %+v, want the plan and a dry-run note", r.Agent, r)
			}
		}
	}
	if got := append(tree(t, home), tree(t, root)...); len(got) != 0 {
		t.Errorf("the dry run wrote %v", got)
	}
}

func TestInstallRefusesBadRequests(t *testing.T) {
	cases := []struct {
		name string
		o    Options
		want string
	}{
		{"no agent", Options{}, "say which agent"},
		{"only blanks", Options{Agents: []string{" "}}, "say which agent"},
		{"an unknown agent", Options{Agents: []string{"claude", "cursor"}}, `does not know the agent "cursor"`},
		{"no skills", Options{Agents: []string{"claude"}, FS: fstest.MapFS{"README.md": {Data: []byte("x")}}}, "no skills to install"},
		{"a skill with another name", Options{Agents: []string{"claude"}, FS: fstest.MapFS{
			"sully-a/SKILL.md": {Data: []byte("a")}, "helper/SKILL.md": {Data: []byte("b")}}}, `"helper"`},
		{"a skill name with capitals", Options{Agents: []string{"claude"}, FS: fstest.MapFS{
			"sully-A/SKILL.md": {Data: []byte("a")}}}, `"sully-A"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home := t.TempDir()
			c.o.Home = home
			runs := map[string]func(Options) ([]Result, error){"install": Install}
			if c.o.FS == nil { // Uninstall does not look at the skills to install
				runs["uninstall"] = Uninstall
			}
			for what, run := range runs {
				results, err := run(c.o)
				if err == nil || !strings.Contains(err.Error(), c.want) {
					t.Errorf("%s: err = %v, want it to contain %q", what, err, c.want)
				}
				if len(results) != 0 {
					t.Errorf("%s: results = %+v, want none", what, results)
				}
			}
			if got := tree(t, home); len(got) != 0 {
				t.Errorf("a refused request wrote %v", got)
			}
		})
	}
}

// TestModesIgnoreTheUmask installs with a umask that would hide everything from other programs.
func TestModesIgnoreTheUmask(t *testing.T) {
	old := syscall.Umask(0o077)
	defer syscall.Umask(old)
	home := t.TempDir()
	mustInstall(t, Options{Agents: []string{"hermes"}, Home: home})
	dir := filepath.Join(home, ".hermes", "skills")
	for rel, want := range map[string]fs.FileMode{
		"sully-a":                  fs.ModeDir | 0o755,
		"sully-a/scripts":          fs.ModeDir | 0o755,
		"sully-a/scripts/check.sh": 0o755,
		"sully-a/SKILL.md":         0o644,
		"sully-a/" + Marker:        0o644,
	} {
		if got := mode(t, filepath.Join(dir, filepath.FromSlash(rel))); got != want {
			t.Errorf("%s has mode %v, want %v", rel, got, want)
		}
	}
}

// TestAFailedInstallLeavesTheOldSkill makes the skills folder read-only, so the new copy cannot be
// written. The skill that was there must still be whole.
func TestAFailedInstallLeavesTheOldSkill(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write to a read-only folder")
	}
	home := t.TempDir()
	dir := filepath.Join(home, ".claude", "skills")
	write(t, filepath.Join(dir, "sully-a", "SKILL.md"), "old a\n")
	if err := os.Chmod(dir, 0o500); err != nil { //nolint:gosec // G302: a folder must stay listable to be read-only
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(dir, 0o700) }() //nolint:gosec // G302: so the test folder can be cleaned up

	results, err := Install(Options{Agents: []string{"claude"}, Home: home, FS: madeUp()})
	if err == nil || !strings.Contains(err.Error(), "could not install sully-a into "+dir) {
		t.Errorf("err = %v, want a plain message naming the skill and the folder", err)
	}
	if len(results) != 0 {
		t.Errorf("results = %+v, want none", results)
	}
	if got := read(t, filepath.Join(dir, "sully-a", "SKILL.md")); got != "old a\n" {
		t.Errorf("the old skill was damaged: %q", got)
	}
	if got, want := tree(t, dir), []string{"sully-a", "sully-a/SKILL.md"}; !reflect.DeepEqual(got, want) {
		t.Errorf("the folder holds %v, want %v", got, want)
	}
}

// TestAFileThatIsNotPlainIsRefused gives Install a skill that holds a link. Nothing of that skill may be
// left behind.
func TestAFileThatIsNotPlainIsRefused(t *testing.T) {
	home := t.TempDir()
	skills := madeUp()
	skills["sully-b/escape"] = &fstest.MapFile{Mode: fs.ModeSymlink, Data: []byte("/etc")}
	_, err := Install(Options{Agents: []string{"claude"}, Home: home, FS: skills})
	if err == nil || !strings.Contains(err.Error(), "not a plain file") {
		t.Fatalf("err = %v, want the link refused", err)
	}
	dir := filepath.Join(home, ".claude", "skills")
	for _, e := range tree(t, dir) {
		if strings.HasPrefix(e, "sully-b") || strings.HasPrefix(e, ".") {
			t.Errorf("%s was left behind", e)
		}
	}
	if !bytes.HasSuffix([]byte(read(t, filepath.Join(dir, "sully-a", "SKILL.md"))), []byte("new a\n")) {
		t.Error("the skill before the bad one should be in place")
	}
}
