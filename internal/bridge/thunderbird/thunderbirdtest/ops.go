package thunderbirdtest

import (
	"encoding/json"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/agentic-incubator/sully/internal/bridge/thunderbird/wire"
)

// This file is the add-on's six answers, written a second time in Go. It follows
// bridges/thunderbird/core.js step by step, including the order in which a request is checked, so
// that the two give the same answers to the recorded conversation.

const (
	replyBudget  = 700000
	bodyBudget   = 300000
	maxSnapshots = 3
)

// The header lines the add-on hands over, in its order (EXTRA_HEADERS in rules.js).
var extraHeaders = []string{"list-id", "list-unsubscribe", "list-unsubscribe-post", "in-reply-to", "references", "precedence", "auto-submitted", "reply-to", "sender"}

func jsLen(s string) int { return len(utf16.Encode([]rune(s))) }

func needText(args map[string]any, key, name string, limit int) (string, error) {
	s, ok := args[key].(string)
	if !ok || s == "" || jsLen(s) > limit {
		return "", fail(wire.CodeBadRequest, "The request is missing "+name+".")
	}
	return s, nil
}

func needPath(args map[string]any, key string) (string, error) {
	s, _ := args[key].(string)
	if _, ok := wire.Levels(s); !ok {
		return "", fail(wire.CodeBadRequest, "The request has no usable folder name in "+key+".")
	}
	return s, nil
}

func wholeNumber(v any, fallback int64) int64 {
	f, ok := v.(float64)
	if !ok || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
		return fallback
	}
	return int64(math.Floor(f))
}

func (a *FakeAddon) account(id string) *fakeAccount {
	for i := range a.accounts {
		if a.accounts[i].ID == id {
			return &a.accounts[i]
		}
	}
	return nil
}

func (a *FakeAddon) requireAccount(id string) error {
	if a.account(id) == nil {
		return fail(wire.CodeNotFound, "That account is not in Thunderbird any more.")
	}
	return nil
}

// findFolder finds a real folder (not a saved search) by its exact path.
func (a *FakeAddon) findFolder(account, path string) *fakeFolder {
	for i := range a.folders {
		if f := &a.folders[i]; f.Account == account && f.Path == path && !f.Virtual {
			return f
		}
	}
	return nil
}

func wireFolder(f *fakeFolder) wire.Folder {
	return wire.Folder{Path: f.Path, Name: f.Name, Special: append([]string{}, f.Special...)}
}

func parentOf(path string) string {
	if cut := strings.LastIndex(path, "/"); cut >= 0 {
		return path[:cut]
	}
	return ""
}

// children lists the folders directly inside parent ("" is the account itself).
func (a *FakeAddon) children(account, parent string) []*fakeFolder {
	var out []*fakeFolder
	for i := range a.folders {
		if f := &a.folders[i]; f.Account == account && parentOf(f.Path) == parent {
			out = append(out, f)
		}
	}
	return out
}

func (a *FakeAddon) in(account, path string) []*stored {
	var out []*stored
	for _, m := range a.messages {
		if m.Account == account && m.path == path {
			out = append(out, m)
		}
	}
	return out
}

func (a *FakeAddon) byLive(live int) *stored {
	for _, m := range a.messages {
		if m.live == live {
			return m
		}
	}
	return nil
}

func nonNil(list []string) []string { return append([]string{}, list...) }

func slim(m *stored) wire.Message {
	return wire.Message{
		ID: m.ID, Date: m.Date.UnixMilli(), Author: m.Author, To: nonNil(m.To), Cc: nonNil(m.Cc), Bcc: []string{},
		Subject: m.Subject, Read: m.Read, Flagged: m.Flagged, Size: m.Size, Path: m.path,
	}
}

func (a *FakeAddon) opAccounts() any {
	out := []wire.Account{}
	for _, acct := range a.accounts {
		top := []string{}
		for _, f := range a.children(acct.ID, "") {
			top = append(top, f.Path)
		}
		out = append(out, wire.Account{ID: acct.ID, Name: acct.Name, Type: acct.Type, Emails: nonNil(acct.Emails), Top: top})
	}
	return wire.AccountsResult{Accounts: out}
}

func (a *FakeAddon) opFolders(args map[string]any) (any, error) {
	account, err := needText(args, "account", "account", wire.MaxAccount)
	if err != nil {
		return nil, err
	}
	if err := a.requireAccount(account); err != nil {
		return nil, err
	}
	out := []wire.Folder{}
	for i := range a.folders {
		if f := &a.folders[i]; f.Account == account && !f.Virtual {
			out = append(out, wireFolder(f))
		}
	}
	return wire.FoldersResult{Folders: out}, nil
}

// collect lists one folder, or a whole account with each message once in its best folder.
func (a *FakeAddon) collect(account, path string, since int64) ([]item, error) {
	if err := a.requireAccount(account); err != nil {
		return nil, err
	}
	var wanted []*fakeFolder
	if path == "" {
		for i := range a.folders {
			if f := &a.folders[i]; f.Account == account && !f.Virtual && wire.Listable(f.Special) {
				wanted = append(wanted, f)
			}
		}
	} else {
		f := a.findFolder(account, path)
		if f == nil {
			return nil, fail(wire.CodeNotFound, "That folder is not in Thunderbird any more.")
		}
		wanted = []*fakeFolder{f}
	}
	best := map[string]item{}
	var order []string
	for _, f := range wanted {
		rank := wire.Priority(f.Special, f.Path)
		for _, m := range a.in(account, f.Path) {
			// Thunderbird compares dates by the second.
			if since > 0 && m.Date.Unix() < since/1000 {
				continue
			}
			if m.ID == "" || jsLen(m.ID) > wire.MaxID {
				continue
			}
			seen, ok := best[m.ID]
			if !ok {
				order = append(order, m.ID)
			}
			if !ok || rank < seen.rank {
				best[m.ID] = item{id: m.ID, date: m.Date.UnixMilli(), live: m.live, path: f.Path, rank: rank}
			}
		}
	}
	items := make([]item, 0, len(order))
	for _, id := range order {
		items = append(items, best[id])
	}
	sort.SliceStable(items, func(i, j int) bool { return before(items[i].date, items[i].id, items[j].date, items[j].id) })
	return items, nil
}

func before(dateA int64, idA string, dateB int64, idB string) bool {
	if dateA != dateB {
		return dateA < dateB
	}
	return idA < idB
}

func (a *FakeAddon) opList(args map[string]any) (any, error) {
	account, err := needText(args, "account", "account", wire.MaxAccount)
	if err != nil {
		return nil, err
	}
	path := ""
	if p, present := args["path"]; present && p != nil && p != "" {
		if path, err = needPath(args, "path"); err != nil {
			return nil, err
		}
	}
	since := wholeNumber(args["since"], 0)
	limit := min(max(wholeNumber(args["limit"], wire.DefaultLimit), 1), wire.MaxLimit)
	var after *wire.Position
	if given, ok := args["after"].(map[string]any); ok {
		id, _ := given["id"].(string)
		after = &wire.Position{Date: wholeNumber(given["date"], 0), ID: id}
	}
	key := account + "\x00" + path + "\x00" + strconv.FormatInt(since, 10)
	token, _ := args["snap"].(string)
	var snap *snapshot
	for _, s := range a.snapshots {
		if s.token == token && s.key == key {
			snap = s
		}
	}
	if snap == nil {
		items, err := a.collect(account, path, since)
		if err != nil {
			return nil, err
		}
		a.counter++
		snap = &snapshot{token: strconv.FormatInt(time.Now().UnixMilli(), 10) + "-" + strconv.Itoa(a.counter), key: key, items: items}
		if len(a.snapshots) >= maxSnapshots {
			a.snapshots = a.snapshots[len(a.snapshots)-maxSnapshots+1:]
		}
		a.snapshots = append(a.snapshots, snap)
	}
	var rest []item
	for _, it := range snap.items {
		if after == nil || before(after.Date, after.ID, it.date, it.id) {
			rest = append(rest, it)
		}
	}
	messages := []wire.Message{}
	size, used := 0, 0
	var last item
	for _, it := range rest {
		if int64(len(messages)) >= limit {
			break
		}
		if m := a.byLive(it.live); m != nil && m.path == it.path && m.ID == it.id {
			message := slim(m)
			raw, _ := json.Marshal(message)
			if len(messages) > 0 && size+len(raw) > replyBudget {
				break
			}
			size += len(raw)
			messages = append(messages, message)
		}
		last = it
		used++
	}
	if used >= len(rest) {
		a.snapshots = slices.DeleteFunc(a.snapshots, func(s *snapshot) bool { return s == snap })
		return wire.ListResult{Messages: messages}, nil
	}
	return wire.ListResult{Messages: messages, Next: &wire.Next{Date: last.date, ID: last.id, Snap: snap.token}}, nil
}

// resolve finds one message by account, folder path and Message-ID.
func (a *FakeAddon) resolve(args map[string]any) (*stored, error) {
	account, err := needText(args, "account", "account", wire.MaxAccount)
	if err != nil {
		return nil, err
	}
	path, err := needPath(args, "path")
	if err != nil {
		return nil, err
	}
	id, err := needText(args, "id", "the message id", wire.MaxID)
	if err != nil {
		return nil, err
	}
	if a.findFolder(account, path) == nil {
		return nil, fail(wire.CodeNotFound, "That folder is not in Thunderbird any more.")
	}
	for _, m := range a.in(account, path) {
		if m.ID == id {
			return m, nil
		}
	}
	return nil, fail(wire.CodeNotFound, "That message is not in this folder in Thunderbird any more.")
}

func notDownloaded(m *stored) bool { return m.Offline != nil && !*m.Offline }

func (a *FakeAddon) opGet(args map[string]any) (any, error) {
	m, err := a.resolve(args)
	if err != nil {
		return nil, err
	}
	if args["headers"] != true {
		return map[string]any{"message": slim(m)}, nil
	}
	if notDownloaded(m) {
		return map[string]any{"message": slim(m), "headers_missing": true}, nil
	}
	lower := map[string][]string{}
	for name, values := range m.Headers {
		lower[strings.ToLower(name)] = values
	}
	picked := map[string][]string{}
	for _, name := range extraHeaders {
		if values := lower[name]; len(values) > 0 {
			picked[name] = values
		}
	}
	return map[string]any{"message": slim(m), "headers": picked}, nil
}

// cutToBudget halves a text until it fits, as the add-on does.
func cutToBudget(s string) (string, bool) {
	cut := false
	for {
		raw, _ := json.Marshal(s)
		if len(raw) <= bodyBudget {
			return s, cut
		}
		units := utf16.Encode([]rune(s))
		s = string(utf16.Decode(units[:len(units)/2]))
		cut = true
	}
}

func (a *FakeAddon) opBody(args map[string]any) (any, error) {
	m, err := a.resolve(args)
	if err != nil {
		return nil, err
	}
	if notDownloaded(m) {
		return nil, fail(wire.CodeBodyNotLocal, "Thunderbird could not read this message. It may not be downloaded yet.")
	}
	plain, cutPlain := cutToBudget(m.Plain)
	html, cutHTML := cutToBudget(m.HTML)
	return wire.BodyResult{Plain: plain, HTML: html, Truncated: cutPlain || cutHTML}, nil
}
