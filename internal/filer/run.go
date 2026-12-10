package filer

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/store"
	"github.com/agentic-incubator/sully/internal/textcut"
)

// Failure is one message the mail client would not move.
type Failure struct {
	AccountID  int64
	MessageID  int64  // message.id in sully's index
	FromFolder string // the folder the message is still in
	ToFolder   string // the folder the move was heading for
	Reason     string
}

// MoveCount is how many messages of one account went from one folder to another.
type MoveCount struct {
	AccountID int64
	Email     string
	From      string // "INBOX" when filing, "2026/12" when moving back
	To        string // "2026/12" when filing, "INBOX" when moving back
	Count     int
}

// Report is what a Run or an Unfile did.
type Report struct {
	Plan      Plan        // what the run set out to do (empty for Unfile)
	Moves     []MoveCount // what was moved, in the order it happened
	Moved     int
	Failed    int
	Failures  []Failure
	Remaining int  // not moved this time though it should be: paused, client closed or over the limit
	Paused    bool // the run was stopped before it finished; run it again to carry on
	// ClientDown means the mail client was not running, so nothing more could be moved. Nothing is
	// lost: the mail is still due and is moved on a later run, once the client is open.
	ClientDown bool
	// NeedsPermission means the computer or the mail client refused sully (a permission is missing),
	// so nothing more could be moved. Nothing is lost and nothing counts as failed: `sully doctor`
	// says which permission to give, and the mail is moved on a later run.
	NeedsPermission bool
}

// errNoAnswer stands in when the mail client returned fewer results than messages.
var errNoAnswer = errors.New("the mail app gave no answer for this message")

// Run files what is due: for each account and month folder it makes sure the folder exists, then
// moves the messages in batches of file.batch per mailbox, writing every move to the filing log.
//
// It returns a Report even when it returns an error. Four errors mean "not finished, run again":
// the context's error when the run was stopped between batches (Report.Paused), an error wrapping
// bridge.ErrClientNotRunning when the mail client is closed (Report.ClientDown), one wrapping
// bridge.ErrPermission when a permission is missing (Report.NeedsPermission), and any other error
// from the client or the index. Running again carries on where it stopped: mail that was moved is no
// longer a candidate, so nothing is done twice.
//
// When the client refuses a whole request for any other reason, every message of that request is
// counted in Report.Failed and listed in Report.Failures, and the run stops.
//
// A single message the client could not move is counted and listed the same way, and asked for again
// after a wait that grows from a minute to an hour. One kind is never asked for again: when the client
// says it will never make the move (its error for that message is a bridge.ErrRefused, a move its
// rules refuse, or a bridge.ErrCopiedNotMoved, a move that ended as a copy, so the message is now in
// both folders). That message is not recorded as filed, it is counted and listed in this run only, its
// reason goes to the filing log, and from then on it shows under Plan.CantMove, also after sully is
// restarted. A second try could only repeat the refusal or make another copy. A plain
// bridge.ErrUnsupported is not of that kind: it is asked for again after the wait.
func (f *Filer) Run(ctx context.Context, o Options) (Report, error) {
	if err := ctx.Err(); err != nil {
		return Report{Paused: true}, err
	}
	work, err := f.decide(ctx, o)
	if err != nil {
		return Report{}, err
	}
	rep := Report{Plan: f.planOf(work)}
	run := &runState{f: f, rep: &rep, total: rep.Plan.Due}
	err = run.fileAll(ctx, work)
	rep.Remaining = rep.Plan.Due - rep.Moved - rep.Failed + rep.Plan.Deferred
	return rep, err
}

// runState carries one run's counters through its batches.
type runState struct {
	f     *Filer
	rep   *Report
	total int
}

// group is the due mail of one account heading for one folder.
type group struct {
	folder string
	items  []decision
}

func (r *runState) fileAll(ctx context.Context, work []accountWork) error {
	for _, w := range work {
		for _, g := range groupByFolder(w.decisions) {
			if err := r.fileGroup(ctx, w.account, g); err != nil {
				return err
			}
		}
	}
	return nil
}

// groupByFolder gathers the due decisions by target folder, folders in name order.
func groupByFolder(decisions []decision) []group {
	index := map[string]int{}
	var groups []group
	for _, d := range decisions {
		if d.verdict != verdictFile {
			continue
		}
		i, ok := index[d.folder]
		if !ok {
			i = len(groups)
			index[d.folder] = i
			groups = append(groups, group{folder: d.folder})
		}
		groups[i].items = append(groups[i].items, d)
	}
	sort.SliceStable(groups, func(i, j int) bool { return groups[i].folder < groups[j].folder })
	return groups
}

// fileGroup ensures one folder and moves one account's due mail into it, a batch per mailbox at a time.
func (r *runState) fileGroup(ctx context.Context, account store.Account, g group) error {
	if err := r.stopped(ctx); err != nil {
		return err
	}
	// The folder first: if the client is closed we find out here, before anything is written to the log.
	target, err := r.f.Client.EnsureFolder(ctx, g.items[0].cand.AccountRef, g.folder)
	if err != nil {
		return r.clientError(ctx, fmt.Sprintf("make the folder %s for %s", g.folder, account.Email), err)
	}
	if target.Path == "" {
		target.Path = g.folder
	}
	if target.AccountRef == "" {
		target.AccountRef = g.items[0].cand.AccountRef
	}
	target.Role = bridge.RoleYearMonth
	row, err := r.f.Store.UpsertFolder(context.WithoutCancel(ctx), account.ID, target)
	if err != nil {
		return fmt.Errorf("record the folder %s in sully's index: %w", target.Path, err)
	}
	for _, source := range groupBySource(g.items) {
		for start := 0; start < len(source); start += r.f.batch() {
			if err := r.stopped(ctx); err != nil {
				return err
			}
			end := min(start+r.f.batch(), len(source))
			err := r.moveBatch(ctx, account, source[start:end], target, row.ID)
			r.f.progress(Event{AccountID: account.ID, Email: account.Email, Folder: target.Path, Moved: r.rep.Moved, Failed: r.rep.Failed, Total: r.total})
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// groupBySource splits a group by the mailbox the messages are in now (Inbox, Sent), keeping order.
func groupBySource(items []decision) [][]decision {
	index := map[string]int{}
	var out [][]decision
	for _, d := range items {
		key := d.cand.FolderRef + "\x00" + d.cand.FolderPath
		i, ok := index[key]
		if !ok {
			i = len(out)
			index[key] = i
			out = append(out, nil)
		}
		out[i] = append(out[i], d)
	}
	return out
}

// batchFilingStore is an optional fast path on Store that writes a batch's filing_log and move
// updates in one SQLite transaction instead of two or three per message.
type batchFilingStore interface {
	LogFilingBatch(ctx context.Context, reqs []store.FilingRequest) ([]int64, error)
	FinishFilingBatch(ctx context.Context, outcomes []store.FilingOutcome) error
}

// moveBatch logs, moves and confirms one batch.
func (r *runState) moveBatch(ctx context.Context, account store.Account, batch []decision, target bridge.Folder, folderID int64) error {
	// Once a batch has started, its bookkeeping is finished even if the run is stopped meanwhile: a move
	// the client made must not go unrecorded.
	keep := context.WithoutCancel(ctx)
	batchStore, hasBatch := r.f.Store.(batchFilingStore)
	logIDs := make([]int64, len(batch))
	refs := make([]bridge.MessageRef, len(batch))
	if hasBatch {
		reqs := make([]store.FilingRequest, len(batch))
		for i, d := range batch {
			reqs[i] = store.FilingRequest{MessageID: d.cand.MessageID, FromFolder: d.cand.FolderPath, ToFolder: target.Path, At: r.f.now()}
			refs[i] = d.cand.Ref()
		}
		var err error
		logIDs, err = batchStore.LogFilingBatch(keep, reqs)
		if err != nil {
			return fmt.Errorf("write to sully's filing log: %w", err)
		}
	} else {
		for i, d := range batch {
			id, err := r.f.Store.LogFiling(keep, d.cand.MessageID, d.cand.FolderPath, target.Path, r.f.now())
			if err != nil {
				return fmt.Errorf("write to sully's filing log: %w", err)
			}
			logIDs[i] = id
			refs[i] = d.cand.Ref()
		}
	}
	doing := fmt.Sprintf("move mail into %s for %s", target.Path, account.Email)
	results, err := r.f.Client.Move(ctx, refs, target)
	if err != nil {
		// Nothing was attempted. Unless the run was stopped mid-call (then we can't know), say so on
		// the rows just logged, so the log has no requests left hanging. A closed client or a missing
		// permission is not a failure of these messages: they stay due and are moved on a later run.
		// Anything else is counted against each message of the request, and sully waits before asking
		// for them again.
		if ctx.Err() == nil {
			reason := plainReason(err)
			if hasBatch {
				outcomes := make([]store.FilingOutcome, len(logIDs))
				for i, id := range logIDs {
					outcomes[i] = store.FilingOutcome{LogID: id, FailReason: reason}
				}
				if ferr := batchStore.FinishFilingBatch(keep, outcomes); ferr != nil {
					return fmt.Errorf("write to sully's filing log: %w", ferr)
				}
				if !stopsRun(err) {
					for i := range logIDs {
						r.failed(account, batch[i], target.Path, err)
					}
				}
			} else {
				for i, id := range logIDs {
					if ferr := r.f.Store.FailFiling(keep, id, reason); ferr != nil {
						return fmt.Errorf("write to sully's filing log: %w", ferr)
					}
					if !stopsRun(err) {
						r.failed(account, batch[i], target.Path, err)
					}
				}
			}
		}
		return r.clientError(ctx, doing, err)
	}
	moved := 0
	var stop error // the client went away or refused sully part-way: the reason the run ends here
	if hasBatch {
		outcomes := make([]store.FilingOutcome, len(batch))
		for i, d := range batch {
			res := bridge.MoveResult{Err: errNoAnswer}
			if i < len(results) {
				res = results[i]
			}
			if res.Err != nil {
				final := cantMove(res.Err)
				reason := plainReason(res.Err)
				if final {
					reason = notAgainReason(res.Err)
				}
				outcomes[i] = store.FilingOutcome{LogID: logIDs[i], FailReason: reason}
				continue
			}
			outcomes[i] = store.FilingOutcome{
				LogID: logIDs[i], MessageID: d.cand.MessageID, FolderID: folderID, NewClientRef: res.NewRef, ConfirmedAt: r.f.now(),
			}
		}
		if err := batchStore.FinishFilingBatch(keep, outcomes); err != nil {
			return fmt.Errorf("write to sully's filing log: %w", err)
		}
		for i, d := range batch {
			res := bridge.MoveResult{Err: errNoAnswer}
			if i < len(results) {
				res = results[i]
			}
			if res.Err != nil {
				final := cantMove(res.Err)
				switch {
				case stopsRun(res.Err):
					if stop == nil {
						stop = res.Err
					}
				case final:
					r.f.noteCantMove(d.cand.MessageID)
					r.count(account, d, target.Path, outcomes[i].FailReason)
				default:
					r.failed(account, d, target.Path, res.Err)
				}
				continue
			}
			r.f.noteMoved(d.cand.MessageID)
			r.rep.Moved++
			moved++
		}
	} else {
		for i, d := range batch {
			res := bridge.MoveResult{Err: errNoAnswer}
			if i < len(results) {
				res = results[i]
			}
			if res.Err != nil {
				// A move the mail app cannot make is asked for this once and never again: the reason
				// written here is how a later run, or a restarted sully, knows (see retry.go).
				final := cantMove(res.Err)
				reason := plainReason(res.Err)
				if final {
					reason = notAgainReason(res.Err)
				}
				if ferr := r.f.Store.FailFiling(keep, logIDs[i], reason); ferr != nil {
					return fmt.Errorf("write to sully's filing log: %w", ferr)
				}
				switch {
				case stopsRun(res.Err):
					if stop == nil {
						stop = res.Err // not this message's fault: it stays due
					}
				case final:
					r.f.noteCantMove(d.cand.MessageID)
					r.count(account, d, target.Path, reason)
				default:
					r.failed(account, d, target.Path, res.Err)
				}
				continue
			}
			at := r.f.now()
			if err := r.f.Store.ConfirmFiling(keep, logIDs[i], at); err != nil {
				return fmt.Errorf("write to sully's filing log: %w", err)
			}
			if err := r.f.Store.MessageMoved(keep, d.cand.MessageID, folderID, res.NewRef); err != nil {
				return fmt.Errorf("record a move in sully's index: %w", err)
			}
			r.f.noteMoved(d.cand.MessageID)
			r.rep.Moved++
			moved++
		}
	}
	if moved > 0 {
		r.rep.Moves = append(r.rep.Moves, MoveCount{AccountID: account.ID, Email: account.Email, From: batch[0].cand.FolderPath, To: target.Path, Count: moved})
	}
	if stop != nil {
		return r.clientError(ctx, doing, stop)
	}
	return nil
}

// stopsRun reports whether an error from the mail client is about the client as a whole, not about one
// message: it is closed, or sully lacks a permission. The run ends and no message counts as failed.
func stopsRun(err error) bool {
	return errors.Is(err, bridge.ErrClientNotRunning) || errors.Is(err, bridge.ErrPermission)
}

// failed counts one message the client would not move, and makes sully wait before asking again.
func (r *runState) failed(account store.Account, d decision, toFolder string, err error) {
	r.f.noteFailure(d.cand.MessageID, r.f.now())
	r.count(account, d, toFolder, plainReason(err))
}

// count adds one message that was not moved to the report, with the reason the person reads.
func (r *runState) count(account store.Account, d decision, toFolder, reason string) {
	r.rep.Failed++
	r.rep.Failures = append(r.rep.Failures, Failure{
		AccountID: account.ID, MessageID: d.cand.MessageID, FromFolder: d.cand.FolderPath, ToFolder: toFolder, Reason: reason,
	})
}

// stopped reports the context's error and marks the run paused, so a long backfill can be stopped
// between batches and carried on later.
func (r *runState) stopped(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		r.rep.Paused = true
		return err
	}
	return nil
}

// clientError words an error from the mail client and notes on the report why the run ended.
func (r *runState) clientError(ctx context.Context, doing string, err error) error {
	switch {
	case ctx.Err() != nil:
		r.rep.Paused = true
		return ctx.Err()
	case errors.Is(err, bridge.ErrClientNotRunning):
		r.rep.ClientDown = true
		return fmt.Errorf("could not %s: %w. Open your mail app; sully files the waiting mail once it is open", doing, err)
	case errors.Is(err, bridge.ErrPermission):
		r.rep.NeedsPermission = true
		return fmt.Errorf("could not %s: %w. Run `sully doctor` to see which permission is missing; sully files the waiting mail once it has it", doing, err)
	}
	return fmt.Errorf("could not %s: %w", doing, err)
}

func (f *Filer) batch() int {
	if f.Config.Batch > 0 {
		return f.Config.Batch
	}
	return 200
}

func (f *Filer) progress(e Event) {
	if f.Progress != nil {
		f.Progress(e)
	}
}

// plainReason turns a mail client's error into words for the filing log and the person.
func plainReason(err error) string {
	switch {
	case errors.Is(err, bridge.ErrClientNotRunning):
		return "the mail app was not running; sully tries again when it is open"
	case errors.Is(err, bridge.ErrPermission):
		return "the mail app refused; run `sully doctor` to check sully's permissions"
	case errors.Is(err, bridge.ErrNotFound):
		return "the mail app could not find this message; it may have been moved or deleted"
	case errors.Is(err, bridge.ErrUnsupported), errors.Is(err, bridge.ErrRefused), errors.Is(err, bridge.ErrCopiedNotMoved):
		// The mail app's own words say what it cannot do: nothing at all on this computer, a move its
		// rules refuse, or a move that ended as a copy.
		return "the mail app can't make this move: " + cut(err.Error())
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return "stopped before the mail app answered"
	}
	return "the mail app could not move it: " + cut(err.Error())
}

// cut keeps a mail client's words short enough for one line of the filing log.
func cut(text string) string {
	text, _ = textcut.Bytes(text, 200)
	return text
}
