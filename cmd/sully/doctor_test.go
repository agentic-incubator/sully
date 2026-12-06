package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge/applemail/applemailtest"
	"github.com/agentic-incubator/sully/internal/bridge/thunderbird"
	"github.com/agentic-incubator/sully/internal/schedule"
)

func TestDoctor(t *testing.T) {
	w := newWorld(t)
	checks := func(v map[string]any) map[string]map[string]any {
		t.Helper()
		out := map[string]map[string]any{}
		problems := 0
		for _, c := range path(t, v, "checks").([]any) {
			check := c.(map[string]any)
			for _, key := range []string{"name", "ok", "detail", "fix"} {
				if _, ok := check[key]; !ok {
					t.Errorf("a check has no %q: %v", key, check)
				}
			}
			if check["ok"] != true {
				problems++
				if check["fix"] == "" {
					t.Errorf("the check %q failed and says nothing to do", check["name"])
				}
			}
			out[check["name"].(string)] = check
		}
		if path(t, v, "problems") != float64(problems) || path(t, v, "ok") != (problems == 0) {
			t.Errorf("doctor counts %v problems, the checks show %d", path(t, v, "problems"), problems)
		}
		return out
	}
	// doctor exits with 1 exactly when a check failed.
	doctor := func() map[string]map[string]any {
		t.Helper()
		res := w.sully("doctor", "--json")
		v := w.parse("doctor --json", res.stdout)
		got := checks(v)
		if (res.code == exitFailure) != (path(t, v, "ok") == false) || res.code > exitFailure {
			t.Errorf("doctor: exit %d with ok=%v", res.code, path(t, v, "ok"))
		}
		return got
	}

	// A fresh computer: nothing synced, nothing scheduled. doctor says so and creates nothing.
	fresh := doctor()
	for name, wantFix := range map[string]string{
		"sully's index":      "Run `sully sync`.",
		"Background service": "Run `sully schedule install`.",
	} {
		if c := fresh[name]; c == nil || c["ok"] != false || c["fix"] != wantFix {
			t.Errorf("on a fresh computer, %q = %v", name, c)
		}
	}
	if c := fresh["Settings file"]; c == nil || c["ok"] != true {
		t.Errorf("Settings file = %v", c)
	}
	if _, err := os.Stat(w.db); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("doctor created sully's index: %v", err)
	}
	if _, err := os.Stat(watchLockPath(w.db)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("doctor created the watcher's lock file: %v", err)
	}

	// After a sync, with the service set up and a watcher running.
	w.ok("sync")
	oldStatus := scheduleStatus
	scheduleStatus = func(context.Context) ([]schedule.JobStatus, error) {
		return []schedule.JobStatus{{Job: "watch", Installed: true, Loaded: true, Running: true}}, nil
	}
	t.Cleanup(func() { scheduleStatus = oldStatus })
	lock, err := acquireWatchLock(watchLockPath(w.db), w.now)
	if err != nil {
		t.Fatal(err)
	}
	ready := doctor()
	for _, name := range []string{"Settings file", "sully's index", "Accounts in use", "Files new mail since", "Last look at your mail", "Background service", "Watcher"} {
		if c := ready[name]; c == nil || c["ok"] != true {
			t.Errorf("after setup, %q = %v", name, c)
		}
	}
	if d := ready["Accounts in use"]["detail"].(string); !strings.Contains(d, applemailtest.GmailAddress) || !strings.Contains(d, applemailtest.OutlookAddress) || strings.Contains(d, applemailtest.OtherAddress) {
		t.Errorf("Accounts in use = %q", d)
	}
	if d := ready["Files new mail since"]["detail"].(string); !strings.Contains(d, "2026-12-05 10:00 UTC") {
		t.Errorf("Files new mail since = %q", d)
	}
	if d := ready["Watcher"]["detail"].(string); !strings.Contains(d, "Running since 2026-12-05 10:00 UTC") {
		t.Errorf("Watcher = %q", d)
	}
	if d := ready["sully's index"]["detail"].(string); !strings.Contains(d, "layout 1") {
		t.Errorf("sully's index = %q", d)
	}

	// The service is set up but the watcher has stopped: that is a problem with a way out.
	w.now = start.Add(time.Hour)
	lock.release(w.now)
	stopped := doctor()
	if c := stopped["Watcher"]; c["ok"] != false || !strings.Contains(c["detail"].(string), "It last ran from 2026-12-05 10:00 UTC to 2026-12-05 11:00 UTC") || !strings.Contains(c["fix"].(string), "sully watch --once") {
		t.Errorf("with the watcher stopped, Watcher = %v", c)
	}

	// Broken settings are one failed line, and the other checks still run.
	w.settings("[file]\ndelay = \"soon\"\n")
	broken := doctor()
	if c := broken["Settings file"]; c["ok"] != false || !strings.Contains(c["fix"].(string), "sully config edit") {
		t.Errorf("with broken settings, Settings file = %v", c)
	}
	if broken["sully's index"]["ok"] != true {
		t.Errorf("with broken settings the index check did not run: %v", broken["sully's index"])
	}

	// The same for people: aligned lines, a count, and exit 1.
	human := w.sully("doctor")
	if human.code != exitFailure || !strings.Contains(human.stdout, "PROBLEM  Settings file") || !strings.Contains(human.stdout, "What to do: Run `sully config edit`") || !strings.Contains(human.stdout, "to fix") {
		t.Errorf("doctor for people: exit %d\n%s", human.code, human.stdout)
	}
	w.onlyEnsureAndMove()
}

func TestDoctorWithThunderbirdChosen(t *testing.T) {
	w := newWorld(t)
	w.settings("[accounts]\nclient = \"thunderbird\"\n")
	// Thunderbird is not set up on this made-up computer, so its checks fail, and each says what to do.
	v := w.object(exitFailure, "doctor", "--json")
	names := map[string]map[string]any{}
	for _, c := range path(t, v, "checks").([]any) {
		names[path(t, c, "name").(string)] = c.(map[string]any)
	}
	if in := names["Mail apps in use"]; in == nil || in["ok"] != true || !strings.Contains(in["detail"].(string), "Thunderbird") || strings.Contains(in["detail"].(string), "Apple Mail") {
		t.Errorf("doctor's line about the mail apps in use = %v", in)
	}
	for _, name := range []string{thunderbird.CheckHelper, thunderbird.CheckAddon} {
		c := names[name]
		if c == nil || c["ok"] != false || c["fix"] == "" {
			t.Errorf("doctor's check %q = %v, want a problem that says what to do", name, c)
		}
	}
	if helper := names[thunderbird.CheckHelper]; helper != nil && !strings.Contains(fmt.Sprint(helper["fix"]), "sully bridge install") {
		t.Errorf("the missing helper file does not point at `sully bridge install`: %v", helper)
	}
	for name := range names {
		if strings.Contains(name, "Mail's index") || strings.Contains(name, "control Mail") {
			t.Errorf("with Thunderbird chosen, doctor ran an Apple Mail check: %q", name)
		}
	}
}

func TestDoctorNamesAMissingPermission(t *testing.T) {
	w := newWorld(t)
	w.deliver(mail{subject: "anything", received: start.Add(-time.Hour)})
	w.ok("sync")
	before, err := os.ReadFile(w.state)
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("FAKE_MAIL_ERROR", "-1743") // macOS: "not allowed to control Mail"
	doctor := w.sully("doctor")
	if doctor.code != exitFailure || !strings.Contains(doctor.stdout, "PROBLEM  Permission to control Mail") {
		t.Errorf("doctor without the permission: exit %d\n%s", doctor.code, doctor.stdout)
	}
	if after, _ := os.ReadFile(w.state); !bytes.Equal(before, after) {
		t.Errorf("doctor without the permission changed the made-up Mail")
	}
}

func TestDoctorSeesARunningWatcher(t *testing.T) {
	w := newWorld(t)
	w.ok("sync")
	w.now = start.Add(10 * time.Minute)

	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	stderr, done := w.begin(ctx, "watch")
	waitFor(t, "the watcher's first check", func() bool { return strings.Contains(stderr.String(), "checking for new mail every") })
	if doctor := w.sully("doctor"); !strings.Contains(doctor.stdout, "Running since 2026-12-05 10:10 UTC") {
		t.Errorf("doctor does not see the watcher:\n%s", doctor.stdout)
	}
	stop()
	select {
	case res := <-done:
		if res.code != exitOK {
			t.Errorf("the watcher: exit %d, stderr %q", res.code, res.stderr)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the watcher did not stop")
	}
	if doctor := w.sully("doctor"); strings.Contains(doctor.stdout, "Running since") {
		t.Errorf("doctor still sees a watcher after it stopped:\n%s", doctor.stdout)
	}
}
