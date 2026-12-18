package addon

import (
	"fmt"
	"sort"
	"strings"
)

// The checker in this file reads the add-on's JavaScript and reports everything that could let it
// do more than read mail details, create a folder and move a message. It works in two directions:
//
//   - a deny-list: words that must never appear (delete, archive, send, fetch, eval, ...), and
//   - an allow-list: Thunderbird may only be reached through "api.<area>.<function>(" written out
//     in full, and every such call must be on a short list.
//
// The allow-list only proves something if a call cannot be hidden from it, so the scripts are held
// to plain JavaScript: no indexing with square brackets (x[name]), no passing "api" around or
// taking it apart, no template text, no regular expressions or division sign, no escapes in
// strings and nothing but plain ASCII outside comments.

type jsToken struct {
	kind string // "ident", "number", "string", "punct"
	text string // for a string: its contents
	line int
}

var jsOperators = []string{
	">>>=", "===", "!==", "...", "**=", "<<=", ">>=", ">>>", "&&=", "||=", "??=",
	"==", "!=", "<=", ">=", "=>", "&&", "||", "++", "--", "+=", "-=", "*=", "%=", "&=", "|=", "^=", "?.", "??", "<<", ">>", "**",
}

// tokenize splits JavaScript into tokens, dropping comments. It reports anything the checker
// refuses to reason about.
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
				return tokens, append(problems, fmt.Sprintf("line %d: a comment never ends", line))
			}
			line += strings.Count(src[i:i+2+end], "\n")
			i += 2 + end + 2
		case c == '/':
			problems = append(problems, fmt.Sprintf("line %d: the division sign and regular expressions are not allowed", line))
			i++
		case c == '`':
			return tokens, append(problems, fmt.Sprintf("line %d: template text (backticks) is not allowed", line))
		case c == '\'' || c == '"':
			j := i + 1
			var sb strings.Builder
			for j < len(src) && src[j] != c {
				if src[j] == '\n' {
					return tokens, append(problems, fmt.Sprintf("line %d: a string never ends", line))
				}
				if src[j] == '\\' {
					// An escape could spell a forbidden word in a way a text check misses.
					problems = append(problems, fmt.Sprintf("line %d: escapes in strings are not allowed", line))
					j++
					if j >= len(src) {
						break
					}
				}
				if src[j] >= 0x80 {
					problems = append(problems, fmt.Sprintf("line %d: only plain ASCII is allowed in strings", line))
				}
				sb.WriteByte(src[j])
				j++
			}
			if j >= len(src) {
				return tokens, append(problems, fmt.Sprintf("line %d: a string never ends", line))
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

// deniedNames must not appear as a name anywhere in the add-on: not as a variable, not as a
// function, not after a dot. Each is something sully must never do, a way to reach the network, or
// a way to run text as code.
var deniedNames = set(
	// changing, sending or removing mail and folders
	"delete", "archive", "update", "copy", "rename", "markAsRead", "markAsUnread", "send", "sendMessage",
	"saveMessage", "sendNow", "sendLater", "saveAsDraft", "saveAsTemplate", "compose", "beginNew", "beginReply",
	"beginForward", "deleteAttachments", "deletePermanently", "tags", "createTag", "getRaw",
	"listAttachments", "getAttachmentFile", "openAttachment",
	// other parts of Thunderbird the add-on has no business in (the allow-list below already
	// refuses them; "identities" is missing here only because an account's own list of addresses
	// has that name)
	"tabs", "windows", "mailTabs", "messageDisplay", "messageDisplayAction", "composeAction",
	"addressBooks", "contacts", "mailingLists", "cloudFile", "storage", "cookies", "webRequest", "downloads",
	"scripting", "management", "permissions", "sendNativeMessage", "openDefaultBrowser", "sessions", "spaces",
	"menus", "commands", "notifications", "alarms", "theme", "userScripts", "declarativeNetRequest",
	// the network
	"fetch", "XMLHttpRequest", "WebSocket", "EventSource", "WebTransport", "RTCPeerConnection", "sendBeacon",
	"navigator", "Worker", "SharedWorker", "importScripts", "Image", "Audio",
	// running text as code, and ways around this check
	"eval", "Function", "constructor", "prototype", "__proto__", "Reflect", "Proxy", "WebAssembly",
	"globalThis", "window", "self", "document", "frames", "browser", "chrome",
	"localStorage", "sessionStorage", "indexedDB", "caches", "require", "process", "setInterval",
	"defineProperty", "getOwnPropertyDescriptor", "call", "apply", "bind", "with", "arguments",
)

// allowedCalls is every Thunderbird function the add-on uses, and the permissions Thunderbird's
// API pages list for it. TestAddonNeverSends fails when the scripts use one that is not here, and
// when one listed here is no longer used.
var allowedCalls = map[string][]string{
	"runtime.connectNative":                  {"nativeMessaging"},
	"runtime.getManifest":                    nil,
	"runtime.getBrowserInfo":                 nil,
	"accounts.list":                          {"accountsRead"},
	"accounts.get":                           {"accountsRead"},
	"folders.query":                          {"accountsRead"},
	"folders.getSubFolders":                  {"accountsRead"},
	"messages.query":                         {"accountsRead", "messagesRead"},
	"messages.continueList":                  {"messagesRead"},
	"messages.get":                           {"messagesRead"},
	"messages.getFull":                       {"messagesRead"},
	"messages.getHeaders":                    {"messagesRead"},
	"messages.onNewMailReceived.addListener": {"accountsRead", "messagesRead"},
	"messages.onMoved.addListener":           {"accountsRead", "messagesRead"},
}

// changingCalls are Thunderbird functions that change mail or folders. Since 0.2.0 the add-on uses
// none of them: TestAddonOnlyReads fails if one comes back into allowedCalls.
var changingCalls = set("folders.create", "folders.rename", "folders.delete", "folders.move", "folders.copy",
	"folders.update", "folders.markAsRead", "messages.move", "messages.copy", "messages.archive",
	"messages.delete", "messages.update", "messages.import", "messages.tags.create", "messages.tags.update")

// backgroundTokens is all background.js may contain, token for token.
var backgroundTokens = strings.Fields(`import { createBridge , defaultEnv } from ./core.js ; createBridge ( messenger , defaultEnv ( ) ) . start ( ) ;`)

// Words after which a "[" starts a list or a pattern rather than indexing something.
var jsKeywords = set("return", "const", "let", "var", "of", "in", "case", "typeof", "else", "yield", "await", "export", "default", "new", "throw", "void", "do")

func set(words ...string) map[string]bool {
	m := make(map[string]bool, len(words))
	for _, w := range words {
		m[w] = true
	}
	return m
}

func (t jsToken) is(kind, text string) bool { return t.kind == kind && t.text == text }

// checkScript returns every problem in one script, and the Thunderbird calls it makes.
func checkScript(file, src string) (problems []string, calls map[string]bool) {
	calls = map[string]bool{}
	tokens, problems := tokenize(src)
	at := func(i int) jsToken {
		if i < 0 || i >= len(tokens) {
			return jsToken{}
		}
		return tokens[i]
	}
	say := func(t jsToken, format string, args ...any) {
		problems = append(problems, fmt.Sprintf("line %d: ", t.line)+fmt.Sprintf(format, args...))
	}

	if file == "background.js" {
		var got []string
		for _, t := range tokens {
			got = append(got, t.text)
		}
		if strings.Join(got, " ") != strings.Join(backgroundTokens, " ") {
			problems = append(problems, "background.js may only start the add-on: import createBridge and defaultEnv from core.js and call createBridge(messenger, defaultEnv()).start()")
		}
	}

	for i, t := range tokens {
		prev := at(i - 1)
		member := prev.is("punct", ".") || prev.is("punct", "?.")
		switch t.kind {
		case "string":
			lower := strings.ToLower(t.text)
			if strings.Contains(lower, "://") || strings.HasPrefix(lower, "http:") || strings.HasPrefix(lower, "https:") ||
				strings.HasPrefix(lower, "ws:") || strings.HasPrefix(lower, "wss:") || strings.HasPrefix(lower, "data:") ||
				strings.HasPrefix(lower, "javascript:") || strings.HasPrefix(lower, "mailto:") {
				say(t, "the add-on must not hold an address (%q)", t.text)
			}
			if deniedNames[t.text] {
				say(t, "the forbidden word %q appears as a string", t.text)
			}
		case "punct":
			if t.text == "[" {
				indexing := prev.kind == "number" || prev.kind == "string" || prev.is("punct", ")") || prev.is("punct", "]") ||
					prev.is("punct", "?.") || (prev.kind == "ident" && !jsKeywords[prev.text])
				if indexing {
					say(t, "indexing with square brackets is not allowed (it can hide a call from this check)")
				}
			}
		case "ident":
			if deniedNames[t.text] {
				say(t, "the forbidden word %q", t.text)
				continue
			}
			switch t.text {
			case "messenger":
				if file != "background.js" || member {
					say(t, "Thunderbird's own object may only be named once, in background.js")
				}
			case "import":
				if member {
					say(t, "the forbidden word %q", t.text)
					continue
				}
				if why := checkImport(tokens, i); why != "" {
					say(t, "%s", why)
				}
			case "api":
				if member {
					say(t, "\"api\" may not be reached through another object")
					continue
				}
				if at(i-1).is("punct", "(") && at(i-2).is("ident", "createBridge") && at(i-3).is("ident", "function") && at(i+1).is("punct", ",") {
					continue // the one place it is handed in
				}
				var chain []string
				j := i + 1
				for at(j).is("punct", ".") && at(j+1).kind == "ident" {
					chain = append(chain, at(j+1).text)
					j += 2
				}
				name := strings.Join(chain, ".")
				switch {
				case len(chain) == 0:
					say(t, "\"api\" may only be used as api.<area>.<function>(...), never passed on, stored or taken apart")
				case allowedCalls[name] == nil && !isAllowedCall(name):
					say(t, "api.%s is not on the list of Thunderbird functions the add-on may use", name)
				case !at(j).is("punct", "(") && !prev.is("ident", "typeof"):
					say(t, "api.%s must be called right there, not stored or passed on", name)
				default:
					calls[name] = true
				}
			}
		}
	}
	return problems, calls
}

func isAllowedCall(name string) bool {
	_, ok := allowedCalls[name]
	return ok
}

// checkImport accepts only: import { names } from "./core.js" or "./rules.js".
func checkImport(tokens []jsToken, i int) string {
	const rule = "only `import { ... } from \"./core.js\"` or \"./rules.js\" is allowed"
	j := i + 1
	if j >= len(tokens) || !tokens[j].is("punct", "{") {
		return rule
	}
	for j++; j < len(tokens) && !tokens[j].is("punct", "}"); j++ {
		if tokens[j].kind != "ident" && !tokens[j].is("punct", ",") {
			return rule
		}
	}
	if j+2 >= len(tokens) || !tokens[j+1].is("ident", "from") || tokens[j+2].kind != "string" {
		return rule
	}
	if from := tokens[j+2].text; from != "./core.js" && from != "./rules.js" {
		return rule
	}
	return ""
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
