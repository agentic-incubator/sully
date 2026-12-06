package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/filer"
)

func TestTwoWatchersTheSecondRefuses(t *testing.T) {
	w := newWorld(t)
	w.ok("sync")
	id := w.deliver(mail{subject: "new", received: start.Add(time.Minute)})
	w.now = start.Add(10 * time.Minute)

	// A watcher is running: it holds the lock beside the index.
	lock, err := acquireWatchLock(watchLockPath(w.db), w.now)
	if err != nil {
		t.Fatal(err)
	}
	scriptsBefore := len(w.mailApp().Calls)
	for _, args := range [][]string{{"watch", "--once"}, {"watch"}} {
		res := w.sully(args...)
		if res.code != exitFailure || !strings.Contains(res.stderr, "sully is already watching your mail on this computer") {
			t.Errorf("a second sully %v: exit %d, stderr %q", args, res.code, res.stderr)
		}
	}
	w.places("while the second watcher was refused", map[int64]string{id: "INBOX"})
	if n := len(w.mailApp().Calls); n != scriptsBefore {
		t.Errorf("the second watcher ran %d scripts", n-scriptsBefore)
	}

	// The first one stops; now a watcher may run.
	lock.release(w.now)
	w.ok("watch", "--once")
	w.places("after the first watcher stopped", map[int64]string{id: "2026/12"})
}

func TestWatchLock(t *testing.T) {
	path := watchLockPath(t.TempDir() + "/data/sully.db")
	if state, err := inspectWatchLock(path); err != nil || state.Known || state.Running {
		t.Errorf("before any watcher: %+v, %v", state, err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("looking at the lock created it: %v", err)
	}

	began := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	first, err := acquireWatchLock(path, began)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := acquireWatchLock(path, began); !errors.Is(err, errWatcherRunning) {
		t.Errorf("a second lock: %v, want errWatcherRunning", err)
	}
	state, err := inspectWatchLock(path)
	if err != nil || !state.Known || !state.Running || state.Note.PID != os.Getpid() || !state.Note.Started.Equal(began) || !state.Note.Stopped.IsZero() {
		t.Errorf("while a watcher runs: %+v, %v", state, err)
	}
	// Looking does not take the lock away from the watcher.
	if _, err := acquireWatchLock(path, began); !errors.Is(err, errWatcherRunning) {
		t.Errorf("after looking, a second lock: %v, want errWatcherRunning", err)
	}

	ended := began.Add(90 * time.Minute)
	first.release(ended)
	first.release(ended) // twice is harmless
	state, err = inspectWatchLock(path)
	if err != nil || !state.Known || state.Running || !state.Note.Started.Equal(began) || !state.Note.Stopped.Equal(ended) {
		t.Errorf("after the watcher stopped: %+v, %v", state, err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the lock file's permissions: %v", err)
	}

	// The next watcher starts a new note.
	later := ended.Add(time.Hour)
	second, err := acquireWatchLock(path, later)
	if err != nil {
		t.Fatal(err)
	}
	defer second.release(later)
	if state, _ := inspectWatchLock(path); !state.Running || !state.Note.Started.Equal(later) || !state.Note.Stopped.IsZero() {
		t.Errorf("with the next watcher running: %+v", state)
	}
}

func TestWatchRunsUntilToldToStop(t *testing.T) {
	w := newWorld(t)
	old := w.deliver(mail{subject: "old", received: lastNovember})
	w.ok("sync")
	fresh := w.deliver(mail{subject: "fresh", received: start.Add(time.Minute)})
	w.now = start.Add(10 * time.Minute)

	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	stderr, done := w.begin(ctx, "watch")
	// The first check is over when the watcher says how often it will check from now on.
	waitFor(t, "the watcher's first check", func() bool { return strings.Contains(stderr.String(), "checking for new mail every") })
	w.places("after the watcher's first check", map[int64]string{fresh: "2026/12", old: "INBOX"})

	// While it runs, a second watcher refuses.
	second := w.sully("watch", "--once")
	if second.code != exitFailure || !strings.Contains(second.stderr, "already watching") {
		t.Errorf("a second watcher: exit %d, stderr %q", second.code, second.stderr)
	}

	stop() // SIGINT and SIGTERM cancel the same context in main
	var res result
	select {
	case res = <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("the watcher did not stop")
	}
	if res.code != exitOK || res.stdout != "" {
		t.Errorf("a watcher that was told to stop: exit %d, stdout %q", res.code, res.stdout)
	}
	for _, want := range []string{
		"2026-12-05 10:10:00 sully is watching your mail",
		"recorded 1 new message",
		"filed 1 message: INBOX -> 2026/12",
		"sully stopped watching",
	} {
		if !strings.Contains(res.stderr, want) {
			t.Errorf("the watcher's log does not say %q:\n%s", want, res.stderr)
		}
	}
	w.noMailText("watch", res.stderr)
	for _, line := range strings.Split(strings.TrimSpace(res.stderr), "\n") {
		if !strings.HasPrefix(line, "2026-12-05 10:10:00 ") {
			t.Errorf("a line of the watcher's log has no time: %q", line)
		}
	}

	// It let go of the lock on the way out, and noted when it stopped.
	state, err := inspectWatchLock(watchLockPath(w.db))
	if err != nil || state.Running || state.Note.Stopped.IsZero() {
		t.Errorf("after the watcher stopped: %+v, %v", state, err)
	}
	w.mailSyncs()
	w.ok("watch", "--once")
}

func TestWatchStopsOnAFailureItCannotRecoverFrom(t *testing.T) {
	w := newWorld(t)
	w.settings("[file]\ndelay = \"soon\"\n")
	res := w.sully("watch")
	if res.code != exitFailure || !strings.Contains(res.stderr, "sully config edit") {
		t.Errorf("watch with broken settings: exit %d, stderr %q", res.code, res.stderr)
	}
	if res := w.sully("watch", "--twice"); res.code != exitUsage {
		t.Errorf("watch --twice: exit %d", res.code)
	}
	if n := w.requests()[scripts.Move]; n != 0 {
		t.Errorf("%d moves were asked for", n)
	}
}

func TestTheWatcherNeverFilesBeforeTheLineIsDrawn(t *testing.T) {
	w := newWorld(t)
	var log bytes.Buffer
	a := &app{stderr: &log, now: clock, zone: time.UTC, configPath: w.config}
	wt := &watcher{a: a, filer: &filer.Filer{}}
	if err := wt.file(context.Background()); !errors.Is(err, errNeverSynced) {
		t.Errorf("filing with no line drawn: %v, want errNeverSynced", err)
	}
}

func TestTheWatcherPicksUpChangedSettings(t *testing.T) {
	w := newWorld(t)
	var log bytes.Buffer
	a := &app{stderr: &log, now: clock, zone: time.UTC, configPath: w.config}
	cfg, err := config.LoadFile(w.config)
	if err != nil {
		t.Fatal(err)
	}
	wt := &watcher{a: a, cfg: cfg, filer: &filer.Filer{Config: cfg.File}, settings: stampOf(w.config)}

	wt.reloadSettings()
	if log.Len() != 0 {
		t.Errorf("unchanged settings were read again: %q", log.String())
	}

	// A new rule is followed from the next check on, without restarting the watcher.
	w.settings("[file]\ndelay = \"2h\"\n\n[[file.rule]]\nfrom = \"boss@example.com\"\naction = \"keep\"\n")
	wt.reloadSettings()
	if wt.filer.Config.Delay.String() != "2h" || len(wt.filer.Config.Rules) != 1 || wt.cfg.File.Delay.String() != "2h" {
		t.Errorf("after the settings changed the filer follows %+v", wt.filer.Config)
	}
	if !strings.Contains(log.String(), "sully now follows the new settings") {
		t.Errorf("the log after a change: %q", log.String())
	}

	// A mistake changes nothing, is said once, and names no setting's value.
	log.Reset()
	w.settings("[file]\ndelay = \"whenever-boss@example.com-says\"\n")
	wt.reloadSettings()
	wt.reloadSettings()
	if wt.filer.Config.Delay.String() != "2h" || len(wt.filer.Config.Rules) != 1 {
		t.Errorf("after a mistake in the settings the filer follows %+v", wt.filer.Config)
	}
	if got := log.String(); strings.Count(got, "has a mistake in it, so sully keeps the settings it had") != 1 || strings.Contains(got, "boss@example.com") {
		t.Errorf("the log after a mistake: %q", got)
	}

	// Corrected, it is picked up again.
	w.settings("[file]\ndelay = \"3h\"\n")
	wt.reloadSettings()
	if wt.filer.Config.Delay.String() != "3h" || len(wt.filer.Config.Rules) != 0 {
		t.Errorf("after the correction the filer follows %+v", wt.filer.Config)
	}
}

func TestRefreshPace(t *testing.T) {
	t0 := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	p := refreshPace{atLeast: time.Minute}
	if !p.due(t0) {
		t.Fatal("the first full look is not due at once")
	}

	// A quick look: the next is due a minute after it ended, not sooner.
	p.ran(t0, t0.Add(2*time.Second))
	for _, tc := range []struct {
		after time.Duration
		want  bool
	}{{15 * time.Second, false}, {45 * time.Second, false}, {61 * time.Second, false}, {62 * time.Second, true}, {time.Hour, true}} {
		if got := p.due(t0.Add(tc.after)); got != tc.want {
			t.Errorf("after a quick look, due %s later = %v, want %v", tc.after, got, tc.want)
		}
	}

	// A slow look (a very large Inbox): never more often than it takes.
	began := t0.Add(10 * time.Minute)
	ended := began.Add(4 * time.Minute)
	p.ran(began, ended)
	for _, tc := range []struct {
		after time.Duration
		want  bool
	}{{time.Minute, false}, {3*time.Minute + 59*time.Second, false}, {4 * time.Minute, true}} {
		if got := p.due(ended.Add(tc.after)); got != tc.want {
			t.Errorf("after a slow look, due %s after it ended = %v, want %v", tc.after, got, tc.want)
		}
	}
}

func TestForTheLog(t *testing.T) {
	if forTheLog(nil) != nil {
		t.Error("no error became an error")
	}
	plain := errors.New("the index is busy")
	if got := forTheLog(plain); !errors.Is(got, plain) {
		t.Errorf("a plain error became %v", got)
	}
}

func TestTheWatcherNeverMovesTheLine(t *testing.T) {
	w := newWorld(t)
	w.deliver(mail{subject: "before sully", received: start.Add(-48 * time.Hour)})
	w.ok("sync")
	want := w.filingSince()

	w.now = start.Add(4 * time.Hour)
	w.deliver(mail{subject: "after sully", received: start.Add(2 * time.Hour)})
	w.ok("watch", "--once")
	w.mailSyncs()
	w.ok("watch", "--once")
	if got := w.filingSince(); got != want || want != "2026-12-05T10:00:00Z" {
		t.Errorf("after the watcher ran, filing-since = %q, want %q", got, want)
	}
}

// Thunderbird is chosen and is not set up or not open: there is nothing the watcher can do, and it
// says what to do in plain words.
func TestTheWatcherWithThunderbirdChosenAndClosed(t *testing.T) {
	w := newWorld(t)
	w.settings("[accounts]\nclient = \"thunderbird\"\n")
	res := w.sully("watch", "--once")
	if res.code != exitFailure || !strings.Contains(res.stderr, "sully doctor") || strings.Contains(res.stderr, "0.3") {
		t.Errorf("sully watch --once with Thunderbird chosen and closed: exit %d, stderr %q", res.code, res.stderr)
	}
	if n := len(w.mailApp().Calls); n != 0 {
		t.Errorf("with Thunderbird chosen, sully ran %d Apple Mail scripts", n)
	}
}
