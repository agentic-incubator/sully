package filer

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/store"
)

// ErrNeedsScope is returned by Unfile when it was not told what to move back.
var ErrNeedsScope = errors.New("say what to move back: mail filed since a date, mail in one folder, or everything")

// UnfileOptions says which filed mail to move back. At least one of Since, Folder and All must be
// set, so that "everything" is always asked for on purpose.
type UnfileOptions struct {
	Since     time.Time // mail filed at or after this moment
	Folder    string    // mail filed into this folder, for example "2026/12"
	All       bool      // everything sully ever filed
	AccountID int64     // only this account; 0 = every account
}

// Unfile moves filed mail back to the folder it came from, using the filing log: the Inbox for Inbox
// mail, Sent for Sent mail. It asks the mail client for the same two things as filing does (make sure
// the folder exists, move the messages) and marks each log entry as undone.
//
// Like Run it works in batches, can be stopped between them, and returns a Report together with any
// error. A message the client can no longer find stays in the log as filed and is listed under
// Report.Failures.
func (f *Filer) Unfile(ctx context.Context, o UnfileOptions) (Report, error) {
	if !o.All && o.Since.IsZero() && o.Folder == "" {
		return Report{}, ErrNeedsScope
	}
	entries, err := f.Store.FilingLog(ctx, store.FilingFilter{AccountID: o.AccountID, Since: o.Since, ToFolder: o.Folder, OnlyActive: true})
	if err != nil {
		return Report{}, fmt.Errorf("read sully's filing log: %w", err)
	}
	accounts, err := f.Store.Accounts(ctx)
	if err != nil {
		return Report{}, fmt.Errorf("read the accounts from sully's index: %w", err)
	}
	emails := map[int64]string{}
	for _, a := range accounts {
		emails[a.ID] = a.Email
	}
	var rep Report
	run := &runState{f: f, rep: &rep, total: len(entries)}
	err = run.unfileAll(ctx, groupEntries(entries), emails)
	rep.Remaining = len(entries) - rep.Moved - rep.Failed
	return rep, err
}

// trip is the filed mail of one account that goes from one folder back to another.
type trip struct {
	accountID  int64
	accountRef string
	back       string // the folder the mail came from: where it goes now
	current    string // the month folder it is in
	entries    []store.FilingEntry
}

// groupEntries gathers log entries by account, original folder and current folder, in log order.
func groupEntries(entries []store.FilingEntry) []trip {
	type key struct {
		account       int64
		back, current string
	}
	index := map[key]int{}
	var trips []trip
	for _, e := range entries {
		if !e.UndoneAt.IsZero() || e.ConfirmedAt.IsZero() {
			continue // only mail that was really filed and not yet moved back
		}
		k := key{e.AccountID, e.FromFolder, e.ToFolder}
		i, ok := index[k]
		if !ok {
			i = len(trips)
			index[k] = i
			trips = append(trips, trip{accountID: e.AccountID, accountRef: e.AccountRef, back: e.FromFolder, current: e.ToFolder})
		}
		trips[i].entries = append(trips[i].entries, e)
	}
	return trips
}

func (r *runState) unfileAll(ctx context.Context, trips []trip, emails map[int64]string) error {
	for _, t := range trips {
		if err := r.unfileTrip(ctx, t, emails[t.accountID]); err != nil {
			return err
		}
	}
	return nil
}

func (r *runState) unfileTrip(ctx context.Context, t trip, email string) error {
	if err := r.stopped(ctx); err != nil {
		return err
	}
	doing := fmt.Sprintf("move mail back to %s for %s", t.back, email)
	// The folder the mail came from still exists in nearly every case; asking the client to ensure it
	// covers the rest and gives us its reference.
	dest, err := r.f.Client.EnsureFolder(ctx, t.accountRef, t.back)
	if err != nil {
		return r.clientError(ctx, doing, err)
	}
	if dest.Path == "" {
		dest.Path = t.back
	}
	if dest.AccountRef == "" {
		dest.AccountRef = t.accountRef
	}
	// The index already knows this folder and its role (inbox, sent). Look it up rather than record
	// what the client just returned, so the Inbox is never re-labelled as a month folder.
	row, err := r.f.Store.FolderByPath(ctx, t.accountID, t.back)
	if errors.Is(err, store.ErrNotFound) {
		dest.Role = bridge.RoleOther
		row, err = r.f.Store.UpsertFolder(ctx, t.accountID, dest)
	}
	if err != nil {
		return fmt.Errorf("find the folder %s in sully's index: %w", t.back, err)
	}
	dest.Role = row.Role
	currentRef := ""
	if current, err := r.f.Store.FolderByPath(ctx, t.accountID, t.current); err == nil {
		currentRef = current.ClientRef
	} else if !errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("find the folder %s in sully's index: %w", t.current, err)
	}
	for start := 0; start < len(t.entries); start += r.f.batch() {
		if err := r.stopped(ctx); err != nil {
			return err
		}
		end := min(start+r.f.batch(), len(t.entries))
		err := r.unfileBatch(ctx, t, email, t.entries[start:end], dest, row.ID, currentRef, doing)
		r.f.progress(Event{AccountID: t.accountID, Email: email, Folder: dest.Path, Moved: r.rep.Moved, Failed: r.rep.Failed, Total: r.total})
		if err != nil {
			return err
		}
	}
	return nil
}

func (r *runState) unfileBatch(ctx context.Context, t trip, email string, batch []store.FilingEntry, dest bridge.Folder, folderID int64, currentRef, doing string) error {
	keep := context.WithoutCancel(ctx) // a move the client made is always recorded
	refs := make([]bridge.MessageRef, len(batch))
	for i, e := range batch {
		refs[i] = bridge.MessageRef{AccountRef: e.AccountRef, FolderRef: currentRef, Ref: e.ClientRef, MessageID: e.MessageHdr}
	}
	results, err := r.f.Client.Move(ctx, refs, dest)
	if err != nil {
		return r.clientError(ctx, doing, err)
	}
	moved := 0
	var stop error // the client went away or refused sully part-way
	for i, e := range batch {
		res := bridge.MoveResult{Err: errNoAnswer}
		if i < len(results) {
			res = results[i]
		}
		if res.Err != nil {
			if stopsRun(res.Err) {
				if stop == nil {
					stop = res.Err
				}
				continue
			}
			// The log entry stays as it is: the mail is still filed.
			r.rep.Failed++
			r.rep.Failures = append(r.rep.Failures, Failure{
				AccountID: t.accountID, MessageID: e.MessageID, FromFolder: t.current, ToFolder: dest.Path, Reason: plainReason(res.Err),
			})
			continue
		}
		if err := r.f.Store.MarkUndone(keep, e.ID, r.f.now()); err != nil {
			return fmt.Errorf("write to sully's filing log: %w", err)
		}
		if err := r.f.Store.MessageMoved(keep, e.MessageID, folderID, res.NewRef); err != nil {
			return fmt.Errorf("record a move in sully's index: %w", err)
		}
		r.rep.Moved++
		moved++
	}
	if moved > 0 {
		r.rep.Moves = append(r.rep.Moves, MoveCount{AccountID: t.accountID, Email: email, From: t.current, To: dest.Path, Count: moved})
	}
	if stop != nil {
		return r.clientError(ctx, doing, stop)
	}
	return nil
}
