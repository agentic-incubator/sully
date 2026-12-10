package main

import (
	"runtime"
	"strings"
	"testing"
	"time"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
	"github.com/agentic-incubator/sully/internal/bridge/applemail/applemailtest"
	"github.com/agentic-incubator/sully/internal/schedule"
)

// archiveWorld is a made-up Mail with a real Mac's habits: Gmail filing only labels. Two Gmail
// messages and one Outlook message arrive after sully started and are filed; the Gmail ones stay in
// the Inbox with their month label, waiting for the archive pass.
func archiveWorld(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.settings("[file]\ndelay = \"0\"\n")
	w.save(applemailtest.RealHabits(w.mailApp()))
	w.ok("sync")
	w.deliver(mail{subject: "one", body: "word-one", received: start.Add(time.Minute)})
	w.deliver(mail{subject: "two", body: "word-two", received: start.Add(2 * time.Minute)})
	w.deliver(mail{account: outlook, subject: "three", body: "word-three", received: start.Add(3 * time.Minute)})
	w.now = start.Add(10 * time.Minute)
	w.ok("sync")
	if res := w.sully("file"); res.code != exitFailure {
		t.Fatalf("file: exit %d, want %d (the Gmail mail only gets labelled)\n%s%s", res.code, exitFailure, res.stdout, res.stderr)
	}
	w.mailSyncs()
	if w.whereNow(gmail, "word-one") != "INBOX" || w.whereNow(outlook, "word-three") != "2026/12" {
		t.Fatalf("after filing: one in %q, three in %q", w.whereNow(gmail, "word-one"), w.whereNow(outlook, "word-three"))
	}
	return w
}

func TestArchiveDryRunChangesNothing(t *testing.T) {
	w := archiveWorld(t)
	v := w.object(exitOK, "archive", "--dry-run", "--json")
	for key, want := range map[string]any{"dry_run": true, "waiting": float64(2), "would_archive": float64(2), "archived": float64(0), "stopped": false} {
		if path(t, v, key) != want {
			t.Errorf("%s = %v, want %v", key, path(t, v, key), want)
		}
	}
	if n := w.requests()[scripts.Archive] + w.requests()[scripts.ArchiveBatch]; n != 0 {
		t.Errorf("a dry run asked Mail to archive %d times", n)
	}
	res := w.ok("archive", "--dry-run")
	if !strings.Contains(res.stdout, "would archive") || !strings.Contains(res.stdout, "Nothing was changed") {
		t.Errorf("dry run output:\n%s", res.stdout)
	}
}

func TestArchiveTakesFiledGmailMailOutOfTheInbox(t *testing.T) {
	w := archiveWorld(t)
	res := w.ok("archive")
	if !strings.Contains(res.stdout, "Archived 2 messages") || !strings.Contains(res.stdout, "All Mailboxes") {
		t.Errorf("output:\n%s", res.stdout)
	}
	// Both messages are archived together in one verified viewer batch click.
	if n := w.requests()[scripts.ArchiveBatch]; n != 1 {
		t.Errorf("Mail was asked to batch-archive %d times, want 1 (single=%d)", n, w.requests()[scripts.Archive])
	}
	// Nothing is left in the Inbox, as Mail's own index shows it, and filing does not take the archive for mail the person moved.
	v := w.object(exitOK, "archive", "--json")
	if path(t, v, "waiting") != float64(0) {
		t.Errorf("second run: %v", v)
	}
	w.ok("sync")
	if v := w.object(exitOK, "file", "--dry-run", "--json"); path(t, v, "plan", "due") != float64(0) || path(t, v, "plan", "moved_back") != float64(0) {
		t.Errorf("filing after the archive pass: %v", path(t, v, "plan"))
	}
}

func TestArchiveLimit(t *testing.T) {
	w := archiveWorld(t)
	v := w.object(exitOK, "archive", "--limit", "1", "--json")
	if path(t, v, "archived") != float64(1) || path(t, v, "remaining") != float64(1) {
		t.Errorf("--limit 1: %v", v)
	}
	if res := w.sully("archive", "--limit", "none"); res.code != exitUsage {
		t.Errorf("--limit none: exit %d", res.code)
	}
}

func TestArchiveStopsOnAMissingPermission(t *testing.T) {
	w := archiveWorld(t)
	state := w.mailApp()
	state.ArchiveFail = "NEEDS_ACCESSIBILITY"
	w.save(state)
	res := w.sully("archive")
	if res.code != exitFailure || !strings.Contains(res.stderr, "Accessibility") || !strings.Contains(res.stderr, "permission") {
		t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s", res.code, res.stdout, res.stderr)
	}
	if n := w.requests()[scripts.Archive] + w.requests()[scripts.ArchiveBatch]; n != 1 {
		t.Errorf("asked %d times after a permission error, want 1", n)
	}
	v := w.parse("archive", w.sully("archive", "--json").stdout)
	if path(t, v, "permission_needed") != true || path(t, v, "stopped") != true {
		t.Errorf("--json: %v", v)
	}
}

func TestArchiveStopsAtASurprise(t *testing.T) {
	w := archiveWorld(t)
	state := w.mailApp()
	state.ArchiveDoesNothing = true
	w.save(state)
	res := w.sully("archive")
	if res.code != exitFailure || !strings.Contains(res.stderr, "first surprise") {
		t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s", res.code, res.stdout, res.stderr)
	}
	if n := w.requests()[scripts.Archive] + w.requests()[scripts.ArchiveBatch]; n != 1 {
		t.Errorf("sully went on after the surprise: %d archive requests", n)
	}
}

func TestScheduledArchiveDoesNothingWhenOnDemand(t *testing.T) {
	w := archiveWorld(t)
	res := w.ok("archive", "--scheduled")
	if !strings.Contains(res.stderr, "did nothing") || w.requests()[scripts.Archive]+w.requests()[scripts.ArchiveBatch] != 0 {
		t.Errorf("stderr:\n%s, %d requests", res.stderr, w.requests()[scripts.Archive]+w.requests()[scripts.ArchiveBatch])
	}
	w.ok("config", "set", "archive.every", "nightly")
	w.ok("archive", "--scheduled")
	if n := w.requests()[scripts.ArchiveBatch]; n != 1 {
		t.Errorf("the scheduled pass asked %d batch times, want 1 (single=%d)", n, w.requests()[scripts.Archive])
	}
}

func TestArchiveWaitsForFiling(t *testing.T) {
	w := archiveWorld(t)
	release, err := tryFilingLock(filingLockPath(w.db))
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	old := filingLockWait
	filingLockWait = 300 * time.Millisecond
	defer func() { filingLockWait = old }()
	res := w.sully("archive")
	if res.code != exitFailure || !strings.Contains(res.stderr, "another sully is filing or archiving") {
		t.Errorf("exit %d\n%s", res.code, res.stderr)
	}
	if n := w.requests()[scripts.Archive] + w.requests()[scripts.ArchiveBatch]; n != 0 {
		t.Errorf("archived %d while filing held the lock", n)
	}
}

// TestWatcherWaitsForTheArchivePass: while the archive pass holds the filing lock, the watcher's
// filing step waits for the next check instead of asking Mail for a move at the same moment.
func TestWatcherWaitsForTheArchivePass(t *testing.T) {
	w := newWorld(t)
	w.ok("sync")
	w.deliver(mail{account: outlook, subject: "new", body: "word-new", received: start.Add(time.Minute)})
	w.now = start.Add(10 * time.Minute)
	release, err := tryFilingLock(filingLockPath(w.db))
	if err != nil {
		t.Fatal(err)
	}
	res := w.ok("watch", "--once")
	if n := w.requests()[scripts.Move]; n != 0 || !strings.Contains(res.stderr, "filing waits") {
		t.Errorf("the watcher asked for %d moves while the lock was held\n%s", n, res.stderr)
	}
	release()
	w.ok("watch", "--once")
	if n := w.requests()[scripts.Move]; n == 0 {
		t.Error("the watcher did not file once the lock was free")
	}
}

func TestScheduleInstallCarriesTheArchiveSettings(t *testing.T) {
	w := newWorld(t)
	var installed []schedule.Plan
	old := scheduleInstall
	scheduleInstall = func(p schedule.Plan) error { installed = append(installed, p); return nil }
	t.Cleanup(func() { scheduleInstall = old })

	res := w.ok("config", "set", "archive.every", "weekly")
	if !strings.Contains(res.stderr, "every Monday at 02:30") || !strings.Contains(res.stderr, "sully schedule install") {
		t.Errorf("config set archive.every says:\n%s", res.stderr)
	}
	w.ok("config", "set", "archive.day", "friday")
	res = w.ok("schedule", "install", "--no-brief")
	if len(installed) != 1 || installed[0].Archive.Every != "weekly" || installed[0].Archive.Day != "friday" {
		t.Fatalf("installed %+v", installed)
	}
	if runtime.GOOS == "darwin" && !strings.Contains(res.stdout, "every Friday at 02:30") {
		t.Errorf("install output:\n%s", res.stdout)
	}
	if runtime.GOOS != "darwin" && !strings.Contains(res.stdout, "not set up here") {
		t.Errorf("install output off a Mac:\n%s", res.stdout)
	}
	w.ok("config", "set", "archive.every", "on-demand")
	w.ok("schedule", "install", "--no-brief")
	if installed[1].Archive.Scheduled() {
		t.Errorf("on-demand still schedules the archive pass: %+v", installed[1].Archive)
	}
}

// sully doctor checks the permissions the archive pass needs once a Gmail account in Apple Mail is in
// use. A missing one is a note while the pass only runs by hand, and a problem once it is scheduled.
func TestDoctorChecksTheArchivePermissions(t *testing.T) {
	w := newWorld(t)
	const name = "Archive pass (Gmail in Apple Mail)"
	w.ok("sync")
	if c := w.doctorCheck(name); c["ok"] != true || c["warning"] != false || !strings.Contains(c["detail"].(string), "only when you run `sully archive`") {
		t.Errorf("all allowed: %v", c)
	}
	state := w.mailApp()
	state.ArchiveCheckFail = "NEEDS_ACCESSIBILITY"
	w.save(state)
	c := w.doctorCheck(name)
	if c["ok"] != true || c["warning"] != true || !strings.Contains(c["detail"].(string), "Accessibility") {
		t.Errorf("by hand, Accessibility missing: %v", c)
	}
	if strings.Contains(c["detail"].(string), "to create a month folder on an Outlook account") {
		t.Errorf("archive doctor check should not reuse the Outlook folder wording: %v", c["detail"])
	}
	w.ok("config", "set", "archive.every", "nightly")
	if c := w.doctorCheck(name); c["ok"] != false || !strings.Contains(c["fix"].(string), "Grant") {
		t.Errorf("scheduled, Accessibility missing: %v", c)
	}
	state = w.mailApp()
	state.ArchiveCheckFail, state.Running = "", false
	w.save(state)
	if c := w.doctorCheck(name); c["ok"] != true || c["warning"] != true || !strings.Contains(c["detail"].(string), "Mail is closed") {
		t.Errorf("Mail closed: %v", c)
	}
	if n := w.requests()[scripts.Archive] + w.requests()[scripts.ArchiveBatch]; n != 0 {
		t.Errorf("doctor asked Mail to archive %d times", n)
	}
}

// TestArchiveLeavesMailMovedBackAlone: on Gmail, `sully unfile` only adds the Inbox label back. The
// message is in the Inbox with its month label again, and the person wants it there: the archive pass
// must not take it out once more.
func TestArchiveLeavesMailMovedBackAlone(t *testing.T) {
	w := archiveWorld(t)
	w.ok("archive")
	w.ok("sync")
	w.sully("unfile", "--all", "--yes") // on Gmail it only adds the Inbox label back, and says so
	w.mailSyncs()
	v := w.object(exitOK, "archive", "--dry-run", "--json")
	if path(t, v, "waiting") != float64(0) {
		t.Errorf("after the person moved the mail back, the archive pass would take it out again: %v", v)
	}
}
