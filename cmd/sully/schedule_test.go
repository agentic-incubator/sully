package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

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
			{Job: "embed", Unit: schedule.EmbedLabel, Path: filepath.Join(home, "units", "embed")},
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

	runs := []struct {
		args         []string
		watch, brief bool
		says         []string
	}{
		{[]string{"schedule", "install"}, true, true, []string{
			"watches your mail in the background", "A brief is written every ", " at 06:00, on mon-sun (brief.every, brief.at, brief.days, brief.quiet)",
			"run `sully schedule install` again", "No engine is chosen yet", "Search by meaning is off (embed.enabled), so there is no nightly job",
		}},
		{[]string{"schedule", "install", "--no-brief"}, true, false, []string{"watches your mail in the background", "No brief job is set up (--no-brief)"}},
		{[]string{"schedule", "install", "--no-watch"}, false, true, []string{"The watcher is not set up (--no-watch)", "A brief is written every "}},
	}
	sully, _ := executablePath()
	for i, run := range runs {
		res := w.ok(run.args...)
		for _, want := range run.says {
			if !strings.Contains(res.stdout, want) {
				t.Errorf("sully %v does not say %q:\n%s", run.args, want, res.stdout)
			}
		}
		if len(installed) != i+1 {
			t.Fatalf("after sully %v, install was asked for %d times", run.args, len(installed))
		}
		p := installed[i]
		if p.Sully != sully || p.Watch != run.watch || p.Brief != run.brief || p.Every != 24*time.Hour || p.At != "06:00" || p.Embed {
			t.Errorf("sully %v: the plan = %+v", run.args, p)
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

	if res := w.sully("schedule", "install", "--no-brief", "--no-watch"); res.code != exitUsage || len(installed) != len(runs) {
		t.Errorf("install with nothing to set up: exit %d, %d installs", res.code, len(installed))
	}

	// Nothing is set up and no brief was written yet: show says so, and that one is due.
	show := w.ok("schedule", "show")
	for _, want := range []string{
		"JOB", "watcher (sully watch)", "brief (sully brief --scheduled)", "not set up", "would write",
		"Briefs: every ", "No scheduled brief was written yet.", "One is due now: no brief has been written yet.", "The brief job is not set up",
	} {
		if !strings.Contains(show.stdout, want) {
			t.Errorf("schedule show does not hold %q:\n%s", want, show.stdout)
		}
	}
	v := w.object(exitOK, "schedule", "show", "--json")
	jobs := path(t, v, "jobs").([]any)
	if len(jobs) != 3 || path(t, jobs[2], "job") != "embed" || path(t, jobs[0], "job") != "watch" || path(t, jobs[0], "installed") != false || path(t, jobs[0], "running") != false || path(t, jobs[1], "job") != "brief" {
		t.Errorf("schedule show --json = %v", v)
	}
	if path(t, v, "brief", "due_now") != true || path(t, v, "brief", "next_due") != "2026-12-05T10:00:00Z" || path(t, v, "brief", "last_scheduled") != "" ||
		path(t, v, "brief", "at") != "06:00" || path(t, v, "brief", "days") != "mon-sun" {
		t.Errorf("schedule show --json, the brief: %v", path(t, v, "brief"))
	}
	writes := path(t, v, "install_writes").([]any)
	if len(writes) < 2 || !strings.Contains(writes[0].(string), "watch") || !strings.Contains(fmt.Sprint(writes[1:]), "brief") {
		t.Errorf("install would write %v, want the unit files of the watcher and of the brief job", writes)
	}
	if len(path(t, v, "install_runs").([]any)) == 0 {
		t.Errorf("schedule show --json lists no commands: %v", v)
	}
	if _, err := os.Stat(w.db); !os.IsNotExist(err) {
		t.Errorf("schedule show made sully's index: %v", err)
	}

	// The times come from the settings. A brief that could never be written is not scheduled.
	w.settings("[brief]\nevery = \"7d\"\nat = \"07:30\"\ndays = \"mon-fri\"\n")
	w.ok("schedule", "install")
	if p := installed[len(installed)-1]; p.Every != 7*24*time.Hour || p.At != "07:30" || !p.Brief || !p.Watch {
		t.Errorf("the plan for a weekly brief = %+v", p)
	}
	// Saturday is not one of the brief's days: the next one is due on Monday.
	if v := w.object(exitOK, "schedule", "show", "--json"); path(t, v, "brief", "due_now") != false || path(t, v, "brief", "next_due") != "2026-12-07T07:30:00Z" {
		t.Errorf("a weekday brief seen on a Saturday: %v", path(t, v, "brief"))
	}
	w.settings("[brief]\nskip = [\"no-such-section\"]\n")
	before := len(installed)
	if res := w.sully("schedule", "install"); res.code != exitFailure || len(installed) != before || !strings.Contains(res.stderr, "no-such-section") || !strings.Contains(res.stderr, "--no-brief") {
		t.Errorf("install with a brief that can't be written: exit %d, %d installs\n%s", res.code, len(installed)-before, res.stderr)
	}
	w.ok("schedule", "install", "--no-brief")
	w.settings("")

	if res := w.ok("schedule", "remove"); removed != 1 || !strings.Contains(res.stdout, "Removed sully's background jobs") {
		t.Errorf("schedule remove: removed %d times, printed %q", removed, res.stdout)
	}

	// Once the brief job is there, changing its times says that it has to be set up again.
	oldStatus := scheduleStatus
	scheduleStatus = func(context.Context) ([]schedule.JobStatus, error) {
		return []schedule.JobStatus{
			{Job: "watch", Unit: schedule.WatchLabel, Installed: true, Loaded: true, Running: true},
			{Job: "brief", Unit: schedule.BriefLabel, Installed: true, Loaded: true, Exited: true, LastExit: 1},
		}, nil
	}
	if res := w.ok("config", "set", "brief.at", "07:00"); !strings.Contains(res.stderr, "Run `sully schedule install` again") {
		t.Errorf("config set brief.at with the brief job set up said %q", res.stderr)
	}
	if res := w.ok("config", "set", "brief.length", "short"); strings.Contains(res.stderr, "schedule install") {
		t.Errorf("config set brief.length said %q", res.stderr)
	}
	if show := w.ok("schedule", "show"); !strings.Contains(show.stdout, "its last run stopped with a problem (code 1): `sully brief --scheduled` shows it") || strings.Contains(show.stdout, "The brief job is not set up") {
		t.Errorf("schedule show with a brief job that failed:\n%s", show.stdout)
	}
	if doctor := w.sully("doctor"); !strings.Contains(doctor.stdout, "PROBLEM  Scheduled brief") || !strings.Contains(doctor.stdout, "sully brief --scheduled") {
		t.Errorf("doctor with a brief job that failed:\n%s", doctor.stdout)
	}
	scheduleStatus = oldStatus
	for _, args := range [][]string{{"schedule"}, {"schedule", "sideways"}} {
		if res := w.sully(args...); res.code != exitUsage {
			t.Errorf("sully %v: exit %d", args, res.code)
		}
	}

	// A computer that will not say how the service is doing: show says so and fails.
	scheduleStatus = func(context.Context) ([]schedule.JobStatus, error) { return nil, errors.New("no service manager here") }
	t.Cleanup(func() { scheduleStatus = oldStatus })
	if res := w.sully("schedule", "show"); res.code != exitFailure || !strings.Contains(res.stderr, "no service manager here") {
		t.Errorf("schedule show without a service manager: exit %d, stderr %q", res.code, res.stderr)
	}
}

// With search by meaning on, `sully schedule install` sets up the nightly job too, at embed.at; it
// can be left out, and `sully schedule show` reports on it.
func TestScheduleTheNightlyJob(t *testing.T) {
	w := newWorld(t)
	var installed []schedule.Plan
	oldInstall := scheduleInstall
	scheduleInstall = func(p schedule.Plan) error { installed = append(installed, p); return nil }
	t.Cleanup(func() { scheduleInstall = oldInstall })
	w.settings(searchAt(nowhereServer))

	res := w.ok("schedule", "install")
	if p := installed[len(installed)-1]; !p.Embed || p.EmbedAt != "02:00" || !p.Watch || !p.Brief {
		t.Errorf("the plan with search by meaning on = %+v", p)
	}
	if !strings.Contains(res.stdout, "prepared each night from 02:00 to 06:00 (embed.at, embed.until)") || !strings.Contains(res.stdout, "After you change embed.at") {
		t.Errorf("schedule install with search by meaning on:\n%s", res.stdout)
	}
	if res := w.ok("schedule", "install", "--no-embed"); installed[len(installed)-1].Embed || !strings.Contains(res.stdout, "No nightly job is set up (--no-embed)") {
		t.Errorf("--no-embed: %+v\n%s", installed[len(installed)-1], res.stdout)
	}
	w.ok("schedule", "install", "--no-brief", "--no-watch")
	if p := installed[len(installed)-1]; !p.Embed || p.Watch || p.Brief {
		t.Errorf("the nightly job alone: %+v", p)
	}
	if res := w.sully("schedule", "install", "--no-brief", "--no-watch", "--no-embed"); res.code != exitUsage {
		t.Errorf("all three left out: exit %d", res.code)
	}
	w.settings(searchAt(nowhereServer) + "at = \"01:15\"\nuntil = \"05:00\"\n")
	w.ok("schedule", "install")
	if p := installed[len(installed)-1]; p.EmbedAt != "01:15" {
		t.Errorf("embed.at 01:15 gave a plan at %q", p.EmbedAt)
	}

	show := w.ok("schedule", "show")
	// The file the nightly job would be written to: a launchd plist on macOS, a systemd timer on Linux.
	unit := schedule.EmbedLabel
	if runtime.GOOS != "darwin" {
		unit = schedule.EmbedTimer
	}
	for _, want := range []string{"nightly job (sully embed --scheduled)", "each night from 01:15 to 05:00", "The nightly job is not set up", unit} {
		if !strings.Contains(show.stdout, want) {
			t.Errorf("schedule show does not hold %q:\n%s", want, show.stdout)
		}
	}
	oldStatus := scheduleStatus
	t.Cleanup(func() { scheduleStatus = oldStatus })
	scheduleStatus = func(context.Context) ([]schedule.JobStatus, error) {
		return []schedule.JobStatus{
			{Job: "watch", Unit: schedule.WatchLabel, Installed: true, Loaded: true, Running: true},
			{Job: "brief", Unit: schedule.BriefLabel, Installed: true, Loaded: true},
			{Job: "embed", Unit: schedule.EmbedLabel, Installed: true, Loaded: true, Exited: true, LastExit: 1},
		}, nil
	}
	show = w.ok("schedule", "show")
	if !strings.Contains(show.stdout, "its last run stopped with a problem (code 1)") || strings.Contains(show.stdout, "The nightly job is not set up") {
		t.Errorf("schedule show with a nightly job that failed:\n%s", show.stdout)
	}
}
