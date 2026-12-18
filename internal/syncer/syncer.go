// Package syncer copies message metadata from a mail client's local copy into sully's index.
//
// It only reads the client (bridge.Source has no way to change anything) and it never reads a body:
// what it records is who, when, what subject, which folder, which attachments by name.
package syncer

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/store"
)

// DefaultPageSize is how many messages are asked of the client at a time.
const DefaultPageSize = 500

// Options says what Run reads.
type Options struct {
	Full     bool     // ignore saved cursors and read everything again
	Accounts []string // account emails to sync; empty = every enabled account
	// Refresh names folder roles, typically bridge.RoleInbox and bridge.RoleSent. After reading what is
	// new, Run lists each folder with one of these roles again from the start. That is how it learns
	// what a cursor never tells it: that a message was read, starred or answered, and that a message
	// left the folder by the person's own hand. The account's saved cursor is not touched.
	Refresh  []string
	PageSize int              // 0 = 500
	Progress func(Progress)   // optional
	Now      func() time.Time // optional, for tests
}

// Progress is reported after each page. Seen and New count the account's messages so far in this run;
// Folder is the folder of the last message read.
type Progress struct {
	Account   string
	Folder    string
	Seen, New int
}

// Result adds up a run: accounts synced without error, folders recorded for them, messages read from
// the client as new or changed, and how many of those were new to the index.
//
// Refreshed counts the messages listed again in the folders named by Options.Refresh; mail the index
// already had is counted there only, never as Seen or New. Left counts the messages that were no
// longer in a refreshed folder and were put aside (store.MarkLeftFolder).
type Result struct {
	Accounts, Folders, Seen, New int
	Refreshed, Left              int
}

// Discover lists the client's accounts and records them (new ones enabled only if provider is gmail or
// outlook), with their folders. Folders are listed only for accounts that are turned on: an account the
// person has not chosen is left alone. An account already in the index keeps its on/off choice.
func Discover(ctx context.Context, src bridge.Source, db store.Writer) ([]store.Account, error) {
	return DiscoverFor(ctx, src, db, nil)
}

// DiscoverFor is Discover with the person's choice of accounts applied as each account is recorded,
// before any of its folders are listed: an account use leaves out is turned off at once, so it is never
// opened, and not even its folder names reach the index. The on/off rule is Apply's. A nil use is
// Discover.
func DiscoverFor(ctx context.Context, src bridge.Source, db store.Writer, use func(email string) bool) ([]store.Account, error) {
	found, err := src.Accounts(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the accounts in the mail client: %w", err)
	}
	out := make([]store.Account, 0, len(found))
	for _, a := range found {
		if a.Client == "" {
			a.Client = src.Client()
		}
		acct, err := db.UpsertAccount(ctx, a)
		if err != nil {
			return out, fmt.Errorf("record account %s: %w", a.Email, err)
		}
		if use != nil {
			want := use(acct.Email)
			if want && acct.Provider != bridge.ProviderGmail && acct.Provider != bridge.ProviderOutlook {
				want = acct.Enabled
			}
			if want != acct.Enabled {
				if err := db.SetAccountEnabled(ctx, acct.ID, want); err != nil {
					return out, fmt.Errorf("turn account %s on or off: %w", acct.Email, err)
				}
				acct.Enabled = want
			}
		}
		out = append(out, acct)
		if !acct.Enabled {
			continue
		}
		if _, err := recordFolders(ctx, src, db, acct); err != nil {
			return out, err
		}
	}
	return out, nil
}

// Apply turns accounts on or off to match the person's choice of accounts in the settings file: use
// reports whether the account with this address is one sully should work with (config.Accounts.Uses).
// Call it after Discover, so an account the mail client has only just shown, and that the settings
// leave out, is turned off before anything of it is synced or filed.
//
// A Gmail or Outlook account is on exactly when use says so. An account at another provider is turned
// off when use leaves it out, and is otherwise left as it is: sully never turns one on by itself.
func Apply(ctx context.Context, db store.Writer, use func(email string) bool) error {
	if use == nil {
		return nil
	}
	accounts, err := db.Accounts(ctx)
	if err != nil {
		return fmt.Errorf("read the accounts from sully's index: %w", err)
	}
	for _, a := range accounts {
		want := use(a.Email)
		if want && a.Provider != bridge.ProviderGmail && a.Provider != bridge.ProviderOutlook {
			want = a.Enabled
		}
		if want == a.Enabled {
			continue
		}
		if err := db.SetAccountEnabled(ctx, a.ID, want); err != nil {
			return fmt.Errorf("turn account %s on or off: %w", a.Email, err)
		}
	}
	return nil
}

// Run records new and changed message metadata for the chosen accounts and saves each account's cursor.
//
// Each account is read page by page from its saved cursor, and the cursor is saved after every page, so
// a run that is stopped picks up where it left off. One account failing does not stop the others; their
// errors come back joined. A cancelled context stops the run between pages.
func Run(ctx context.Context, src bridge.Source, db store.Writer, opts Options) (Result, error) {
	if opts.PageSize <= 0 {
		opts.PageSize = DefaultPageSize
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	var res Result
	accounts, err := choose(ctx, src, db, opts.Accounts)
	if err != nil {
		return res, err
	}
	var failed []error
	for _, a := range accounts {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		err := syncAccount(ctx, src, db, a, opts, &res)
		switch {
		case err == nil:
			res.Accounts++
		case ctx.Err() != nil:
			return res, ctx.Err()
		default:
			failed = append(failed, fmt.Errorf("sync %s: %w", a.Email, err))
		}
	}
	return res, errors.Join(failed...)
}

// choose picks the accounts to sync. With no names: every account of this client that is turned on,
// except other providers, which are synced only when asked for by name. A named account must exist and
// be turned on.
func choose(ctx context.Context, src bridge.Source, db store.Writer, names []string) ([]store.Account, error) {
	all, err := db.Accounts(ctx)
	if err != nil {
		return nil, err
	}
	var mine []store.Account
	for _, a := range all {
		if a.Client == src.Client() {
			mine = append(mine, a)
		}
	}
	if len(names) == 0 {
		var out []store.Account
		for _, a := range mine {
			if a.Enabled && a.Provider != bridge.ProviderOther {
				out = append(out, a)
			}
		}
		return out, nil
	}
	var out []store.Account
	picked := map[int64]bool{}
	for _, name := range names {
		name = strings.ToLower(strings.TrimSpace(name))
		if name == "" {
			continue
		}
		var match *store.Account
		for i := range mine {
			if strings.EqualFold(mine[i].Email, name) {
				match = &mine[i]
				break
			}
		}
		switch {
		case match == nil:
			return nil, fmt.Errorf("no account %s is known; run `sully accounts` to see the accounts your mail client has", name)
		case !match.Enabled:
			return nil, fmt.Errorf("account %s is turned off; turn it on with `sully accounts` before syncing it", name)
		case !picked[match.ID]:
			picked[match.ID] = true
			out = append(out, *match)
		}
	}
	return out, nil
}

// recordFolders lists the account's folders in the client, records them, and returns them by ref.
func recordFolders(ctx context.Context, src bridge.Source, db store.Writer, a store.Account) (map[string]bridge.Folder, error) {
	folders, err := src.Folders(ctx, a.ClientRef)
	if err != nil {
		return nil, fmt.Errorf("list the folders of %s: %w", a.Email, err)
	}
	known := make(map[string]bridge.Folder, len(folders))
	for _, f := range folders {
		if _, err := db.UpsertFolder(ctx, a.ID, f); err != nil {
			return nil, fmt.Errorf("record folder %q of %s: %w", f.Path, a.Email, err)
		}
		known[f.Ref] = f
	}
	return known, nil
}

func syncAccount(ctx context.Context, src bridge.Source, db store.Writer, a store.Account, opts Options, res *Result) error {
	known, err := recordFolders(ctx, src, db, a)
	if err != nil {
		return err
	}
	defer func() { res.Folders += len(known) }()
	var cursor string
	if known, cursor, err = readNew(ctx, src, db, a, known, opts, res); err != nil {
		return err
	}
	a.SyncCursor = cursor
	return refresh(ctx, src, db, a, known, opts, res)
}

// readNew reads the account from its saved cursor, page by page, and saves the cursor after each page.
// It returns the folders it knows of at the end, and the latest saved cursor.
func readNew(ctx context.Context, src bridge.Source, db store.Writer, a store.Account, known map[string]bridge.Folder, opts Options, res *Result) (map[string]bridge.Folder, string, error) {
	cursor := a.SyncCursor
	if opts.Full {
		cursor = ""
	}
	asked := map[string]bool{} // folder refs the client was already asked about again
	seen, fresh := 0, 0
	for {
		if err := ctx.Err(); err != nil {
			return known, cursor, err
		}
		page, err := src.Messages(ctx, bridge.ListQuery{AccountRef: a.ClientRef, Cursor: cursor, Limit: opts.PageSize})
		if err != nil {
			return known, cursor, fmt.Errorf("read messages from the mail client: %w", err)
		}
		// A folder made since the list was read: read the list once more. This happens before anything
		// of the page is written, as the page is written in one transaction.
		for _, m := range page.Messages {
			if _, ok := known[m.FolderRef]; !ok && !asked[m.FolderRef] {
				asked[m.FolderRef] = true
				if known, err = recordFolders(ctx, src, db, a); err != nil {
					return known, cursor, err
				}
			}
		}
		// Mail in a folder the client does not list stops the page there: what comes before it is
		// recorded, and the cursor is not saved, so the next run starts again from this page.
		take := len(page.Messages)
		for i, m := range page.Messages {
			if _, ok := known[m.FolderRef]; !ok {
				take = i
				break
			}
		}
		recorded, err := recordPage(ctx, src, db, a, page.Messages[:take], opts)
		folder := ""
		for i, r := range recorded {
			seen++
			res.Seen++
			if r.Created {
				fresh++
				res.New++
			}
			folder = known[page.Messages[i].FolderRef].Path
		}
		if err != nil {
			return known, cursor, err
		}
		if take < len(page.Messages) {
			return known, cursor, fmt.Errorf("the mail client reported a message in a folder it does not list (%q); check the account with `sully doctor`, then run `sully sync` again", page.Messages[take].FolderRef)
		}
		moved := page.Next != cursor
		if moved {
			if err := db.SetSyncCursor(ctx, a.ID, page.Next); err != nil {
				return known, cursor, fmt.Errorf("save how far sync got: %w", err)
			}
			cursor = page.Next
		}
		if opts.Progress != nil {
			opts.Progress(Progress{Account: a.Email, Folder: folder, Seen: seen, New: fresh})
		}
		if page.Done {
			return known, cursor, nil
		}
		if !moved {
			return known, cursor, errStuck
		}
	}
}

// errStuck is returned when the client claims there is more to read but hands back the same cursor.
var errStuck = errors.New("the mail client says more mail is waiting but did not move forward; run `sully sync` again, and `sully doctor` if it keeps happening")

// recordPage writes a page of messages' metadata into the index in one transaction and returns what
// it recorded, in order. On an error the messages before the one that failed are still recorded and
// returned (see store.UpsertMessages).
func recordPage(ctx context.Context, src bridge.Source, db store.Writer, a store.Account, msgs []bridge.Message, opts Options) ([]store.Upserted, error) {
	if len(msgs) == 0 {
		return nil, nil
	}
	links := make([]string, len(msgs))
	for i, m := range msgs {
		if m.MessageID != "" {
			links[i] = src.ClientLink(m.MessageID)
		}
	}
	recorded, err := db.UpsertMessages(ctx, a.ID, msgs, links, opts.Now())
	if err != nil {
		return recorded, fmt.Errorf("record a message: %w", err)
	}
	return recorded, nil
}

// refresh lists the folders whose role is named in opts.Refresh again from the start, so the index
// catches up with what the person did there since: mail read, starred or answered, and mail moved or
// deleted. It never moves the account's saved cursor.
func refresh(ctx context.Context, src bridge.Source, db store.Writer, a store.Account, known map[string]bridge.Folder, opts Options, res *Result) error {
	var folders []bridge.Folder
	for _, f := range known {
		if slices.Contains(opts.Refresh, f.Role) {
			folders = append(folders, f)
		}
	}
	sort.Slice(folders, func(i, j int) bool { return folders[i].Path < folders[j].Path })
	for _, f := range folders {
		if err := refreshFolder(ctx, src, db, a, f, opts, res); err != nil {
			return err
		}
	}
	return nil
}

// folderRefresher is an optional fast path on store.Writer used during Inbox/Sent refreshes:
// existing rows only check flags, folder and labels without rehashing immutable headers.
type folderRefresher interface {
	RefreshMessages(ctx context.Context, accountID int64, msgs []bridge.Message, clientLinks []string, now time.Time) ([]store.Upserted, error)
}

func refreshPage(ctx context.Context, src bridge.Source, db store.Writer, a store.Account, msgs []bridge.Message, opts Options) ([]store.Upserted, error) {
	if len(msgs) == 0 {
		return nil, nil
	}
	if r, ok := db.(folderRefresher); ok {
		links := make([]string, len(msgs))
		for i, m := range msgs {
			if m.MessageID != "" {
				links[i] = src.ClientLink(m.MessageID)
			}
		}
		recorded, err := r.RefreshMessages(ctx, a.ID, msgs, links, opts.Now())
		if err != nil {
			return recorded, fmt.Errorf("record a message: %w", err)
		}
		return recorded, nil
	}
	return recordPage(ctx, src, db, a, msgs, opts)
}

// refreshFolder records everything the client lists in one folder, then puts aside the mail the index
// still has there that the client no longer lists. The second step runs only after the listing was
// read to its end: half a list would make mail look gone that is merely on the next page.
func refreshFolder(ctx context.Context, src bridge.Source, db store.Writer, a store.Account, f bridge.Folder, opts Options, res *Result) error {
	row, err := db.FolderByPath(ctx, a.ID, f.Path)
	if err != nil {
		return fmt.Errorf("find the folder %q of %s in sully's index: %w", f.Path, a.Email, err)
	}
	knownThrough := ""
	if _, ok := db.(folderRefresher); ok {
		knownThrough = a.SyncCursor
	}
	var there []string
	cursor := ""
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		page, err := src.Messages(ctx, bridge.ListQuery{AccountRef: a.ClientRef, FolderRef: f.Ref, Cursor: cursor, Limit: opts.PageSize, KnownThrough: knownThrough})
		if err != nil {
			return fmt.Errorf("read the folder %q again from the mail client: %w", f.Path, err)
		}
		var msgs []bridge.Message
		for _, m := range page.Messages {
			if m.FolderRef == f.Ref { // anything else was not asked for; the next ordinary read records it
				msgs = append(msgs, m)
			}
		}
		recorded, err := refreshPage(ctx, src, db, a, msgs, opts)
		for i, r := range recorded {
			res.Refreshed++
			if r.Created { // it arrived while this run was under way
				res.Seen++
				res.New++
			}
			there = append(there, store.MessageKey(msgs[i]))
		}
		if err != nil {
			return err
		}
		if page.Done {
			break
		}
		if page.Next == cursor {
			return errStuck
		}
		cursor = page.Next
	}
	left, err := db.MarkLeftFolder(ctx, a.ID, row.ID, there)
	if err != nil {
		return fmt.Errorf("note the mail that left %q of %s: %w", f.Path, a.Email, err)
	}
	res.Left += int(left)
	return nil
}
