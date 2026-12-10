package applemail

import (
	"fmt"
	"strings"
	"testing"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
)

// The archive pass's two scripts are AppleScript, which TestNeverSends's JavaScript checker can't
// read. This checker holds them to rules of their own, in the same two directions:
//
//   - an allow-list: every word a script uses must be on a short list, or be a name the script
//     declared itself (a handler, its parameters, or a "local"); anything else fails, so a new Mail
//     verb or a new Objective-C class cannot slip in;
//   - a deny-list of words that must never appear, in code or in a string: send, delete, reply,
//     forward, flag, mark, move, keystroke, shell and the rest;
//
// and a few shapes that pin down the one change: the only applications are Mail and System Events,
// the only process is Mail, the only menu item is the one named exactly "Archive" under "Message",
// and archive clicks it exactly once, in exactly this form, while archive_check never clicks at all.

// archiveClick is the one click sully may make, word for word.
const archiveClick = `click menu item "Archive" of menu 1 of menu bar item "Message" of menu bar 1`

// The words the archive scripts may use, lower case: AppleScript's own, the few Mail and System
// Events terms the steps need, and the Objective-C names for reading and writing JSON.
var archiveAllowedWords = set(
	// AppleScript
	"use", "applescript", "version", "framework", "scripting", "additions", "on", "end", "return", "my",
	"true", "false", "missing", "value", "local", "set", "to", "try", "error", "if", "then", "else", "not",
	"is", "and", "or", "of", "item", "count", "tell", "with", "timeout", "seconds", "repeat", "from", "exit",
	"delay", "number", "as", "text", "integer", "contains", "first", "exists", "run", "argv", "current",
	"starts", "length", "thru", "in", "list",
	"application",
	// Mail
	"running", "account", "id", "mailbox", "mailboxes", "messages", "message", "whose", "subject", "windows", "window",
	"name", "activate", "open", "close", "viewer", "viewers", "selected",
	// System Events
	"process", "frontmost", "menu", "bar", "enabled", "click",
	// Objective-C, for JSON only
	"framework", "nsdictionary", "dictionarywithdictionary", "nsjsonserialization", "datawithjsonobject",
	"jsonobjectwithdata", "options", "nsstring", "alloc", "initwithdata", "encoding", "nsutf8stringencoding",
	"stringwithstring", "datausingencoding", "objectforkey",
)

// Names in |pipes|: the keys of the JSON the scripts read and write.
var archiveAllowedPipes = set("ok", "data", "error", "code", "message", "clicked", "closed", "count", "archiveItem")

// archiveBatchSets are the only Mail viewer properties archive_batch may set besides its own locals.
var archiveBatchSets = set(
	`set selected mailboxes of message viewer 1 to { theInbox }`,
	`set selected mailboxes of message viewer 1 to theOldBoxes`,
	`set selected messages of message viewer 1 to theMessages`,
)

// Words that may never appear, in code or in a string, whatever the case.
var archiveDeniedWords = set(
	"send", "reply", "forward", "redirect", "bounce", "delete", "deleted", "duplicate", "move", "make", "copy",
	"save", "print", "quit", "import", "synchronize", "check", "status", "flag", "flagged", "junk", "color",
	"colour", "read", "unread", "mark", "label", "labels", "outgoing", "recipient", "recipients", "signature",
	"rule", "rules", "keystroke", "key", "shell", "do", "script", "load", "store", "location", "url", "mailto",
	"nstask", "nsapplescript", "nsworkspace", "nsfilemanager", "nsurl", "performselector", "system",
	"attribute", "finder", "terminal", "properties", "perform", "choose", "button", "buttons", "entire",
	"contents", "ui", "elements", "value", "focused",
)

// value is denied only in strings and only as itself: "missing value" is needed in code.
var archiveDeniedInCodeExceptions = set("value")

func checkAppleScript(name, src string) []string {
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

	// Names the script declares: handlers, their parameters, and locals.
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
				// "on error errText number errNumber": the names it binds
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
		if archiveDeniedWords[d] && !archiveDeniedInCodeExceptions[d] {
			problems = append(problems, fmt.Sprintf("%q may not be used as a name", d))
		}
	}

	clicks, opens := 0, 0
	for i, t := range tokens {
		switch t.kind {
		case "string":
			// "System Events" is the one place "system" may appear: the name of the application.
			for _, w := range wordSplit.Split(strings.ToLower(strings.ReplaceAll(t.text, "System Events", "")), -1) {
				if archiveDeniedWords[w] {
					bad(t, "the word %q may not appear in a string", w)
				}
			}
		case "pipe":
			if !archiveAllowedPipes[t.text] {
				bad(t, "|%s| is not on the list of keys a script may use", t.text)
			}
		case "rawclass":
			if (name != scripts.Archive && name != scripts.ArchiveBatch) || t.text != "class mssg" || !word(i+1, "id") {
				bad(t, "rawclass may only be used as «class mssg» id in archive scripts")
			}
		case "word":
			lower := strings.ToLower(t.text)
			if archiveDeniedWords[lower] && (!archiveDeniedInCodeExceptions[lower] || !word(i-1, "missing")) {
				bad(t, "%q is never allowed", t.text)
				continue
			}
			if !archiveAllowedWords[lower] && !declared[lower] {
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
					if !str(i+2, "Archive") {
						bad(t, `the only menu item a script may reach is menu item "Archive"`)
					}
				case word(i+1, "bar") && word(i+2, "item"):
					if !str(i+3, "Message") {
						bad(t, `the only menu bar item a script may reach is menu bar item "Message"`)
					}
				case word(i+1, "bar") && at(i+2).kind == "number", at(i+1).kind == "number":
				default:
					bad(t, "menu may only be used as menu item \"Archive\", menu 1, menu bar item \"Message\" or menu bar 1")
				}
			case "click":
				clicks++
				if lineText(tokens, i) != archiveClick {
					bad(t, "the only click allowed is, word for word: %s", archiveClick)
				}
			case "open":
				opens++
				if at(i+1).kind != "word" || !strings.EqualFold(at(i+1).text, "theMessage") || at(i+2).line == t.line {
					bad(t, "open is only allowed as: open theMessage")
				}
			case "close":
				if lineFrom(tokens, i) != "close ( first window whose name starts with theSubject )" {
					bad(t, "close is only allowed as: close (first window whose name starts with theSubject)")
				}
			case "set":
				target := at(i + 1)
				switch {
				case target.kind == "word" && strings.EqualFold(target.text, "frontmost") && word(i+2, "to") && word(i+3, "true"):
				case target.kind == "word" && declared[strings.ToLower(target.text)] && word(i+2, "to"):
				case name == scripts.ArchiveBatch && word(i+1, "end") && word(i+2, "of") && at(i+3).kind == "word" && declared[strings.ToLower(at(i+3).text)] && word(i+4, "to"):
				case name == scripts.ArchiveBatch && archiveBatchSets[lineFrom(tokens, i)]:
				default:
					bad(t, "set is only allowed on the script's own locals (and as set frontmost to true)")
				}
			}
		}
	}
	switch name {
	case scripts.Archive:
		if clicks != 1 {
			problems = append(problems, fmt.Sprintf("archive must click exactly once, found %d clicks", clicks))
		}
		if opens != 1 {
			problems = append(problems, fmt.Sprintf("archive must open exactly one message, found %d opens", opens))
		}
	case scripts.ArchiveBatch:
		if clicks != 1 {
			problems = append(problems, fmt.Sprintf("archive_batch must click exactly once, found %d clicks", clicks))
		}
		if opens != 0 {
			problems = append(problems, fmt.Sprintf("archive_batch must not open message windows, found %d opens", opens))
		}
	default:
		if clicks != 0 || opens != 0 {
			problems = append(problems, fmt.Sprintf("%s may not click or open anything, found %d clicks and %d opens", name, clicks, opens))
		}
	}
	return problems
}

// lineFrom is lineText, named for where it is used: the rest of the line from a token.
func lineFrom(tokens []asToken, i int) string { return lineText(tokens, i) }

// TestArchiveScripts is the guard for the archive pass: the AppleScript scripts may only read, and
// archive may only click Mail's Message > Archive menu item, once.
func TestArchiveScripts(t *testing.T) {
	checkAppleScriptNames(t)
	for _, name := range []string{scripts.Archive, scripts.ArchiveBatch, scripts.ArchiveCheck} {
		t.Run(name, func(t *testing.T) {
			src := scripts.MustSource(name)
			for _, problem := range checkAppleScript(name, src) {
				t.Errorf("%s.applescript: %s", name, problem)
			}
			for _, need := range []string{
				`return my toJSON({|ok|:true, |data|:theData, |error|:missing value})`,
				`return my toJSON({|ok|:false, |data|:missing value, |error|:{|code|:theCode, |message|:theText}})`,
				"on run argv",
			} {
				if !strings.Contains(src, need) {
					t.Errorf("%s.applescript: missing %q", name, need)
				}
			}
		})
	}
}

// TestArchiveScriptsCatchBadScripts proves the AppleScript checker is not a rubber stamp.
func TestArchiveScriptsCatchBadScripts(t *testing.T) {
	src := scripts.MustSource(scripts.Archive)
	if problems := checkAppleScript(scripts.Archive, src); len(problems) > 0 {
		t.Fatalf("the real archive script was refused: %v", problems)
	}
	swap := func(old, repl string) string {
		if !strings.Contains(src, old) {
			t.Fatalf("the archive script no longer contains %q; update this test", old)
		}
		return strings.Replace(src, old, repl, 1)
	}
	const runLine = "\tset theClosed to my closeShown(theSubject)\n\treturn my done("
	add := func(extra string) string { return swap(runLine, "\t"+extra+"\n"+runLine) }
	cases := []struct {
		name, script, want string
	}{
		{"send", add(`tell application "Mail" to send theMessage`), `"send" is never allowed`},
		{"delete", add(`tell application "Mail" to delete theMessage`), `"delete" is never allowed`},
		{"move", add(`tell application "Mail" to move theMessage to mailbox "Trash" of theAccount`), `"move" is never allowed`},
		{"reply", add(`tell application "Mail" to reply theMessage`), `"reply" is never allowed`},
		{"forward", add(`tell application "Mail" to forward theMessage`), `"forward" is never allowed`},
		{"mark read", add(`tell application "Mail" to set read status of theMessage to true`), `"read" is never allowed`},
		{"flag", add(`tell application "Mail" to set flagged status of theMessage to true`), `"flagged" is never allowed`},
		{"set a property", add(`set name of theAccount to "x"`), "set is only allowed on the script's own locals"},
		{"a second click", add(archiveClick), "archive must click exactly once"},
		{"click another item", swap(`click menu item "Archive" of menu 1`, `click menu item "Archive" of menu 2`), "the only click allowed is"},
		{"click Delete", swap(`click menu item "Archive"`, `click menu item "Delete"`), `the word "delete" may not appear`},
		{"another menu item", add(`set theShown to exists menu item "Move to" of menu 1 of menu bar item "Message" of menu bar 1`), `the only menu item a script may reach is menu item "Archive"`},
		{"another menu bar item", swap(`click menu item "Archive" of menu 1 of menu bar item "Message"`, `click menu item "Archive" of menu 1 of menu bar item "Mailbox"`), `the only menu bar item`},
		{"a built menu name", swap(`click menu item "Archive"`, `click menu item ("Arch" & "ive")`), "the only click allowed is"},
		{"keystroke", add(`tell application "System Events" to keystroke "d"`), `"keystroke" is never allowed`},
		{"key code", add(`tell application "System Events" to key code 51`), `"key" is never allowed`},
		{"shell", add(`do shell script "true"`), `"do" is never allowed`},
		{"another application", add(`tell application "Finder" to activate`), `the only applications`},
		{"another process", add(`tell application "System Events" to tell process "Safari" to activate`), `the only process`},
		{"objc", add(`set theShown to current application's NSTask's alloc()`), `"NSTask" is never allowed`},
		{"open a url", add(`open location "https://example.com"`), `"location" is never allowed`},
		{"open something else", add(`tell application "Mail" to open theAccount`), "open is only allowed as"},
		{"unknown word", add(`tell application "Mail" to synchronize theAccount`), `"synchronize" is never allowed`},
		{"unknown verb", add(`tell application "Mail" to bounce theMessage`), `"bounce" is never allowed`},
		{"unlisted word", add(`tell application "Mail" to check for new mail`), `"check" is never allowed`},
		{"close another window", swap("close (first window whose name starts with theSubject)", "close window 1"), "close is only allowed as"},
		{"a new pipe key", swap(`|clicked|:true`, `|sent|:true`), "|sent| is not on the list"},
		{"escape", add(`set theShown to "a\u"`), "escapes in strings"},
		{"other raw chevron", swap(`«class mssg»`, `«event coregetd»`), "only plain ASCII is allowed"},
		{"rawclass without id", add(`set theShown to «class mssg»`), "rawclass may only be used as"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			problems := checkAppleScript(scripts.Archive, c.script)
			if len(problems) == 0 {
				t.Fatalf("accepted, but must be refused")
			}
			if !strings.Contains(strings.Join(problems, "\n"), c.want) {
				t.Errorf("refused, but not for the expected reason.\nwant: %s\ngot:\n  %s", c.want, strings.Join(problems, "\n  "))
			}
		})
	}
	check := scripts.MustSource(scripts.ArchiveCheck)
	if problems := checkAppleScript(scripts.ArchiveCheck, check+"\n"+archiveClick+"\n"); len(problems) == 0 {
		t.Error("archive_check with a click was accepted")
	}
	if problems := checkAppleScript(scripts.Archive, strings.Replace(src, archiveClick, "", 1)); len(problems) == 0 {
		t.Error("archive without its click was accepted")
	}
	batch := scripts.MustSource(scripts.ArchiveBatch)
	if problems := checkAppleScript(scripts.ArchiveBatch, batch); len(problems) > 0 {
		t.Fatalf("the real archive_batch script was refused: %v", problems)
	}
	if problems := checkAppleScript(scripts.ArchiveBatch, strings.Replace(batch, "set selected messages of message viewer 1 to theMessages", "set selected messages of message viewer 1 to {}", 1)); len(problems) == 0 {
		t.Error("archive_batch with unexpected selection set was accepted")
	}
	if problems := checkAppleScript(scripts.ArchiveBatch, strings.Replace(batch, archiveClick, "", 1)); len(problems) == 0 {
		t.Error("archive_batch without its click was accepted")
	}
}
