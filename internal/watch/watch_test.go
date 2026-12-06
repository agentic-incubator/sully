package watch

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

// fakeClock never sleeps: a wait returns at once with the next scripted reason and moves the time on.
// When the script runs out it stops the watcher. Everything happens on the watcher's own goroutine,
// so a test is the same on every run.
type fakeClock struct {
	now    time.Time
	script []Wake          // why each wait ends, in order
	waits  []time.Duration // the waits the watcher asked for
	stop   context.CancelFunc
}

func (c *fakeClock) Now() time.Time { return c.now }

func (c *fakeClock) Wait(_ context.Context, d time.Duration, _ <-chan struct{}) Wake {
	c.waits = append(c.waits, d)
	if len(c.waits) > len(c.script) {
		c.stop()
		return WakeStop
	}
	why := c.script[len(c.waits)-1]
	switch why {
	case WakeTimer:
		c.now = c.now.Add(d)
	case WakeNotify:
		c.now = c.now.Add(time.Second) // mail arrived a moment into the wait
	case WakeStop:
		c.stop()
	}
	return why
}

// rig runs the watcher against scripted steps and a fake clock.
type rig struct {
	t     *testing.T
	clock *fakeClock
	calls []string // "sync", "file", "embed", in the order they ran
	logs  []string
	check int // the number of the check under way, from 1

	start   time.Time
	fileAt  []time.Duration // when File ran, counted from the start
	embedAt []time.Duration // when Embed ran

	// What each step does on a given check; a missing entry means "nothing new, no error".
	found     map[int]int           // new messages Sync reports
	syncErr   map[int]error         // errors by check
	embedErr  map[int]error         //
	fileErr   map[int]error         //
	syncTakes map[int]time.Duration // how long Sync takes
	battery   map[int]bool          // on battery after this check
	noEmbed   bool                  // run without an Embed step
}

func newRig(t *testing.T, waits ...Wake) *rig {
	start := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	return &rig{
		t: t, clock: &fakeClock{now: start, script: waits}, start: start,
		found: map[int]int{}, syncErr: map[int]error{}, embedErr: map[int]error{}, fileErr: map[int]error{},
		syncTakes: map[int]time.Duration{}, battery: map[int]bool{},
	}
}

// timers returns n waits that all end because the time is up.
func timers(n int) []Wake { return make([]Wake, n) }

func (r *rig) run(o Options) error {
	r.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.clock.stop = cancel
	steps := Steps{
		Sync: func(context.Context) (int, error) {
			r.check++
			r.calls = append(r.calls, "sync")
			r.clock.now = r.clock.now.Add(r.syncTakes[r.check])
			return r.found[r.check], r.syncErr[r.check]
		},
		Embed: func(context.Context) error {
			r.calls = append(r.calls, "embed")
			r.embedAt = append(r.embedAt, r.clock.now.Sub(r.start))
			return r.embedErr[r.check]
		},
		File: func(context.Context) error {
			r.calls = append(r.calls, "file")
			r.fileAt = append(r.fileAt, r.clock.now.Sub(r.start))
			return r.fileErr[r.check]
		},
	}
	if r.noEmbed {
		steps.Embed = nil
	}
	o.Clock = r.clock
	o.OnBattery = func() bool { return r.battery[r.check] }
	o.Log = func(format string, a ...any) { r.logs = append(r.logs, fmt.Sprintf(format, a...)) }
	return Run(ctx, steps, o)
}

// perCheck splits the recorded calls into one string per check: "sync file embed".
func (r *rig) perCheck() []string {
	var out []string
	for _, c := range r.calls {
		if c == "sync" {
			out = append(out, c)
			continue
		}
		out[len(out)-1] += " " + c
	}
	return out
}

func (r *rig) logged(part string) int {
	n := 0
	for _, line := range r.logs {
		if strings.Contains(line, part) {
			n++
		}
	}
	return n
}

func TestCatchUpRunsEveryStepOnceBeforeWaiting(t *testing.T) {
	r := newRig(t) // the very first wait stops the watcher
	if err := r.run(Options{}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"sync", "file", "embed"}; !reflect.DeepEqual(r.calls, want) {
		t.Errorf("at start the steps ran as %v, want %v", r.calls, want)
	}
	if want := []time.Duration{poll}; !reflect.DeepEqual(r.clock.waits, want) {
		t.Errorf("waits = %v, want %v", r.clock.waits, want)
	}
}

func TestPaceFollowsTheMail(t *testing.T) {
	// Poll every 15s; quiet after one minute without new mail; then every 5 minutes.
	r := newRig(t, timers(9)...)
	r.found[7] = 3 // mail arrives, seen by the seventh check
	if err := r.run(Options{IdleAfter: time.Minute}); err != nil {
		t.Fatal(err)
	}
	want := []time.Duration{
		poll, poll, poll, // 0s, 15s, 30s after the start: still fresh
		poll, // 45s
		idle, // 60s: a minute with nothing new, slow down
		idle, // 6m
		poll, // 11m: three new messages, back to the fast pace
		poll, poll,
		poll, // and the wait that stops the test
	}
	if !reflect.DeepEqual(r.clock.waits, want) {
		t.Errorf("waits = %v\nwant    %v", r.clock.waits, want)
	}
	if r.logged("every 5 minutes: no new mail for a while") != 1 || r.logged("every 15 seconds: the usual pace") != 2 {
		t.Errorf("the pace changes should be logged once each: %q", r.logs)
	}
}

func TestBatteryAndSlowChecksBackOff(t *testing.T) {
	r := newRig(t, timers(6)...)
	r.battery[2], r.battery[3] = true, true
	r.syncTakes[5] = 20 * time.Second // longer than a poll
	if err := r.run(Options{}); err != nil {
		t.Fatal(err)
	}
	want := []time.Duration{poll, idle, idle, poll, idle, poll, poll}
	if !reflect.DeepEqual(r.clock.waits, want) {
		t.Errorf("waits = %v\nwant    %v", r.clock.waits, want)
	}
	if r.logged("on battery") != 1 || r.logged("took a long time") != 1 {
		t.Errorf("logs = %q", r.logs)
	}
}

func TestNotifyTriggersACheckAtOnce(t *testing.T) {
	r := newRig(t, WakeTimer, WakeTimer, WakeNotify, WakeTimer)
	r.found[4] = 1 // the mail the client announced
	if err := r.run(Options{IdlePoll: time.Hour, IdleAfter: 30 * time.Second}); err != nil {
		t.Fatal(err)
	}
	// Checks at the start, after 15s and after 30s; by then it is quiet, so the next wait is an hour.
	// One second into that hour the client speaks up: check 4 runs at once, finds the mail, and the
	// pace is fast again.
	want := []time.Duration{poll, poll, time.Hour, poll, poll}
	if !reflect.DeepEqual(r.clock.waits, want) {
		t.Errorf("waits = %v\nwant    %v", r.clock.waits, want)
	}
	if got := r.perCheck(); len(got) != 5 || got[3] != "sync file embed" {
		t.Errorf("checks = %q", got)
	}
	if elapsed := r.clock.now.Sub(time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)); elapsed != 2*poll+time.Second+poll {
		t.Errorf("the test took %v of made-up time: the notified check did not run at once", elapsed)
	}
}

func TestFileEveryCheckEmbedOnlyWhenNeeded(t *testing.T) {
	r := newRig(t, timers(6)...)
	r.found[3] = 2
	r.found[5] = 1
	if err := r.run(Options{}); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"sync file embed", // catch-up
		"sync file",       // nothing new: no embedding, but filing still runs
		"sync file embed", // new mail: filed first, then embedded
		"sync file",
		"sync file embed", // new mail
		"sync file",
		"sync file",
	}
	if got := r.perCheck(); !reflect.DeepEqual(got, want) {
		t.Errorf("checks = %q\nwant     %q", got, want)
	}

	t.Run("no Embed step", func(t *testing.T) {
		r := newRig(t, timers(2)...)
		r.noEmbed = true
		r.found[2] = 5
		if err := r.run(Options{}); err != nil {
			t.Fatal(err)
		}
		if got, want := r.perCheck(), []string{"sync file", "sync file", "sync file"}; !reflect.DeepEqual(got, want) {
			t.Errorf("checks = %q, want %q", got, want)
		}
	})
}

func TestFailingStepsAreRetriedWithBackOff(t *testing.T) {
	boom := errors.New("the mail app did not answer")
	r := newRig(t, timers(9)...)
	for check := 2; check <= 7; check++ {
		r.fileErr[check] = boom
	}
	r.syncErr[9] = errors.New("the index is busy")
	if err := r.run(Options{}); err != nil {
		t.Fatalf("a failing step must never stop the watcher: %v", err)
	}
	want := []time.Duration{
		poll,             // check 1 fine
		30 * time.Second, // check 2 fails
		time.Minute,      // 3
		2 * time.Minute,  // 4
		4 * time.Minute,  // 5
		idle,             // 6: capped
		idle,             // 7
		poll,             // 8 works again
		30 * time.Second, // 9: another step fails
		poll,             // 10 fine
	}
	if !reflect.DeepEqual(r.clock.waits, want) {
		t.Errorf("waits = %v\nwant    %v", r.clock.waits, want)
	}
	// Every step still runs in a check where another one fails.
	for i, c := range r.perCheck() {
		if !strings.HasPrefix(c, "sync file") {
			t.Errorf("check %d ran %q: sync and file must both run", i+1, c)
		}
	}
	// The same failure is said once, not six times; so is the recovery.
	if n := r.logged("could not file mail: the mail app did not answer"); n != 1 {
		t.Errorf("the filing failure was logged %d times, want once: %q", n, r.logs)
	}
	if n := r.logged("sully can file mail again"); n != 1 {
		t.Errorf("the recovery was logged %d times, want once: %q", n, r.logs)
	}
	if n := r.logged("could not check for new mail: the index is busy"); n != 1 {
		t.Errorf("the sync failure was logged %d times: %q", n, r.logs)
	}
}

func TestAPanickingStepDoesNotCrashTheWatcher(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	clock := &fakeClock{now: time.Now(), script: timers(2), stop: cancel}
	var logs []string
	files := 0
	err := Run(ctx, Steps{
		Sync: func(context.Context) (int, error) {
			panic("a bug in a step")
		},
		File: func(context.Context) error { files++; return nil },
	}, Options{Clock: clock, Log: func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) }})
	if err != nil {
		t.Fatal(err)
	}
	if files != 3 {
		t.Errorf("File ran %d times, want 3: the loop must carry on after a panic", files)
	}
	if want := []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute}; !reflect.DeepEqual(clock.waits, want) {
		t.Errorf("waits = %v, want the back-off %v", clock.waits, want)
	}
	if len(logs) == 0 || !strings.Contains(logs[0], "stopped unexpectedly") {
		t.Errorf("logs = %q", logs)
	}
}

func TestStopDuringAStepIsNotAFailure(t *testing.T) {
	for _, during := range []string{"sync", "file", "embed"} {
		t.Run(during, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			clock := &fakeClock{now: time.Now(), stop: cancel}
			var logs, ran []string
			step := func(name string) error {
				ran = append(ran, name)
				if name == during {
					cancel()
					return ctx.Err()
				}
				return nil
			}
			err := Run(ctx, Steps{
				Sync:  func(context.Context) (int, error) { return 0, step("sync") },
				Embed: func(context.Context) error { return step("embed") },
				File:  func(context.Context) error { return step("file") },
			}, Options{Clock: clock, Log: func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) }})
			if err != nil {
				t.Errorf("Run = %v, want nil when stopped", err)
			}
			if ran[len(ran)-1] != during {
				t.Errorf("steps ran %v: nothing may run after the stop", ran)
			}
			if len(clock.waits) != 0 || len(logs) != 0 {
				t.Errorf("after a stop there is no wait and nothing to log: waits %v, logs %q", clock.waits, logs)
			}
		})
	}
}

func TestRunNeedsItsSteps(t *testing.T) {
	ok := func(context.Context) error { return nil }
	sync := func(context.Context) (int, error) { return 0, nil }
	if err := Run(context.Background(), Steps{File: ok}, Options{}); err == nil {
		t.Error("Run without Sync should fail")
	}
	if err := Run(context.Background(), Steps{Sync: sync}, Options{}); err == nil {
		t.Error("Run without File should fail")
	}
}

// The remaining tests use the real clock, with waits long enough that only a stop or a notification
// can end them, and generous deadlines so a slow machine does not make them fail.

func TestStopReturnsPromptly(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	checked := make(chan struct{}, 1)
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Steps{
			Sync: func(context.Context) (int, error) { return 0, nil },
			File: func(context.Context) error {
				select {
				case checked <- struct{}{}:
				default:
				}
				return nil
			},
		}, Options{Poll: time.Hour, IdlePoll: time.Hour})
	}()
	select {
	case <-checked:
	case <-time.After(10 * time.Second):
		t.Fatal("the first check never ran")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Run = %v, want nil", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after it was told to stop")
	}
}

func TestRealNotifyWakesTheWatcher(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	notify := make(chan struct{}, 8)
	checks := make(chan int, 16)
	n := 0
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Steps{
			Sync: func(context.Context) (int, error) { n++; checks <- n; return 0, nil },
			File: func(context.Context) error { return nil },
		}, Options{Poll: time.Hour, IdlePoll: time.Hour, Notify: notify, Now: time.Now})
	}()
	next := func(want int) {
		t.Helper()
		select {
		case got := <-checks:
			if got != want {
				t.Fatalf("check %d ran, want %d", got, want)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("check %d never ran", want)
		}
	}
	next(1) // catch-up
	notify <- struct{}{}
	next(2) // an hour early: the notification did it
	notify <- struct{}{}
	next(3)
	// A closed channel must not make the watcher spin: no further check comes.
	close(notify)
	select {
	case got := <-checks:
		t.Fatalf("check %d ran after the notify channel was closed", got)
	case <-time.After(200 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Run = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return")
	}
}

func TestPlainWaits(t *testing.T) {
	for d, want := range map[time.Duration]string{
		15 * time.Second: "15 seconds", time.Second: "1 second", 90 * time.Second: "90 seconds",
		time.Minute: "1 minute", 5 * time.Minute: "5 minutes", time.Hour: "1 hour", 3 * time.Hour: "3 hours",
	} {
		if got := plain(d); got != want {
			t.Errorf("plain(%v) = %q, want %q", d, got, want)
		}
	}
}
