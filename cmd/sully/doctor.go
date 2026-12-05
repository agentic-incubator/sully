package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/schedule"
	"github.com/agentic-incubator/sully/internal/store"
)

var doctorCommand = command{
	name: "doctor",
	usage: []usageLine{
		{"doctor [--json]", "check every part of sully and say what to fix"},
	},
	notes: "It checks the settings file, the mail app and its permissions, sully's index, which accounts are in\n" +
		"use, since when sully files new mail, and the background service. Every line is ok or a problem, and\n" +
		"every problem says what to do. It changes nothing, never opens your mail app, and exits with 1 when\n" +
		"there is a problem.\n",
	run: runDoctor,
}

func runDoctor(ctx context.Context, a *app, args []string) error {
	fs := a.flags()
	asJSON := fs.Bool("json", false, "")
	if err := noWords(a.parse(fs, args)); err != nil {
		return err
	}
	var checks []checkView
	cfg, settings := checkSettings(a)
	checks = append(checks, settings)
	checks = append(checks, checkMailApp(ctx, cfg)...)
	checks = append(checks, checkIndex(ctx, a, cfg)...)
	checks = append(checks, checkBackground(ctx, a)...)
	return reportChecks(a, checks, *asJSON)
}

// checkSettings reads the settings file. When it has a mistake the other checks go on with the
// settings sully starts with, so one slip does not hide everything else.
func checkSettings(a *app) (config.Config, checkView) {
	c := checkView{Name: "Settings file"}
	path, err := a.configFile()
	if err != nil {
		c.Detail, c.Fix = "sully could not work out where its settings file is: "+err.Error(), "Say where it is with --config FILE."
		return config.Default(), c
	}
	cfg, err := config.LoadFile(path)
	if err != nil {
		c.Detail = fmt.Sprintf("%s has a mistake: %v", path, err)
		c.Fix = "Run `sully config edit` and correct it. Until then sully's commands stop here."
		return config.Default(), c
	}
	c.OK = true
	if _, err := os.Stat(path); err != nil {
		c.Detail = fmt.Sprintf("Not written yet, so sully uses the settings it starts with. It will be at %s", path)
	} else {
		c.Detail = path
	}
	return cfg, c
}

// checkMailApp runs the checks of the bridge to the mail app.
func checkMailApp(ctx context.Context, cfg config.Config) []checkView {
	mail, err := openMailBridge(cfg.Accounts.Client)
	if err != nil {
		c := checkView{Name: "Mail app", Detail: err.Error()}
		switch {
		case cfg.Accounts.Client == config.ClientThunderbird:
			c.Fix = "On a Mac, use Apple Mail meanwhile: `sully config set accounts.client auto`."
		case errors.Is(err, bridge.ErrUnsupported):
			c.Fix = "sully 0.1 needs a Mac with Apple Mail. Thunderbird, on Mac and Linux, arrives in 0.3."
		default:
			c.Fix = "Please report this, with the text above."
		}
		return []checkView{c}
	}
	if closer, ok := mail.(io.Closer); ok {
		defer closer.Close()
	}
	doctor, ok := mail.(bridge.Doctor)
	if !ok {
		return []checkView{{Name: "Mail app", OK: true, Detail: clientName(mail.Client()) + " (sully has no checks for it yet)"}}
	}
	return viewOf(doctor.Doctor(ctx))
}

// checkIndex looks at sully's own index without ever creating or changing it: does it open, which
// accounts are in use, since when is new mail filed, and when did sully last read the mail app.
func checkIndex(ctx context.Context, a *app, cfg config.Config) []checkView {
	index := checkView{Name: "sully's index"}
	path, err := a.indexFile()
	if err != nil {
		index.Detail, index.Fix = "sully could not work out where its index is: "+err.Error(), "Say where it is with --db FILE."
		return []checkView{index}
	}
	db, err := store.OpenReadOnly(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		index.Detail, index.Fix = "Not there yet: sully has not looked at your mail. It will be at "+path, "Run `sully sync`."
		return []checkView{index}
	case err != nil:
		index.Detail = fmt.Sprintf("%s could not be opened: %v", path, err)
		index.Fix = "If another sully is busy with it, wait and try again. If this stays, move the file away and run `sully sync` to build a new one."
		return []checkView{index}
	}
	defer db.Close()
	var schema int
	if err := db.Reader().QueryRowContext(ctx, "PRAGMA user_version").Scan(&schema); err != nil {
		index.Detail = fmt.Sprintf("%s opened but could not be read: %v", path, err)
		index.Fix = "Move the file away and run `sully sync` to build a new one."
		return []checkView{index}
	}
	switch {
	case schema > store.SchemaVersion:
		index.Detail = fmt.Sprintf("%s was written by a newer sully (layout %d; this sully knows layout %d).", path, schema, store.SchemaVersion)
		index.Fix = "Update sully, or point this one at another index with --db FILE."
	default:
		index.OK = true
		index.Detail = fmt.Sprintf("%s (layout %d)", path, schema)
	}
	checks := []checkView{index}
	if !index.OK {
		return checks
	}

	accounts := checkView{Name: "Accounts in use"}
	all, err := db.Accounts(ctx)
	var on []string
	for _, acct := range all {
		if acct.Enabled && supported(acct) {
			on = append(on, acct.Email)
		}
	}
	switch {
	case err != nil:
		accounts.Detail, accounts.Fix = "The accounts could not be read from the index: "+err.Error(), "Run `sully sync`."
	case len(on) == 0:
		accounts.Detail = "None. sully works with the Gmail and Outlook accounts of your mail app."
		accounts.Fix = "Run `sully accounts` to see what your mail app has, then `sully accounts use <email>` or `sully accounts use --all`."
	default:
		accounts.OK = true
		accounts.Detail = fmt.Sprintf("%d: %s", len(on), strings.Join(on, ", "))
		if len(cfg.Accounts.Use) == 0 {
			accounts.Detail += " (every Gmail and Outlook account found)"
		}
	}
	checks = append(checks, accounts)

	since := checkView{Name: "Files new mail since"}
	switch when, err := filingSince(ctx, db); {
	case errors.Is(err, errNeverSynced):
		since.Detail, since.Fix = "Not decided yet: sully has not looked at your mail.", "Run `sully sync`."
	case err != nil:
		since.Detail, since.Fix = err.Error(), "Please report this. sully files nothing until it is fixed."
	default:
		since.OK = true
		since.Detail = fmt.Sprintf("%s. Mail that arrived before then is the backlog: only `sully file --backfill` files it.", a.when(when))
	}
	checks = append(checks, since)

	last := checkView{Name: "Last look at your mail"}
	switch value, err := db.Meta(ctx, metaLastSync); {
	case err != nil:
		last.Detail, last.Fix = "Could not be read from the index: "+err.Error(), "Run `sully sync`."
	case value == "":
		last.Detail, last.Fix = "sully has not finished a look at your mail yet.", "Run `sully sync`."
	default:
		last.OK = true
		last.Detail = value
		if when, err := time.Parse(time.RFC3339, value); err == nil {
			last.Detail = a.when(when)
		}
	}
	return append(checks, last)
}

// when writes a moment in the computer's time zone.
func (a *app) when(t time.Time) string {
	return t.In(a.zone).Format("2006-01-02 15:04 MST")
}

// checkBackground reports on the background service and on the watcher itself.
func checkBackground(ctx context.Context, a *app) []checkView {
	state := watcherState{}
	lockErr := error(nil)
	if indexFile, err := a.indexFile(); err == nil {
		state, lockErr = inspectWatchLock(watchLockPath(indexFile))
	}

	service := checkView{Name: "Background service"}
	jobs, err := scheduleStatus(ctx)
	var job schedule.JobStatus
	for _, j := range jobs {
		if j.Job == "watch" {
			job = j
		}
	}
	setUp := job.Installed && job.Loaded
	switch {
	case err != nil:
		service.Detail = "sully could not ask the computer about it: " + err.Error()
		service.Fix = "Run `sully schedule show` to see more."
	case setUp:
		service.OK = true
		service.Detail = "Set up: `sully watch` runs whenever you are signed in."
	case state.Running:
		service.OK = true
		service.Detail = "Not set up, but `sully watch` is running by hand. `sully schedule install` makes it start by itself."
	case job.Installed:
		service.Detail = "Set up, but the computer has not started it."
		service.Fix = "Run `sully schedule install` again."
	default:
		service.Detail = "Not set up, so new mail is not filed by itself."
		service.Fix = "Run `sully schedule install`."
	}

	watcher := checkView{Name: "Watcher", OK: true}
	switch {
	case lockErr != nil:
		watcher.OK = false
		watcher.Detail, watcher.Fix = "sully could not read its lock file: "+lockErr.Error(), "Please report this, with the text above."
	case state.Running:
		watcher.Detail = "Running"
		if !state.Note.Started.IsZero() {
			watcher.Detail += " since " + a.when(state.Note.Started)
		}
	case setUp:
		watcher.OK = false
		watcher.Detail = "The background service is set up, but no watcher is running." + lastRun(a, state)
		watcher.Fix = "Run `sully watch --once` to see what stops it, fix that, then run `sully schedule install` again."
	default:
		watcher.Detail = "Not running." + lastRun(a, state)
	}
	return []checkView{service, watcher}
}

// lastRun says when the watcher last ran, from what its lock file notes.
func lastRun(a *app, s watcherState) string {
	switch {
	case !s.Known || s.Note.Started.IsZero():
		return " It has not run here yet."
	case s.Note.Stopped.IsZero():
		return " It last started " + a.when(s.Note.Started) + " and did not stop cleanly."
	}
	return " It last ran from " + a.when(s.Note.Started) + " to " + a.when(s.Note.Stopped) + "."
}
