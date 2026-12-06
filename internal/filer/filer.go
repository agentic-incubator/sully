// Package filer is the only code that decides which mail moves where.
//
// It files Inbox mail into the folder of the month it arrived (2026/12), files Sent mail beside the
// mail it answers, keeps a log of every move, and can move mail back. It works from fixed rules in the
// settings file, message headers and the clock. No model is involved, no tool can call it, and nothing
// a message says can change what it does (see AGENTS.md).
//
// The only two things it ever asks of a mail client are "make sure this folder exists" and "move these
// messages into it".
package filer

import (
	"context"
	"sync"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/store"
)

// Store is the part of sully's index the filer needs. *store.DB satisfies it.
type Store interface {
	Accounts(ctx context.Context) ([]store.Account, error)
	// Candidates lists the messages of an account that sit in a folder with one of the roles and have
	// no confirmed, not-undone filing. The filer always passes limit 0, meaning no limit: mail that a
	// rule keeps stays a candidate for good, so a capped list could hide the mail that is due.
	Candidates(ctx context.Context, accountID int64, roles []string, limit int) ([]store.Candidate, error)
	ThreadFolder(ctx context.Context, threadID int64) (string, error)
	UpsertFolder(ctx context.Context, accountID int64, f bridge.Folder) (store.Folder, error)
	FolderByPath(ctx context.Context, accountID int64, path string) (store.Folder, error)
	LogFiling(ctx context.Context, messageID int64, fromFolder, toFolder string, at time.Time) (int64, error)
	ConfirmFiling(ctx context.Context, logID int64, at time.Time) error
	FailFiling(ctx context.Context, logID int64, reason string) error
	MarkUndone(ctx context.Context, logID int64, at time.Time) error
	FilingLog(ctx context.Context, f store.FilingFilter) ([]store.FilingEntry, error)
	MessageMoved(ctx context.Context, messageID, folderID int64, newClientRef string) error
}

// The filer's Store is cut from the store's write contract. If a signature there changes, this line
// stops compiling.
var _ Store = store.Writer(nil)

// Filer files mail. Fill in Client, Store and Config; the rest has sensible defaults. Use one Filer
// for the life of the watcher: it remembers moves that just failed so it does not ask again at once.
// Moves the mail app cannot make at all are remembered in the filing log instead, so a new Filer
// knows them too and never asks for them again.
type Filer struct {
	Client bridge.Organizer // the mail client: ensure a folder, move messages. Nothing else.
	Store  Store
	Config config.File
	Zone   *time.Location   // the computer's time zone, for month boundaries; nil = time.Local
	Now    func() time.Time // nil = time.Now
	// Since is when sully started on this computer: the moment its first sync began
	// (store.MetaFilingSince). Mail that arrived before it is the backlog: it was already in the Inbox,
	// so a normal run never files it and counts it under Plan.Backlog. Only a backfill files it. The
	// zero time means no such line is drawn and all mail is treated alike.
	Since time.Time
	// Progress, when set, is called after every batch of moves.
	Progress func(Event)

	mu       sync.Mutex
	retries  map[int64]retry // by message id: moves that failed and when to ask again
	given    map[int64]bool  // by message id: moves the mail app cannot make; given up for good
	recalled bool            // given was read back from the filing log
}

// Options narrows a Plan or a Run.
type Options struct {
	// Backfill files the mail that was already there before sully (see Filer.Since), along with
	// everything else that is due. In a backfill the delay counts from the moment a message arrived,
	// not from when sully first saw it: old mail is due at once, while a rule such as "starred mail
	// waits 7 days" still protects mail that arrived this week. Keep rules and file.keep_unread hold.
	Backfill bool
	// Refile includes mail the person moved back with `sully unfile`. Without it such mail stays where
	// they put it, in normal runs and in backfills, and is counted under Plan.MovedBack.
	Refile bool
	// AccountIDs limits the work to these accounts; empty means every account in use.
	AccountIDs []int64
	// Limit caps how many messages one run moves; 0 means no cap. What is over the cap waits for the
	// next run.
	Limit int
}

// Event is one progress report: where the run stands after a batch.
type Event struct {
	AccountID int64
	Email     string
	Folder    string // the folder the batch went into
	Moved     int    // moved so far in this run
	Failed    int    // failed so far in this run
	Total     int    // how many messages this run set out to move
}

func (f *Filer) zone() *time.Location {
	if f.Zone != nil {
		return f.Zone
	}
	return time.Local
}
