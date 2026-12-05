package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/agentic-incubator/sully/internal/schedule"
)

var scheduleCommand = command{
	name: "schedule",
	usage: []usageLine{
		{"schedule install [--no-brief]", "run `sully watch` whenever you are signed in"},
		{"schedule remove", "stop the background service and remove it"},
		{"schedule show [--json]", "how the background service is doing"},
	},
	notes: "The background service runs as you, and only while you are signed in: a launchd agent on a Mac, a\n" +
		"systemd user unit on Linux. Nothing here needs admin rights, and `sully schedule remove` undoes it.\n" +
		"`sully schedule show` changes nothing.\n\n" +
		"The scheduled brief arrives together with briefs in a later version. Until then `install` sets up the\n" +
		"watcher only, with or without --no-brief.\n",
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
	Jobs          []jobView `json:"jobs"`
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

func runSchedule(ctx context.Context, a *app, args []string) error {
	fs := a.flags()
	fs.Bool("no-brief", false, "") // accepted already; it starts to matter when briefs arrive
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
		return scheduleInstallNow(a)
	case "remove":
		if err := scheduleRemove(); err != nil {
			return fmt.Errorf("could not remove the background service: %w. `sully schedule show` says what is still there", err)
		}
		a.out("Removed sully's background service. Your mail, your settings and sully's index are untouched.\n")
		return nil
	case "show":
		return scheduleShow(ctx, a, *asJSON)
	}
	return usagef("%q is not something `sully schedule` knows: use install, remove or show", words[0])
}

// schedulePlan is what `sully schedule install` sets up in 0.1: the watcher, and no brief job yet.
func schedulePlan(a *app) (schedule.Plan, error) {
	sully, err := sullyProgram()
	if err != nil {
		return schedule.Plan{}, err
	}
	plan := schedule.Plan{Sully: sully, Watch: true, Env: map[string]string{}}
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
		return "", fmt.Errorf("could not find where the sully program is (%w), so the background service can't be set up", err)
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

func scheduleInstallNow(a *app) error {
	plan, err := schedulePlan(a)
	if err != nil {
		return err
	}
	if err := scheduleInstall(plan); err != nil {
		return fmt.Errorf("could not set up the background service: %w. `sully schedule show` says what is there now", err)
	}
	a.out("sully now watches your mail in the background whenever you are signed in.\n")
	if files, err := plan.Files(); err == nil {
		for _, f := range files {
			a.out("  wrote %s\n", f.Path)
		}
	}
	a.out("It starts %s.\n", plan.Sully)
	a.out("The scheduled brief arrives with briefs in a later version, so no brief job was set up.\n" +
		"`sully schedule show` says how the service is doing; `sully schedule remove` takes it away.\n")
	return nil
}

func scheduleShow(ctx context.Context, a *app, asJSON bool) error {
	view := scheduleView{Jobs: []jobView{}, InstallWrites: []string{}, InstallRuns: []string{}}
	jobs, statusErr := scheduleStatus(ctx)
	for _, j := range jobs {
		view.Jobs = append(view.Jobs, jobView{
			Job: j.Job, Unit: j.Unit, File: j.Path, Installed: j.Installed, Loaded: j.Loaded,
			Running: j.Running, HasRun: j.Exited, LastExit: j.LastExit,
		})
	}
	plan, planErr := schedulePlan(a)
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
		a.out("\nThe brief job arrives with briefs in a later version.\n")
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
		return fmt.Errorf("could not ask the computer about the background service: %w", statusErr)
	}
	return nil
}

func jobName(job string) string {
	switch job {
	case "watch":
		return "watcher (sully watch)"
	case "brief":
		return "brief"
	}
	return job
}

// jobState says how one background job is doing, in a few words.
func jobState(j schedule.JobStatus) string {
	switch {
	case !j.Installed:
		return "not set up"
	case j.Running:
		return "running"
	case !j.Loaded:
		return "set up, but not started (run `sully schedule install` again)"
	case j.Exited && j.LastExit != 0:
		return fmt.Sprintf("not running: it last stopped with a problem (code %d)", j.LastExit)
	}
	return "set up, not running right now"
}
