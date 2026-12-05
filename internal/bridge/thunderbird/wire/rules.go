package wire

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"
)

// The rules in this file are written a second time in the add-on (bridges/thunderbird/rules.js).
// Both copies are tested against the same table, testdata/thunderbird/guard_cases.json, so they
// cannot drift apart unnoticed. The add-on's copy is the one that decides inside Thunderbird; this
// copy lets sully refuse a bad request before it is ever sent.

// Folder kinds, as Thunderbird names them in "specialUse".
var (
	neverInto         = []string{"trash", "junk", "drafts", "templates", "outbox", "archives"}
	neverUnderRestore = []string{"trash", "junk", "drafts", "templates", "outbox"}
	neverUnderFiling  = []string{"trash", "junk", "drafts", "templates", "outbox", "archives", "sent"}
	restoreInto       = []string{"inbox", "sent"}
	notListed         = []string{"trash", "junk", "drafts", "templates", "outbox"}
)

var yearPattern = regexp.MustCompile(`(19[7-9][0-9]|2[01][0-9][0-9])`)

func hasAny(list, wanted []string) bool {
	return slices.ContainsFunc(list, func(s string) bool { return slices.Contains(wanted, s) })
}

// Levels splits "2026/12" into its levels. ok is false when the path is not a usable folder name:
// empty, too long, too deep, or with an empty, blank, "." or ".." level.
func Levels(path string) (levels []string, ok bool) {
	if path == "" || len(utf16.Encode([]rune(path))) > MaxPath {
		return nil, false
	}
	levels = strings.Split(path, "/")
	if len(levels) > MaxLevels {
		return nil, false
	}
	for _, level := range levels {
		if blank(level) || level == "." || level == ".." {
			return nil, false
		}
	}
	return levels, true
}

// blank reports whether a level is nothing but white space, as JavaScript's trim() sees it (which
// also counts the byte order mark, U+FEFF).
func blank(level string) bool {
	return strings.TrimFunc(level, func(r rune) bool { return unicode.IsSpace(r) || r == 0xFEFF }) == ""
}

// IsMonthPath reports whether a folder path looks like one sully files into: a usable path with a
// four-digit year in it ("2026/12", "2026/12 Dec", "Filed/2026-12"). Every value file.folders may
// have in sully's settings produces such a path.
func IsMonthPath(path string) bool {
	_, ok := Levels(path)
	return ok && yearPattern.MatchString(path)
}

// Destination describes a folder mail might be moved into.
type Destination struct {
	Path    string   // without the leading slash
	Special []string // its special uses
	Above   []string // the special uses of every folder it sits inside
	Root    bool     // the account itself
	Virtual bool     // a saved search, unified or tag folder
}

// DestinationProblem says why mail may not be moved into a folder, or "" when it may.
//
// Filing (restore false) only goes into month folders. Undo (restore true) may also put mail back
// into the Inbox, Sent or an ordinary folder. Neither may ever reach Trash, Junk, Drafts,
// Templates, the Outbox or the Archives.
func DestinationProblem(d Destination, restore bool) string {
	if _, ok := Levels(d.Path); d.Root || !ok {
		return "sully does not move mail into the account itself, only into a folder."
	}
	if d.Virtual {
		return "sully does not move mail into saved searches or unified folders."
	}
	if hasAny(d.Special, neverInto) {
		return "sully never moves mail into Trash, Junk, Drafts, Templates, the Outbox or the Archives."
	}
	under := neverUnderFiling
	if restore {
		under = neverUnderRestore
	}
	if hasAny(d.Above, under) {
		return "sully never moves mail into a folder inside Trash, Junk, Drafts, Templates, the Outbox, the Archives or Sent."
	}
	if restore {
		for _, s := range d.Special {
			if !slices.Contains(restoreInto, s) {
				return "sully only puts mail back into the Inbox, Sent or an ordinary folder."
			}
		}
		return ""
	}
	if len(d.Special) > 0 {
		return "sully files mail into month folders only. Putting mail back into the Inbox or Sent is an undo and must be asked for as one."
	}
	if !IsMonthPath(d.Path) {
		return "sully files mail into month folders only, such as 2026/12."
	}
	return ""
}

// CreationProblem says why a folder may not be created, or "" when it may. sully only creates
// month folders, and never inside a special folder other than the Inbox.
func CreationProblem(path string, above []string) string {
	if !IsMonthPath(path) {
		return "sully only creates month folders, such as 2026/12."
	}
	if hasAny(above, neverUnderFiling) {
		return "sully never creates folders inside Trash, Junk, Drafts, Templates, the Outbox, the Archives or Sent."
	}
	return ""
}

// Listable reports whether sully reads the messages of a folder with these special uses.
func Listable(special []string) bool { return !hasAny(special, notListed) }

// Priority orders the folders one message can be in at once (Gmail shows a message in the Inbox,
// in every label and in All Mail). The lowest number is the folder sully reports: Inbox, Sent, a
// month folder, any other folder, All Mail or Archives.
func Priority(special []string, path string) int {
	switch {
	case slices.Contains(special, "inbox"):
		return 0
	case slices.Contains(special, "sent"):
		return 1
	case slices.Contains(special, "archives"):
		return 4
	case len(special) == 0 && IsMonthPath(path):
		return 2
	}
	return 3
}

func bad(message string) *Error { return &Error{Code: CodeBadRequest, Message: message} }

func checkAccount(account string) *Error {
	if account == "" || len(account) > MaxAccount {
		return bad("The request does not name an account.")
	}
	return nil
}

func checkPath(path, name string) *Error {
	if _, ok := Levels(path); !ok {
		return bad("The request has no usable folder name in " + name + ".")
	}
	return nil
}

// Check is the host's look at a request before it goes to Thunderbird. It refuses any request
// that is not one of the eight, and any "ensure_folder" or "move" whose shape is wrong: a move
// that is not an undo must go into a month folder. The add-on checks again, with what only it can
// see (which folders are Trash, Junk and so on).
func Check(op string, args json.RawMessage) *Error {
	if !KnownOp(op) {
		return &Error{Code: CodeUnknownOp, Message: "sully does not know this request, so it refused it."}
	}
	if trimmed := strings.TrimSpace(string(args)); trimmed != "" && trimmed != "null" && !strings.HasPrefix(trimmed, "{") {
		return bad("The request's details are not in the form sully expects.")
	}
	switch op {
	case OpEnsureFolder:
		var a EnsureFolderArgs
		if err := decodeArgs(args, &a); err != nil {
			return err
		}
		if err := checkAccount(a.Account); err != nil {
			return err
		}
		return checkPath(a.Path, "path")
	case OpMove:
		var a MoveArgs
		if err := decodeArgs(args, &a); err != nil {
			return err
		}
		return checkMove(a)
	}
	return nil
}

func decodeArgs(args json.RawMessage, into any) *Error {
	if len(args) == 0 {
		return bad("The request has no details.")
	}
	if err := json.Unmarshal(args, into); err != nil {
		return bad("The request's details are not in the form sully expects.")
	}
	return nil
}

func checkMove(a MoveArgs) *Error {
	if err := checkAccount(a.Account); err != nil {
		return err
	}
	if err := checkPath(a.From, "from"); err != nil {
		return err
	}
	if err := checkPath(a.To, "to"); err != nil {
		return err
	}
	if len(a.IDs) == 0 || len(a.IDs) > MaxMove {
		return bad("A move needs between 1 and 500 messages.")
	}
	for _, id := range a.IDs {
		if id == "" || len(utf16.Encode([]rune(id))) > MaxID {
			return bad("A move names a message without a usable id.")
		}
	}
	if !a.Restore && !IsMonthPath(a.To) {
		return &Error{Code: CodeRefused, Message: "sully files mail into month folders only, such as 2026/12."}
	}
	return nil
}
