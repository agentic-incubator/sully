// Package archive is the archive pass: on Gmail accounts in Apple Mail, it takes the mail sully filed
// out of the Inbox, one message at a time.
//
// Why it exists: on Gmail, Apple Mail's scripting can only add a label. A message sully files into
// 2026/12 gets that label and stays in the Inbox as well; the filing log keeps that try as "labelled
// but still in the Inbox". Mail's own Archive command takes the Inbox label off and keeps the others,
// so the pass asks the bridge to use it (bridge.Archiver), for exactly those messages and nothing else.
//
// It works from fixed rules and sully's filing log, never from a tool call or anything a message says.
// It runs only when the person runs `sully archive` or turned on a schedule for it (archive.every).
// Outlook, Exchange and every other account are left alone: their moves are real moves. Thunderbird
// moves Gmail mail out of the Inbox itself, so it needs no pass.
//
// It is strict: one message at a time; a message is only touched while Mail's own index shows it in
// the Inbox with its month label; and the first thing that does not go exactly as planned stops the
// whole run (bridge.ErrUnexpected, a missing permission, Mail closed).
package archive

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/filer"
	"github.com/agentic-incubator/sully/internal/store"
)

// Store is the part of sully's index the pass needs. *store.DB satisfies it.
type Store interface {
	Accounts(ctx context.Context) ([]store.Account, error)
	FilingLog(ctx context.Context, f store.FilingFilter) ([]store.FilingEntry, error)
	ConfirmFiling(ctx context.Context, logID int64, at time.Time) error
	FolderByPath(ctx context.Context, accountID int64, path string) (store.Folder, error)
	MessageMoved(ctx context.Context, messageID, folderID int64, newClientRef string) error
}

var _ Store = store.Writer(nil)

// Pass runs the archive pass. Fill in Store and For.
type Pass struct {
	Store Store
	// For returns the archiver of the mail app an account is in. bridge.ErrUnsupported means that
	// mail app needs no archive pass (Thunderbird).
	For func(ctx context.Context, account store.Account) (bridge.Archiver, error)
	// Lock, when set, is held around each message's archive, so it never runs at the same moment as
	// filing. It returns the function that lets go.
	Lock func(ctx context.Context) (func(), error)
	Now  func() time.Time
	// Sleep waits between batches when adaptive back-pressure pauses for Mail's sync queue.
	// nil uses a context-aware timer.
	Sleep func(context.Context, time.Duration) error
	// Progress, when set, is told about each message as it is done (or would be, in a dry run).
	Progress func(Item)
}

// Options narrows a run.
type Options struct {
	DryRun     bool    // list what would be archived; ask the mail app for nothing
	AccountIDs []int64 // only these accounts; empty means every Gmail account in use
	Limit      int     // the most messages one run archives; 0 means no cap
}

// Outcomes of one message.
const (
	WouldArchive = "would archive"
	Archived     = "archived"
	Skipped      = "left alone"
	Failed       = "stopped here"
)

// Item is one message of a run. It names the account and the folder, never anything from the message.
type Item struct {
	AccountID int64
	Email     string
	Folder    string // the month folder, whose label it keeps
	Outcome   string // WouldArchive, Archived, Skipped or Failed
	Reason    string // for Skipped and Failed
}

// AccountCount is one account's share of a run.
type AccountCount struct {
	AccountID int64
	Email     string
	Waiting   int // filed by sully and still in the Inbox, as Mail shows it now
	Archived  int
	Skipped   int
}

// Report is what a run did.
type Report struct {
	DryRun    bool
	Accounts  []AccountCount
	Items     []Item
	Waiting   int // in all accounts, before this run
	Archived  int
	Skipped   int
	Remaining int // still waiting after this run: over the limit, or not reached because it stopped
	// NotNeeded lists the Gmail accounts whose mail app moves Gmail mail out of the Inbox itself.
	NotNeeded []string
	// Stopped means the run ended early; Reason says why in the person's words.
	Stopped         bool
	Reason          string
	NeedsPermission bool // a permission is missing; `sully doctor` says which
	ClientDown      bool // Mail is closed
	Paused          bool // the run was told to stop between messages
}

// waiting is one message the log says sully filed and that may still be in the Inbox.
type waiting struct {
	entry   store.FilingEntry
	account store.Account
	arch    bridge.Archiver
}

// Run archives what is waiting, oldest filing first, up to Options.Limit. It returns a Report even
// with an error. The error is the reason the run stopped: a missing permission (wrapping
// bridge.ErrPermission), Mail closed, bridge.ErrUnexpected, the index, or the context.
func (p *Pass) Run(ctx context.Context, o Options) (Report, error) {
	rep := Report{DryRun: o.DryRun}
	work, err := p.find(ctx, o, &rep)
	if err != nil {
		// Nothing was asked of the mail app, and what is waiting is not known.
		rep.Stopped, rep.Reason = true, plain(err)
		rep.NeedsPermission = errors.Is(err, bridge.ErrPermission)
		rep.ClientDown = errors.Is(err, bridge.ErrClientNotRunning)
		rep.Paused = errors.Is(err, context.Canceled)
		return rep, err
	}
	at := map[int64]int{}
	for _, w := range work {
		if _, ok := at[w.account.ID]; !ok {
			at[w.account.ID] = len(rep.Accounts)
			rep.Accounts = append(rep.Accounts, AccountCount{AccountID: w.account.ID, Email: w.account.Email})
		}
	}
	done := 0
	pacer := newBatchPacer()
	for i := 0; i < len(work); {
		if err := ctx.Err(); err != nil {
			rep.Paused, rep.Stopped, rep.Reason = true, true, "stopped before this message"
			rep.Remaining = rep.Waiting - rep.Archived - rep.Skipped
			return rep, err
		}
		if o.Limit > 0 && done >= o.Limit {
			rep.Remaining = rep.Waiting - done - rep.Skipped
			return rep, nil
		}
		if o.DryRun {
			w := work[i]
			p.note(&rep, Item{AccountID: w.account.ID, Email: w.account.Email, Folder: w.entry.ToFolder, Outcome: WouldArchive})
			done++
			i++
			continue
		}

		// When the archiver supports batched viewer archiving and at least two consecutive items
		// belong to the same account (within Limit), archive them in one paced batch.
		batchArch, canBatch := work[i].arch.(bridge.BatchArchiver)
		remainingCap := len(work) - i
		if o.Limit > 0 {
			remainingCap = min(remainingCap, o.Limit-done)
		}
		if canBatch && remainingCap >= 2 && pacer.size >= 2 {
			end := i + 1
			maxEnd := min(i+pacer.size, i+remainingCap)
			for end < maxEnd && work[end].account.ID == work[i].account.ID && work[end].arch == work[i].arch {
				end++
			}
			if end-i >= 2 {
				chunk := work[i:end]
				lag, fallbacks, err := p.runBatch(ctx, batchArch, chunk, &rep, at, &done)
				if err != nil {
					rep.Stopped, rep.Reason = true, plain(err)
					rep.NeedsPermission = errors.Is(err, bridge.ErrPermission)
					rep.ClientDown = errors.Is(err, bridge.ErrClientNotRunning)
					rep.Paused = errors.Is(err, context.Canceled)
					rep.Remaining = rep.Waiting - rep.Archived - rep.Skipped
					return rep, err
				}
				// Any item excluded from the batch (partial Inbox thread, viewer fallback) runs
				// safely one message at a time through its own window.
				for _, fw := range fallbacks {
					if o.Limit > 0 && done >= o.Limit {
						rep.Remaining = rep.Waiting - done - rep.Skipped
						return rep, nil
					}
					if err := p.runOneItem(ctx, fw, &rep, at, &done); err != nil {
						return rep, err
					}
				}
				i = end
				_, pause := pacer.observe(lag)
				if pause > 0 && i < len(work) && (o.Limit == 0 || done < o.Limit) {
					if err := p.sleep(ctx, pause); err != nil {
						rep.Paused, rep.Stopped, rep.Reason = true, true, "stopped between batches"
						rep.Remaining = rep.Waiting - rep.Archived - rep.Skipped
						return rep, err
					}
				}
				continue
			}
		}

		if err := p.runOneItem(ctx, work[i], &rep, at, &done); err != nil {
			return rep, err
		}
		i++
	}
	if o.DryRun {
		rep.Remaining = rep.Waiting - done
	}
	return rep, nil
}

func (p *Pass) runOneItem(ctx context.Context, w waiting, rep *Report, at map[int64]int, done *int) error {
	count := &rep.Accounts[at[w.account.ID]]
	item := Item{AccountID: w.account.ID, Email: w.account.Email, Folder: w.entry.ToFolder}
	err := p.one(ctx, w)
	switch {
	case err == nil:
		item.Outcome = Archived
		rep.Archived++
		count.Archived++
		*done++
	case errors.Is(err, bridge.ErrNotFound) || errors.Is(err, bridge.ErrRefused):
		// Nothing was asked of Mail: the message left the Inbox meanwhile, or it is one sully
		// leaves alone on purpose.
		item.Outcome, item.Reason = Skipped, plain(err)
		rep.Skipped++
		count.Skipped++
	default:
		item.Outcome, item.Reason = Failed, plain(err)
		p.note(rep, item)
		rep.Stopped, rep.Reason = true, plain(err)
		rep.NeedsPermission = errors.Is(err, bridge.ErrPermission)
		rep.ClientDown = errors.Is(err, bridge.ErrClientNotRunning)
		rep.Paused = errors.Is(err, context.Canceled)
		rep.Remaining = rep.Waiting - rep.Archived - rep.Skipped
		return err
	}
	p.note(rep, item)
	return nil
}

type batchArchiveStore interface {
	ConfirmArchiveBatch(ctx context.Context, items []store.ArchiveConfirm) error
}

func (p *Pass) runBatch(ctx context.Context, batchArch bridge.BatchArchiver, chunk []waiting, rep *Report, at map[int64]int, done *int) (time.Duration, []waiting, error) {
	checks := make([]bridge.InboxCheck, len(chunk))
	for i, w := range chunk {
		checks[i] = bridge.InboxCheck{
			Ref:   bridge.MessageRef{AccountRef: w.account.ClientRef, Ref: w.entry.ClientRef, MessageID: w.entry.MessageHdr},
			Label: w.entry.ToFolder,
		}
	}
	var release func()
	if p.Lock != nil {
		var err error
		release, err = p.Lock(ctx)
		if err != nil {
			return 0, nil, err
		}
	}
	res, err := batchArch.ArchiveBatch(ctx, checks)
	if release != nil {
		release()
	}
	if err != nil {
		w := chunk[0]
		p.note(rep, Item{AccountID: w.account.ID, Email: w.account.Email, Folder: w.entry.ToFolder, Outcome: Failed, Reason: plain(err)})
		return 0, nil, err
	}

	var archived []waiting
	var fallbacks []waiting
	for i, w := range chunk {
		var itemErr error
		if i < len(res.ItemErrs) {
			itemErr = res.ItemErrs[i]
		}
		switch {
		case itemErr == nil:
			archived = append(archived, w)
		case errors.Is(itemErr, bridge.ErrBatchFallback):
			fallbacks = append(fallbacks, w)
		case errors.Is(itemErr, bridge.ErrNotFound) || errors.Is(itemErr, bridge.ErrRefused):
			count := &rep.Accounts[at[w.account.ID]]
			rep.Skipped++
			count.Skipped++
			p.note(rep, Item{AccountID: w.account.ID, Email: w.account.Email, Folder: w.entry.ToFolder, Outcome: Skipped, Reason: plain(itemErr)})
		default:
			p.note(rep, Item{AccountID: w.account.ID, Email: w.account.Email, Folder: w.entry.ToFolder, Outcome: Failed, Reason: plain(itemErr)})
			return 0, nil, itemErr
		}
	}
	if len(archived) > 0 {
		keep := context.WithoutCancel(ctx)
		if err := p.confirmArchived(keep, archived); err != nil {
			return 0, nil, err
		}
		for _, w := range archived {
			count := &rep.Accounts[at[w.account.ID]]
			rep.Archived++
			count.Archived++
			*done++
			p.note(rep, Item{AccountID: w.account.ID, Email: w.account.Email, Folder: w.entry.ToFolder, Outcome: Archived})
		}
	}
	return res.Lag, fallbacks, nil
}

func (p *Pass) confirmArchived(ctx context.Context, archived []waiting) error {
	now := p.now()
	if batchStore, ok := p.Store.(batchArchiveStore); ok {
		items := make([]store.ArchiveConfirm, len(archived))
		for i, w := range archived {
			items[i] = store.ArchiveConfirm{
				LogID:       w.entry.ID,
				MessageID:   w.entry.MessageID,
				AccountID:   w.account.ID,
				ToFolder:    w.entry.ToFolder,
				ConfirmedAt: now,
				NeedConfirm: w.entry.ConfirmedAt.IsZero(),
			}
		}
		if err := batchStore.ConfirmArchiveBatch(ctx, items); err != nil {
			return fmt.Errorf("the messages were archived, but sully could not write that in its index: %w", err)
		}
		return nil
	}
	for _, w := range archived {
		if w.entry.ConfirmedAt.IsZero() {
			if err := p.Store.ConfirmFiling(ctx, w.entry.ID, now); err != nil {
				return fmt.Errorf("the message was archived, but sully could not write that in its filing log: %w", err)
			}
		}
		folder, err := p.Store.FolderByPath(ctx, w.account.ID, w.entry.ToFolder)
		if err != nil {
			return fmt.Errorf("the message was archived, but sully could not find %s in its index: %w", w.entry.ToFolder, err)
		}
		if err := p.Store.MessageMoved(ctx, w.entry.MessageID, folder.ID, ""); err != nil {
			return fmt.Errorf("the message was archived, but sully could not record where it is now: %w", err)
		}
	}
	return nil
}

func (p *Pass) sleep(ctx context.Context, d time.Duration) error {
	if p.Sleep != nil {
		return p.Sleep(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (p *Pass) note(rep *Report, item Item) {
	rep.Items = append(rep.Items, item)
	if p.Progress != nil {
		p.Progress(item)
	}
}

// one archives one message under the lock, then records it in the index.
func (p *Pass) one(ctx context.Context, w waiting) error {
	ref := bridge.MessageRef{AccountRef: w.account.ClientRef, Ref: w.entry.ClientRef, MessageID: w.entry.MessageHdr}
	if p.Lock != nil {
		release, err := p.Lock(ctx)
		if err != nil {
			return err
		}
		defer release()
	}
	if err := w.arch.Archive(ctx, ref, w.entry.ToFolder); err != nil {
		return err
	}
	// The filing is now what it was meant to be: the message is in its month folder only. Record it as
	// sully's own move, so the next look at the Inbox does not take it for one the person made.
	keep := context.WithoutCancel(ctx)
	if w.entry.ConfirmedAt.IsZero() {
		if err := p.Store.ConfirmFiling(keep, w.entry.ID, p.now()); err != nil {
			return fmt.Errorf("the message was archived, but sully could not write that in its filing log: %w", err)
		}
	}
	folder, err := p.Store.FolderByPath(keep, w.account.ID, w.entry.ToFolder)
	if err != nil {
		return fmt.Errorf("the message was archived, but sully could not find %s in its index: %w", w.entry.ToFolder, err)
	}
	if err := p.Store.MessageMoved(keep, w.entry.MessageID, folder.ID, ""); err != nil {
		return fmt.Errorf("the message was archived, but sully could not record where it is now: %w", err)
	}
	return nil
}

// find lists, oldest filing first, the messages the filing log says sully filed out of a Gmail Inbox
// and that Mail still shows in the Inbox with their month label. It fills in Waiting and NotNeeded.
func (p *Pass) find(ctx context.Context, o Options, rep *Report) ([]waiting, error) {
	accounts, err := p.Store.Accounts(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the accounts from sully's index: %w", err)
	}
	byID := map[int64]store.Account{}
	for _, a := range accounts {
		if !a.Enabled || a.Provider != bridge.ProviderGmail {
			continue
		}
		if len(o.AccountIDs) > 0 && !slices.Contains(o.AccountIDs, a.ID) {
			continue
		}
		byID[a.ID] = a
	}
	entries, err := p.Store.FilingLog(ctx, store.FilingFilter{})
	if err != nil {
		return nil, fmt.Errorf("read sully's filing log: %w", err)
	}
	seen := map[int64]bool{}
	var latest []store.FilingEntry
	for _, e := range entries { // newest first: the first entry of a message is its latest
		if seen[e.MessageID] {
			continue
		}
		seen[e.MessageID] = true
		if _, ok := byID[e.AccountID]; ok && filedOutOfInbox(e) {
			latest = append(latest, e)
		}
	}
	sort.SliceStable(latest, func(i, j int) bool {
		if !latest[i].RequestedAt.Equal(latest[j].RequestedAt) {
			return latest[i].RequestedAt.Before(latest[j].RequestedAt)
		}
		return latest[i].ID < latest[j].ID
	})

	archivers := map[int64]bridge.Archiver{}
	notNeeded := map[int64]bool{}
	var candidates []waiting
	for _, e := range latest {
		a := byID[e.AccountID]
		if notNeeded[a.ID] {
			continue
		}
		arch, ok := archivers[a.ID]
		if !ok {
			arch, err = p.For(ctx, a)
			if errors.Is(err, bridge.ErrUnsupported) {
				notNeeded[a.ID] = true
				rep.NotNeeded = append(rep.NotNeeded, a.Email)
				continue
			}
			if err != nil {
				return nil, err
			}
			archivers[a.ID] = arch
		}
		candidates = append(candidates, waiting{entry: e, account: a, arch: arch})
	}

	// Group by archiver so a bridge that supports bulk lookups checks all waiting messages in one
	// pass instead of one query per message. Preserve oldest-first order in out.
	keep := make([]bool, len(candidates))
	byArch := map[bridge.Archiver][]int{}
	var archOrder []bridge.Archiver
	for i, c := range candidates {
		if _, ok := byArch[c.arch]; !ok {
			archOrder = append(archOrder, c.arch)
		}
		byArch[c.arch] = append(byArch[c.arch], i)
	}
	for _, arch := range archOrder {
		idxs := byArch[arch]
		if bulk, ok := arch.(bridge.BulkInboxChecker); ok {
			checks := make([]bridge.InboxCheck, len(idxs))
			for j, i := range idxs {
				c := candidates[i]
				checks[j] = bridge.InboxCheck{
					Ref:   bridge.MessageRef{AccountRef: c.account.ClientRef, Ref: c.entry.ClientRef, MessageID: c.entry.MessageHdr},
					Label: c.entry.ToFolder,
				}
			}
			there, err := bulk.InboxWithLabels(ctx, checks)
			if err != nil {
				return nil, fmt.Errorf("could not look in your mail app for what is waiting: %w", err)
			}
			for j, i := range idxs {
				if j < len(there) && there[j] {
					keep[i] = true
				}
			}
			continue
		}
		for _, i := range idxs {
			c := candidates[i]
			ref := bridge.MessageRef{AccountRef: c.account.ClientRef, Ref: c.entry.ClientRef, MessageID: c.entry.MessageHdr}
			there, err := arch.InboxWithLabel(ctx, ref, c.entry.ToFolder)
			switch {
			case errors.Is(err, bridge.ErrRefused):
				// Not Gmail after all, as Mail sees it, or no way to find it again: leave it alone.
				continue
			case err != nil:
				return nil, fmt.Errorf("could not look in your mail app for what is waiting: %w", err)
			case there:
				keep[i] = true
			}
		}
	}
	var out []waiting
	for i, c := range candidates {
		if keep[i] {
			out = append(out, c)
		}
	}
	rep.Waiting = len(out)
	return out, nil
}

// filedOutOfInbox reports whether a log entry is a filing out of the Inbox that the mail app could only
// label: not confirmed, not undone. Only those are archived. Once archived, the entry is confirmed, so a
// message the person later brings back to the Inbox (on Gmail, `sully unfile` or their own hand only
// adds the Inbox label again) is never taken out a second time.
func filedOutOfInbox(e store.FilingEntry) bool {
	return e.ToFolder != "" && filer.LabelledInInbox(e)
}

func (p *Pass) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

// plain says why a message was left alone or the run stopped, in the person's words.
func plain(err error) string {
	switch {
	case errors.Is(err, bridge.ErrClientNotRunning):
		return "Mail is not open; open it and run this again"
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return "stopped before Mail was asked"
	}
	return err.Error()
}
