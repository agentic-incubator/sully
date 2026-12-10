// Package scripts holds the scripts sully runs through osascript to work with Apple Mail. They are
// embedded in the binary.
//
// Most are JavaScript for Automation (JXA, *.js). Rules for every one of them, checked by
// TestNeverSends in internal/bridge/applemail:
//
//   - The first line is "// sully-script: <name>", matching the file name.
//   - It reads ONE JSON argument and returns ONE JSON result: {ok, data, error: {code, message}}.
//   - The only changes it may ask Mail for are creating a mailbox and moving a message.
//   - Plain "function" syntax only: no arrow functions, template strings, regular expressions,
//     ternaries or computed property names, so the checker can read every script completely.
//
// Three are AppleScript (*.applescript). new_mailbox creates ONE folder level on an Exchange account
// (Outlook.com, Hotmail, Microsoft 365) through Mail's own Mailbox > New Mailbox command, because a
// folder Mail's scripting creates there stays on the Mac and never reaches the server. For the archive
// pass, archive takes ONE Gmail message sully filed out of the Inbox through Mail's own Archive
// command, and archive_check only looks whether sully may use that command (JXA can't set which
// message Mail shows). They keep the same JSON in and out, their first line is
// "-- sully-script: <name>", and TestMenuScripts and TestArchiveScripts hold them to their own,
// narrower rules: new_mailbox may reach only New Mailbox and click only it and the dialog's OK and
// Cancel; archive's one click is on the menu item named exactly "Archive".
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

//go:embed *.js *.applescript
var files embed.FS

// Script names.
const (
	Ping          = "ping"
	Accounts      = "accounts"
	EnsureMailbox = "ensure_mailbox"
	Move          = "move"
	Body          = "body"
	// NewMailbox, Archive, ArchiveBatch and ArchiveCheck are the AppleScript ones.
	NewMailbox   = "new_mailbox"
	Archive      = "archive"
	ArchiveBatch = "archive_batch"
	ArchiveCheck = "archive_check"
)

// The languages osascript runs the scripts in (its -l option).
const (
	JavaScript  = "JavaScript"
	AppleScript = "AppleScript"
)

// MarkerPrefix starts the first line of every JavaScript script; AppleScriptMarkerPrefix of every
// AppleScript one. tools/fakeosascript reads the line to tell scripts apart.
const (
	MarkerPrefix            = "// sully-script: "
	AppleScriptMarkerPrefix = "-- sully-script: "
)

// Source returns the text of the named script, whichever language it is in.
func Source(name string) (string, error) {
	for _, ext := range []string{".js", ".applescript"} {
		if b, err := files.ReadFile(name + ext); err == nil {
			return string(b), nil
		}
	}
	return "", fmt.Errorf("no Apple Mail script named %q", name)
}

// MustSource is Source for names known at compile time. It panics when the script is missing.
func MustSource(name string) string {
	s, err := Source(name)
	if err != nil {
		panic(err)
	}
	return s
}

// Names lists every embedded JavaScript script, sorted.
func Names() []string { return namesWith(".js") }

// AppleScriptNames lists every embedded AppleScript script, sorted.
func AppleScriptNames() []string { return namesWith(".applescript") }

func namesWith(ext string) []string {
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
	for _, prefix := range []string{MarkerPrefix, AppleScriptMarkerPrefix} {
		if strings.HasPrefix(line, prefix) {
			return strings.TrimSpace(strings.TrimPrefix(line, prefix))
		}
	}
	return ""
}

// LanguageOf returns the language a script is written in, by its first line: AppleScript for a
// "-- sully-script:" line, JavaScript otherwise.
func LanguageOf(source string) string {
	line, _, _ := strings.Cut(source, "\n")
	if strings.HasPrefix(strings.TrimSpace(line), AppleScriptMarkerPrefix) {
		return AppleScript
	}
	return JavaScript
}
