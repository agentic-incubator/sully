package filer

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/store"
)

// FolderCount is how many messages go, or went, into one folder.
type FolderCount struct {
	Folder string
	Inbox  int // from the Inbox
	Sent   int // from Sent
}

// Total returns Inbox plus Sent.
func (c FolderCount) Total() int { return c.Inbox + c.Sent }

// RuleCount is how many messages one filing rule keeps where they are.
type RuleCount struct {
	Rule    int    // the rule's position in the settings file, counting from 1
	Summary string // the rule in a few words: "from boss@example.com"
	Count   int
}

// AccountPlan is the plan for one account.
type AccountPlan struct {
	AccountID int64
	Email     string
	Provider  string
	Folders   []FolderCount // what is due, by month folder, oldest folder name first
	Kept      []RuleCount   // what rules keep back, by rule
	Due       int           // due now: the sum of Folders
	KeptCount int           // kept by rules: the sum of Kept
	NotDue    int           // waiting for the delay to pass
	Unread    int           // waiting to be read (file.keep_unread)
	Undated   int           // left alone because they have no usable date
	Retrying  int           // a move failed a moment ago; waiting before asking again
	Deferred  int           // due, but over this run's limit
	MovedBack int           // moved back by you with `sully unfile`; left alone unless Options.Refile
	Backlog   int           // already in the Inbox before sully started; filed only by a backfill
	// CantMove counts mail the mail app said it cannot move, or copied instead of moving. sully asked
	// once, wrote the reason to the filing log, and does not ask again: it stays where it is.
	CantMove int
}

// Plan is a dry run: what a Run with the same options would do, without asking the mail client for
// anything.
type Plan struct {
	Accounts  []AccountPlan
	Due       int
	KeptCount int
	NotDue    int
	Unread    int
	Undated   int
	Retrying  int
	Deferred  int
	MovedBack int // held back: moved back by you with `sully unfile`
	Backlog   int // already in the Inbox before sully started; use backfill
	CantMove  int // the mail app cannot move it, or copied it instead; asked once, never again
}

func (f *Filer) now() time.Time {
	if f.Now != nil {
		return f.Now()
	}
	return time.Now()
}

// accountWork is every decision for one account.
type accountWork struct {
	account   store.Account
	decisions []decision
}

// Plan is the dry run behind `sully file --dry-run` and `sully file --backfill`: counts per account
// and month folder, what each rule keeps back, and what is not due yet. It reads sully's index and
// asks the mail client for nothing.
func (f *Filer) Plan(ctx context.Context, o Options) (Plan, error) {
	work, err := f.decide(ctx, o)
	if err != nil {
		return Plan{}, err
	}
	return f.planOf(work), nil
}

// decide judges every candidate of every account in use. It is shared by Plan and Run, so a dry run
// and the real run can't disagree.
func (f *Filer) decide(ctx context.Context, o Options) ([]accountWork, error) {
	if err := f.Config.Validate(); err != nil {
		return nil, err
	}
	// First, which mail an earlier run found the mail app cannot move: without that, a restarted
	// watcher would ask for it again.
	if err := f.recall(ctx); err != nil {
		return nil, err
	}
	accounts, err := f.Store.Accounts(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the accounts from sully's index: %w", err)
	}
	roles := []string{bridge.RoleInbox}
	if f.Config.Sent {
		roles = append(roles, bridge.RoleSent)
	}
	type candidateOptionsStore interface {
		CandidatesWithOptions(ctx context.Context, accountID int64, roles []string, limit int, opts store.CandidateOptions) ([]store.Candidate, error)
	}
	candOpts := store.CandidateOptions{}
	for _, r := range f.Config.Rules {
		if len(r.Label) > 0 {
			candOpts.NeedLabels = true
		}
		if len(r.To) > 0 {
			candOpts.NeedRecipients = true
		}
	}
	now := f.now()
	left := o.Limit
	var work []accountWork
	for _, a := range accounts {
		if !f.uses(a, o) {
			continue
		}
		var cands []store.Candidate
		var err error
		if fast, ok := f.Store.(candidateOptionsStore); ok {
			cands, err = fast.CandidatesWithOptions(ctx, a.ID, roles, 0, candOpts)
		} else {
			cands, err = f.Store.Candidates(ctx, a.ID, roles, 0)
		}
		if err != nil {
			return nil, fmt.Errorf("read the mail waiting to be filed for %s: %w", a.Email, err)
		}
		decisions, err := f.judgeAll(ctx, cands, now, o)
		if err != nil {
			return nil, err
		}
		if o.Limit > 0 {
			for i := range decisions {
				if decisions[i].verdict != verdictFile {
					continue
				}
				if left == 0 {
					decisions[i].verdict = verdictDeferred
					continue
				}
				left--
			}
		}
		work = append(work, accountWork{account: a, decisions: decisions})
	}
	return work, nil
}

// uses reports whether the filer works on this account: one the person chose, at Gmail or Outlook.
func (f *Filer) uses(a store.Account, o Options) bool {
	if !a.Enabled || (a.Provider != bridge.ProviderGmail && a.Provider != bridge.ProviderOutlook) {
		return false
	}
	if len(o.AccountIDs) == 0 {
		return true
	}
	for _, id := range o.AccountIDs {
		if id == a.ID {
			return true
		}
	}
	return false
}

// judgeAll decides every candidate of one account, oldest first, and picks each one's folder. Inbox
// mail goes to the month it arrived. Sent mail goes beside the mail it answers.
func (f *Filer) judgeAll(ctx context.Context, cands []store.Candidate, now time.Time, o Options) ([]decision, error) {
	sort.SliceStable(cands, func(i, j int) bool {
		if !cands[i].Received.Equal(cands[j].Received) {
			return cands[i].Received.Before(cands[j].Received)
		}
		return cands[i].MessageID < cands[j].MessageID
	})
	decisions := make([]decision, 0, len(cands))
	// Where the Inbox mail of this run is heading, so a reply in Sent can follow it even when nothing
	// of the thread has been filed yet (the usual case in a backfill).
	byHeader := map[string]string{}
	byThread := map[int64][]heading{}
	for _, c := range cands {
		if c.FolderRole == bridge.RoleSent {
			continue
		}
		d := f.judge(c, now, o)
		if d.folder != "" {
			if c.MessageHdr != "" {
				byHeader[c.MessageHdr] = d.folder
			}
			if c.ThreadID != 0 {
				byThread[c.ThreadID] = append(byThread[c.ThreadID], heading{c.Received, d.folder})
			}
		}
		decisions = append(decisions, d)
	}
	for _, c := range cands {
		if c.FolderRole != bridge.RoleSent {
			continue
		}
		d := f.judge(c, now, o)
		if d.folder != "" {
			folder, err := f.sentFolder(ctx, c, byHeader, byThread, d.folder)
			if err != nil {
				return nil, err
			}
			d.folder = folder
		}
		decisions = append(decisions, d)
	}
	return decisions, nil
}

// heading is where one Inbox message of a thread is going.
type heading struct {
	received time.Time
	folder   string
}

// sentFolder picks the month folder for a message in Sent: the folder of the mail it answers, so a
// month folder holds both sides of a conversation. In order: the message it replies to, when that one
// is being filed in this run; the latest mail of its thread in this run that arrived before it; the
// folder its thread already uses; and, for mail that answers nothing, the month it was sent.
func (f *Filer) sentFolder(ctx context.Context, c store.Candidate, byHeader map[string]string, byThread map[int64][]heading, ownMonth string) (string, error) {
	if c.InReplyTo != "" {
		if folder, ok := byHeader[c.InReplyTo]; ok {
			return folder, nil
		}
	}
	if c.ThreadID != 0 {
		folder := ""
		for _, h := range byThread[c.ThreadID] { // oldest first
			if !h.received.After(c.Received) {
				folder = h.folder
			}
		}
		if folder != "" {
			return folder, nil
		}
		used, err := f.Store.ThreadFolder(ctx, c.ThreadID)
		if err != nil {
			return "", fmt.Errorf("look up the folder of a conversation in sully's index: %w", err)
		}
		if used != "" {
			return used, nil
		}
	}
	return ownMonth, nil
}

// planOf counts the decisions.
func (f *Filer) planOf(work []accountWork) Plan {
	var p Plan
	for _, w := range work {
		ap := AccountPlan{AccountID: w.account.ID, Email: w.account.Email, Provider: w.account.Provider}
		folders := map[string]*FolderCount{}
		kept := map[int]int{}
		for _, d := range w.decisions {
			switch d.verdict {
			case verdictFile:
				fc := folders[d.folder]
				if fc == nil {
					fc = &FolderCount{Folder: d.folder}
					folders[d.folder] = fc
				}
				if d.cand.FolderRole == bridge.RoleSent {
					fc.Sent++
				} else {
					fc.Inbox++
				}
				ap.Due++
			case verdictKept:
				kept[d.rule]++
				ap.KeptCount++
			case verdictWaiting:
				ap.NotDue++
			case verdictUnread:
				ap.Unread++
			case verdictUndated:
				ap.Undated++
			case verdictRetrying:
				ap.Retrying++
			case verdictDeferred:
				ap.Deferred++
			case verdictMovedBack:
				ap.MovedBack++
			case verdictBacklog:
				ap.Backlog++
			case verdictCantMove:
				ap.CantMove++
			}
		}
		for _, fc := range folders {
			ap.Folders = append(ap.Folders, *fc)
		}
		sort.Slice(ap.Folders, func(i, j int) bool { return ap.Folders[i].Folder < ap.Folders[j].Folder })
		for rule, n := range kept {
			ap.Kept = append(ap.Kept, RuleCount{Rule: rule + 1, Summary: RuleSummary(f.Config.Rules[rule]), Count: n})
		}
		sort.Slice(ap.Kept, func(i, j int) bool { return ap.Kept[i].Rule < ap.Kept[j].Rule })
		p.Accounts = append(p.Accounts, ap)
		p.Due += ap.Due
		p.KeptCount += ap.KeptCount
		p.NotDue += ap.NotDue
		p.Unread += ap.Unread
		p.Undated += ap.Undated
		p.Retrying += ap.Retrying
		p.Deferred += ap.Deferred
		p.MovedBack += ap.MovedBack
		p.Backlog += ap.Backlog
		p.CantMove += ap.CantMove
	}
	return p
}

// RuleSummary says in a few words which mail a filing rule is for: "from boss@example.com,
// *@school.example.org", "starred".
func RuleSummary(r config.Rule) string {
	var parts []string
	list := func(word string, patterns config.Patterns) {
		if len(patterns) > 0 {
			parts = append(parts, word+" "+strings.Join(patterns, ", "))
		}
	}
	list("from", r.From)
	list("to", r.To)
	list("label", r.Label)
	list("list", r.ListID)
	list("subject", r.Subject)
	if r.Flagged != nil {
		if *r.Flagged {
			parts = append(parts, "starred")
		} else {
			parts = append(parts, "not starred")
		}
	}
	if r.Unread != nil {
		if *r.Unread {
			parts = append(parts, "unread")
		} else {
			parts = append(parts, "read")
		}
	}
	return strings.Join(parts, "; ")
}
