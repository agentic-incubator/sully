package applemail

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
)

// The new_mailbox script is AppleScript, which TestNeverSends's JavaScript checker can't read. This
// checker holds it to rules of its own, in the same two directions:
//
//   - an allow-list: every word the script uses must be on a short list, or be a name the script
//     declared itself (a handler, its parameters, or a "local"); anything else fails, so a new Mail
//     verb or a new Objective-C class cannot slip in;
//   - a deny-list of words that must never appear, in code or in a string: send, delete, reply,
//     forward, flag, mark, move, make, keystroke, shell and the rest;
//
// and a few shapes that pin down the one change: the only applications are Mail and System Events,
// the only process is Mail, the only menu item is the one sully passes in (New Mailbox) under the
// "Mailbox" menu, the only buttons are OK and Cancel, and the only clicks are, word for word, the
// lines in menuClicks: the menu item once, OK once, and Cancel.

// menuClicks are the only clicks new_mailbox may make, word for word, and how many times each may
// appear in the script (0 means any number: Cancel only closes a dialog without making anything).
var menuClicks = map[string]int{
	`click menu item theMenuItem of menu 1 of menu bar item "Mailbox" of menu bar 1`: 1,
	`click button "OK" of theSheet`:      1,
	`click button "Cancel" of theDialog`: 0,
}

// menuSets are the only things new_mailbox may set besides its own locals, word for word.
var menuSets = []string{
	`set frontmost to true`,
	`set selected mailboxes of message viewer 1 to { theParent }`,
	`set selected mailboxes of message viewer 1 to theOld`,
	`set value of text field 1 of theSheet to theLeaf`,
}

type asToken struct {
	kind string // "word", "pipe" (|name|), "string", "number", "punct"
	text string
	line int
}

// tokenizeAS splits AppleScript into tokens, dropping comments.
func tokenizeAS(src string) (tokens []asToken, problems []string) {
	line := 1
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case c == '\n':
			line++
			i++
		case c == ' ' || c == '\t' || c == '\r':
			i++
		case strings.HasPrefix(src[i:], "--") || c == '#':
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case strings.HasPrefix(src[i:], "(*"):
			end := strings.Index(src[i+2:], "*)")
			if end < 0 {
				problems = append(problems, fmt.Sprintf("line %d: comment never ends", line))
				return tokens, problems
			}
			line += strings.Count(src[i:i+2+end], "\n")
			i += 2 + end + 2
		case c == '"':
			j := i + 1
			for j < len(src) && src[j] != '"' {
				if src[j] == '\n' {
					problems = append(problems, fmt.Sprintf("line %d: string never ends", line))
					return tokens, problems
				}
				if src[j] == '\\' {
					problems = append(problems, fmt.Sprintf("line %d: escapes in strings are not allowed", line))
				}
				if src[j] >= 0x80 {
					problems = append(problems, fmt.Sprintf("line %d: only plain ASCII is allowed outside comments", line))
				}
				j++
			}
			tokens = append(tokens, asToken{"string", src[i+1 : min(j, len(src))], line})
			i = j + 1
		case c == '|':
			j := strings.IndexByte(src[i+1:], '|')
			if j < 0 {
				problems = append(problems, fmt.Sprintf("line %d: | never ends", line))
				return tokens, problems
			}
			tokens = append(tokens, asToken{"pipe", src[i+1 : i+1+j], line})
			i += j + 2
		case c == '\'' && strings.HasPrefix(src[i:], "'s") && (i+2 >= len(src) || !isIdentStart(src[i+2])):
			tokens = append(tokens, asToken{"punct", "'s", line})
			i += 2
		case isIdentStart(c):
			j := i
			for j < len(src) && (isIdentStart(src[j]) || src[j] >= '0' && src[j] <= '9') {
				j++
			}
			tokens = append(tokens, asToken{"word", src[i:j], line})
			i = j
		case c >= '0' && c <= '9':
			j := i
			for j < len(src) && (src[j] >= '0' && src[j] <= '9' || src[j] == '.') {
				j++
			}
			tokens = append(tokens, asToken{"number", src[i:j], line})
			i = j
		case strings.HasPrefix(src[i:], "«class mssg»"):
			// The one raw Apple Event class code allowed (for O(1) by-id message lookup in
			// archive.applescript, because AppleScript parses "message id" as a property name).
			// Only archive.applescript accepts this token; every other chevron is rejected below.
			tokens = append(tokens, asToken{"rawclass", "class mssg", line})
			i += len("«class mssg»")
		case c >= 0x80:
			problems = append(problems, fmt.Sprintf("line %d: only plain ASCII is allowed outside comments", line))
			i++
		case strings.ContainsRune("(){}:,-.+&", rune(c)):
			tokens = append(tokens, asToken{"punct", string(c), line})
			i++
		default:
			problems = append(problems, fmt.Sprintf("line %d: %q is not allowed", line, string(c)))
			i++
		}
	}
	return tokens, problems
}

func wordSet(words ...string) map[string]bool {
	m := make(map[string]bool, len(words))
	for _, w := range words {
		m[w] = true
	}
	return m
}

// The words new_mailbox may use, lower case: AppleScript's own, the few Mail and System Events terms
// the steps need, and the Objective-C names for reading and writing JSON.
var asAllowedWords = wordSet(
	// AppleScript
	"use", "applescript", "version", "framework", "scripting", "additions", "on", "end", "return", "my",
	"true", "false", "missing", "value", "local", "set", "to", "try", "error", "if", "then", "else", "not",
	"is", "and", "or", "of", "item", "count", "tell", "with", "timeout", "seconds", "repeat", "from", "exit",
	"delay", "number", "as", "text", "integer", "contains", "exists", "run", "argv", "current", "list",
	"last", "in", "does", "contain", "contents", "starts",
	"application",
	// Mail
	"running", "account", "id", "mailbox", "message", "viewer", "viewers", "selected", "mailboxes", "name",
	"activate",
	// System Events
	"process", "frontmost", "menu", "bar", "enabled", "click", "windows", "subrole", "sheets", "sheet",
	"static", "texts", "field", "button",
	// Objective-C, for JSON only
	"nsdictionary", "dictionarywithdictionary", "nsjsonserialization", "datawithjsonobject",
	"jsonobjectwithdata", "options", "nsstring", "alloc", "initwithdata", "encoding", "nsutf8stringencoding",
	"stringwithstring", "datausingencoding", "objectforkey",
)

// Names in |pipes|: the keys of the JSON the script reads and writes.
var asAllowedPipes = wordSet("ok", "data", "error", "code", "message", "clicked", "existed")

// Words that may never appear, in code or in a string, whatever the case.
var asDeniedWords = wordSet(
	"send", "reply", "forward", "redirect", "bounce", "delete", "deleted", "duplicate", "move", "make", "copy",
	"save", "print", "quit", "import", "synchronize", "check", "status", "flag", "flagged", "junk", "color",
	"colour", "read", "unread", "mark", "label", "labels", "outgoing", "recipient", "recipients", "signature",
	"rule", "rules", "keystroke", "key", "shell", "do", "script", "load", "store", "location", "url", "mailto",
	"nstask", "nsapplescript", "nsworkspace", "nsfilemanager", "nsurl", "performselector", "system",
	"attribute", "finder", "terminal", "properties", "perform", "choose", "entire", "ui", "elements",
	"focused", "rename", "erase", "export", "open", "close", "trash",
)

var asWordSplit = regexp.MustCompile(`[^a-z]+`)

func checkMenuScript(name, src string) []string {
	var problems []string
	bad := func(t asToken, format string, args ...any) {
		problems = append(problems, fmt.Sprintf("line %d: ", t.line)+fmt.Sprintf(format, args...))
	}
	if got := scripts.NameOf(src); got != name || scripts.LanguageOf(src) != scripts.AppleScript {
		problems = append(problems, fmt.Sprintf("first line must be %q, found name %q", scripts.AppleScriptMarkerPrefix+name, got))
	}
	tokens, tp := tokenizeAS(src)
	problems = append(problems, tp...)
	at := func(i int) asToken {
		if i < 0 || i >= len(tokens) {
			return asToken{}
		}
		return tokens[i]
	}
	word := func(i int, w string) bool { t := at(i); return t.kind == "word" && strings.EqualFold(t.text, w) }
	str := func(i int, s string) bool { t := at(i); return t.kind == "string" && t.text == s }
	punct := func(i int, p string) bool { t := at(i); return t.kind == "punct" && t.text == p }

	// Names the script declares: handlers, their parameters, locals, and the names "on error" and
	// "repeat with" bind.
	declared := map[string]bool{}
	hasRun := false
	for i, t := range tokens {
		if t.kind != "word" {
			continue
		}
		switch {
		case strings.EqualFold(t.text, "on") && at(i+1).kind == "word" && (i == 0 || at(i-1).line != t.line):
			h := at(i + 1)
			if strings.EqualFold(h.text, "run") {
				hasRun = true
				if at(i+2).kind == "word" {
					declared[strings.ToLower(at(i+2).text)] = true
				}
				continue
			}
			if strings.EqualFold(h.text, "error") {
				for j := i + 2; at(j).line == t.line && at(j).kind == "word"; j++ {
					if !strings.EqualFold(at(j).text, "number") {
						declared[strings.ToLower(at(j).text)] = true
					}
				}
				continue
			}
			declared[strings.ToLower(h.text)] = true
			if punct(i+2, "(") {
				for j := i + 3; j < len(tokens) && !punct(j, ")"); j++ {
					if at(j).kind == "word" {
						declared[strings.ToLower(at(j).text)] = true
					}
				}
			}
		case strings.EqualFold(t.text, "local"):
			for j := i + 1; at(j).line == t.line; j++ {
				if at(j).kind == "word" {
					declared[strings.ToLower(at(j).text)] = true
				}
			}
		}
	}
	if !hasRun {
		problems = append(problems, "the script must have an `on run argv` handler")
	}
	for d := range declared {
		if asDeniedWords[d] {
			problems = append(problems, fmt.Sprintf("%q may not be used as a name", d))
		}
	}

	clicks := map[string]int{}
	for i, t := range tokens {
		switch t.kind {
		case "string":
			// "System Events" is the one place "system" may appear: the name of the application.
			for _, w := range asWordSplit.Split(strings.ToLower(strings.ReplaceAll(t.text, "System Events", "")), -1) {
				if asDeniedWords[w] {
					bad(t, "the word %q may not appear in a string", w)
				}
			}
		case "pipe":
			if !asAllowedPipes[t.text] {
				bad(t, "|%s| is not on the list of keys a script may use", t.text)
			}
		case "rawclass":
			bad(t, "raw Apple Event class codes are not allowed in new_mailbox")
		case "word":
			lower := strings.ToLower(t.text)
			if asDeniedWords[lower] {
				bad(t, "%q is never allowed", t.text)
				continue
			}
			if !asAllowedWords[lower] && !declared[lower] {
				bad(t, "%q is not a word this script declared or is allowed to use", t.text)
				continue
			}
			switch lower {
			case "application":
				switch {
				case word(i-1, "current") && punct(i+1, "'s"):
				case str(i+1, "Mail") || str(i+1, "System Events"):
				default:
					bad(t, `the only applications a script may talk to are "Mail" and "System Events"`)
				}
			case "current":
				if !word(i+1, "application") {
					bad(t, "current may only be used as current application")
				}
			case "process":
				if !str(i+1, "Mail") {
					bad(t, `the only process a script may reach is process "Mail"`)
				}
			case "tell":
				if word(i-1, "end") {
					break
				}
				ok := (word(i+1, "application") && (str(i+2, "Mail") || str(i+2, "System Events"))) || (word(i+1, "process") && str(i+2, "Mail"))
				if !ok {
					bad(t, `tell is only allowed as tell application "Mail", tell application "System Events" or tell process "Mail"`)
				}
			case "menu":
				switch {
				case word(i+1, "item"):
					if !word(i+2, "theMenuItem") {
						bad(t, "the only menu item a script may reach is menu item theMenuItem, the one sully passes in")
					}
				case word(i+1, "bar") && word(i+2, "item"):
					if !str(i+3, "Mailbox") {
						bad(t, `the only menu bar item a script may reach is menu bar item "Mailbox"`)
					}
				case word(i+1, "bar") && at(i+2).kind == "number", at(i+1).kind == "number":
				default:
					bad(t, `menu may only be used as menu item theMenuItem, menu 1, menu bar item "Mailbox" or menu bar 1`)
				}
			case "button":
				if !str(i+1, "OK") && !str(i+1, "Cancel") {
					bad(t, `the only buttons a script may reach are button "OK" and button "Cancel"`)
				}
			case "field":
				if !word(i-1, "text") || at(i+1).kind != "number" || at(i+1).text != "1" || !word(i+2, "of") || !word(i+3, "theSheet") {
					bad(t, "the only text field a script may reach is text field 1 of theSheet")
				}
			case "value":
				switch {
				case word(i-1, "missing"):
				case word(i+1, "of") && (word(i+2, "text") && word(i+3, "field") || word(i+2, "static") && word(i+3, "texts")):
				default:
					bad(t, "value may only be used as missing value, value of text field 1, or value of static texts")
				}
			case "selected":
				if !word(i+1, "mailboxes") || !word(i+2, "of") || !word(i+3, "message") || !word(i+4, "viewer") {
					bad(t, "selected may only be used as selected mailboxes of message viewer 1")
				}
			case "click":
				line := lineText(tokens, i)
				if _, ok := menuClicks[line]; !ok {
					bad(t, "the only clicks allowed are, word for word: %s", strings.Join(sortedKeys(menuClicks), " | "))
				} else {
					clicks[line]++
				}
			case "set":
				target := at(i + 1)
				line := lineText(tokens, i)
				switch {
				case target.kind == "word" && declared[strings.ToLower(target.text)] && word(i+2, "to"):
				case word(i+1, "end") && word(i+2, "of") && at(i+3).kind == "word" && declared[strings.ToLower(at(i+3).text)] && word(i+4, "to"):
				case contains(menuSets, line):
				default:
					bad(t, "set is only allowed on the script's own locals, set end of a local, and: %s", strings.Join(menuSets, " | "))
				}
			}
		}
	}
	for line, want := range menuClicks {
		if want > 0 && clicks[line] != want {
			problems = append(problems, fmt.Sprintf("the script must have exactly %d of: %s, found %d", want, line, clicks[line]))
		}
	}
	return problems
}

// lineText rebuilds the rest of the line from token i as AppleScript, strings in quotes.
func lineText(tokens []asToken, i int) string {
	var parts []string
	for j := i; j < len(tokens) && tokens[j].line == tokens[i].line; j++ {
		switch tokens[j].kind {
		case "string":
			parts = append(parts, `"`+tokens[j].text+`"`)
		case "pipe":
			parts = append(parts, "|"+tokens[j].text+"|")
		default:
			parts = append(parts, tokens[j].text)
		}
	}
	return strings.Join(parts, " ")
}

func sortedKeys(m map[string]int) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// checkAppleScriptNames fails unless the embedded AppleScript scripts are exactly the ones a guard
// test covers: TestMenuScripts (new_mailbox) and TestArchiveScripts (archive, archive_batch, archive_check).
func checkAppleScriptNames(t *testing.T) {
	t.Helper()
	names := scripts.AppleScriptNames()
	want := []string{scripts.Archive, scripts.ArchiveBatch, scripts.ArchiveCheck, scripts.NewMailbox}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("embedded AppleScript scripts are %v, want exactly %v: a new one must be added to a guard test on purpose", names, want)
	}
}

// TestMenuScripts is the guard for new_mailbox: it may only create one folder, through Mail's New
// Mailbox menu item and the dialog's OK button.
func TestMenuScripts(t *testing.T) {
	checkAppleScriptNames(t)
	src := scripts.MustSource(scripts.NewMailbox)
	for _, problem := range checkMenuScript(scripts.NewMailbox, src) {
		t.Errorf("new_mailbox.applescript: %s", problem)
	}
	for _, need := range []string{
		`return my toJSON({|ok|:true, |data|:theData, |error|:missing value})`,
		`return my toJSON({|ok|:false, |data|:missing value, |error|:{|code|:theCode, |message|:theText}})`,
		"on run argv",
		`if theLeaf is "" or theLeaf contains "/" then return my fail("BAD_REQUEST"`,
		`if theTexts does not contain {theWanted} then`,
		`if (count of my dialogs()) is not 0 then`,
		`if not (theMenuItem starts with "New Mailbox") then return my fail("BAD_REQUEST"`,
		`if theOpened then my cancelDialogs()`,
	} {
		if !strings.Contains(src, need) {
			t.Errorf("new_mailbox.applescript: missing %q", need)
		}
	}
}

// TestMenuScriptsCatchBadScripts proves the AppleScript checker is not a rubber stamp.
func TestMenuScriptsCatchBadScripts(t *testing.T) {
	src := scripts.MustSource(scripts.NewMailbox)
	if problems := checkMenuScript(scripts.NewMailbox, src); len(problems) > 0 {
		t.Fatalf("the real new_mailbox script was refused: %v", problems)
	}
	swap := func(old, repl string) string {
		if !strings.Contains(src, old) {
			t.Fatalf("the new_mailbox script no longer contains %q; update this test", old)
		}
		return strings.Replace(src, old, repl, 1)
	}
	const runLine = "\tmy putBack(theOld)\n\treturn my done({|clicked|:true"
	add := func(extra string) string { return swap(runLine, "\t"+extra+"\n"+runLine) }
	const menuClick = `click menu item theMenuItem of menu 1 of menu bar item "Mailbox" of menu bar 1`
	cases := []struct {
		name, script, want string
	}{
		{"send", add(`tell application "Mail" to send theParent`), `"send" is never allowed`},
		{"delete", add(`tell application "Mail" to delete theParent`), `"delete" is never allowed`},
		{"move", add(`tell application "Mail" to move theParent to theAccount`), `"move" is never allowed`},
		{"make", add(`tell application "Mail" to make new mailbox with properties {name:theLeaf}`), `"make" is never allowed`},
		{"rename", add(`tell application "Mail" to set name of theParent to "x"`), "set is only allowed"},
		{"a second menu click", add(menuClick), "must have exactly 1 of: " + menuClick},
		{"a second OK", add(`click button "OK" of theSheet`), `must have exactly 1 of: click button "OK" of theSheet`},
		{"another menu item", swap(`click menu item theMenuItem of menu 1`, `click menu item "Delete Mailbox" of menu 1`), "the only menu item"},
		{"another menu bar item", swap(`click menu item theMenuItem of menu 1 of menu bar item "Mailbox"`, `click menu item theMenuItem of menu 1 of menu bar item "Message"`), "the only menu bar item"},
		{"another button", add(`click button "Help" of theSheet`), "the only buttons"},
		{"keystroke", add(`tell application "System Events" to keystroke "d"`), `"keystroke" is never allowed`},
		{"key code", add(`tell application "System Events" to key code 51`), `"key" is never allowed`},
		{"shell", add(`do shell script "true"`), `"do" is never allowed`},
		{"another application", add(`tell application "Finder" to activate`), "the only applications"},
		{"another process", add(`tell application "System Events" to tell process "Safari" to activate`), "the only process"},
		{"objc", add(`set theTyped to current application's NSTask's alloc()`), `"NSTask" is never allowed`},
		{"open", add(`tell application "Mail" to open theParent`), `"open" is never allowed`},
		{"set another field", swap(`set value of text field 1 of theSheet to theLeaf`, `set value of text field 2 of theSheet to theLeaf`), "the only text field"},
		{"set a value elsewhere", add(`set value of static texts of theSheet to "x"`), "set is only allowed"},
		{"select something else", add(`tell application "Mail" to set selected messages of message viewer 1 to {}`), "selected may only be used"},
		{"a new pipe key", swap(`|existed|:false})`, `|sent|:false})`), "|sent| is not on the list"},
		{"escape", add(`set theTyped to "a\u"`), "escapes in strings"},
		{"non-ascii", add("set theTyped to \"…\""), "only plain ASCII"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			problems := checkMenuScript(scripts.NewMailbox, c.script)
			if len(problems) == 0 {
				t.Fatalf("accepted, but must be refused")
			}
			if !strings.Contains(strings.Join(problems, "\n"), c.want) {
				t.Errorf("refused, but not for the expected reason.\nwant: %s\ngot:\n  %s", c.want, strings.Join(problems, "\n  "))
			}
		})
	}
	if problems := checkMenuScript(scripts.NewMailbox, strings.Replace(src, `click button "OK" of theSheet`, "", 1)); len(problems) == 0 {
		t.Error("new_mailbox without its OK click was accepted")
	}
}
