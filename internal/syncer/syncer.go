// Package syncer copies message metadata from a mail client's local copy into sully's index.
//
// It only reads the client (bridge.Source has no way to change anything) and it never reads a body:
// what it records is who, when, what subject, which folder, which attachments by name.
package syncer

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/store"
)

// DefaultPageSize is how many messages are asked of the client at a time.
const DefaultPageSize = 500

// Options says what Run reads.
type Options struct {
	Full     bool             // ignore saved cursors and read everything again
	Accounts []string         // account emails to sync; empty = every enabled account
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
// the client, and how many of those were new to the index.
type Result struct{ Accounts, Folders, Seen, New int }

// Discover lists the client's accounts and records them (new ones enabled only if provider is gmail or
// outlook), with their folders. Folders are listed only for accounts that are turned on: an account the
// person has not chosen is left alone. An account already in the index keeps its on/off choice.
func Discover(ctx context.Context, src bridge.Source, db store.Writer) ([]store.Account, error) {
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

// recordFolders lists the account's folders in the client, records them, and returns their paths by ref.
func recordFolders(ctx context.Context, src bridge.Source, db store.Writer, a store.Account) (map[string]string, error) {
	folders, err := src.Folders(ctx, a.ClientRef)
	if err != nil {
		return nil, fmt.Errorf("list the folders of %s: %w", a.Email, err)
	}
	known := make(map[string]string, len(folders))
	for _, f := range folders {
		if _, err := db.UpsertFolder(ctx, a.ID, f); err != nil {
			return nil, fmt.Errorf("record folder %q of %s: %w", f.Path, a.Email, err)
		}
		known[f.Ref] = f.Path
	}
	return known, nil
}

func syncAccount(ctx context.Context, src bridge.Source, db store.Writer, a store.Account, opts Options, res *Result) error {
	known, err := recordFolders(ctx, src, db, a)
	if err != nil {
		return err
	}
	defer func() { res.Folders += len(known) }()
	cursor := a.SyncCursor
	if opts.Full {
		cursor = ""
	}
	asked := map[string]bool{} // folder refs the client was already asked about again
	seen, fresh := 0, 0
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		page, err := src.Messages(ctx, bridge.ListQuery{AccountRef: a.ClientRef, Cursor: cursor, Limit: opts.PageSize})
		if err != nil {
			return fmt.Errorf("read messages from the mail client: %w", err)
		}
		folder := ""
		for _, m := range page.Messages {
			if _, ok := known[m.FolderRef]; !ok && !asked[m.FolderRef] {
				// A folder made since the list was read: read the list once more.
				asked[m.FolderRef] = true
				if known, err = recordFolders(ctx, src, db, a); err != nil {
					return err
				}
			}
			path, ok := known[m.FolderRef]
			if !ok {
				// The cursor is not saved, so the next run starts again from this page.
				return fmt.Errorf("the mail client reported a message in a folder it does not list (%q); check the account with `sully doctor`, then run `sully sync` again", m.FolderRef)
			}
			link := ""
			if m.MessageID != "" {
				link = src.ClientLink(m.MessageID)
			}
			_, created, err := db.UpsertMessage(ctx, a.ID, m, link, opts.Now())
			if err != nil {
				return fmt.Errorf("record a message: %w", err)
			}
			seen++
			res.Seen++
			if created {
				fresh++
				res.New++
			}
			folder = path
		}
		if page.Next != cursor {
			if err := db.SetSyncCursor(ctx, a.ID, page.Next); err != nil {
				return fmt.Errorf("save how far sync got: %w", err)
			}
		}
		if opts.Progress != nil {
			opts.Progress(Progress{Account: a.Email, Folder: folder, Seen: seen, New: fresh})
		}
		if page.Done {
			return nil
		}
		if page.Next == cursor {
			return errors.New("the mail client says more mail is waiting but did not move forward; run `sully sync` again, and `sully doctor` if it keeps happening")
		}
		cursor = page.Next
	}
}
