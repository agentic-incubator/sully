package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/filer"
	"github.com/agentic-incubator/sully/internal/store"
	"github.com/agentic-incubator/sully/internal/syncer"
	"github.com/agentic-incubator/sully/internal/watch"
)

var watchCommand = command{
	name: "watch",
	usage: []usageLine{
		{"watch [--once]", "the background service: record new mail, file what is due"},
	},
	notes: "You rarely start this yourself: `sully schedule install` sets it up to run whenever you are signed in.\n" +
		"It checks every 15 seconds while mail is arriving and every 5 minutes when it is quiet or the computer\n" +
		"is on battery (see the watch settings). Thunderbird tells sully when mail arrives, so that mail is\n" +
		"seen at once. Only one watcher runs at a time; a second one stops at once.\n\n" +
		"  --once   do one check (read what is new, file what is due) and stop\n\n" +
		"After filing, it prepares new mail for search by meaning, a hundred messages at a time, newest\n" +
		"first (see `sully help embed`; a large backlog is the nightly job's, or `sully embed`'s). When the\n" +
		"model for that does not answer, it says so once, goes on recording and filing, and tries again\n" +
		"later.\n\n" +
		"Last, it reads new receipts for the review of the year (see `sully help extract`), a few per check,\n" +
		"and only when your engine may be shown the text of mail: an engine on this computer, or another\n" +
		"one with engine.tools on. Otherwise it reads none and says nothing. When the engine does not\n" +
		"answer, it says so once and tries again later; `sully extract` catches up at any time.\n\n" +
		"With two mail apps in use, one that is closed holds back only its own mail: the watcher says so\n" +
		"once, goes on with the other, and says when the first is back. sully never opens Thunderbird.\n\n" +
		"It writes one line per event to standard error: counts and folder names, never anything from a message.\n" +
		"Stop it with Ctrl-C. The mail that was already in your Inbox before sully's first look is never filed\n" +
		"by the watcher; that is what `sully file --backfill` is for.\n",
	run: runWatch,
}

// refreshEvery is the shortest time between two full looks at the Inbox and Sent.
const refreshEvery = time.Minute

func runWatch(ctx context.Context, a *app, args []string) error {
	fs := a.flags()
	once := fs.Bool("once", false, "")
	if err := noWords(a.parse(fs, args)); err != nil {
		return err
	}
	cfg, err := a.config()
	if err != nil {
		return err
	}
	mail, err := a.bridge()
	if err != nil {
		return err
	}
	indexFile, err := a.indexFile()
	if err != nil {
		return err
	}
	lock, err := acquireWatchLock(watchLockPath(indexFile), a.now())
	if err != nil {
		return err
	}
	defer func() { lock.release(a.now()) }()
	db, err := a.index()
	if err != nil {
		return err
	}

	w := &watcher{a: a, db: db, mail: mail, cfg: cfg, pace: refreshPace{atLeast: refreshEvery}, filingLock: filingLockPath(indexFile)}
	// One filer for the whole life of the watcher: it remembers moves that just failed, so it does not
	// ask the mail app for them again at once.
	w.filer = &filer.Filer{Client: mail, Store: db, Config: cfg.File, Zone: a.zone, Now: a.now}
	if since, err := filingSince(ctx, db); err == nil {
		w.filer.Since = since
	} else if !errors.Is(err, errNeverSynced) {
		return err
	}
	if path, err := a.configFile(); err == nil {
		w.settings = stampOf(path)
	}

	if *once {
		err := w.once(ctx)
		if ctx.Err() != nil {
			w.logf("sully was told to stop; what was done stays done, and the next check carries on")
			err = nil
		}
		return err
	}
	steps := watch.Steps{
		Sync: func(ctx context.Context) (int, error) {
			n, err := w.sync(ctx)
			return n, forTheLog(err)
		},
		File: func(ctx context.Context) error { return forTheLog(w.file(ctx)) },
		// What needs a model comes last, and the watch package keeps it apart: when it fails, recording
		// and filing go on at their usual pace, and only this step is tried less often.
		Embed: w.afterFiling,
	}
	opts := watch.Options{
		Poll: cfg.Watch.Poll.Std(), IdlePoll: cfg.Watch.IdlePoll.Std(), IdleAfter: cfg.Watch.IdleAfter.Std(),
		OnBattery: watch.OnBattery, Now: a.now, Log: w.logf,
		Notify: mail.newMail(ctx), // nil when no mail app in use can say that mail arrived
	}
	w.logf("sully is watching your mail in %s", mail.names())
	err = watch.Run(ctx, steps, opts)
	w.logf("sully stopped watching")
	return err
}

// watcher is what the steps of `sully watch` share.
type watcher struct {
	a        *app
	db       *store.DB
	mail     *mailApps
	cfg      config.Config
	filer    *filer.Filer
	pace     refreshPace
	settings fileStamp
	waiting  string      // what the filer last said it is waiting for, so it is logged once
	away     []awayApp   // the mail apps that did not answer at the last check
	receipts receiptPace // how reading new receipts went
	// filingLock is the lock file held while filing, so a round never runs at the same moment as a
	// message of the archive pass. busy notes that a round was skipped for it, so that is logged once.
	filingLock string
	busy       bool
}

// logf writes one line to standard error. Lines hold counts and folder names only: never a subject, a
// sender or anything else from a message.
func (w *watcher) logf(format string, args ...any) {
	w.a.errf("%s %s\n", w.a.now().In(w.a.zone).Format("2006-01-02 15:04:05"), sprintf(format, args...))
}

// once is `sully watch --once`: record, file, then do what needs a model, one time. Recording or
// filing that fails stops it; a model that does not answer does not.
func (w *watcher) once(ctx context.Context) error {
	if _, err := w.sync(ctx); err != nil {
		return err
	}
	if err := w.file(ctx); err != nil {
		return err
	}
	if err := w.afterFiling(ctx); err != nil && ctx.Err() == nil {
		w.logf("search by meaning: %v. sully goes on recording and filing, and tries this again later", err)
	}
	return nil
}

// watchEmbedRound is how many messages one check prepares for search by meaning at most, so that
// filing is never kept waiting long by a large backlog.
var watchEmbedRound = 100

// afterFiling is the watcher's last step, the one that needs a model: it prepares a round of new mail
// for search by meaning, and then reads a few new receipts for the review of the year. The error it
// returns is made of sully's own words only, never of what a model server wrote back, because it goes
// to the log.
//
// The watch package calls it when mail arrived or the last try failed, and paces the tries after a
// failure itself (five minutes, then twice as long each time, up to an hour), while recording and
// filing go on as before. That error and that pace are about search by meaning. Reading receipts
// uses another model, so it tells its own problems and keeps its own pace (see readReceipts); while
// search by meaning is paused, receipts wait with it.
func (w *watcher) afterFiling(ctx context.Context) error {
	err := w.prepare(ctx)
	if ctx.Err() == nil {
		w.readReceipts(ctx) // tells its own problems, and paces itself
	}
	return err
}

// prepare makes one round of waiting mail searchable by meaning, the newest first.
func (w *watcher) prepare(ctx context.Context) error {
	if !w.cfg.Embed.Enabled {
		return nil
	}
	got, err := w.a.prepareForSearch(ctx, w.db, w.mail, w.cfg, watchEmbedRound, nil)
	if got.StartedOver {
		w.logf("%s (`sully embed` does it in one go)", startedOverNote)
	}
	if got.Done > 0 {
		if got.Waiting > 0 {
			w.logf("prepared %s for search by meaning; %s waiting", count(got.Done, "message"), countAre(got.Waiting, "more message"))
		} else {
			w.logf("prepared %s for search by meaning", count(got.Done, "message"))
		}
	}
	if err != nil && ctx.Err() == nil {
		return errors.New(prepareProblem(err, w.cfg))
	}
	return nil
}

// sync records the mail that arrived since the last check and returns how many messages were new.
//
// Every check reads what is new. At most once a minute, and never more often than it takes, the check
// also lists the accounts and folders again and looks at the whole Inbox and Sent, which is how sully
// learns that mail was read or moved by hand.
//
// A mail app that does not answer while another one does is not a failed check: the watcher says so
// once and goes on with the one that is there.
func (w *watcher) sync(ctx context.Context) (int, error) {
	start := w.a.now()
	opts := syncer.Options{Now: w.a.now}
	whole := w.pace.due(start) || w.filer.Since.IsZero()
	away := w.stillAway(ctx, whole)
	if whole {
		accounts, since, first, gone, err := look(ctx, w.mail, w.db, w.cfg, start)
		if err != nil {
			return 0, err
		}
		away = gone
		w.filer.Since = since
		if first {
			w.logf("this is sully's first look at your mail: the mail already in the Inbox stays there, and mail that arrives from now on is filed")
		}
		if inUse(accounts) == 0 {
			return 0, errNoAccountInUse
		}
		opts.Refresh = refreshRoles
	}
	res, away, err := readNew(ctx, w.mail, away, w.db, opts)
	w.sayAway(away)
	if whole {
		w.pace.ran(start, w.a.now())
	}
	if res.New > 0 {
		w.logf("recorded %s", count(res.New, "new message"))
	}
	if res.Left > 0 {
		w.logf("%s left the Inbox or Sent by your own hand; sully leaves them where they are", count(res.Left, "message"))
	}
	if err == nil {
		_ = w.db.SetMeta(ctx, metaLastSync, w.a.now().UTC().Format(time.RFC3339))
		// Once a day: who writes how often, for `sully subs` and the model's tools.
		_ = refreshSenderStats(ctx, w.db, w.a.now(), false)
	}
	return res.New, err
}

// stillAway asks the mail apps that did not answer last time whether they are back, on a check that
// does not ask everybody anyway (whole). It returns the ones that are still away.
func (w *watcher) stillAway(ctx context.Context, whole bool) []awayApp {
	if whole || len(w.away) == 0 {
		return nil
	}
	var still []awayApp
	for _, b := range w.mail.open {
		if !isAway(w.away, b.Client()) {
			continue
		}
		if err := discover(ctx, b, w.db, w.cfg); err != nil {
			still = append(still, awayApp{client: b.Client(), err: err})
		}
	}
	return still
}

// sayAway logs, once, each mail app that stopped answering, and each one that answers again.
func (w *watcher) sayAway(away []awayApp) {
	for _, now := range away {
		if !isAway(w.away, now.client) {
			w.logf("%s, so its mail is not read or filed for now; sully goes on with the rest and looks again at every check", now.why())
		}
	}
	for _, before := range w.away {
		if !isAway(away, before.client) {
			w.logf("%s answers again", clientName(before.client))
		}
	}
	w.away = away
}

// file files what is due. It never touches the backlog, and it refuses to file anything until the
// line between old mail and new has been drawn.
//
// Each mail app's mail is filed through it. When one is closed or lacks a permission, its mail waits
// and the others' is filed; that is said once and is not a failed check. It is one only when no mail
// app could do its share.
func (w *watcher) file(ctx context.Context) error {
	w.reloadSettings()
	if w.filer.Since.IsZero() {
		return errNeverSynced
	}
	if w.filingLock != "" {
		release, err := tryFilingLock(w.filingLock)
		if errors.Is(err, errFilingBusy) {
			if !w.busy {
				w.logf("the archive pass is asking Mail for a change, so filing waits for the next check")
			}
			w.busy = true
			return nil
		}
		if err != nil {
			return err
		}
		defer release()
		w.busy = false
	}
	report, parts, err := w.mail.perApp(ctx, nil, func(accountIDs []int64) (filer.Report, error) {
		return w.filer.Run(ctx, filer.Options{AccountIDs: accountIDs})
	})
	for _, m := range mergeMoves(report.Moves) {
		w.logf("filed %s: %s -> %s", count(m.Count, "message"), m.From, m.To)
	}
	if report.Failed > 0 {
		w.logf("%s could not be moved; `sully file` says why", count(report.Failed, "message"))
	}
	var waiting []string
	worked, hard := false, false
	for _, part := range parts {
		who, missing, whose := "your mail app", "a permission is missing", "mail"
		if len(w.mail.open) > 1 {
			who, whose = clientName(part.client), "its mail"
			missing += " for " + who
		}
		switch {
		case part.report.ClientDown:
			waiting = append(waiting, who+" is not open, so "+whose+" that is due waits to be filed until it is")
		case part.report.NeedsPermission:
			waiting = append(waiting, missing+", so "+whose+" that is due waits to be filed; `sully doctor` says which")
		case part.err == nil:
			worked = true
		default:
			hard = true
		}
	}
	if line := strings.Join(waiting, "; "); line != w.waiting {
		if line != "" {
			w.logf("%s", line)
		}
		w.waiting = line
	}
	if worked && !hard && ctx.Err() == nil {
		return nil
	}
	return err
}

// reloadSettings picks up a changed settings file, so a new filing rule works without restarting the
// watcher. A file with a mistake in it changes nothing: sully keeps the settings it had.
func (w *watcher) reloadSettings() {
	path, err := w.a.configFile()
	if err != nil {
		return
	}
	stamp := stampOf(path)
	if stamp == w.settings {
		return
	}
	w.settings = stamp
	cfg, err := config.LoadFile(path)
	if err != nil {
		w.logf("the settings file changed and has a mistake in it, so sully keeps the settings it had. `sully doctor` says what is wrong")
		return
	}
	w.cfg, w.a.cfg, w.filer.Config = cfg, &cfg, cfg.File
	w.logf("the settings file changed; sully now follows the new settings")
}

// forTheLog shortens the two failures that are not sully's to fix, for the watcher's log. Every other
// error is passed on as it is.
func forTheLog(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, bridge.ErrPermission):
		return errors.New("a permission is missing (`sully doctor` says which)")
	case errors.Is(err, bridge.ErrClientNotRunning):
		return errors.New("your mail app is not open")
	}
	return err
}

// fileStamp is enough about a file to notice that it changed.
type fileStamp struct {
	exists   bool
	size     int64
	modified time.Time
}

func stampOf(path string) fileStamp {
	info, err := os.Stat(path)
	if err != nil {
		return fileStamp{}
	}
	return fileStamp{exists: true, size: info.Size(), modified: info.ModTime()}
}

// refreshPace decides when the watcher may take a full look at the Inbox and Sent again: at most once
// in atLeast, and never sooner after a look than that look took. A look that needs three minutes is
// followed by at least three minutes of ordinary checks.
type refreshPace struct {
	atLeast time.Duration
	next    time.Time // the earliest moment for the next full look; zero = now
}

func (p *refreshPace) due(now time.Time) bool { return !now.Before(p.next) }

func (p *refreshPace) ran(started, ended time.Time) {
	p.next = ended.Add(max(p.atLeast, ended.Sub(started)))
}
