// Package scripts holds the scripts sully runs through osascript to work with Apple Mail. They are
// embedded in the binary.
//
// All three are JavaScript for Automation (JXA, *.js). Rules for every one of them, checked by
// TestNeverSends in internal/bridge/applemail:
//
//   - The first line is "// sully-script: <name>", matching the file name.
//   - It reads ONE JSON argument and returns ONE JSON result: {ok, data, error: {code, message}}.
//   - It only reads: it may not ask Mail to make, move, set or delete anything.
//   - Plain "function" syntax only: no arrow functions, template strings, regular expressions,
//     ternaries or computed property names, so the checker can read every script completely.
//
// None of these scripts has been run against Mail by the tests; see the UNVERIFIED notes in each file.
package scripts

import (
	"embed"
	"fmt"
	"io/fs"
	"sort"
	"strings"
)

//go:embed *.js
var files embed.FS

// Script names. These three are all there are, and each only reads (TestNeverSends). Until 0.2.0
// there were also scripts that made mailboxes, moved mail and archived it; they are gone.
const (
	Ping     = "ping"
	Accounts = "accounts"
	Body     = "body"
)

// JavaScript is the language osascript runs the scripts in (its -l option).
const JavaScript = "JavaScript"

// MarkerPrefix starts the first line of every script. tools/fakeosascript reads the line to tell
// scripts apart.
const MarkerPrefix = "// sully-script: "

// Source returns the text of the named script.
func Source(name string) (string, error) {
	b, err := files.ReadFile(name + ".js")
	if err != nil {
		return "", fmt.Errorf("no Apple Mail script named %q", name)
	}
	return string(b), nil
}

// MustSource is Source for names known at compile time. It panics when the script is missing.
func MustSource(name string) string {
	s, err := Source(name)
	if err != nil {
		panic(err)
	}
	return s
}

// Names lists every embedded script, sorted.
func Names() []string {
	const ext = ".js"
	entries, err := fs.ReadDir(files, ".")
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ext) {
			out = append(out, strings.TrimSuffix(e.Name(), ext))
		}
	}
	sort.Strings(out)
	return out
}

// NameOf returns the script name written in a script's first line, or "" when there is none.
func NameOf(source string) string {
	line, _, _ := strings.Cut(source, "\n")
	line = strings.TrimSpace(line)
	if strings.HasPrefix(line, MarkerPrefix) {
		return strings.TrimSpace(strings.TrimPrefix(line, MarkerPrefix))
	}
	return ""
}
