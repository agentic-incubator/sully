// Package fakemail is a made-up Mail that sully's scripts can be "run" against in tests.
//
// It does not run JavaScript. It recognises which of sully's embedded scripts it was handed (by the
// "// sully-script: name" first line, and only if the text is exactly the embedded script), then
// does in Go what that script would ask Mail to do, against a small State. The command
// tools/fakeosascript wraps it as a stand-in for the osascript program.
//
// It is a test tool only: it never touches Mail, and it can do nothing but what sully's scripts do.
package fakemail

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
)

// State is the whole made-up Mail.
type State struct {
	Running   bool      `json:"running"`
	Version   string    `json:"version"`
	Accounts  []Account `json:"accounts"`
	Mailboxes []Mailbox `json:"mailboxes"`
	Messages  []Message `json:"messages"`
	// FailMove makes moving a message fail with a code, keyed by message number: {"42": "-10000"}.
	FailMove map[string]string `json:"fail_move,omitempty"`
	// Calls records every script run, in order.
	Calls []Call `json:"calls,omitempty"`

	// Index is the made-up Envelope Index of this Mail. When it is set, a folder Mail creates and a
	// move Mail makes are written into it, as Mail's own sync does: sully reads only the index, and
	// checks there that a move really happened.
	Index string `json:"index,omitempty"`
	// Habits says, per account id, how the account's server treats a move: HabitRenumber or
	// HabitKeepsSource. An account with none keeps the message's number, and a Gmail message has its
	// folder label swapped.
	Habits map[string]string `json:"habits,omitempty"`
	// HoldSync keeps moves out of the index until SyncIndex is called, as when Mail is slow to sync.
	HoldSync bool `json:"hold_sync,omitempty"`
	// Pending holds the moves made while HoldSync was on.
	Pending []PendingMove `json:"pending,omitempty"`
	// Wrote lists every file the made-up Mail itself has changed (the index, moved message files), so
	// a test that checks sully never writes Mail's files can leave Mail's own writes out.
	Wrote []string `json:"wrote,omitempty"`

	// new_mailbox (Mail's New Mailbox menu, for Exchange accounts). By default it makes the one level
	// asked for. MenuFail makes it answer with this code before it clicks anything
	// ("NEEDS_ACCESSIBILITY", "WRONG_PLACE" ...). MenuMakesNothing makes the click change nothing, and
	// MenuAlsoMakes makes it create this other folder path in the same account as well.
	MenuFail         string `json:"menu_fail,omitempty"`
	MenuMakesNothing bool   `json:"menu_makes_nothing,omitempty"`
	MenuAlsoMakes    string `json:"menu_also_makes,omitempty"`

	// The archive pass (archive and archive_check, which need Index). By default a click on Archive
	// takes the message's Inbox label off and keeps the rest, as Mail does for Gmail.
	//
	// ArchiveFail makes archive answer with this code before it clicks anything ("NEEDS_ACCESSIBILITY",
	// "NEEDS_AUTOMATION", "ARCHIVE_DISABLED", "WRONG_WINDOW" ...). ArchiveBatchFail does the same for
	// archive_batch ("NO_VIEWER", "SELECTION_MISMATCH", ...). ArchiveCheckFail does the same for
	// archive_check, and ArchiveNoMenu makes archive_check find no Archive menu item.
	ArchiveFail      string `json:"archive_fail,omitempty"`
	ArchiveBatchFail string `json:"archive_batch_fail,omitempty"`
	ArchiveCheckFail string `json:"archive_check_fail,omitempty"`
	ArchiveNoMenu    bool   `json:"archive_no_menu,omitempty"`
	// ArchiveDoesNothing makes the click change nothing at all.
	ArchiveDoesNothing bool `json:"archive_does_nothing,omitempty"`
	// ArchiveDropsLabels makes the click take every label off, not only the Inbox one.
	ArchiveDropsLabels bool `json:"archive_drops_labels,omitempty"`
	// ArchiveAlsoTakes makes the click take this other message (by Message-ID, in any account) out
	// of its Inbox as well, as was once seen on a real Mac.
	ArchiveAlsoTakes string `json:"archive_also_takes,omitempty"`
}

// Account is one made-up account.
type Account struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Emails []string `json:"emails"`
	Type   string   `json:"type"`
	Server string   `json:"server"`
}

// Mailbox is one folder of an account. Path uses "/" between levels.
type Mailbox struct {
	Account string `json:"account"`
	Path    string `json:"path"`
}

// Message is one message as scripting sees it: a number, the folder it shows in, and its text.
type Message struct {
	ID      int64  `json:"id"`
	Account string `json:"account"`
	Mailbox string `json:"mailbox"`
	Content string `json:"content"`
}

// Call is one script run: which script, and the JSON argument it was given.
type Call struct {
	Script string          `json:"script"`
	Arg    json.RawMessage `json:"arg"`
}

// Load reads a State from a JSON file.
func Load(path string) (*State, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var s State
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("fakemail: bad state file: %w", err)
	}
	return &s, nil
}

// Save writes the State to a JSON file.
func (s *State) Save(path string) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

// HasMailbox reports whether the account has a folder at path.
func (s *State) HasMailbox(account, path string) bool {
	for _, mb := range s.Mailboxes {
		if mb.Account == account && mb.Path == path {
			return true
		}
	}
	return false
}

// Where returns the folder a message shows in, or "" when there is no such message.
func (s *State) Where(id int64) string {
	for _, m := range s.Messages {
		if m.ID == id {
			return m.Mailbox
		}
	}
	return ""
}

// CallsOf returns the recorded runs of one script.
func (s *State) CallsOf(script string) []Call {
	var out []Call
	for _, c := range s.Calls {
		if c.Script == script {
			out = append(out, c)
		}
	}
	return out
}

func (s *State) hasAccount(id string) bool {
	for _, a := range s.Accounts {
		if a.ID == id {
			return true
		}
	}
	return false
}

type envelope struct {
	OK    bool    `json:"ok"`
	Data  any     `json:"data"`
	Error *failed `json:"error"`
}

type failed struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func done(data any) (string, error) {
	out, err := json.Marshal(envelope{OK: true, Data: data})
	return string(out), err
}

func fail(code, message string) (string, error) {
	out, err := json.Marshal(envelope{Error: &failed{Code: code, Message: message}})
	return string(out), err
}

// Run plays one script against the State and returns what the script would print. It returns an
// error (as osascript would fail) when the text is not exactly one of sully's embedded scripts or
// the argument is not JSON.
func Run(s *State, source, argJSON string) (string, error) {
	name := scripts.NameOf(source)
	embedded, err := scripts.Source(name)
	if name == "" || err != nil {
		return "", fmt.Errorf("fakemail: not one of sully's scripts (no %q line)", strings.TrimSpace(scripts.MarkerPrefix))
	}
	if source != embedded {
		return "", fmt.Errorf("fakemail: the %q script is not the one embedded in sully", name)
	}
	if !json.Valid([]byte(argJSON)) {
		return "", fmt.Errorf("fakemail: the argument is not JSON")
	}
	s.Calls = append(s.Calls, Call{Script: name, Arg: json.RawMessage(argJSON)})

	switch name {
	case scripts.Ping:
		if !s.Running {
			return done(map[string]any{"running": false, "scriptable": false, "version": ""})
		}
		return done(map[string]any{"running": true, "scriptable": true, "version": s.Version})
	case scripts.Accounts:
		if !s.Running {
			return fail("MAIL_NOT_RUNNING", "Mail is closed.")
		}
		accounts := s.Accounts
		if accounts == nil {
			accounts = []Account{}
		}
		return done(map[string]any{"accounts": accounts})
	case scripts.EnsureMailbox:
		return s.ensureMailbox(argJSON)
	case scripts.Move:
		return s.move(argJSON)
	case scripts.Body:
		return s.body(argJSON)
	case scripts.NewMailbox:
		return s.newMailbox(argJSON)
	case scripts.Archive:
		return s.archive(argJSON)
	case scripts.ArchiveBatch:
		return s.archiveBatch(argJSON)
	case scripts.ArchiveCheck:
		if !s.Running {
			return fail("MAIL_NOT_RUNNING", "Mail is closed.")
		}
		if s.ArchiveCheckFail != "" {
			return fail(s.ArchiveCheckFail, "made-up failure")
		}
		return done(map[string]any{"archiveItem": !s.ArchiveNoMenu})
	}
	return "", fmt.Errorf("fakemail: no behaviour written for the %q script", name)
}

func (s *State) ensureMailbox(argJSON string) (string, error) {
	var req struct {
		AccountID string `json:"accountId"`
		Path      string `json:"path"`
	}
	if err := json.Unmarshal([]byte(argJSON), &req); err != nil {
		return fail("SCRIPT_ERROR", err.Error())
	}
	parts := strings.Split(req.Path, "/")
	for _, p := range parts {
		if p == "" {
			return fail("BAD_REQUEST", "The folder path has an empty level.")
		}
	}
	if !s.Running {
		return fail("MAIL_NOT_RUNNING", "Mail is closed.")
	}
	if !s.hasAccount(req.AccountID) {
		return fail("ACCOUNT_MISSING", "Mail has no account with that id.")
	}
	created := []string{}
	for i := 1; i <= len(parts); i++ {
		path := strings.Join(parts[:i], "/")
		if s.HasMailbox(req.AccountID, path) {
			continue
		}
		s.Mailboxes = append(s.Mailboxes, Mailbox{Account: req.AccountID, Path: path})
		created = append(created, path)
		if err := s.addFolder(req.AccountID, path); err != nil {
			return "", err
		}
	}
	return done(map[string]any{"accountId": req.AccountID, "path": req.Path, "created": created})
}

func (s *State) newMailbox(argJSON string) (string, error) {
	var req struct {
		AccountID    string   `json:"accountId"`
		ParentLevels []string `json:"parentLevels"`
		ParentPaths  []string `json:"parentPaths"`
		Leaf         string   `json:"leaf"`
		MenuItem     string   `json:"menuItem"`
		OpenQuote    string   `json:"openQuote"`
		CloseQuote   string   `json:"closeQuote"`
	}
	if err := json.Unmarshal([]byte(argJSON), &req); err != nil {
		return fail("BAD_REQUEST", "The request was not understood.")
	}
	if req.Leaf == "" || strings.Contains(req.Leaf, "/") {
		return fail("BAD_REQUEST", "The folder name must be one level, with no slash.")
	}
	if req.OpenQuote == "" || req.CloseQuote == "" {
		return fail("BAD_REQUEST", "The quote marks were not given.")
	}
	if !strings.HasPrefix(req.MenuItem, "New Mailbox") {
		return fail("BAD_REQUEST", "The only menu item allowed here is New Mailbox.")
	}
	if len(req.ParentLevels) != len(req.ParentPaths) {
		return fail("BAD_REQUEST", "The parent folder's levels and paths differ.")
	}
	if !s.Running {
		return fail("MAIL_NOT_RUNNING", "Mail is closed.")
	}
	if !s.hasAccount(req.AccountID) {
		return fail("-1728", "Mail can't get that account.")
	}
	parent := strings.Join(req.ParentLevels, "/")
	if parent != "" && !s.HasMailbox(req.AccountID, parent) {
		return fail("MAILBOX_MISSING", "Mail has no folder at the place the new one should go.")
	}
	path := req.Leaf
	if parent != "" {
		path = parent + "/" + req.Leaf
	}
	if s.HasMailbox(req.AccountID, path) {
		return done(map[string]any{"clicked": false, "existed": true})
	}
	if s.MenuFail != "" {
		return fail(s.MenuFail, "made-up failure")
	}
	if !s.MenuMakesNothing {
		if err := s.makeFolder(req.AccountID, path); err != nil {
			return "", err
		}
	}
	if s.MenuAlsoMakes != "" && !s.HasMailbox(req.AccountID, s.MenuAlsoMakes) {
		if err := s.makeFolder(req.AccountID, s.MenuAlsoMakes); err != nil {
			return "", err
		}
	}
	return done(map[string]any{"clicked": true, "existed": false})
}

func (s *State) makeFolder(account, path string) error {
	s.Mailboxes = append(s.Mailboxes, Mailbox{Account: account, Path: path})
	return s.addFolder(account, path)
}

type moveResult struct {
	ID      int64  `json:"id"`
	OK      bool   `json:"ok"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (s *State) move(argJSON string) (string, error) {
	var req struct {
		AccountID   string  `json:"accountId"`
		Source      string  `json:"source"`
		Destination string  `json:"destination"`
		IDs         []int64 `json:"ids"`
	}
	if err := json.Unmarshal([]byte(argJSON), &req); err != nil {
		return fail("SCRIPT_ERROR", err.Error())
	}
	if !s.Running {
		return fail("MAIL_NOT_RUNNING", "Mail is closed.")
	}
	if !s.hasAccount(req.AccountID) {
		return fail("ACCOUNT_MISSING", "Mail has no account with that id.")
	}
	if !s.HasMailbox(req.AccountID, req.Source) {
		return fail("MAILBOX_MISSING", "Mail has no folder at the place the messages should come from.")
	}
	if !s.HasMailbox(req.AccountID, req.Destination) {
		return fail("MAILBOX_MISSING", "Mail has no folder at the place the messages should go to.")
	}
	results := make([]moveResult, 0, len(req.IDs))
	stopped := false
	for _, id := range req.IDs {
		if stopped {
			results = append(results, moveResult{ID: id, Code: "TIMEOUT", Message: "Not tried: Mail took too long."})
			continue
		}
		if code := s.FailMove[strconv.FormatInt(id, 10)]; code != "" {
			results = append(results, moveResult{ID: id, Code: code, Message: "made-up failure"})
			stopped = code == "-1712"
			continue
		}
		moved := false
		for i := range s.Messages {
			m := &s.Messages[i]
			if m.ID == id && m.Account == req.AccountID && m.Mailbox == req.Source {
				if s.Habits[req.AccountID] != HabitKeepsSource {
					m.Mailbox = req.Destination
				}
				moved = true
				break
			}
		}
		if !moved {
			results = append(results, moveResult{ID: id, Code: "NOT_FOUND", Message: "The message is not in that folder."})
			continue
		}
		if err := s.afterMove(PendingMove{ID: id, Account: req.AccountID, Source: req.Source, Destination: req.Destination}); err != nil {
			return "", err
		}
		results = append(results, moveResult{ID: id, OK: true})
	}
	return done(map[string]any{"results": results})
}

func (s *State) body(argJSON string) (string, error) {
	var req struct {
		AccountID string `json:"accountId"`
		Mailbox   string `json:"mailbox"`
		ID        int64  `json:"id"`
		MaxChars  int    `json:"maxChars"`
	}
	if err := json.Unmarshal([]byte(argJSON), &req); err != nil {
		return fail("SCRIPT_ERROR", err.Error())
	}
	if !s.Running {
		return fail("MAIL_NOT_RUNNING", "Mail is closed.")
	}
	if !s.hasAccount(req.AccountID) {
		return fail("ACCOUNT_MISSING", "Mail has no account with that id.")
	}
	if !s.HasMailbox(req.AccountID, req.Mailbox) {
		return fail("MAILBOX_MISSING", "Mail has no folder with that name.")
	}
	for _, m := range s.Messages {
		if m.ID != req.ID || m.Account != req.AccountID || m.Mailbox != req.Mailbox {
			continue
		}
		text, truncated := m.Content, false
		if runes := []rune(text); req.MaxChars > 0 && len(runes) > req.MaxChars {
			text, truncated = string(runes[:req.MaxChars]), true
		}
		return done(map[string]any{"id": m.ID, "content": text, "truncated": truncated})
	}
	return fail("NOT_FOUND", "The message is not in that folder.")
}
