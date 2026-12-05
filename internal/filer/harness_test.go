package filer

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/fake"
	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/store"
)

// Everything in these tests is made up: two accounts of one invented person and invented senders.
const (
	gmailRef   = "acct-gmail"
	outlookRef = "acct-outlook"
	gmailSent  = "[Gmail]/Sent Mail"
)

// memStore is a tiny in-memory stand-in for sully's index, holding only what the filer uses. Like a
// real database it refuses to work once the context is cancelled.
type memStore struct {
	accounts []store.Account
	folders  []store.Folder
	msgs     []*store.Candidate // every message, wherever it is now
	log      []store.FilingEntry
	writes   []string // every write asked of the store, in order

	candidateLimits []int // the limit passed to each Candidates call
	failLog         error // makes LogFiling fail
}

func (s *memStore) Accounts(ctx context.Context) ([]store.Account, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return append([]store.Account(nil), s.accounts...), nil
}

func (s *memStore) account(ref string) store.Account {
	for _, a := range s.accounts {
		if a.ClientRef == ref {
			return a
		}
	}
	panic("no such account " + ref)
}

func (s *memStore) folder(id int64) store.Folder {
	for _, f := range s.folders {
		if f.ID == id {
			return f
		}
	}
	panic(fmt.Sprintf("no such folder %d", id))
}

func (s *memStore) msg(id int64) *store.Candidate {
	for _, m := range s.msgs {
		if m.MessageID == id {
			return m
		}
	}
	panic(fmt.Sprintf("no such message %d", id))
}

// filed reports whether a message has a confirmed filing that was not undone.
func (s *memStore) filed(messageID int64) bool {
	for _, e := range s.log {
		if e.MessageID == messageID && !e.ConfirmedAt.IsZero() && e.UndoneAt.IsZero() {
			return true
		}
	}
	return false
}

func (s *memStore) Candidates(_ context.Context, accountID int64, roles []string, limit int) ([]store.Candidate, error) {
	s.candidateLimits = append(s.candidateLimits, limit)
	var out []store.Candidate
	for _, m := range s.msgs {
		if m.AccountID != accountID || s.filed(m.MessageID) {
			continue
		}
		for _, role := range roles {
			if m.FolderRole == role {
				c := *m
				// As in the real index: the last time sully moved this message back, if it ever did.
				for _, e := range s.log {
					if e.MessageID == m.MessageID && e.UndoneAt.After(c.UndoneAt) {
						c.UndoneAt = e.UndoneAt
					}
				}
				out = append(out, c)
			}
		}
	}
	return out, nil
}

func (s *memStore) ThreadFolder(_ context.Context, threadID int64) (string, error) {
	for _, m := range s.msgs {
		if m.ThreadID == threadID && m.FolderRole == bridge.RoleYearMonth {
			return m.FolderPath, nil
		}
	}
	return "", nil
}

func (s *memStore) UpsertFolder(ctx context.Context, accountID int64, f bridge.Folder) (store.Folder, error) {
	if err := ctx.Err(); err != nil {
		return store.Folder{}, err
	}
	s.writes = append(s.writes, "folder "+f.Path+" "+f.Role)
	for i := range s.folders {
		if s.folders[i].AccountID == accountID && s.folders[i].Path == f.Path {
			s.folders[i].ClientRef, s.folders[i].Role = f.Ref, f.Role
			return s.folders[i], nil
		}
	}
	row := store.Folder{ID: int64(len(s.folders) + 1), AccountID: accountID, Path: f.Path, ClientRef: f.Ref, Role: f.Role}
	s.folders = append(s.folders, row)
	return row, nil
}

func (s *memStore) FolderByPath(_ context.Context, accountID int64, path string) (store.Folder, error) {
	for _, f := range s.folders {
		if f.AccountID == accountID && f.Path == path {
			return f, nil
		}
	}
	return store.Folder{}, store.ErrNotFound
}

func (s *memStore) LogFiling(ctx context.Context, messageID int64, fromFolder, toFolder string, at time.Time) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if s.failLog != nil {
		return 0, s.failLog
	}
	s.writes = append(s.writes, "log")
	m := s.msg(messageID)
	e := store.FilingEntry{
		ID: int64(len(s.log) + 1), MessageID: messageID, AccountID: m.AccountID, AccountRef: m.AccountRef,
		MessageHdr: m.MessageHdr, FromFolder: fromFolder, ToFolder: toFolder, RequestedAt: at,
	}
	s.log = append(s.log, e)
	return e.ID, nil
}

func (s *memStore) ConfirmFiling(ctx context.Context, logID int64, at time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.writes = append(s.writes, "confirm")
	s.log[logID-1].ConfirmedAt = at
	return nil
}

func (s *memStore) FailFiling(ctx context.Context, logID int64, reason string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.writes = append(s.writes, "fail")
	s.log[logID-1].Error = reason
	return nil
}

func (s *memStore) MarkUndone(ctx context.Context, logID int64, at time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.writes = append(s.writes, "undone")
	s.log[logID-1].UndoneAt = at
	return nil
}

func (s *memStore) FilingLog(_ context.Context, f store.FilingFilter) ([]store.FilingEntry, error) {
	var out []store.FilingEntry
	for _, e := range s.log {
		switch {
		case f.AccountID != 0 && e.AccountID != f.AccountID,
			!f.Since.IsZero() && e.RequestedAt.Before(f.Since),
			f.ToFolder != "" && e.ToFolder != f.ToFolder,
			f.OnlyActive && (e.ConfirmedAt.IsZero() || !e.UndoneAt.IsZero()):
			continue
		}
		e.ClientRef = s.msg(e.MessageID).ClientRef
		out = append(out, e)
		if f.Limit > 0 && len(out) == f.Limit {
			break
		}
	}
	return out, nil
}

func (s *memStore) MessageMoved(ctx context.Context, messageID, folderID int64, newClientRef string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.writes = append(s.writes, "moved")
	m, f := s.msg(messageID), s.folder(folderID)
	m.FolderID, m.FolderPath, m.FolderRef, m.FolderRole, m.ClientRef = f.ID, f.Path, f.ClientRef, f.Role, newClientRef
	return nil
}

// entriesFor returns the log entries of one message.
func (s *memStore) entriesFor(messageID int64) []store.FilingEntry {
	var out []store.FilingEntry
	for _, e := range s.log {
		if e.MessageID == messageID {
			out = append(out, e)
		}
	}
	return out
}

var _ Store = (*memStore)(nil)

// world is a made-up mail client and a made-up index that agree with each other, as after a sync.
type world struct {
	t      *testing.T
	client *fake.Client
	store  *memStore
	now    time.Time
}

// mailSpec describes one made-up message.
type mailSpec struct {
	id        string // Message-ID; made up when empty
	from      string
	to        []string // To and Cc addresses
	subject   string
	labels    []string
	listID    string
	unread    bool
	flagged   bool
	received  time.Time // when it arrived; default: an hour before now
	firstSeen time.Time // when sully first saw it; default: when it arrived
	inReplyTo string
	thread    int64
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, client: fake.New(bridge.ClientAppleMail), store: &memStore{}, now: noon}
	w.addAccount(gmailRef, bridge.ProviderGmail, "dana@example.com")
	w.addAccount(outlookRef, bridge.ProviderOutlook, "dana@example.org")
	return w
}

func (w *world) addAccount(ref, provider, email string) store.Account {
	w.t.Helper()
	w.client.AddAccount(ref, provider, email)
	a := store.Account{ID: int64(len(w.store.accounts) + 1), Provider: provider, Email: email, Client: bridge.ClientAppleMail, ClientRef: ref, Enabled: true}
	w.store.accounts = append(w.store.accounts, a)
	folders, err := w.client.Folders(context.Background(), ref)
	if err != nil {
		w.t.Fatal(err)
	}
	for _, f := range folders {
		w.store.folders = append(w.store.folders, store.Folder{ID: int64(len(w.store.folders) + 1), AccountID: a.ID, Path: f.Path, ClientRef: f.Ref, Role: f.Role})
	}
	return a
}

// add delivers a message to the made-up client and records it in the made-up index.
func (w *world) add(accountRef, path string, spec mailSpec) int64 {
	w.t.Helper()
	if spec.received.IsZero() {
		spec.received = w.now.Add(-time.Hour)
	}
	if spec.firstSeen.IsZero() {
		spec.firstSeen = spec.received
	}
	if spec.from == "" {
		spec.from = "news@northwind.example"
	}
	to := make([]bridge.Address, len(spec.to))
	for i, email := range spec.to {
		to[i] = bridge.Address{Email: email}
	}
	delivered := w.client.Deliver(accountRef, path, bridge.Message{
		MessageID: spec.id, InReplyTo: spec.inReplyTo, Date: spec.received, Received: spec.received,
		Subject: spec.subject, From: bridge.Address{Email: spec.from}, To: to, Seen: !spec.unread, Flagged: spec.flagged,
		ListID: spec.listID, Labels: spec.labels,
	}, "")
	account := w.store.account(accountRef)
	folder, err := w.store.FolderByPath(context.Background(), account.ID, path)
	if err != nil {
		w.t.Fatalf("folder %s: %v", path, err)
	}
	id := int64(len(w.store.msgs) + 1)
	w.store.msgs = append(w.store.msgs, &store.Candidate{
		MessageID: id, AccountID: account.ID, AccountRef: accountRef, Provider: account.Provider,
		FolderID: folder.ID, FolderPath: folder.Path, FolderRef: folder.ClientRef, FolderRole: folder.Role,
		ClientRef: delivered.Ref, MessageHdr: delivered.MessageID, InReplyTo: spec.inReplyTo, ThreadID: spec.thread,
		From: spec.from, To: spec.to, Subject: spec.subject, Labels: spec.labels, ListID: spec.listID,
		Seen: !spec.unread, Flagged: spec.flagged, Received: spec.received, FirstSeenAt: spec.firstSeen,
	})
	return id
}

// hdr returns the Message-ID of a message in the index.
func (w *world) hdr(id int64) string { return w.store.msg(id).MessageHdr }

// where returns the folder the made-up client has a message in.
func (w *world) where(id int64) string { return w.client.Where(w.hdr(id)) }

// filer returns a Filer over the world. change adjusts the default filing settings.
func (w *world) filer(change func(c *config.File)) *Filer {
	cfg := config.Default().File
	if change != nil {
		change(&cfg)
	}
	return &Filer{Client: w.client, Store: w.store, Config: cfg, Zone: time.UTC, Now: func() time.Time { return w.now }}
}

// counting wraps the made-up client to see each Move request as a whole, and to act just before one.
type counting struct {
	inner      bridge.Organizer
	moves      []int       // how many messages each Move request carried
	sources    []string    // the mailbox each Move request took from
	beforeMove func(n int) // called with the request's number, from 1, before it reaches the client
}

func (c *counting) EnsureFolder(ctx context.Context, accountRef, path string) (bridge.Folder, error) {
	return c.inner.EnsureFolder(ctx, accountRef, path)
}

func (c *counting) Move(ctx context.Context, refs []bridge.MessageRef, to bridge.Folder) ([]bridge.MoveResult, error) {
	if c.beforeMove != nil {
		c.beforeMove(len(c.moves) + 1)
	}
	c.moves = append(c.moves, len(refs))
	source := ""
	if len(refs) > 0 {
		source = refs[0].FolderRef
	}
	c.sources = append(c.sources, source)
	return c.inner.Move(ctx, refs, to)
}

func bg() context.Context { return context.Background() }

func mustPlan(t *testing.T, f *Filer, o Options) Plan {
	t.Helper()
	p, err := f.Plan(bg(), o)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	return p
}

var errBoom = errors.New("made-up failure")
