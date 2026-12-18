package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// startsProgram finds a place where Go code starts another program.
var startsProgram = regexp.MustCompile(`exec\.Command(Context)?\(`)

// programStarts lists the Go files of the sully program (not tests, not tools/, not test helpers)
// that start another program, in the tree at root.
func programStarts(t *testing.T, root string) []string {
	t.Helper()
	var found []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel != "." && (strings.HasPrefix(d.Name(), ".") || rel == "tools" || strings.HasSuffix(rel, "test") || d.Name() == "node_modules") {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path) //nolint:gosec // G304: the walk stays inside this tree
		if err != nil {
			return err
		}
		if startsProgram.Match(src) {
			found = append(found, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(found)
	return found
}

// Every place sully starts another program is on this list, and only the Apple Mail bridge names
// osascript, the one way to ask Mail for anything. A new place fails the build until someone has
// looked at it and added it here.
func TestEveryProgramSullyStartsIsKnown(t *testing.T) {
	want := []string{
		"cmd/sully/config.go",                    // the person's own editor, for `sully config edit`
		"cmd/sully/locale.go",                    // /usr/bin/defaults, to read the Mac's language
		"cmd/sully/open.go",                      // open or xdg-open, to show one message
		"internal/bridge/applemail/applemail.go", // sw_vers, for the macOS version
		"internal/bridge/applemail/runner.go",    // osascript, with one of the three read-only scripts
		"internal/engine/claude.go",              // the Claude Code program, when it is the engine
		"internal/schedule/schedule.go",          // launchctl or systemctl
		"internal/watch/battery.go",              // pmset, to see whether the Mac runs on battery
	}
	root := filepath.Join("..", "..")
	if got := programStarts(t, root); !reflect.DeepEqual(got, want) {
		t.Errorf("sully starts programs from %v, want exactly %v", got, want)
	}
	for _, rel := range want {
		src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel))) //nolint:gosec // G304: a file of this tree
		if err != nil {
			t.Fatal(err)
		}
		// The name is set in one place (the bridge's default) and run only by runner.go.
		if names := strings.Contains(string(src), `"osascript"`); names != (rel == "internal/bridge/applemail/applemail.go") {
			t.Errorf("%s names osascript: %v", rel, names)
		}
	}
}

// The check above catches a new place: one planted in a copy of a small tree.
func TestEveryProgramSullyStartsCatchesANewOne(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "internal", "x"), 0o750); err != nil {
		t.Fatal(err)
	}
	planted := "package x\n\nimport \"os/exec\"\n\nfunc f() { _ = exec.Command(\"osascript\", \"-e\", \"tell Mail to move\") }\n"
	if err := os.WriteFile(filepath.Join(root, "internal", "x", "x.go"), []byte(planted), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := programStarts(t, root); !reflect.DeepEqual(got, []string{"internal/x/x.go"}) {
		t.Errorf("the planted start was not found: %v", got)
	}
}
