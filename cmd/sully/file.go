package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/filer"
	"github.com/agentic-incubator/sully/internal/store"
	"github.com/agentic-incubator/sully/internal/syncer"
)

var fileCommand = command{
	name: "file",
	usage: []usageLine{
		{"file [--dry-run] [--backfill] [--yes] [--refile] [--no-sync] [--account EMAIL] [--json]", "file mail into Year/Month folders now"},
	},
	notes: "Without options it files what is due: new mail whose delay has passed. This is what `sully watch` does\n" +
		"by itself, so you rarely need it.\n\n" +
		"It first reads what is new in your mail app, the way `sully sync` does, so that it works from your\n" +
		"mailbox as it is now: mail you read, moved or deleted a minute ago is seen. A dry run does the same.\n\n" +
		"  --dry-run    show what would be filed, and move nothing\n" +
		"  --no-sync    work from what sully already knows, without reading what is new first\n" +
		"  --backfill   also file the mail that was in your Inbox before sully started. It shows the counts per\n" +
		"               month first and asks before moving anything. Stop it with Ctrl-C at any time and run the\n" +
		"               same command again to carry on where it stopped.\n" +
		"  --yes        do not ask (for scripts)\n" +
		"  --refile     also file mail you moved back with `sully unfile`\n" +
		"  --account    work on one account only\n\n" +
		"Filing follows the rules in your settings (`sully config rule list`). Filing only ever asks your mail\n" +
		"app to create a folder or move a message. `sully unfile` moves mail back. On Gmail in Apple Mail a\n" +
		"filed message only gets its label; `sully archive` takes it out of the Inbox, when you ask.\n\n" +
		"Some mail a mail app can't move, or copies instead of moving. sully asks once, notes why, and from\n" +
		"then on holds that mail where it is: the plan counts it as held. One case is known: Gmail keeps\n" +
		"sent mail in Sent whatever is asked, so with file.sent on, Gmail's sent mail filed through\n" +
		"Thunderbird ends up in both folders and is held after one try.\n\n" +
		"With two mail apps in use, each one's mail is filed through it. When one is closed, its mail waits\n" +
		"and the other's is still filed.\n",
	run: runFile,
}

// fileView is `sully file --json`.
type fileView struct {
	DryRun      bool        `json:"dry_run"`
	Backfill    bool        `json:"backfill"`
	Refile      bool        `json:"refile"`
	FilingSince string      `json:"filing_since"` // mail that arrived before this is the backlog
	Synced      bool        `json:"synced"`       // true: sully read what is new in the mail app first
	NewMessages int         `json:"new_messages"` // messages that first read recorded
	Plan        planView    `json:"plan"`
	Ran         bool        `json:"ran"`       // false: nothing was asked of the mail app
	NeedsYes    bool        `json:"needs_yes"` // true: nothing was moved because nobody said yes
	Report      *reportView `json:"report,omitempty"`
}

// planView is a filer.Plan with stable names.
type planView struct {
	Due         int `json:"due"`          // messages that would be filed now
	FolderCount int `json:"folder_count"` // folders they would go into
	Kept        int `json:"kept"`         // kept back by a rule
	NotDue      int `json:"not_due"`      // waiting for the delay to pass
	Unread      int `json:"unread"`       // waiting to be read (file.keep_unread)
	MovedBack   int `json:"moved_back"`   // moved back by you; left alone without --refile
	Backlog     int `json:"backlog"`      // already there before sully; filed only by --backfill
	Undated     int `json:"undated"`      // left alone: no usable date
	Retrying    int `json:"retrying"`     // a move failed a moment ago
	// CantMove counts the mail that is held for good: the mail app said it can't move it, or copied it
	// instead of moving it. sully asked once and does not ask again.
	CantMove int               `json:"cant_move"`
	Accounts []accountPlanView `json:"accounts"`
}

type accountPlanView struct {
	Email     string           `json:"email"`
	Provider  string           `json:"provider"`
	Due       int              `json:"due"`
	Folders   []folderView     `json:"folders"`
	KeptBy    []keptByRuleView `json:"kept_by_rule"`
	Kept      int              `json:"kept"`
	NotDue    int              `json:"not_due"`
	Unread    int              `json:"unread"`
	MovedBack int              `json:"moved_back"`
	Backlog   int              `json:"backlog"`
	Undated   int              `json:"undated"`
	Retrying  int              `json:"retrying"`
	CantMove  int              `json:"cant_move"`
}

type folderView struct {
	Folder string `json:"folder"`
	Inbox  int    `json:"inbox"`
	Sent   int    `json:"sent"`
}

type keptByRuleView struct {
	Rule    int    `json:"rule"`    // the rule's number in `sully config rule list`
	Summary string `json:"summary"` // the rule in a few words
	Count   int    `json:"count"`
}

// reportView is a filer.Report with stable names. It says how many, from where to where and why not;
// it never names a message.
type reportView struct {
	Moved            int           `json:"moved"`
	Failed           int           `json:"failed"`
	Remaining        int           `json:"remaining"`
	Paused           bool          `json:"paused"`
	ClientNotRunning bool          `json:"client_not_running"`
	PermissionNeeded bool          `json:"permission_needed"`
	Moves            []moveView    `json:"moves"`
	Failures         []failureView `json:"failures"`
}

type moveView struct {
	Account string `json:"account"`
	From    string `json:"from"`
	To      string `json:"to"`
	Count   int    `json:"count"`
}

type failureView struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}

func runFile(ctx context.Context, a *app, args []string) error {
	fs := a.flags()
	dryRun := fs.Bool("dry-run", false, "")
	backfill := fs.Bool("backfill", false, "")
	yes := fs.Bool("yes", false, "")
	refile := fs.Bool("refile", false, "")
	account := fs.String("account", "", "")
	asJSON := fs.Bool("json", false, "")
	noSync := fs.Bool("no-sync", false, "")
	if err := noWords(a.parse(fs, args)); err != nil {
		return err
	}
	cfg, err := a.config()
	if err != nil {
		return err
	}

	// A dry run without the first read only reads sully's index: it needs neither the mail app nor
	// the right to write.
	var db *store.DB
	if *dryRun && *noSync {
		db, err = a.readIndex()
	} else {
		db, err = a.existingIndex()
	}
	if err != nil {
		return err
	}
	// Before the first `sully sync` there is no line between old mail and new, and this stops here:
	// filing never draws that line itself.
	f, err := a.newFiler(ctx, db, cfg.File)
	if err != nil {
		return err
	}
	view := fileView{DryRun: *dryRun, Backfill: *backfill, Refile: *refile, FilingSince: f.Since.Format(time.RFC3339)}
	if !*noSync {
		n, err := a.quickSync(ctx, db, cfg)
		if err != nil {
			return fmt.Errorf("sully could not read what is new in your mail app before filing, so nothing was moved (--no-sync files from what sully already knows): %w", err)
		}
		view.Synced, view.NewMessages = true, n
	}
	opts := filer.Options{Backfill: *backfill, Refile: *refile}
	if *account != "" {
		id, err := accountID(ctx, db, *account)
		if err != nil {
			return err
		}
		opts.AccountIDs = []int64{id}
	}

	// A backfill always shows its plan first. So does a dry run, which stops there.
	if *dryRun || *backfill {
		plan, err := f.Plan(ctx, opts)
		if err != nil {
			return err
		}
		view.Plan = viewOfPlan(plan)
		if !*asJSON {
			printPlan(a, plan, opts)
		}
		if *dryRun || plan.Due == 0 {
			if *asJSON {
				return a.printJSON(view)
			}
			return nil
		}
		question := fmt.Sprintf("File %s into %s?", count(plan.Due, "message"), count(view.Plan.FolderCount, "folder"))
		answer, err := a.mayProceed(ctx, *yes, question)
		if err != nil {
			return err
		}
		if answer != goAhead {
			view.NeedsYes = true
			if *asJSON {
				if err := a.printJSON(view); err != nil {
					return err
				}
			}
			if answer == unattended {
				a.errf("%s\n", needsYes)
				return errReported
			}
			a.errf("Nothing was moved.\n")
			return nil
		}
	}

	mail, err := a.bridge()
	if err != nil {
		return err
	}
	f.Client = mail
	f.Progress = func(e filer.Event) {
		a.errf("moved %d of %d (now: %s)\n", e.Moved, e.Total, e.Folder)
	}
	// Never at the same moment as the archive pass: wait for it to let go.
	release, err := a.filingLock(ctx)
	if err != nil {
		return err
	}
	defer release()
	// Once per mail app, each for its own accounts: a mail app that is closed holds back only its own mail.
	report, _, runErr := mail.perApp(ctx, opts.AccountIDs, func(accountIDs []int64) (filer.Report, error) {
		o := opts
		o.AccountIDs = accountIDs
		return f.Run(ctx, o)
	})
	view.Ran = true
	view.Plan = viewOfPlan(report.Plan)
	view.Report = viewOfReport(report)
	if *asJSON {
		if err := a.printJSON(view); err != nil {
			return err
		}
	} else {
		printReport(a, report, "Filed", "file")
	}
	return afterRun(ctx, a, report, runErr)
}

// filingLock waits for and takes the lock held while sully asks a mail app for a change.
func (a *app) filingLock(ctx context.Context) (func(), error) {
	indexFile, err := a.indexFile()
	if err != nil {
		return nil, err
	}
	return waitFilingLock(ctx, filingLockPath(indexFile))
}

// quickSync reads what is new in the mail app into sully's index, the way `sully sync` does, and
// returns how many messages were new. It is what `sully file` does before it decides anything, so that
// mail the person read, moved or deleted since the last look is seen. It does not prepare mail for
// search by meaning: `sully sync`, `sully embed` and the watcher do that.
//
// It is only called once the line between old mail and new exists, so it never draws that line.
func (a *app) quickSync(ctx context.Context, db *store.DB, cfg config.Config) (int, error) {
	mail, err := a.bridge()
	if err != nil {
		return 0, err
	}
	accounts, _, _, away, err := look(ctx, mail, db, cfg, a.now())
	if err != nil {
		return 0, err
	}
	if inUse(accounts) == 0 {
		return 0, errNoAccountInUse
	}
	res, away, err := readNew(ctx, mail, away, db, syncer.Options{Refresh: refreshRoles, Now: a.now})
	for _, w := range away {
		a.errf("%s, so sully works from what it last knew of the mail there.\n", w.why())
	}
	if err != nil {
		return res.New, err
	}
	_ = db.SetMeta(ctx, metaLastSync, a.now().UTC().Format(time.RFC3339))
	if res.New > 0 || res.Left > 0 {
		a.errf("Read what is new in your mail app first: %s", count(res.New, "new message"))
		if res.Left > 0 {
			a.errf(", and %s had left the Inbox or Sent by your own hand", count(res.Left, "message"))
		}
		a.errf(".\n")
	}
	return res.New, nil
}

// newFiler builds the filer every command uses: the same rules, clock and time zone, and the line
// between old mail and new read from the index. It refuses to build one when that line was never drawn.
func (a *app) newFiler(ctx context.Context, db *store.DB, cfg config.File) (*filer.Filer, error) {
	since, err := filingSince(ctx, db)
	if err != nil {
		return nil, err
	}
	return &filer.Filer{Store: db, Config: cfg, Zone: a.zone, Now: a.now, Since: since}, nil
}

// accountID finds an account in use by its address.
func accountID(ctx context.Context, db *store.DB, email string) (int64, error) {
	accounts, err := db.Accounts(ctx)
	if err != nil {
		return 0, fmt.Errorf("read the accounts from sully's index: %w", err)
	}
	acct, ok := accountByEmail(accounts, email)
	switch {
	case !ok:
		return 0, fmt.Errorf("sully knows no account %s. It knows: %s. Run `sully accounts` to look again", email, describeAccounts(accounts))
	case !acct.Enabled || !supported(acct):
		return 0, fmt.Errorf("the account %s is not in use. Turn it on with `sully accounts use %s`", acct.Email, acct.Email)
	}
	return acct.ID, nil
}

// afterRun turns the end of a filing or unfiling run into the command's result. A run that was stopped
// with Ctrl-C is not an error to explain: it is paused, and running the command again carries on.
func afterRun(ctx context.Context, a *app, report filer.Report, runErr error) error {
	switch {
	case runErr == nil && report.Failed == 0:
		return nil
	case runErr == nil:
		return errReported // the failures were listed
	case report.Paused || ctx.Err() != nil:
		a.errf("Paused: run the same command again to continue. What was moved so far stays moved.\n")
		return errReported
	}
	return runErr
}

func viewOfPlan(p filer.Plan) planView {
	v := planView{
		Due: p.Due, Kept: p.KeptCount, NotDue: p.NotDue, Unread: p.Unread, MovedBack: p.MovedBack,
		Backlog: p.Backlog, Undated: p.Undated, Retrying: p.Retrying, CantMove: p.CantMove, Accounts: []accountPlanView{},
	}
	for _, ap := range p.Accounts {
		av := accountPlanView{
			Email: ap.Email, Provider: ap.Provider, Due: ap.Due, Folders: []folderView{}, KeptBy: []keptByRuleView{},
			Kept: ap.KeptCount, NotDue: ap.NotDue, Unread: ap.Unread, MovedBack: ap.MovedBack,
			Backlog: ap.Backlog, Undated: ap.Undated, Retrying: ap.Retrying, CantMove: ap.CantMove,
		}
		for _, fc := range ap.Folders {
			av.Folders = append(av.Folders, folderView(fc))
		}
		for _, k := range ap.Kept {
			av.KeptBy = append(av.KeptBy, keptByRuleView(k))
		}
		v.FolderCount += len(ap.Folders)
		v.Accounts = append(v.Accounts, av)
	}
	return v
}

func viewOfReport(r filer.Report) *reportView {
	v := &reportView{
		Moved: r.Moved, Failed: r.Failed, Remaining: r.Remaining, Paused: r.Paused,
		ClientNotRunning: r.ClientDown, PermissionNeeded: r.NeedsPermission,
		Moves: []moveView{}, Failures: failuresByReason(r.Failures),
	}
	v.Moves = append(v.Moves, mergeMoves(r.Moves)...)
	return v
}

// failuresByReason adds the failures up by folder and reason, in the order they first happened.
func failuresByReason(failures []filer.Failure) []failureView {
	out := []failureView{}
	at := map[failureView]int{}
	for _, f := range failures {
		key := failureView{From: f.FromFolder, To: f.ToFolder, Reason: f.Reason}
		i, ok := at[key]
		if !ok {
			i = len(out)
			at[key] = i
			out = append(out, key)
		}
		out[i].Count++
	}
	return out
}

// printPlan shows a dry run: per account, the month folders with how much Inbox and Sent mail goes
// into each, then everything that stays where it is and why.
func printPlan(a *app, p filer.Plan, o filer.Options) {
	if len(p.Accounts) == 0 {
		a.out("No Gmail or Outlook account is in use. Run `sully accounts`.\n")
		return
	}
	for i, ap := range p.Accounts {
		if i > 0 {
			a.out("\n")
		}
		a.out("%s (%s)\n", ap.Email, ap.Provider)
		if len(ap.Folders) == 0 {
			a.out("  Nothing to file now.\n")
		} else {
			t := newTable(a.stdout)
			t.row("  FOLDER", "FROM INBOX", "FROM SENT")
			for _, fc := range ap.Folders {
				t.row("  "+fc.Folder, fmt.Sprint(fc.Inbox), fmt.Sprint(fc.Sent))
			}
			t.flush()
		}
		for _, k := range ap.Kept {
			a.out("  Kept where it is by rule %d (%s): %d\n", k.Rule, k.Summary, k.Count)
		}
		line := func(n int, what string) {
			if n > 0 {
				a.out("  %s: %d\n", what, n)
			}
		}
		line(ap.NotDue, "Not due yet (the delay has not passed)")
		line(ap.Unread, "Waiting to be read")
		line(ap.MovedBack, "Moved back by you, so left alone")
		line(ap.Backlog, "Already there before sully started (the backlog)")
		line(ap.Undated, "Left alone because they have no date")
		line(ap.Retrying, "A move failed a moment ago; sully will try again")
		line(ap.CantMove, "Held where they are, because the mail app can't move them")
	}
	folders := 0
	for _, ap := range p.Accounts {
		folders += len(ap.Folders)
	}
	a.out("\nTo file now: %s into %s.\n", count(p.Due, "message"), count(folders, "folder"))
	if p.Backlog > 0 && !o.Backfill {
		a.out("The backlog is only filed by `sully file --backfill`, which asks first.\n")
	}
	if p.MovedBack > 0 && !o.Refile {
		a.out("Mail you moved back is only filed again with --refile.\n")
	}
	if line := heldLine(p.CantMove); line != "" {
		a.out("%s\n", line)
	}
}

// heldLine says in one plain line how many messages are held for good, and why. "" when there are none.
func heldLine(n int) string {
	if n == 0 {
		return ""
	}
	return countAre(n, "message") + " held where " + theyAre(n) + ": your mail app said it can't move " + them(n) +
		", or copied " + them(n) + " instead of moving. sully asked once and does not ask again."
}

func theyAre(n int) string {
	if n == 1 {
		return "it is"
	}
	return "they are"
}

func them(n int) string {
	if n == 1 {
		return "it"
	}
	return "them"
}

// printReport shows what a run did: how many moved from where to where, what failed and why, and
// what is still to do. done is "Filed" or "Moved back"; verb is "file" or "move back".
func printReport(a *app, r filer.Report, done, verb string) {
	a.out("%s %s.\n", done, count(r.Moved, "message"))
	if len(r.Moves) > 0 {
		t := newTable(a.stdout)
		for _, m := range mergeMoves(r.Moves) {
			t.row("  "+m.Account, m.From+" -> "+m.To, fmt.Sprint(m.Count))
		}
		t.flush()
	}
	if r.Failed > 0 {
		a.out("%s could not be moved:\n", count(r.Failed, "message"))
		t := newTable(a.stdout)
		for _, f := range failuresByReason(r.Failures) {
			t.row("  "+fmt.Sprint(f.Count), f.From+" -> "+f.To, f.Reason)
		}
		t.flush()
	}
	if r.Remaining > 0 {
		a.out("Still to %s: %s.\n", verb, count(r.Remaining, "message"))
	}
	if line := heldLine(r.Plan.CantMove); line != "" {
		a.out("%s\n", line)
	}
}

// mergeMoves adds up the batches of a run by account and folders, in the order they first happened.
func mergeMoves(moves []filer.MoveCount) []moveView {
	var out []moveView
	at := map[string]int{}
	for _, m := range moves {
		key := strings.Join([]string{m.Email, m.From, m.To}, "\x00")
		i, ok := at[key]
		if !ok {
			i = len(out)
			at[key] = i
			out = append(out, moveView{Account: m.Email, From: m.From, To: m.To})
		}
		out[i].Count += m.Count
	}
	return out
}
