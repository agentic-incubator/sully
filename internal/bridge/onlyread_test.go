package bridge_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/agentic-incubator/sully/internal/bridge"
)

// These tests are the guard behind R-READ-4: sully only reads mail. Since 0.2.0 no bridge has a way
// to change anything in a mail app, and these tests fail the build if one comes back. They read
// sully's own Go source, so a new way in has to be added to the lists below in plain sight.

// repoRoot is the top of the repository, two levels up from this package.
func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("no go.mod at %s: %v", root, err)
	}
	return root
}

// goFiles parses every non-test Go file under the given folders of the repository.
func goFiles(t *testing.T, dirs ...string) map[string]*ast.File {
	t.Helper()
	root := repoRoot(t)
	fset := token.NewFileSet()
	out := map[string]*ast.File{}
	for _, dir := range dirs {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && (d.Name() == "testdata" || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, path)
			out[filepath.ToSlash(rel)] = f
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// TestTheBridgeOnlyReads: what every bridge offers sully is reading, and nothing else.
func TestTheBridgeOnlyReads(t *testing.T) {
	bridgeT := reflect.TypeFor[bridge.Bridge]()
	sourceT := reflect.TypeFor[bridge.Source]()
	var got, want []string
	for i := range bridgeT.NumMethod() {
		got = append(got, bridgeT.Method(i).Name)
	}
	for i := range sourceT.NumMethod() {
		want = append(want, sourceT.Method(i).Name)
	}
	if !slices.Equal(got, want) {
		t.Errorf("bridge.Bridge has %v, want exactly the reading methods of bridge.Source %v", got, want)
	}
}

// changeWords are the verbs of a method that would change mail. A method of a bridge, exported or
// not, may not be named with one of them.
var changeWords = regexp.MustCompile(`(?i)^(move|archive|ensure|create|make|new_?mailbox|delete|remove|trash|` +
	`flag|mark|label|tag|send|reply|forward|draft|rename|copy|update|set|organi[sz]e)`)

// readMethods are functions whose names start like a change but do not touch mail, by file and
// name. Each is here on purpose, with its reason.
var readMethods = map[string]string{
	"internal/bridge/thunderbird/host.go:reply": "answers one of sully's own requests over the local socket",
}

// testDoubles are packages that stand in for a mail app in tests. They never reach a real one, and
// TestTheBridgeOnlyReads still holds them to the reading interface.
var testDoubles = []string{"internal/bridge/fake/", "internal/bridge/applemail/applemailtest/", "internal/bridge/thunderbird/thunderbirdtest/"}

// TestNoBridgeMethodChangesMail looks at every method and function declared in the bridge packages
// and the add-on's Go side, and fails on one whose name says it changes mail.
func TestNoBridgeMethodChangesMail(t *testing.T) {
	files := goFiles(t, "internal/bridge", "bridges")
	if len(files) == 0 {
		t.Fatal("found no bridge source")
	}
	for path, f := range files {
		if slices.ContainsFunc(testDoubles, func(p string) bool { return strings.HasPrefix(path, p) }) {
			continue
		}
		allowed := func(name string) bool { return readMethods[path+":"+name] != "" }
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			if changeWords.MatchString(fn.Name.Name) && !allowed(fn.Name.Name) {
				t.Errorf("%s: %s is named like a change to mail; a bridge only reads", path, fn.Name.Name)
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			it, ok := n.(*ast.InterfaceType)
			if !ok {
				return true
			}
			for _, m := range it.Methods.List {
				for _, name := range m.Names {
					if changeWords.MatchString(name.Name) && !allowed(name.Name) {
						t.Errorf("%s: the interface method %s is named like a change to mail", path, name.Name)
					}
				}
			}
			return true
		})
	}
}

// TestNoBridgeMethodChangesMailCatchesOne proves the name check is not a rubber stamp.
func TestNoBridgeMethodChangesMailCatchesOne(t *testing.T) {
	for _, name := range []string{"Move", "move", "EnsureFolder", "Archive", "ArchiveBatch", "createFolder",
		"MakeMailbox", "newMailbox", "DeleteMessage", "Flag", "MarkRead", "SetLabels", "Send"} {
		if !changeWords.MatchString(name) {
			t.Errorf("%s was not caught", name)
		}
	}
	for _, name := range []string{"Accounts", "Folders", "Messages", "Body", "LocalBody", "TextState", "NewMail", "Doctor", "Ping"} {
		if changeWords.MatchString(name) {
			t.Errorf("the read method %s was caught", name)
		}
	}
}

// startsPrograms is every non-test file that may start another program, and why. osascript is
// started only from the Apple Mail runner, which only runs the three embedded read scripts
// (TestNeverSends pins them).
var startsPrograms = map[string]string{
	"internal/bridge/applemail/runner.go":     "osascript, with one of the embedded read scripts",
	"internal/bridge/applemail/applemail.go":  "open -a Mail (start Mail) and sw_vers (the macOS version)",
	"cmd/sully/config.go":                     "the person's editor, for sully config edit",
	"cmd/sully/locale.go":                     "defaults read, for the region's date order",
	"cmd/sully/open.go":                       "open, to show one message in the mail app",
	"internal/schedule/schedule.go":           "launchctl or systemctl, for the background jobs",
	"internal/watch/battery.go":               "pmset, to slow down on battery",
	"internal/engine/claude.go":               "the claude command, when it is the engine",
	"internal/bridge/applemail/applemailtest": "",
}

// TestProgramsSullyStarts fails when a file not on the list above starts a program.
func TestProgramsSullyStarts(t *testing.T) {
	var found []string
	for path, f := range goFiles(t, "cmd", "internal", "bridges") {
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if x, ok := sel.X.(*ast.Ident); ok && x.Name == "exec" && (sel.Sel.Name == "Command" || sel.Sel.Name == "CommandContext") {
				found = append(found, path)
			}
			if x, ok := sel.X.(*ast.Ident); ok && x.Name == "os" && sel.Sel.Name == "StartProcess" {
				found = append(found, path)
			}
			return true
		})
	}
	sort.Strings(found)
	for _, path := range slices.Compact(found) {
		allowed := false
		for file := range startsPrograms {
			if path == file || strings.HasPrefix(path, file+"/") {
				allowed = true
			}
		}
		if !allowed {
			t.Errorf("%s starts a program but is not on the list in this test", path)
		}
	}
}
