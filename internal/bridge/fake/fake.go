// Package fake is an in-memory mail client for tests. It behaves like a bridge, which only reads: it
// lists made-up accounts, folders and messages and hands out their text. A test plays the person with
// Deliver, MarkRead, MoveByHand and Remove; sully itself can ask it for nothing that changes mail.
package fake

import (
	"context"
	"fmt"
	"regexp"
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
}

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
		name:    client,
		folders: map[string][]bridge.Folder{},
		bodies:  map[string]bridge.Body{},
		notify:  make(chan struct{}, 1),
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

// yearMonth is how the Apple Mail bridge tells a month folder by its path (see applemail/folders.go).
var yearMonth = regexp.MustCompile(`^\d{4}/(0[1-9]|1[0-2])\b`)

func (c *Client) folderLocked(accountRef, path string) bridge.Folder {
	for _, f := range c.folders[accountRef] {
		if f.Path == path {
			return f
		}
	}
	role := bridge.RoleOther
	if yearMonth.MatchString(path) {
		role = bridge.RoleYearMonth // as the real bridges tell a month folder by its path
	}
	f := bridge.Folder{AccountRef: accountRef, Ref: accountRef + ":" + path, Path: path, Role: role}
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

func links(body string) []string {
	var out []string
	for _, w := range strings.Fields(body) {
		if strings.HasPrefix(w, "http://") || strings.HasPrefix(w, "https://") {
			out = append(out, strings.TrimRight(w, ".,;)>\"'"))
		}
	}
	return out
}

var (
	_ bridge.Bridge   = (*Client)(nil)
	_ bridge.Notifier = (*Client)(nil)
)
