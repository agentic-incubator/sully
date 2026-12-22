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
	notListed = []string{"trash", "junk", "drafts", "templates", "outbox"}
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

// IsMonthPath reports whether a folder path looks like a month folder, such as the ones sully 0.1
// filed into: a usable path with a four-digit year in it ("2026/12", "2026/12 Dec", "Filed/2026-12").
// Every value file.folders could have in sully 0.1's settings produced such a path.
func IsMonthPath(path string) bool {
	_, ok := Levels(path)
	return ok && yearPattern.MatchString(path)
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

// Check is the host's look at a request before it goes to Thunderbird. It refuses any request
// that is not one of the six reads; the add-on checks again.
func Check(op string, args json.RawMessage) *Error {
	if !KnownOp(op) {
		return &Error{Code: CodeUnknownOp, Message: "sully does not know this request, so it refused it."}
	}
	if trimmed := strings.TrimSpace(string(args)); trimmed != "" && trimmed != "null" && !strings.HasPrefix(trimmed, "{") {
		return bad("The request's details are not in the form sully expects.")
	}
	return nil
}
