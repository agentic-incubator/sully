package applemail

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
)

// The checker below reads every script sully can hand to osascript and fails unless it can prove the
// script only reads, creates a mailbox, or moves a message. It works in two directions at once:
//
//   - a deny-list of words that must never appear (send, delete, reply, forward, ...), and
//   - an allow-list: every property, method, object key and global a script uses must be on a short
//     list. Anything not on the list fails, so a new Mail verb cannot slip in unnoticed.
//
// To keep the proof simple the scripts are held to a small subset of JavaScript: no arrow functions,
// template strings, regular expressions, ternaries, "new", or computed property names (x[name]).
// That closes the usual ways of hiding a call from a text check.

type jsToken struct {
	kind string // "ident", "number", "string", "punct"
	text string // for a string: its contents
	line int
}

var jsOperators = []string{
	"===", "!==", "...", "**=", "<<=", ">>=", "&&=", "||=", "??=",
	"==", "!=", "<=", ">=", "=>", "&&", "||", "++", "--", "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "?.", "??", "<<", ">>",
}

// tokenize splits JavaScript into tokens, dropping comments. It returns problems for anything the
// checker refuses to reason about.
func tokenize(src string) (tokens []jsToken, problems []string) {
	line := 1
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case c == '\n':
			line++
			i++
		case c == ' ' || c == '\t' || c == '\r':
			i++
		case strings.HasPrefix(src[i:], "//"):
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case strings.HasPrefix(src[i:], "/*"):
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				problems = append(problems, fmt.Sprintf("line %d: comment never ends", line))
				return tokens, problems
			}
			line += strings.Count(src[i:i+2+end], "\n")
			i += 2 + end + 2
		case c == '`':
			problems = append(problems, fmt.Sprintf("line %d: template strings are not allowed", line))
			return tokens, problems
		case c == '\'' || c == '"':
			j := i + 1
			var sb strings.Builder
			for j < len(src) && src[j] != c {
				if src[j] == '\n' {
					problems = append(problems, fmt.Sprintf("line %d: string never ends", line))
					return tokens, problems
				}
				if src[j] == '\\' {
					// An escape could spell a forbidden word in a way a text check misses.
					problems = append(problems, fmt.Sprintf("line %d: escapes in strings are not allowed", line))
					j++
				}
				sb.WriteByte(src[j])
				j++
			}
			tokens = append(tokens, jsToken{"string", sb.String(), line})
			i = j + 1
		case isIdentStart(c):
			j := i
			for j < len(src) && (isIdentStart(src[j]) || src[j] >= '0' && src[j] <= '9') {
				j++
			}
			tokens = append(tokens, jsToken{"ident", src[i:j], line})
			i = j
		case c >= '0' && c <= '9':
			j := i
			for j < len(src) && (src[j] >= '0' && src[j] <= '9' || src[j] == '.') {
				j++
			}
			tokens = append(tokens, jsToken{"number", src[i:j], line})
			i = j
		case c >= 0x80:
			problems = append(problems, fmt.Sprintf("line %d: only plain ASCII is allowed outside comments", line))
			i++
		default:
			op := string(c)
			for _, candidate := range jsOperators {
				if strings.HasPrefix(src[i:], candidate) {
					op = candidate
					break
				}
			}
			tokens = append(tokens, jsToken{"punct", op, line})
			i += len(op)
		}
	}
	return tokens, problems
}

func isIdentStart(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c == '$'
}

// Words that must not appear anywhere in a script, as an identifier or inside a string, whatever the
// letter case. Each is something sully must never do or a way to run something else.
var deniedWords = []string{
	// changing or sending mail
	"send", "delete", "reply", "replyall", "forward", "redirect", "bounce", "duplicate", "outgoing",
	"outgoingmessage", "outgoingmessages", "recipient", "torecipients", "ccrecipients", "bccrecipients",
	"readstatus", "flaggedstatus", "junkmailstatus", "deletedstatus", "flagindex", "backgroundcolor",
	"checkfornewmail", "synchronize", "importmailmbox", "performmailactionwithmessages", "rule", "rules",
	"signature", "signatures", "geturl", "mailto", "quit", "activate", "launch", "open", "save", "print", "close",
	// listing or filtering a whole mailbox (slow enough to make Mail stop answering)
	"whose",
	// ways out of the sandbox
	"doshellscript", "shell", "currentapplication", "includestandardadditions", "standardadditions", "objc",
	"eval", "function_", "require", "library", "importscripts", "systemevents", "finder", "terminal",
}

var deniedIdent = func() map[string]bool {
	m := map[string]bool{"Function": true}
	for _, w := range deniedWords {
		m[w] = true
	}
	return m
}()

// Words in a string literal are compared one by one.
var wordSplit = regexp.MustCompile(`[^A-Za-z]+`)

// The JavaScript keywords the scripts may use. Notably absent: new, this, delete, in, of, with,
// class, import, typeof, throw, let, const, switch.
var allowedKeywords = set("var", "function", "return", "if", "else", "for", "while", "try", "catch", "continue", "true", "false", "null", "undefined")

// Globals the scripts may use. Application is further limited to Application('Mail').
var allowedGlobals = set("Application", "JSON", "Date", "Number", "String", "Boolean", "delay")

// Everything that may follow a dot.
var allowedMembers = set(
	// Mail: the application
	"running", "applicationVersion", "accounts", "move", "Mailbox",
	// Mail: accounts, mailboxes, messages (reads, lookups by id or name, and the one assignable property)
	"byId", "byName", "exists", "id", "name", "emailAddresses", "accountType", "serverName", "enabled",
	"mailboxes", "messages", "content", "mailbox", "push",
	// plain JavaScript
	"length", "parse", "stringify", "now", "isInteger", "split", "slice", "join", "concat", "message", "errorNumber",
	// fields of the JSON request and of the scripts' own result objects
	"accountId", "path", "source", "destination", "ids", "timeout", "maxChars", "code",
)

// Keys the scripts may use in object literals: their own result shapes, plus the two that are
// parameters to Mail ({to: mailbox} for move, {name: path} for a new mailbox).
var allowedKeys = set(
	"ok", "data", "error", "code", "message", "id", "name", "emails", "type", "server", "enabled", "running",
	"scriptable", "version", "accounts", "accountId", "path", "created", "results", "content", "truncated", "to",
)

// What may follow "Mail.".
var allowedMailVerbs = set("running", "applicationVersion", "accounts", "move", "Mailbox")

var assignmentOps = set("=", "+=", "-=", "*=", "/=", "%=", "**=", "<<=", ">>=", "&=", "|=", "^=", "&&=", "||=", "??=", "++", "--")

var forbiddenPunct = map[string]string{
	"?":   "ternaries and optional chaining are not allowed",
	"?.":  "optional chaining is not allowed",
	"??":  "?? is not allowed",
	"=>":  "arrow functions are not allowed",
	"/":   "division and regular expressions are not allowed",
	"/=":  "division is not allowed",
	"...": "spread is not allowed",
}

func set(words ...string) map[string]bool {
	m := make(map[string]bool, len(words))
	for _, w := range words {
		m[w] = true
	}
	return m
}

// checkScript returns every reason a script is not provably limited to reads, "make a mailbox" and
// "move a message". An empty result means it passed.
func checkScript(name, src string) []string {
	var problems []string
	bad := func(t jsToken, format string, args ...any) {
		problems = append(problems, fmt.Sprintf("line %d: ", t.line)+fmt.Sprintf(format, args...))
	}

	if got := scripts.NameOf(src); got != name {
		problems = append(problems, fmt.Sprintf("first line must be %q, found name %q", scripts.MarkerPrefix+name, got))
	}
	tokens, tokenProblems := tokenize(src)
	problems = append(problems, tokenProblems...)

	at := func(i int) jsToken {
		if i < 0 || i >= len(tokens) {
			return jsToken{}
		}
		return tokens[i]
	}
	is := func(i int, kind, text string) bool { t := at(i); return t.kind == kind && t.text == text }

	// Names the script declares itself: variables, functions, parameters and caught errors.
	declared := map[string]bool{}
	hasRun := false
	for i, t := range tokens {
		if t.kind != "ident" {
			continue
		}
		switch t.text {
		case "var":
			if n := at(i + 1); n.kind == "ident" {
				declared[n.text] = true
			}
		case "function":
			j := i + 1
			if n := at(j); n.kind == "ident" {
				declared[n.text] = true
				if n.text == "run" {
					hasRun = true
				}
				j++
			} else {
				bad(t, "functions must be named and declared at the top level")
			}
			if is(j, "punct", "(") {
				for j++; j < len(tokens) && !is(j, "punct", ")"); j++ {
					if p := at(j); p.kind == "ident" {
						declared[p.text] = true
					} else if !is(j, "punct", ",") {
						bad(p, "unexpected %q in a parameter list", p.text)
					}
				}
			}
		case "catch":
			if is(i+1, "punct", "(") && at(i+2).kind == "ident" {
				declared[at(i+2).text] = true
			}
		}
	}
	if !hasRun {
		problems = append(problems, "the script must define function run(argv)")
	}
	for name := range declared {
		if allowedGlobals[name] || allowedKeywords[name] {
			problems = append(problems, fmt.Sprintf("%q may not be redefined", name))
		}
	}

	for i, t := range tokens {
		switch t.kind {
		case "string":
			for _, w := range wordSplit.Split(strings.ToLower(t.text), -1) {
				if deniedIdent[w] {
					bad(t, "the word %q may not appear in a string", w)
				}
			}
			joined := strings.ToLower(wordSplit.ReplaceAllString(t.text, ""))
			for _, w := range []string{"doshellscript", "outgoingmessage", "systemevents", "standardadditions"} {
				if strings.Contains(joined, w) {
					bad(t, "the phrase %q may not appear in a string", w)
				}
			}

		case "punct":
			if why, no := forbiddenPunct[t.text]; no {
				bad(t, "%s", why)
			}
			if t.text == "[" {
				prev := at(i - 1)
				indexing := prev.kind == "ident" && !allowedKeywords[prev.text] || prev.kind == "punct" && (prev.text == ")" || prev.text == "]")
				if indexing {
					inner := at(i + 1)
					simple := inner.kind == "number" || inner.kind == "ident" && (inner.text == "i" || inner.text == "j" || inner.text == "k")
					if !simple || !is(i+2, "punct", "]") {
						bad(t, "only a number or a loop counter (i, j, k) may be used as an index, never a computed name")
					}
					// Find the matching bracket and refuse writing through an index.
					if is(i+2, "punct", "]") && at(i+3).kind == "punct" && assignmentOps[at(i+3).text] {
						bad(t, "assigning through an index is not allowed")
					}
				}
			}

		case "ident":
			lower := strings.ToLower(t.text)
			if deniedIdent[lower] || deniedIdent[t.text] {
				bad(t, "%q is never allowed", t.text)
				continue
			}
			if strings.Contains(t.text, "$") {
				bad(t, "the Objective-C bridge ($) is never allowed")
				continue
			}
			afterDot := is(i-1, "punct", ".")
			next := at(i + 1)
			switch {
			case afterDot:
				if !allowedMembers[t.text] {
					bad(t, ".%s is not on the list of things a script may use", t.text)
				}
				if next.kind == "punct" && assignmentOps[next.text] && (t.text != "mailbox" || next.text != "=") {
					bad(t, "assigning to .%s is not allowed; the only property a script may set is a message's mailbox", t.text)
				}
				switch t.text {
				case "push":
					// Only: <account>.mailboxes.push(Mail.Mailbox({...}))
					ok := is(i-2, "ident", "mailboxes") && is(i-3, "punct", ".") &&
						is(i+1, "punct", "(") && is(i+2, "ident", "Mail") && is(i+3, "punct", ".") && is(i+4, "ident", "Mailbox") && is(i+5, "punct", "(")
					if !ok {
						bad(t, ".push is only allowed as <account>.mailboxes.push(Mail.Mailbox({...}))")
					}
				case "Mailbox":
					if !is(i-2, "ident", "Mail") || !is(i-4, "ident", "push") {
						bad(t, "Mail.Mailbox is only allowed inside <account>.mailboxes.push(...)")
					}
				case "move":
					if !is(i-2, "ident", "Mail") || !is(i+1, "punct", "(") {
						bad(t, ".move is only allowed as Mail.move(message, {to: mailbox})")
					}
				case "messages":
					// Never list or filter a mailbox: only look one message up by its number.
					if !is(i+1, "punct", ".") || !is(i+2, "ident", "byId") {
						bad(t, ".messages must be followed by .byId(...)")
					}
				case "mailboxes":
					if !is(i+1, "punct", ".") || (!is(i+2, "ident", "byName") && !is(i+2, "ident", "push")) {
						bad(t, ".mailboxes must be followed by .byName(...) or .push(...)")
					}
				}
			case next.kind == "punct" && next.text == ":" && (is(i-1, "punct", "{") || is(i-1, "punct", ",")):
				if !allowedKeys[t.text] {
					bad(t, "the object key %q is not on the list of keys a script may use", t.text)
				}
			default:
				if !allowedKeywords[t.text] && !allowedGlobals[t.text] && !declared[t.text] {
					bad(t, "%q is not a name this script declared or is allowed to use", t.text)
				}
				switch t.text {
				case "Application":
					if !is(i+1, "punct", "(") || !is(i+2, "string", "Mail") || !is(i+3, "punct", ")") {
						bad(t, "the only application a script may talk to is Application('Mail')")
					}
				case "Mail":
					switch {
					case next.kind == "punct" && next.text == ".":
						if !allowedMailVerbs[at(i+2).text] {
							bad(t, "Mail.%s is not on the list of things a script may ask Mail", at(i+2).text)
						}
					case next.kind == "punct" && (next.text == "," || next.text == ")"):
						// passed to, or received by, one of the script's own functions
					case next.kind == "punct" && next.text == "=" && is(i-1, "ident", "var"):
						if !is(i+2, "ident", "Application") {
							bad(t, "Mail must be Application('Mail')")
						}
					default:
						bad(t, "Mail may only be used as Mail.<something> or passed to a function")
					}
				}
			}
		}
	}
	return problems
}

// TestNeverSends is the guard AGENTS.md names: every script sully can run against Mail may only read,
// create a mailbox, or move a message.
func TestNeverSends(t *testing.T) {
	names := scripts.Names()
	want := []string{scripts.Accounts, scripts.Body, scripts.EnsureMailbox, scripts.Move, scripts.Ping}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("embedded scripts are %v, want exactly %v: a new script must be added here on purpose", names, want)
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			for _, problem := range checkScript(name, scripts.MustSource(name)) {
				t.Errorf("%s.js: %s", name, problem)
			}
		})
	}

	// Which scripts may change anything: only these two, and each only in its one way.
	changes := map[string]string{scripts.EnsureMailbox: ".mailboxes.push(", scripts.Move: "Mail.move("}
	for _, name := range names {
		src := stripComments(scripts.MustSource(name))
		compact := strings.Join(strings.Fields(src), "")
		for _, marker := range []string{".push(", "Mail.move(", ".mailbox="} {
			allowed := changes[name] != "" && (strings.Contains(changes[name], marker) || name == scripts.Move && marker == ".mailbox=")
			if strings.Contains(compact, marker) && !allowed {
				t.Errorf("%s.js is a read-only script but contains %q", name, marker)
			}
		}
	}
}

func stripComments(src string) string {
	var out []string
	for _, line := range strings.Split(src, "\n") {
		if i := strings.Index(line, "//"); i >= 0 {
			line = line[:i]
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// TestNeverSendsCatchesBadScripts proves the checker is not a rubber stamp: each of these scripts
// must be refused, for the reason given.
func TestNeverSendsCatchesBadScripts(t *testing.T) {
	const head = "// sully-script: bad\nfunction run(argv) {\n  var Mail = Application('Mail');\n  var req = JSON.parse(argv[0]);\n  var acct = Mail.accounts.byId(String(req.accountId));\n  var box = acct.mailboxes.byName('INBOX');\n  var m = box.messages.byId(1);\n"
	const tail = "\n  return JSON.stringify({ ok: true, data: null, error: null });\n}\n"

	good := head + "  var x = m.exists();" + tail
	if problems := checkScript("bad", good); len(problems) > 0 {
		t.Fatalf("the harmless baseline script was refused: %v", problems)
	}

	cases := []struct {
		name string
		body string // goes between head and tail
		want string // must appear in one of the problems
	}{
		{"send", "  m.send();", `"send" is never allowed`},
		{"send on a new message", "  var o = Mail.OutgoingMessage({ subject: 'x' });", `"OutgoingMessage" is never allowed`},
		{"push onto outgoing messages", "  Mail.outgoingMessages.push(m);", `"outgoingMessages" is never allowed`},
		{"push onto something else", "  acct.messages.push(m);", ".push is only allowed as"},
		{"push a non-mailbox", "  acct.mailboxes.push(m);", ".push is only allowed as"},
		{"delete verb", "  Mail.delete(m);", `"delete" is never allowed`},
		{"delete keyword", "  delete m.name;", `"delete" is never allowed`},
		{"reply", "  m.reply({ openingWindow: false });", `"reply" is never allowed`},
		{"forward", "  m.forward();", `"forward" is never allowed`},
		{"redirect", "  m.redirect();", `"redirect" is never allowed`},
		{"bounce", "  m.bounce();", `"bounce" is never allowed`},
		{"duplicate", "  Mail.duplicate(m, { to: box });", `"duplicate" is never allowed`},
		{"mark read", "  m.readStatus = true;", `"readStatus" is never allowed`},
		{"read the read flag", "  var r = m.readStatus();", `"readStatus" is never allowed`},
		{"flag", "  m.flaggedStatus = true;", `"flaggedStatus" is never allowed`},
		{"flag colour", "  m.flagIndex = 2;", `"flagIndex" is never allowed`},
		{"junk", "  m.junkMailStatus = true;", `"junkMailStatus" is never allowed`},
		{"mark deleted", "  m.deletedStatus = true;", `"deletedStatus" is never allowed`},
		{"background colour", "  m.backgroundColor = 'red';", `"backgroundColor" is never allowed`},
		{"rename a mailbox", "  box.name = 'Other';", "assigning to .name is not allowed"},
		{"disable an account", "  acct.enabled = false;", "assigning to .enabled is not allowed"},
		{"compound assignment", "  m.mailbox += box;", "assigning to .mailbox is not allowed"},
		{"check for new mail", "  Mail.checkForNewMail();", `"checkForNewMail" is never allowed`},
		{"unknown Mail verb", "  Mail.synchronizeNow();", ".synchronizeNow is not on the list"},
		{"unknown property", "  var s = m.allHeaders();", ".allHeaders is not on the list"},
		{"list a mailbox", "  var all = box.messages();", ".messages must be followed by .byId"},
		{"filter a mailbox", "  var some = box.messages.whose({ id: 1 });", `"whose" is never allowed`},
		{"list mailboxes", "  var boxes = acct.mailboxes();", ".mailboxes must be followed by"},
		{"shell", "  var app = Application.currentApplication(); app.includeStandardAdditions = true; app.doShellScript('date');", `"doShellScript" is never allowed`},
		{"current application", "  var app = Application.currentApplication();", `"currentApplication" is never allowed`},
		{"standard additions", "  Mail.includeStandardAdditions = true;", `"includeStandardAdditions" is never allowed`},
		{"another application", "  var se = Application('System Events');", "the only application a script may talk to"},
		{"application by variable", "  var other = Application(req.path);", "the only application a script may talk to"},
		{"objc import", "  ObjC.import('Foundation');", `"ObjC" is never allowed`},
		{"objc bridge", "  var fm = $.NSFileManager.defaultManager;", "Objective-C bridge"},
		{"eval", "  eval(req.path);", `"eval" is never allowed`},
		{"Function constructor", "  var f = Function('return 1');", `"Function" is never allowed`},
		{"new", "  var d = new Date();", `"new" is not a name`},
		{"computed name from a string", "  m['se' + 'nd']();", "only a number or a loop counter"},
		{"computed name from the request", "  Mail[req.path](m);", "Mail may only be used as"},
		{"computed name on a message", "  m[req.path]();", "only a number or a loop counter"},
		{"write through an index", "  argv[0] = 'x';", "assigning through an index"},
		{"template string", "  var s = `x`;", "template strings are not allowed"},
		{"arrow function", "  var f = (a) => a;", "arrow functions are not allowed"},
		{"ternary", "  var y = m.exists() ? 1 : 2;", "ternaries"},
		{"optional chaining", "  var y = m?.name();", "optional chaining"},
		{"regular expression", "  var y = 'a'.split(/a/);", "regular expressions are not allowed"},
		{"string escape", "  var y = 'se\\x6ed';", "escapes in strings are not allowed"},
		{"forbidden word in a string", "  var y = Mail.make({ new: 'outgoing message' });", `the word "outgoing" may not appear in a string`},
		{"make", "  Mail.make({ ok: 1 });", "Mail.make is not on the list"},
		{"unknown object key", "  var o = { withProperties: 1 };", `the object key "withProperties"`},
		{"unknown global", "  var p = Path('/tmp/x');", `"Path" is not a name`},
		{"alias for Mail", "  var other = Mail; other.accounts();", "Mail may only be used as"},
		{"redefine a global", "  var JSON = m;", `"JSON" may not be redefined`},
		{"open a url", "  Mail.open('x');", `"open" is never allowed`},
		{"quit", "  Mail.quit();", `"quit" is never allowed`},
		{"move not through Mail", "  m.move({ to: box });", ".move is only allowed as Mail.move"},
		{"non-ASCII lookalike", "  m.sеnd();", "only plain ASCII"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			problems := checkScript("bad", head+c.body+tail)
			if len(problems) == 0 {
				t.Fatalf("this script was accepted but must be refused:\n%s", c.body)
			}
			if !strings.Contains(strings.Join(problems, "\n"), c.want) {
				t.Errorf("refused, but not for the expected reason.\nwant a problem containing: %s\ngot:\n  %s", c.want, strings.Join(problems, "\n  "))
			}
		})
	}

	t.Run("wrong first line", func(t *testing.T) {
		if problems := checkScript("move", good); len(problems) == 0 {
			t.Error("a script whose first line names another script was accepted")
		}
	})
	t.Run("no run function", func(t *testing.T) {
		if problems := checkScript("bad", "// sully-script: bad\nvar x = 1;\n"); len(problems) == 0 {
			t.Error("a script with no run function was accepted")
		}
	})
}

// TestScriptsParse runs each script through a JavaScript parser when node happens to be installed.
// Nothing else in the test suite executes the scripts themselves (the stand-in for osascript is
// written in Go), so this is the only check that they are valid JavaScript at all.
func TestScriptsParse(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed; skipping the JavaScript syntax check")
	}
	dir := t.TempDir()
	for _, name := range scripts.Names() {
		path := filepath.Join(dir, name+".js")
		if err := os.WriteFile(path, []byte(scripts.MustSource(name)), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(node, "--check", path).CombinedOutput(); err != nil {
			t.Errorf("%s.js is not valid JavaScript: %v\n%s", name, err, out)
		}
	}
}

func TestScriptEnvelopeShape(t *testing.T) {
	// Every script must build its answer with the same two helpers, so the envelope never varies.
	for _, name := range scripts.Names() {
		src := scripts.MustSource(name)
		for _, want := range []string{
			"return JSON.stringify({ ok: true, data: data, error: null });",
			"return JSON.stringify({ ok: false, data: null, error: { code: String(code), message: String(message) } });",
			"function run(argv) {",
		} {
			if !strings.Contains(src, want) {
				t.Errorf("%s.js: missing %q", name, want)
			}
		}
	}
}
