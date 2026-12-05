package main

import (
	"context"
	"errors"
	"os"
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
		"is on battery (see the watch settings). Only one watcher runs at a time; a second one stops at once.\n\n" +
		"  --once   do one check (read what is new, file what is due) and stop\n\n" +
		"It writes one line per event to standard error: counts and folder names, never anything from a message.\n" +
		"Stop it with Ctrl-C. The mail that was already in your Inbox before sully's first look is never filed\n" +
		"by the watcher; that is what `sully file --backfill` is for.\n",
	run: runWatch,
}

// embedStep prepares new mail for topic search. It arrives with search; until then there is nothing to
// embed and the watcher skips the step. It is a variable so that search can plug in without touching
// the watcher.
var embedStep func(ctx context.Context, a *app) error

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

	w := &watcher{a: a, db: db, mail: mail, cfg: cfg, pace: refreshPace{atLeast: refreshEvery}}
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
	}
	if embedStep != nil {
		steps.Embed = func(ctx context.Context) error { return forTheLog(embedStep(ctx, a)) }
	}
	opts := watch.Options{
		Poll: cfg.Watch.Poll.Std(), IdlePoll: cfg.Watch.IdlePoll.Std(), IdleAfter: cfg.Watch.IdleAfter.Std(),
		OnBattery: watch.OnBattery, Now: a.now, Log: w.logf,
	}
	if n, ok := mail.(bridge.Notifier); ok {
		opts.Notify = n.NewMail(ctx)
	}
	w.logf("sully is watching your mail")
	err = watch.Run(ctx, steps, opts)
	w.logf("sully stopped watching")
	return err
}

// watcher is what the steps of `sully watch` share.
type watcher struct {
	a        *app
	db       *store.DB
	mail     bridge.Bridge
	cfg      config.Config
	filer    *filer.Filer
	pace     refreshPace
	settings fileStamp
	waiting  string // what the filer last said it is waiting for, so it is logged once
}

// logf writes one line to standard error. Lines hold counts and folder names only: never a subject, a
// sender or anything else from a message.
func (w *watcher) logf(format string, args ...any) {
	w.a.errf("%s %s\n", w.a.now().In(w.a.zone).Format("2006-01-02 15:04:05"), sprintf(format, args...))
}

// once is `sully watch --once`: every step one time, stopping at the first that fails.
func (w *watcher) once(ctx context.Context) error {
	if _, err := w.sync(ctx); err != nil {
		return err
	}
	if embedStep != nil {
		if err := embedStep(ctx, w.a); err != nil {
			return err
		}
	}
	return w.file(ctx)
}

// sync records the mail that arrived since the last check and returns how many messages were new.
//
// Every check reads what is new. At most once a minute, and never more often than it takes, the check
// also lists the accounts and folders again and looks at the whole Inbox and Sent, which is how sully
// learns that mail was read or moved by hand.
func (w *watcher) sync(ctx context.Context) (int, error) {
	start := w.a.now()
	opts := syncer.Options{Now: w.a.now}
	whole := w.pace.due(start) || w.filer.Since.IsZero()
	if whole {
		accounts, since, first, err := look(ctx, w.mail, w.db, w.cfg, start)
		if err != nil {
			return 0, err
		}
		w.filer.Since = since
		if first {
			w.logf("this is sully's first look at your mail: the mail already in the Inbox stays there, and mail that arrives from now on is filed")
		}
		if inUse(accounts) == 0 {
			return 0, errors.New("no Gmail or Outlook account is in use. Run `sully accounts` to see what your mail app has")
		}
		opts.Refresh = refreshRoles
	}
	res, err := syncer.Run(ctx, w.mail, w.db, opts)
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
	}
	return res.New, err
}

// file files what is due. It never touches the backlog, and it refuses to file anything until the
// line between old mail and new has been drawn.
func (w *watcher) file(ctx context.Context) error {
	w.reloadSettings()
	if w.filer.Since.IsZero() {
		return errNeverSynced
	}
	report, err := w.filer.Run(ctx, filer.Options{})
	for _, m := range mergeMoves(report.Moves) {
		w.logf("filed %s: %s -> %s", count(m.Count, "message"), m.From, m.To)
	}
	if report.Failed > 0 {
		w.logf("%s could not be moved; `sully file` says why", count(report.Failed, "message"))
	}
	waiting := ""
	switch {
	case report.ClientDown:
		waiting = "your mail app is not open, so mail that is due waits to be filed until it is"
	case report.NeedsPermission:
		waiting = "a permission is missing, so mail that is due waits to be filed; `sully doctor` says which"
	}
	if waiting != w.waiting {
		if waiting != "" {
			w.logf("%s", waiting)
		}
		w.waiting = waiting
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
