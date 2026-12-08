// Package fake is an in-memory mail client for tests. It behaves like a bridge: it lists made-up
// accounts, folders and messages, creates folders and moves messages, and records every change asked
// of it so a test can assert that nothing else was ever requested.
package fake

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/agentic-incubator/sully/internal/bridge"
)

// Client is a made-up mail client. The zero value is not usable; call New.
type Client struct {
	mu       sync.Mutex
	name     string
	accounts []bridge.Account
	folders  map[string][]bridge.Folder // by account ref
	messages []*entry                   // in arrival order
	bodies   map[string]bridge.Body     // by Message-ID
	seq      int                        // arrival counter, used as the cursor
	nextRef  int
	notify   chan struct{}

	// Calls lists every change asked of the client, in order: "ensure <account> <path>" and, for each
	// message of a move request, "move <account> <message-id> -> <path>".
	Calls []string
	// MoveCalls counts the move requests the client took, one per Move call however many messages it
	// carried. A request refused because the client is Down is not counted, as it is not in Calls.
	MoveCalls int
	// Down makes every Organizer call fail with bridge.ErrClientNotRunning.
	Down bool
	// FailMove makes Move report an error for these Message-IDs.
	FailMove map[string]error
	// Habits makes an account treat a move differently, by account ref. The one habit is
	// HabitKeepsSource. Every other move does what Exchange does on a real Mac: the message gets a
	// new ref, its old ref no longer finds it, and Move reports the new one.
	Habits map[string]string

	// The archive pass (bridge.Archiver). Archive takes a Gmail message out of the Inbox into the
	// folder of its label, and adds "archive <account> <message-id>" to Calls.
	//
	// ArchiveFail makes Archive return an error for these Message-IDs without changing anything;
	// ArchiveAccessErr is what ArchiveAccess returns; ArchiveCalls counts Archive calls that reached
	// the client.
	ArchiveFail      map[string]error
	ArchiveAccessErr error
	ArchiveCalls     int
}

// HabitKeepsSource is Gmail through Apple Mail's scripting on macOS 27: a move only adds the
// destination label, and the message stays in the folder it came from. Move reports that as an
// error that is a bridge.ErrCopiedNotMoved ("labelled ... but still in ..."), as the Apple Mail
// bridge does.
const HabitKeepsSource = "keeps-source"

type entry struct {
	seq int
	msg bridge.Message
}

// New returns an empty client that reports itself as the given client (bridge.ClientAppleMail by default).
func New(client string) *Client {
	if client == "" {
		client = bridge.ClientAppleMail
	}
	return &Client{
		name:     client,
		folders:  map[string][]bridge.Folder{},
		bodies:   map[string]bridge.Body{},
		notify:   make(chan struct{}, 1),
		FailMove: map[string]error{},
	}
}

// AddAccount adds an account with Inbox and Sent folders and returns it.
func (c *Client) AddAccount(ref, provider, email string) bridge.Account {
	c.mu.Lock()
	defer c.mu.Unlock()
	a := bridge.Account{Ref: ref, Client: c.name, Provider: provider, Email: strings.ToLower(email), Name: email}
	c.accounts = append(c.accounts, a)
	sent := "Sent"
	if provider == bridge.ProviderGmail {
		sent = "[Gmail]/Sent Mail"
	}
	c.folders[ref] = []bridge.Folder{
		{AccountRef: ref, Ref: ref + ":INBOX", Path: "INBOX", Role: bridge.RoleInbox},
		{AccountRef: ref, Ref: ref + ":" + sent, Path: sent, Role: bridge.RoleSent},
	}
	return a
}

// Deliver puts a message into the folder at path of its account, as if it had just arrived, and wakes
// anything waiting on NewMail. It fills AccountRef-dependent fields and returns the stored message.
func (c *Client) Deliver(accountRef, path string, m bridge.Message, body string) bridge.Message {
	c.mu.Lock()
	defer c.mu.Unlock()
	f := c.folderLocked(accountRef, path)
	c.seq++
	c.nextRef++
	m.AccountRef = accountRef
	m.FolderRef = f.Ref
	m.Ref = strconv.Itoa(c.nextRef)
	if m.MessageID == "" {
		m.MessageID = fmt.Sprintf("m%d@fake.example", c.nextRef)
	}
	if m.Received.IsZero() {
		m.Received = m.Date
	}
	c.messages = append(c.messages, &entry{seq: c.seq, msg: m})
	c.bodies[m.MessageID] = bridge.Body{Text: body, Links: links(body)}
	select {
	case c.notify <- struct{}{}:
	default:
	}
	return m
}

// MarkRead makes a message read, as when the person opens it. It is not a change sully asked for, so it
// is not recorded in Calls. It reports whether the client has the message.
func (c *Client) MarkRead(messageID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entryLocked(messageID)
	if e == nil {
		return false
	}
	e.msg.Seen = true
	return true
}

// MoveByHand puts a message into the folder at path of its account, as when the person drags it there.
// Like a real move it gives the message a new ref. It is not recorded in Calls and, like a real client,
// does not report the message as new mail. It reports whether the client has the message.
func (c *Client) MoveByHand(messageID, path string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entryLocked(messageID)
	if e == nil {
		return false
	}
	c.nextRef++
	e.msg.FolderRef = c.folderLocked(e.msg.AccountRef, path).Ref
	e.msg.Ref = strconv.Itoa(c.nextRef)
	return true
}

// Remove deletes a message from the client, as when the person deletes it. It is not recorded in
// Calls. It reports whether the client had the message.
func (c *Client) Remove(messageID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, e := range c.messages {
		if e.msg.MessageID == messageID {
			c.messages = append(c.messages[:i], c.messages[i+1:]...)
			delete(c.bodies, messageID)
			return true
		}
	}
	return false
}

func (c *Client) entryLocked(messageID string) *entry {
	for _, e := range c.messages {
		if e.msg.MessageID == messageID {
			return e
		}
	}
	return nil
}

// Where returns the folder path a message is in, or "" when the client does not have it.
func (c *Client) Where(messageID string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, e := range c.messages {
		if e.msg.MessageID == messageID {
			for _, f := range c.folders[e.msg.AccountRef] {
				if f.Ref == e.msg.FolderRef {
					return f.Path
				}
			}
		}
	}
	return ""
}

// FolderPaths returns the folder paths of an account, sorted.
func (c *Client) FolderPaths(accountRef string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, f := range c.folders[accountRef] {
		out = append(out, f.Path)
	}
	sort.Strings(out)
	return out
}

func (c *Client) folderLocked(accountRef, path string) bridge.Folder {
	for _, f := range c.folders[accountRef] {
		if f.Path == path {
			return f
		}
	}
	f := bridge.Folder{AccountRef: accountRef, Ref: accountRef + ":" + path, Path: path, Role: bridge.RoleOther}
	c.folders[accountRef] = append(c.folders[accountRef], f)
	return f
}

// Client implements bridge.Source.
func (c *Client) Client() string { return c.name }

// Accounts implements bridge.Source.
func (c *Client) Accounts(context.Context) ([]bridge.Account, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]bridge.Account(nil), c.accounts...), nil
}

// Folders implements bridge.Source.
func (c *Client) Folders(_ context.Context, accountRef string) ([]bridge.Folder, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	fs, ok := c.folders[accountRef]
	if !ok {
		return nil, bridge.ErrNotFound
	}
	return append([]bridge.Folder(nil), fs...), nil
}

// Messages implements bridge.Source. The cursor is the arrival counter of the last message returned.
func (c *Client) Messages(_ context.Context, q bridge.ListQuery) (bridge.Page, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	after := 0
	if q.Cursor != "" {
		n, err := strconv.Atoi(q.Cursor)
		if err != nil {
			return bridge.Page{}, fmt.Errorf("bad cursor %q", q.Cursor)
		}
		after = n
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 500
	}
	page := bridge.Page{Next: q.Cursor, Done: true}
	for _, e := range c.messages {
		if e.seq <= after || e.msg.AccountRef != q.AccountRef {
			continue
		}
		if q.FolderRef != "" && e.msg.FolderRef != q.FolderRef {
			continue
		}
		if len(page.Messages) == limit {
			page.Done = false
			break
		}
		page.Messages = append(page.Messages, e.msg)
		page.Next = strconv.Itoa(e.seq)
	}
	return page, nil
}

// Body implements bridge.Source.
func (c *Client) Body(_ context.Context, ref bridge.MessageRef, maxChars int) (bridge.Body, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b, ok := c.bodies[ref.MessageID]
	if !ok {
		return bridge.Body{}, bridge.ErrNotFound
	}
	if maxChars > 0 && len(b.Text) > maxChars {
		b.Text = b.Text[:maxChars]
		b.Truncated = true
	}
	return b, nil
}

// ClientLink implements bridge.Source.
func (c *Client) ClientLink(messageID string) string { return "message://%3C" + messageID + "%3E" }

// NewMail implements bridge.Notifier.
func (c *Client) NewMail(context.Context) <-chan struct{} { return c.notify }

// monthFolder is what a folder sully files into looks like: a year, then a level below it ("2026/12",
// "2026/12 Dec", "2026/December").
var monthFolder = regexp.MustCompile(`^\d{4}/.`)

// EnsureFolder implements bridge.Organizer. It creates each missing level, as a real client does. A
// folder it creates is a year_month folder when its path looks like one; a folder that was already
// there keeps its role, so asking for the Inbox (as an unfile does) never re-labels it.
func (c *Client) EnsureFolder(_ context.Context, accountRef, path string) (bridge.Folder, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.Down {
		return bridge.Folder{}, bridge.ErrClientNotRunning
	}
	if _, ok := c.folders[accountRef]; !ok {
		return bridge.Folder{}, bridge.ErrNotFound
	}
	c.Calls = append(c.Calls, "ensure "+accountRef+" "+path)
	existed := false
	for _, f := range c.folders[accountRef] {
		if f.Path == path {
			existed = true
		}
	}
	var f bridge.Folder
	parts := strings.Split(path, "/")
	for i := range parts {
		f = c.folderLocked(accountRef, strings.Join(parts[:i+1], "/"))
	}
	if existed || !monthFolder.MatchString(path) {
		return f, nil
	}
	for i := range c.folders[accountRef] {
		if c.folders[accountRef][i].Path == path {
			c.folders[accountRef][i].Role = bridge.RoleYearMonth
			f = c.folders[accountRef][i]
		}
	}
	return f, nil
}

// Move implements bridge.Organizer.
func (c *Client) Move(_ context.Context, refs []bridge.MessageRef, to bridge.Folder) ([]bridge.MoveResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.Down {
		return nil, bridge.ErrClientNotRunning
	}
	c.MoveCalls++
	out := make([]bridge.MoveResult, 0, len(refs))
	for _, ref := range refs {
		res := bridge.MoveResult{Ref: ref}
		c.Calls = append(c.Calls, "move "+ref.AccountRef+" "+ref.MessageID+" -> "+to.Path)
		if err := c.FailMove[ref.MessageID]; err != nil {
			res.Err = err
			out = append(out, res)
			continue
		}
		e := c.findLocked(ref)
		switch {
		case e == nil:
			res.Err = bridge.ErrNotFound
		case c.Habits[ref.AccountRef] == HabitKeepsSource:
			if !slices.Contains(e.msg.Labels, to.Path) {
				e.msg.Labels = append(e.msg.Labels, to.Path)
				sort.Strings(e.msg.Labels)
			}
			res.Err = fmt.Errorf("%w: labelled %q but still in %s", bridge.ErrCopiedNotMoved, to.Path, c.pathLocked(e.msg.AccountRef, e.msg.FolderRef))
		default:
			c.nextRef++
			e.msg.FolderRef = to.Ref
			e.msg.Ref = strconv.Itoa(c.nextRef)
			res.NewRef = e.msg.Ref
		}
		out = append(out, res)
	}
	return out, nil
}

// findLocked finds the message a ref points at: by its Message-ID when the ref has one (as the Apple
// Mail bridge does; a ref gone stale after a renumbering move still finds it), else by its ref in its
// folder.
func (c *Client) findLocked(ref bridge.MessageRef) *entry {
	if ref.MessageID == "" {
		for _, e := range c.messages {
			if ref.Ref != "" && e.msg.Ref == ref.Ref && e.msg.AccountRef == ref.AccountRef && e.msg.FolderRef == ref.FolderRef {
				return e
			}
		}
	}
	if ref.MessageID == "" {
		return nil
	}
	for _, e := range c.messages {
		if e.msg.MessageID == ref.MessageID && e.msg.AccountRef == ref.AccountRef {
			return e
		}
	}
	return nil
}

// pathLocked names a folder of an account for an error: "the Inbox", or its path in quotes.
func (c *Client) pathLocked(accountRef, folderRef string) string {
	for _, f := range c.folders[accountRef] {
		if f.Ref == folderRef {
			if f.Role == bridge.RoleInbox {
				return "the Inbox"
			}
			return strconv.Quote(f.Path)
		}
	}
	return strconv.Quote(folderRef)
}

func links(body string) []string {
	var out []string
	for _, w := range strings.Fields(body) {
		if strings.HasPrefix(w, "http://") || strings.HasPrefix(w, "https://") {
			out = append(out, strings.TrimRight(w, ".,;)>\"'"))
		}
	}
	return out
}

// gmailEntryLocked finds a message of a Gmail account for the archive pass.
func (c *Client) gmailEntryLocked(ref bridge.MessageRef) (*entry, error) {
	for _, a := range c.accounts {
		if a.Ref == ref.AccountRef && a.Provider != bridge.ProviderGmail {
			return nil, fmt.Errorf("%w: only Gmail accounts need the archive pass", bridge.ErrRefused)
		}
	}
	e := c.findLocked(ref)
	if e == nil {
		return nil, fmt.Errorf("%w: the message is not there", bridge.ErrNotFound)
	}
	return e, nil
}

// InboxWithLabel implements bridge.Archiver.
func (c *Client) InboxWithLabel(_ context.Context, ref bridge.MessageRef, label string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.Down {
		return false, bridge.ErrClientNotRunning
	}
	e, err := c.gmailEntryLocked(ref)
	if errors.Is(err, bridge.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return c.pathLocked(e.msg.AccountRef, e.msg.FolderRef) == "the Inbox" && slices.Contains(e.msg.Labels, label), nil
}

// Archive implements bridge.Archiver: the message leaves the Inbox for the folder of its label.
func (c *Client) Archive(_ context.Context, ref bridge.MessageRef, label string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.Down {
		return bridge.ErrClientNotRunning
	}
	e, err := c.gmailEntryLocked(ref)
	if err != nil {
		return err
	}
	if c.pathLocked(e.msg.AccountRef, e.msg.FolderRef) != "the Inbox" || !slices.Contains(e.msg.Labels, label) {
		return fmt.Errorf("%w: not in the Inbox with that label", bridge.ErrNotFound)
	}
	c.ArchiveCalls++
	c.Calls = append(c.Calls, "archive "+ref.AccountRef+" "+e.msg.MessageID)
	if err := c.ArchiveFail[e.msg.MessageID]; err != nil {
		return err
	}
	e.msg.FolderRef = c.folderLocked(e.msg.AccountRef, label).Ref
	e.msg.Labels = slices.DeleteFunc(e.msg.Labels, func(l string) bool { return l == label })
	return nil
}

// ArchiveAccess implements bridge.Archiver.
func (c *Client) ArchiveAccess(context.Context) error { return c.ArchiveAccessErr }

var (
	_ bridge.Bridge   = (*Client)(nil)
	_ bridge.Notifier = (*Client)(nil)
	_ bridge.Archiver = (*Client)(nil)
)
