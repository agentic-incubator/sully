package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentic-incubator/sully/internal/schedule"
)

// No test may reach launchd or systemd. This runs before any test does: installing and removing fail,
// and asking what is installed answers "nothing".
func init() {
	scheduleInstall = func(schedule.Plan) error { return errors.New("a test tried to install a real background job") }
	scheduleRemove = func() error { return errors.New("a test tried to remove a real background job") }
	scheduleStatus = func(context.Context) ([]schedule.JobStatus, error) {
		home := os.Getenv("HOME") // the tests' own temporary home folder, set in TestMain
		return []schedule.JobStatus{
			{Job: "watch", Unit: schedule.WatchLabel, Path: filepath.Join(home, "units", "watch")},
			{Job: "brief", Unit: schedule.BriefLabel, Path: filepath.Join(home, "units", "brief")},
		}, nil
	}
	executablePath = func() (string, error) { return filepath.Join(testRoot, "bin", "sully"), nil }
}

func TestSchedule(t *testing.T) {
	w := newWorld(t)
	var installed []schedule.Plan
	removed := 0
	oldInstall, oldRemove := scheduleInstall, scheduleRemove
	scheduleInstall = func(p schedule.Plan) error { installed = append(installed, p); return nil }
	scheduleRemove = func() error { removed++; return nil }
	t.Cleanup(func() { scheduleInstall, scheduleRemove = oldInstall, oldRemove })

	for _, args := range [][]string{{"schedule", "install"}, {"schedule", "install", "--no-brief"}} {
		res := w.ok(args...)
		if !strings.Contains(res.stdout, "watches your mail in the background") || !strings.Contains(res.stdout, "no brief job was set up") {
			t.Errorf("sully %v printed:\n%s", args, res.stdout)
		}
	}
	if len(installed) != 2 {
		t.Fatalf("install was asked for %d times", len(installed))
	}
	sully, _ := executablePath()
	for _, p := range installed {
		if p.Sully != sully || !p.Watch || p.Brief {
			t.Errorf("the plan = %+v: want the watcher only, starting %s", p, sully)
		}
		// This run was pointed at its own settings and index, so the job must be too.
		if p.Env["SULLY_CONFIG"] != w.config || p.Env["SULLY_DB"] != w.db {
			t.Errorf("the job's environment = %v", p.Env)
		}
		for key := range p.Env {
			if key != "SULLY_CONFIG" && key != "SULLY_DB" {
				t.Errorf("the job's environment carries %s", key)
			}
		}
	}

	show := w.ok("schedule", "show")
	for _, want := range []string{"JOB", "watcher (sully watch)", "not set up", "would write", "brief job arrives with briefs"} {
		if !strings.Contains(show.stdout, want) {
			t.Errorf("schedule show does not hold %q:\n%s", want, show.stdout)
		}
	}
	v := w.object(exitOK, "schedule", "show", "--json")
	jobs := path(t, v, "jobs").([]any)
	if len(jobs) != 2 || path(t, jobs[0], "job") != "watch" || path(t, jobs[0], "installed") != false || path(t, jobs[0], "running") != false {
		t.Errorf("schedule show --json = %v", v)
	}
	writes := path(t, v, "install_writes").([]any)
	if len(writes) != 1 || !strings.Contains(writes[0].(string), "watch") {
		t.Errorf("install would write %v, want the watcher's unit file only", writes)
	}
	if len(path(t, v, "install_runs").([]any)) == 0 {
		t.Errorf("schedule show --json lists no commands: %v", v)
	}

	if res := w.ok("schedule", "remove"); removed != 1 || !strings.Contains(res.stdout, "Removed sully's background service") {
		t.Errorf("schedule remove: removed %d times, printed %q", removed, res.stdout)
	}
	for _, args := range [][]string{{"schedule"}, {"schedule", "sideways"}} {
		if res := w.sully(args...); res.code != exitUsage {
			t.Errorf("sully %v: exit %d", args, res.code)
		}
	}

	// A computer that will not say how the service is doing: show says so and fails.
	oldStatus := scheduleStatus
	scheduleStatus = func(context.Context) ([]schedule.JobStatus, error) { return nil, errors.New("no service manager here") }
	t.Cleanup(func() { scheduleStatus = oldStatus })
	if res := w.sully("schedule", "show"); res.code != exitFailure || !strings.Contains(res.stderr, "no service manager here") {
		t.Errorf("schedule show without a service manager: exit %d, stderr %q", res.code, res.stderr)
	}
}
