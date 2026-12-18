package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/agentic-incubator/sully/internal/schedule"
)

// Every name and address in these tests is made up.
//
// sully 0.2.0 reads and briefs; it no longer files or archives mail (plan step 6). These tests pin
// what a person who used 0.1.1 sees.

// The filing commands are gone outright, and the help no longer lists them.
func TestFilingCommandsAreGone(t *testing.T) {
	w := newWorld(t)
	for _, args := range [][]string{{"file"}, {"file", "--backfill"}, {"unfile", "--all"}, {"archive"}} {
		res := w.sully(args...)
		if res.code != exitUsage || !strings.Contains(res.stderr, "there is no command") {
			t.Errorf("sully %s: exit %d, stderr %q", strings.Join(args, " "), res.code, res.stderr)
		}
	}
	if res := w.sully("config", "rule", "list"); res.code != exitUsage {
		t.Errorf("sully config rule list: exit %d, stderr %q", res.code, res.stderr)
	}
	help := w.ok("help").stdout
	for _, gone := range []string{"sully file", "sully unfile", "sully archive", "config rule"} {
		if strings.Contains(help, gone) {
			t.Errorf("the help still lists %q", gone)
		}
	}
}

// A 0.1.1 settings file with [file] and [archive] still works. Each run says once, on standard
// error, which sections to delete; --json output stays clean.
func TestOldSettingsFileLoadsWithANotice(t *testing.T) {
	w := newWorld(t)
	w.settings("[file]\ndelay = \"10m\"\nfolders = \"{yyyy}/{mm}\"\n\n[archive]\nevery = \"nightly\"\nat = \"02:30\"\n")
	res := w.sully("config", "show")
	if res.code != exitOK {
		t.Fatalf("config show with a 0.1.1 file: exit %d, stderr %q", res.code, res.stderr)
	}
	if n := strings.Count(res.stderr, "[file]"); n != 1 || !strings.Contains(res.stderr, "[archive]") {
		t.Errorf("the notice should name [file] and [archive] once, got:\n%s", res.stderr)
	}
	js := w.sully("config", "show", "--json")
	if js.code != exitOK {
		t.Fatalf("config show --json: exit %d, stderr %q", js.code, js.stderr)
	}
	var v any
	if err := json.Unmarshal([]byte(js.stdout), &v); err != nil {
		t.Errorf("--json output is not JSON with the notice around: %v\n%s", err, js.stdout)
	}
	if strings.Contains(js.stdout, "[file]") {
		t.Error("the notice went into the JSON output")
	}

	// A fresh install hears nothing about it.
	fresh := newWorld(t)
	if res := fresh.sully("config", "show"); strings.Contains(res.stderr, "[file]") || strings.Contains(res.stderr, "0.2.0") {
		t.Errorf("a fresh install shows the notice:\n%s", res.stderr)
	}
}

// doctor no longer asks for the Accessibility permission or checks filing and the archive pass.
func TestDoctorOnlyChecksReading(t *testing.T) {
	w := newWorld(t)
	w.ok("sync")
	res := w.sully("doctor")
	for _, gone := range []string{"Accessibility", "System Events", "Archive pass", "Filing", "filed"} {
		if strings.Contains(res.stdout, gone) {
			t.Errorf("doctor still mentions %q:\n%s", gone, res.stdout)
		}
	}
}

// A Mac that ran 0.1.1 may still have the archive pass's background job. doctor says so.
func TestDoctorFindsTheOldArchiveJob(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the archive job only ever existed on macOS")
	}
	w := newWorld(t)
	w.oldArchiveJob()
	res := w.sully("doctor")
	if !strings.Contains(res.stdout, "sully schedule install") || !strings.Contains(res.stdout, "archive") {
		t.Errorf("doctor does not report the leftover archive job:\n%s", res.stdout)
	}
}

// oldArchiveJob puts a 0.1.1 archive plist in the tests' home folder, and takes it away afterwards.
func (w *world) oldArchiveJob() {
	w.t.Helper()
	dir := filepath.Join(os.Getenv("HOME"), "Library", "LaunchAgents")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		w.t.Fatal(err)
	}
	path := filepath.Join(dir, schedule.RetiredArchiveLabel+".plist")
	if err := os.WriteFile(path, []byte("<plist/>"), 0o600); err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(func() { _ = os.Remove(path) })
}

// `sully schedule install` and `remove` take away a 0.1.1 archive job, and say so; with none there,
// they say nothing about it.
func TestScheduleSaysItTookAwayTheOldArchiveJob(t *testing.T) {
	w := newWorld(t)
	oldInstall, oldRemove, oldLeft := scheduleInstall, scheduleRemove, leftoverArchiveJob
	scheduleInstall = func(schedule.Plan) error { return nil }
	scheduleRemove = func() error { return nil }
	t.Cleanup(func() { scheduleInstall, scheduleRemove, leftoverArchiveJob = oldInstall, oldRemove, oldLeft })

	for _, left := range []bool{true, false} {
		leftoverArchiveJob = func() (string, bool) { return "/made/up/archive.plist", left }
		for _, args := range [][]string{{"schedule", "install"}, {"schedule", "remove"}} {
			res := w.ok(args...)
			if said := strings.Contains(res.stdout, "took away the archive job an older sully left"); said != left {
				t.Errorf("sully %v with an old archive job %v: said so = %v\n%s", args, left, said, res.stdout)
			}
		}
	}
}
