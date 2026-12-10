package applemail

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
	"github.com/agentic-incubator/sully/internal/bridge"
)

// EnsureFolder implements bridge.Organizer: it asks Mail to make sure a folder such as "2026/12"
// exists in an account, creating each missing level, and returns it. Asking again is harmless.
//
// Mail must be open; if it is closed it is opened in the background first.
//
// On an Exchange account (Outlook.com, Hotmail, Microsoft 365) a folder made by Mail's scripting stays
// on the Mac, so there each missing level is made through Mail's New Mailbox menu command instead
// (see mailboxmenu.go). That needs the Accessibility permission, and only when a level is missing.
func (b *Bridge) EnsureFolder(ctx context.Context, accountRef, path string) (bridge.Folder, error) {
	if accountRef == "" {
		return bridge.Folder{}, fmt.Errorf("which account? Pass the account to create the folder in")
	}
	if err := checkFolderPath(path); err != nil {
		return bridge.Folder{}, err
	}
	exchange, ix, boxes, err := b.accountBoxes(ctx, accountRef)
	if err != nil {
		return bridge.Folder{}, err
	}
	if exchange {
		if err := b.ensureByMenu(ctx, ix, accountRef, path); err != nil {
			return bridge.Folder{}, err
		}
		return bridge.Folder{AccountRef: accountRef, Ref: b.folderRef(ctx, accountRef, path), Path: path, Role: roleOfPath(path)}, nil
	}
	// If Mail's index already lists this folder and scripts are allowed, skip spawning osascript.
	if !b.scriptsOff {
		for _, mb := range boxes {
			if mb.account == accountRef && mb.path == path {
				return bridge.Folder{
					AccountRef: accountRef,
					Ref:        mb.url,
					Path:       path,
					Role:       roleOfPath(path),
				}, nil
			}
		}
	}
	arg := struct {
		AccountID string `json:"accountId"`
		Path      string `json:"path"`
		Timeout   int    `json:"timeout"`
	}{accountRef, path, b.innerTimeoutSeconds()}
	var data struct {
		AccountID string `json:"accountId"`
		Path      string `json:"path"`
	}
	if err := b.runScriptWithMail(ctx, scripts.EnsureMailbox, arg, &data); err != nil {
		return bridge.Folder{}, err
	}
	account, folderPath := firstNonEmpty(data.AccountID, accountRef), firstNonEmpty(data.Path, path)
	return bridge.Folder{
		AccountRef: account,
		Ref:        b.folderRef(ctx, account, folderPath),
		Path:       folderPath,
		Role:       roleOfPath(folderPath),
	}, nil
}

// accountBoxes reports whether Mail's index lists the account as an Exchange one, and returns the
// index handle and mailbox list so EnsureFolder does not query them twice.
func (b *Bridge) accountBoxes(ctx context.Context, account string) (bool, *index, []mailbox, error) {
	ix, err := b.index(ctx)
	if err != nil {
		return false, nil, nil, err
	}
	boxes, err := ix.mailboxes(ctx)
	if err != nil {
		return false, nil, nil, err
	}
	return accountScheme(boxes, account) == "ews", ix, boxes, nil
}

func checkFolderPath(path string) error {
	if strings.TrimSpace(path) == "" {
		return fmt.Errorf("the folder name is empty")
	}
	for _, level := range strings.Split(path, "/") {
		if strings.TrimSpace(level) == "" {
			return fmt.Errorf("the folder name %q has an empty level; write it like 2026/12", path)
		}
	}
	return nil
}

// folderRef returns the mailbox URL for a folder: the one in Mail's index when it is there, and
// otherwise one built the way Mail builds them.
//
// UNVERIFIED: a folder Mail has just created may not be in the index yet, and the built URL may not
// be spelled exactly as Mail will spell it (its percent-encoding is assumed). Both forms name the
// same account and path, which is all Move needs.
func (b *Bridge) folderRef(ctx context.Context, account, path string) string {
	scheme := "imap"
	if ix, err := b.index(ctx); err == nil {
		if boxes, err := ix.mailboxes(ctx); err == nil {
			found := false
			for _, mb := range boxes {
				if mb.account != account {
					continue
				}
				if mb.path == path {
					return mb.url
				}
				if !found {
					scheme, found = mb.scheme, true
				}
			}
		}
	}
	return buildMailboxURL(scheme, account, path)
}

// moveGroup is the messages of one Move call that share a source folder.
type moveGroup struct {
	source  string
	indexes []int   // positions in the caller's list
	ids     []int64 // message numbers, same order
}

// Move implements bridge.Organizer: it asks Mail to move messages of one account into a folder.
//
// It returns one result per message, in the order given. Messages are grouped by the folder they
// come from and sent to Mail in small batches (MoveChunk, 25 by default) so that Mail stays
// responsive and a long run can be stopped between batches through ctx.
//
// A non-nil error means nothing was attempted: Mail is closed and could not be opened, or macOS
// refused permission. After a timeout the remaining messages are not tried, because Mail may still
// be working; check the index before trying them again.
//
// Mail's "done" is not taken on trust: each move is checked in the index (see movecheck.go). A
// message counts as moved once it shows in the destination and no longer in the source, and NewRef
// is its number there (Exchange gives a moved message a new one). A message is found by its
// Message-ID, so a stale number, as the filing log keeps after an Exchange move, still finds it. A
// message that shows in both folders afterwards was not moved, and its result says so.
func (b *Bridge) Move(ctx context.Context, refs []bridge.MessageRef, to bridge.Folder) ([]bridge.MoveResult, error) {
	if len(refs) == 0 {
		return nil, nil
	}
	account, destination := to.AccountRef, to.Path
	if dst, ok := parseMailboxURL(to.Ref); ok {
		account, destination = dst.account, dst.path
	}
	if account == "" || destination == "" {
		return nil, fmt.Errorf("%w: the folder to move into is not one of this mail client's", bridge.ErrNotFound)
	}

	results := make([]bridge.MoveResult, len(refs))
	var groups []*moveGroup
	bySource := map[string]*moveGroup{}
	for i, ref := range refs {
		results[i].Ref = ref
		src, ok := parseMailboxURL(ref.FolderRef)
		id, convErr := strconv.ParseInt(ref.Ref, 10, 64)
		switch {
		case !ok:
			results[i].Err = fmt.Errorf("%w: the message's folder is not one of this mail client's", bridge.ErrNotFound)
		case (convErr != nil || id <= 0) && bridge.CleanMessageID(ref.MessageID) == "":
			results[i].Err = fmt.Errorf("%w: %q is not a message number from Apple Mail", bridge.ErrNotFound, ref.Ref)
		case src.account != account || (ref.AccountRef != "" && ref.AccountRef != account):
			results[i].Err = fmt.Errorf("this message belongs to another account; a move stays inside one account")
		case src.path == destination:
			results[i].NewRef = ref.Ref // already there: nothing to ask Mail for
		default:
			g := bySource[src.path]
			if g == nil {
				g = &moveGroup{source: src.path}
				bySource[src.path] = g
				groups = append(groups, g)
			}
			g.indexes = append(g.indexes, i)
			g.ids = append(g.ids, id)
		}
	}

	attempted := false // has any batch reached Mail?
	var stop error     // once set, every remaining message gets this error and Mail is not asked again
	for _, g := range groups {
		for start := 0; start < len(g.ids); start += b.moveChunk {
			end := min(start+b.moveChunk, len(g.ids))
			if stop == nil && ctx.Err() != nil {
				stop = fmt.Errorf("stopped before this message was moved: %w", ctx.Err())
			}
			if stop != nil {
				for _, i := range g.indexes[start:end] {
					results[i].Err = stop
				}
				continue
			}
			batch := make([]bridge.MessageRef, 0, end-start)
			for _, i := range g.indexes[start:end] {
				batch = append(batch, refs[i])
			}
			outcome, err := b.moveChecked(ctx, account, g.source, destination, batch, g.ids[start:end])
			if err != nil {
				if !attempted && (errors.Is(err, bridge.ErrClientNotRunning) || errors.Is(err, bridge.ErrPermission) || errors.Is(err, bridge.ErrUnsupported)) {
					return nil, err
				}
				for _, i := range g.indexes[start:end] {
					results[i].Err = err
				}
				if stopsTheRun(err) {
					stop = fmt.Errorf("not tried: %w", err)
				}
				attempted = true
				continue
			}
			attempted = true
			for k, i := range g.indexes[start:end] {
				results[i].NewRef, results[i].Err = outcome[k].newRef, outcome[k].err
				if stop == nil && outcome[k].err != nil && stopsTheRun(outcome[k].err) {
					stop = fmt.Errorf("not tried: %w", outcome[k].err)
				}
			}
		}
	}
	return results, nil
}

// stopsTheRun says whether an error means asking Mail again right now is pointless or risky.
func stopsTheRun(err error) bool {
	return errors.Is(err, ErrTooSlow) || errors.Is(err, bridge.ErrClientNotRunning) ||
		errors.Is(err, bridge.ErrPermission) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// moveBatch runs the move script once and returns one error (or nil) per id, in order.
func (b *Bridge) moveBatch(ctx context.Context, account, source, destination string, ids []int64) ([]error, error) {
	arg := struct {
		AccountID   string  `json:"accountId"`
		Source      string  `json:"source"`
		Destination string  `json:"destination"`
		IDs         []int64 `json:"ids"`
		Timeout     int     `json:"timeout"`
	}{account, source, destination, ids, b.innerTimeoutSeconds()}
	var data struct {
		Results []struct {
			ID      int64  `json:"id"`
			OK      bool   `json:"ok"`
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"results"`
	}
	if err := b.runScriptWithMail(ctx, scripts.Move, arg, &data); err != nil {
		return nil, err
	}
	type answer struct {
		ok            bool
		code, message string
	}
	answers := make(map[int64]answer, len(data.Results))
	for _, r := range data.Results {
		answers[r.ID] = answer{r.OK, r.Code, r.Message}
	}
	out := make([]error, len(ids))
	for k, id := range ids {
		a, ok := answers[id]
		switch {
		case !ok:
			out[k] = fmt.Errorf("no answer from Mail for this message; check where it is before trying again")
		case !a.ok:
			out[k] = mapScriptError(a.code, a.message)
		}
	}
	return out, nil
}

var _ bridge.Bridge = (*Bridge)(nil)
