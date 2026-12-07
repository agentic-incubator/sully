package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/brief"
	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/schedule"
)

var scheduleCommand = command{
	name: "schedule",
	usage: []usageLine{
		{"schedule install [--no-brief] [--no-watch] [--no-embed]", "watch your mail and write your brief in the background"},
		{"schedule remove", "stop the background jobs and remove them"},
		{"schedule show [--json]", "how the background jobs are doing, and when a brief is due"},
	},
	notes: "sully has three background jobs. The watcher (`sully watch`) notices new mail and files it. The\n" +
		"brief job starts `sully brief --scheduled` at the times your settings name, and that writes a brief\n" +
		"when one is due: every brief.every (24h, 7d, 4h ...), at brief.at for a day or longer, on\n" +
		"brief.days, and never in brief.quiet for briefs that come more than once a day. The nightly job\n" +
		"starts `sully embed --scheduled` each day at embed.at (02:00), which prepares the mail still waiting\n" +
		"for search by meaning until embed.until (06:00); it is set up when search by meaning is on.\n\n" +
		"A fourth job, on a Mac only, is the archive pass (`sully archive --scheduled`). It is set up only when\n" +
		"you turned it on with archive.every (nightly, weekly or monthly), at archive.at and archive.day.\n" +
		"With archive.every on-demand (the default) it is left out, and taken away if it was there.\n\n" +
		"All run as you, and only while you are signed in: launchd agents on a Mac, systemd user units on\n" +
		"Linux. Nothing here needs admin rights, and `sully schedule remove` undoes it.\n\n" +
		"  --no-brief   leave out the brief job\n" +
		"  --no-watch   leave out the watcher\n" +
		"  --no-embed   leave out the nightly job\n\n" +
		"The times are written into the jobs when they are set up. After you change brief.every, brief.at,\n" +
		"embed.at or archive.every, archive.at or archive.day, run `sully schedule install` again.\n" +
		"`sully schedule show` changes nothing.\n",
	run: runSchedule,
}

// The three things that reach launchd or systemd, and the way sully finds its own program. They are
// variables so that tests never start, stop or ask about a real background job.
var (
	scheduleInstall = func(p schedule.Plan) error { return p.Install() }
	scheduleRemove  = schedule.Uninstall
	scheduleStatus  = schedule.Status
	executablePath  = os.Executable
)

// scheduleView is `sully schedule show --json`.
type scheduleView struct {
	Jobs  []jobView     `json:"jobs"`
	Brief briefSchedule `json:"brief"`
	// Rhythms are the weekly and monthly briefs and the yearly review, on or off, and when each is next
	// due (`sully brief --next` shows the same).
	Rhythms       []nextRow `json:"rhythms"`
	InstallWrites []string  `json:"install_writes"` // the files `sully schedule install` would write
	InstallRuns   []string  `json:"install_runs"`   // the commands it would run
}

type jobView struct {
	Job       string `json:"job"`
	Unit      string `json:"unit"`
	File      string `json:"file"`
	Installed bool   `json:"installed"`
	Loaded    bool   `json:"loaded"`
	Running   bool   `json:"running"`
	HasRun    bool   `json:"has_run"`   // it has finished at least once, so last_exit means something
	LastExit  int    `json:"last_exit"` // 0 is a clean finish
}

// briefSchedule is when briefs are written, by the settings and by what sully's index knows.
type briefSchedule struct {
	Every string `json:"every"`
	At    string `json:"at"`
	Days  string `json:"days"`
	Quiet string `json:"quiet"`
	// LastScheduled is where the last brief that ran on the schedule ended; "" when there was none.
	LastScheduled string `json:"last_scheduled"`
	// DueNow says whether `sully brief --scheduled` would write a brief right now; Reason says why or
	// why not. NextDue is the first moment one is due: now, or later; "" when sully can't tell.
	DueNow  bool   `json:"due_now"`
	NextDue string `json:"next_due"`
	Reason  string `json:"reason"`
}

func runSchedule(ctx context.Context, a *app, args []string) error {
	fs := a.flags()
	noBrief := fs.Bool("no-brief", false, "")
	noWatch := fs.Bool("no-watch", false, "")
	noEmbed := fs.Bool("no-embed", false, "")
	asJSON := fs.Bool("json", false, "")
	words, err := a.parse(fs, args)
	if err != nil {
		return err
	}
	if len(words) != 1 {
		return usagef("say which: install, remove or show")
	}
	switch words[0] {
	case "install":
		if err := optionsFor(fs, "schedule install", "no-brief", "no-watch", "no-embed"); err != nil {
			return err
		}
		if *noBrief && *noWatch && *noEmbed {
			return usagef("--no-brief, --no-watch and --no-embed together leave nothing to set up. `sully schedule remove` takes the background jobs away")
		}
		return scheduleInstallNow(a, !*noWatch, !*noBrief, !*noEmbed)
	case "remove":
		if err := optionsFor(fs, "schedule remove"); err != nil {
			return err
		}
		if err := scheduleRemove(); err != nil {
			return fmt.Errorf("could not remove the background jobs: %w. `sully schedule show` says what is still there", err)
		}
		a.out("Removed sully's background jobs. Your mail, your settings, your briefs and sully's index are untouched.\n")
		return nil
	case "show":
		if err := optionsFor(fs, "schedule show", "json"); err != nil {
			return err
		}
		return scheduleShow(ctx, a, *asJSON)
	}
	return usagef("%q is not something `sully schedule` knows: use install, remove or show", words[0])
}

// schedulePlan is what `sully schedule install` sets up: the watcher, the brief job at the times the
// settings name, and the nightly job at embed.at. The nightly job is left out while search by meaning
// is off: it would have nothing to do.
func schedulePlan(a *app, cfg config.Config, watch, withBrief, withEmbed bool) (schedule.Plan, error) {
	sully, err := sullyProgram()
	if err != nil {
		return schedule.Plan{}, err
	}
	plan := schedule.Plan{
		Sully: sully, Watch: watch, Brief: withBrief, Every: cfg.Brief.Every.Std(), At: cfg.Brief.At,
		Embed: withEmbed && cfg.Embed.Enabled, EmbedAt: cfg.Embed.At, Archive: cfg.Archive, Rhythms: cfg.Rhythms, BriefAt: cfg.Brief.At,
		Env: map[string]string{},
	}
	// A background job starts with an almost empty environment. When this run was pointed at a settings
	// file or an index of its own, the job must be pointed at the same ones.
	if a.configPath != "" || os.Getenv("SULLY_CONFIG") != "" {
		if path, err := a.configFile(); err == nil {
			plan.Env["SULLY_CONFIG"] = absolute(path)
		}
	}
	if a.dbPath != "" || os.Getenv("SULLY_DB") != "" {
		if path, err := a.indexFile(); err == nil {
			plan.Env["SULLY_DB"] = absolute(path)
		}
	}
	return plan, nil
}

func absolute(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return path
}

// sullyProgram returns the path the background job should start. It prefers the `sully` found on the
// PATH when that is this same program: a package manager keeps that path steady across upgrades, while
// the file behind it moves.
func sullyProgram() (string, error) {
	self, err := executablePath()
	if err != nil {
		return "", fmt.Errorf("could not find where the sully program is: %w", err)
	}
	self = absolute(self)
	if onPath, err := exec.LookPath("sully"); err == nil {
		a, errA := os.Stat(onPath)
		b, errB := os.Stat(self)
		if errA == nil && errB == nil && os.SameFile(a, b) {
			return absolute(onPath), nil
		}
	}
	return self, nil
}

// briefTimes says when briefs are written, from the settings, in a few plain words.
func briefTimes(b config.Brief) string {
	every := b.Every.Std()
	if every <= 0 {
		every = 24 * time.Hour
	}
	text := "every " + b.Every.String()
	if every >= 24*time.Hour {
		text += " at " + b.At
	}
	if days := strings.TrimSpace(b.Days); days != "" {
		text += ", on " + days
	}
	if quiet := strings.TrimSpace(b.Quiet); quiet != "" && every < 24*time.Hour {
		text += ", not between " + strings.Replace(quiet, "-", " and ", 1)
	}
	return text
}

func scheduleInstallNow(a *app, watch, withBrief, withEmbed bool) error {
	cfg, err := a.config()
	if err != nil {
		return err
	}
	if !watch && !withBrief && !cfg.Embed.Enabled && !archiveHere(cfg) {
		return usagef("with search by meaning off there is no nightly job, so --no-brief and --no-watch leave nothing to set up")
	}
	if withBrief {
		// A brief job that can never write a brief is not set up: the settings come first.
		if err := checkRecipe(cfg); err != nil {
			return fmt.Errorf("%w\n  Or set up the watcher alone: `sully schedule install --no-brief`", err)
		}
	}
	plan, err := schedulePlan(a, cfg, watch, withBrief, withEmbed)
	if err != nil {
		return err
	}
	if err := scheduleInstall(plan); err != nil {
		return fmt.Errorf("could not set up the background jobs: %w. `sully schedule show` says what is there now", err)
	}
	if watch {
		a.out("sully now watches your mail in the background whenever you are signed in.\n")
	} else {
		a.out("The watcher is not set up (--no-watch), so new mail is not filed by itself.\n")
	}
	if withBrief {
		a.out("A brief is written %s (brief.every, brief.at, brief.days, brief.quiet).\n", briefTimes(cfg.Brief))
		a.out("  After you change brief.every or brief.at, run `sully schedule install` again.\n")
		if !engineChosen(cfg.Engine) {
			a.out("  No engine is chosen yet, so no brief can be written until you pick one: `sully engine list`.\n")
		}
	} else {
		a.out("No brief job is set up (--no-brief). `sully brief` writes one whenever you ask.\n")
	}
	switch {
	case plan.Embed:
		a.out("Mail still waiting for search by meaning is prepared each night from %s to %s (embed.at, embed.until).\n", cfg.Embed.At, cfg.Embed.Until)
		a.out("  After you change embed.at, run `sully schedule install` again.\n")
	case !cfg.Embed.Enabled:
		a.out("Search by meaning is off (embed.enabled), so there is no nightly job to prepare mail for it.\n")
	default:
		a.out("No nightly job is set up (--no-embed). `sully watch` prepares new mail; `sully embed` does the rest.\n")
	}
	switch {
	case archiveHere(cfg):
		a.out("Gmail mail sully filed is taken out of the Inbox %s (archive.every, archive.at, archive.day).\n", cfg.Archive.Describe())
		a.out("  After you change those, run `sully schedule install` again. `sully doctor` checks the permissions it needs.\n")
	case cfg.Archive.Scheduled():
		a.out("archive.every is %s, but the archive pass is for Apple Mail on a Mac, so it is not set up here.\n", cfg.Archive.Every)
	}
	if files, err := plan.Files(); err == nil {
		for _, f := range files {
			a.out("  wrote %s\n", f.Path)
		}
	}
	a.out("The jobs start %s.\n", plan.Sully)
	a.out("`sully schedule show` says how they are doing; `sully schedule remove` takes them away.\n")
	return nil
}

// archiveHere reports whether the archive pass gets a job on this computer: it was turned on, and this
// is a Mac.
func archiveHere(cfg config.Config) bool {
	return cfg.Archive.Scheduled() && runtime.GOOS == "darwin"
}

// nextBrief says when the next scheduled brief is due: now, or at the first minute from now on at
// which the rules say yes. The zero time means not within two months, or never (no day is left).
func nextBrief(now, last time.Time, b config.Brief) (when time.Time, dueNow bool, reason string) {
	due, reason := brief.Due(now, last, b)
	if due {
		return now, true, reason
	}
	// A timer may fire up to a minute early and still count as on time, so the rules say yes from one
	// minute before the moment itself: the moment is the minute after the first yes.
	const twoMonths = 62 * 24 * 60
	t := now.Truncate(time.Minute)
	for range twoMonths {
		t = t.Add(time.Minute)
		if ok, _ := brief.Due(t, last, b); ok {
			return t.Add(time.Minute), false, reason
		}
	}
	return time.Time{}, false, reason
}

// briefScheduleNow works out when briefs are written. It reads sully's index for the last scheduled
// brief, and never creates or changes it; without an index there was no brief yet.
func briefScheduleNow(ctx context.Context, a *app, cfg config.Config) briefSchedule {
	view := briefSchedule{Every: cfg.Brief.Every.String(), At: cfg.Brief.At, Days: cfg.Brief.Days, Quiet: cfg.Brief.Quiet}
	var last time.Time
	if db, err := a.readIndex(); err == nil {
		if last, err = lastTimersBrief(ctx, db); err != nil {
			last = time.Time{}
		}
	} else if !errors.Is(err, errNoIndex) {
		view.Reason = "sully's index could not be read, so sully can't tell when the last brief was written"
	}
	now := a.now().In(a.zone)
	if !last.IsZero() {
		view.LastScheduled = last.In(a.zone).Format(time.RFC3339)
	}
	when, dueNow, reason := nextBrief(now, last, cfg.Brief)
	view.DueNow = dueNow
	if view.Reason == "" {
		view.Reason = reason
	}
	if !when.IsZero() {
		view.NextDue = when.Format(time.RFC3339)
	}
	return view
}

func scheduleShow(ctx context.Context, a *app, asJSON bool) error {
	cfg, err := a.config()
	if err != nil {
		return err
	}
	view := scheduleView{Jobs: []jobView{}, InstallWrites: []string{}, InstallRuns: []string{}, Brief: briefScheduleNow(ctx, a, cfg), Rhythms: []nextRow{}}
	if db, err := a.readIndex(); err == nil {
		if rows, err := nextRows(ctx, db, cfg, a.now().In(a.zone)); err == nil {
			view.Rhythms = rows[1:]
		}
	}
	jobs, statusErr := scheduleStatus(ctx)
	briefJob, embedJob := false, false
	for _, j := range jobs {
		view.Jobs = append(view.Jobs, jobView{
			Job: j.Job, Unit: j.Unit, File: j.Path, Installed: j.Installed, Loaded: j.Loaded,
			Running: j.Running, HasRun: j.Exited, LastExit: j.LastExit,
		})
		if j.Job == "brief" && j.Installed && j.Loaded {
			briefJob = true
		}
		if j.Job == "embed" && j.Installed && j.Loaded {
			embedJob = true
		}
	}
	plan, planErr := schedulePlan(a, cfg, true, true, true)
	if planErr == nil {
		if files, err := plan.Files(); err == nil {
			for _, f := range files {
				view.InstallWrites = append(view.InstallWrites, f.Path)
			}
		}
		for _, c := range plan.Commands() {
			view.InstallRuns = append(view.InstallRuns, strings.Join(c, " "))
		}
	}
	if asJSON {
		if err := a.printJSON(view); err != nil {
			return err
		}
	} else {
		t := newTable(a.stdout)
		t.row("JOB", "STATE", "FILE")
		for _, j := range jobs {
			t.row(jobName(j.Job), jobState(j), j.Path)
		}
		t.flush()
		if len(jobs) == 0 && statusErr == nil {
			a.out("Nothing is set up.\n")
		}
		a.out("\nBriefs: %s (brief.every, brief.at, brief.days, brief.quiet).\n", briefTimes(cfg.Brief))
		const layout = "Mon 2 Jan 2006 15:04"
		if last, err := time.Parse(time.RFC3339, view.Brief.LastScheduled); err == nil {
			a.out("The last scheduled brief covered mail up to %s.\n", last.In(a.zone).Format(layout))
		} else {
			a.out("No scheduled brief was written yet.\n")
		}
		next, nextErr := time.Parse(time.RFC3339, view.Brief.NextDue)
		switch {
		case view.Brief.DueNow:
			a.out("One is due now: %s.\n", view.Brief.Reason)
		case nextErr == nil:
			a.out("The next one is due %s.\n", next.In(a.zone).Format(layout))
		default:
			a.out("sully can't tell when the next one is due: %s.\n", view.Brief.Reason)
		}
		for _, r := range view.Rhythms {
			if !r.On {
				continue
			}
			line := fmt.Sprintf("The %s brief: %s (rhythms.%s).", r.Rhythm, r.When, r.Rhythm)
			if r.Rhythm == config.RhythmYearly {
				line = fmt.Sprintf("The yearly review: %s (rhythms.yearly).", r.When)
			}
			switch next, err := time.Parse(time.RFC3339, r.Next); {
			case r.DueNow:
				line += " One is due now: " + r.Covers + "."
			case err == nil:
				line += " Next: " + next.In(a.zone).Format(layout) + "."
			}
			a.out("%s\n", line)
		}
		if !briefJob {
			a.out("The brief job is not set up, so no brief is written by itself. `sully brief` writes one now.\n")
		}
		if cfg.Embed.Enabled {
			a.out("\nSearch by meaning: the mail still waiting is prepared each night from %s to %s (embed.at, embed.until).\n", cfg.Embed.At, cfg.Embed.Until)
			if !embedJob {
				a.out("The nightly job is not set up, so only `sully watch` (new mail) and `sully embed` prepare it.\n")
			}
		}
		if archiveHere(cfg) {
			a.out("\nThe archive pass: %s (archive.every, archive.at, archive.day).\n", cfg.Archive.Describe())
		}
		if len(view.InstallWrites) > 0 {
			a.out("\n`sully schedule install` would write:\n")
			for _, p := range view.InstallWrites {
				a.out("  %s\n", p)
			}
			a.out("and run:\n")
			for _, c := range view.InstallRuns {
				a.out("  %s\n", c)
			}
		}
	}
	if statusErr != nil {
		return fmt.Errorf("could not ask the computer about the background jobs: %w", statusErr)
	}
	return nil
}

func jobName(job string) string {
	switch job {
	case "watch":
		return "watcher (sully watch)"
	case "brief":
		return "brief (sully brief --scheduled)"
	case "embed":
		return "nightly job (sully embed --scheduled)"
	case "archive":
		return "archive pass (sully archive --scheduled)"
	}
	return job
}

// jobState says how one background job is doing, in a few words. The brief job runs for a moment at
// its set times, so "not running right now" is its usual state.
func jobState(j schedule.JobStatus) string {
	switch {
	case !j.Installed:
		return "not set up"
	case j.Running:
		return "running"
	case !j.Loaded:
		return "set up, but not started (run `sully schedule install` again)"
	case j.Exited && j.LastExit != 0:
		if j.Job == "brief" {
			return fmt.Sprintf("its last run stopped with a problem (code %d): `sully brief --scheduled` shows it", j.LastExit)
		}
		if j.Job == "embed" {
			return fmt.Sprintf("its last run stopped with a problem (code %d): `sully embed` shows it", j.LastExit)
		}
		if j.Job == "archive" {
			return fmt.Sprintf("its last run stopped (code %d): the archive log says why, and `sully doctor` checks the permissions", j.LastExit)
		}
		return fmt.Sprintf("not running: it last stopped with a problem (code %d)", j.LastExit)
	}
	if j.Job == "brief" {
		return "set up; it runs at its set times"
	}
	if j.Job == "embed" {
		return "set up; it runs each night"
	}
	if j.Job == "archive" {
		return "set up; it runs at its set time"
	}
	return "set up, not running right now"
}
