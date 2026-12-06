package watch

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

// minutes turns whole minutes into durations, to keep the tables below readable.
func minutes(ms ...int) []time.Duration {
	out := make([]time.Duration, len(ms))
	for i, m := range ms {
		out[i] = time.Duration(m) * time.Minute
	}
	return out
}

// embedDown makes Embed fail in every check from first to last, with different words each time, the
// way a real failure reads ("connection refused" now, "timed out" later).
func (r *rig) embedDown(first, last int) {
	for check := first; check <= last; check++ {
		r.embedErr[check] = fmt.Errorf("the model did not answer (try %d)", check)
	}
}

// The embedding server is stopped for ten minutes. Mail must be looked for and filed every 15 seconds
// all the same: no back-off, no check skipped, and filing before embedding in the checks that do both.
func TestFilingIsOnTimeWhileEmbeddingFails(t *testing.T) {
	const checks = 41 // 0s, 15s ... 10 minutes
	r := newRig(t, timers(checks-1)...)
	r.embedDown(1, checks)
	r.found[10] = 2 // new mail while embedding is down changes nothing about its pause
	if err := r.run(Options{}); err != nil {
		t.Fatal(err)
	}

	for i, wait := range r.clock.waits {
		if wait != poll {
			t.Fatalf("wait %d was %v, want %v: a failing Embed must not slow the watcher down\nwaits = %v", i+1, wait, poll, r.clock.waits)
		}
	}
	if len(r.fileAt) != checks {
		t.Fatalf("File ran %d times, want %d", len(r.fileAt), checks)
	}
	for i, at := range r.fileAt {
		if want := time.Duration(i) * poll; at != want {
			t.Fatalf("filing %d ran at %v, want %v", i+1, at, want)
		}
	}
	// Embed itself: at the start, and once more when its 5 minutes are up.
	if want := minutes(0, 5); !reflect.DeepEqual(r.embedAt, want) {
		t.Errorf("Embed ran at %v, want %v", r.embedAt, want)
	}
	for i, c := range r.perCheck() {
		want := "sync file"
		if i == 0 || i == 20 {
			want = "sync file embed"
		}
		if c != want {
			t.Errorf("check %d ran %q, want %q", i+1, c, want)
		}
	}
	// One line about it, and nothing that says the watcher as a whole is in trouble.
	if n := r.logged("could not prepare new mail for search"); n != 1 {
		t.Errorf("the embedding failure was logged %d times, want once: %q", n, r.logs)
	}
	if r.logged("a step failed") != 0 || r.logged("keep trying") != 0 {
		t.Errorf("logs = %q", r.logs)
	}
	if len(r.logs) != 2 { // the pace, said once at the start, and the one line about embedding
		t.Errorf("%d lines were logged, want 2: %q", len(r.logs), r.logs)
	}
	for _, line := range r.logs {
		if strings.Contains(line, "\n") {
			t.Errorf("a log entry is more than one line: %q", line)
		}
	}
}

// Embed is tried again after 5 minutes, then 10, 20 and 40, and from then on once an hour.
func TestEmbedIsRetriedOnItsOwnGrowingPause(t *testing.T) {
	// A check every 5 minutes, so every pause ends exactly on a check.
	const checks = 60 // the last one 4 hours 55 minutes in
	r := newRig(t, timers(checks-1)...)
	r.embedDown(1, checks)
	if err := r.run(Options{Poll: 5 * time.Minute, IdlePoll: 5 * time.Minute}); err != nil {
		t.Fatal(err)
	}
	//                0  +5 +10 +20 +40  +60  +60  +60
	want := minutes(0, 5, 15, 35, 75, 135, 195, 255)
	if !reflect.DeepEqual(r.embedAt, want) {
		t.Errorf("Embed ran at %v\nwant         %v", r.embedAt, want)
	}
	if len(r.fileAt) != checks {
		t.Errorf("File ran %d times, want %d: it runs in every check", len(r.fileAt), checks)
	}
	if n := r.logged("could not prepare new mail for search"); n != 1 {
		t.Errorf("four hours of the same trouble were logged %d times, want once: %q", n, r.logs)
	}
}

// When Embed works again that is said once, and the next trouble starts again at 5 minutes.
func TestEmbedRecoveryResetsThePause(t *testing.T) {
	const checks = 16 // every 5 minutes: 0, 5 ... 75
	r := newRig(t, timers(checks-1)...)
	r.embedDown(1, 7)   // down for the first half hour: tried at 0, 5 and 15 minutes
	r.found[10] = 4     // 45 minutes in: new mail, and Embed is down again
	r.embedDown(10, 12) // tried at 45 and 50 minutes; the try at 60 works
	if err := r.run(Options{Poll: 5 * time.Minute, IdlePoll: 5 * time.Minute}); err != nil {
		t.Fatal(err)
	}
	want := minutes(
		0, 5, 15, // down: pauses of 5 and 10 minutes
		35,     // after a pause of 20 minutes it works: nothing more is owed
		45, 50, // new mail, down again: the pause is back to 5 minutes, not 40
		60, // after a pause of 10 minutes it works
	)
	if !reflect.DeepEqual(r.embedAt, want) {
		t.Errorf("Embed ran at %v\nwant         %v", r.embedAt, want)
	}
	if n := r.logged("could not prepare new mail for search"); n != 2 {
		t.Errorf("two separate troubles were logged %d times, want once each: %q", n, r.logs)
	}
	if n := r.logged("sully can prepare new mail for search again"); n != 2 {
		t.Errorf("the recovery was logged %d times, want once each time: %q", n, r.logs)
	}
	if len(r.fileAt) != checks {
		t.Errorf("File ran %d times, want %d", len(r.fileAt), checks)
	}
}

// A failing Embed and a failing File at the same time: the watcher backs off for File exactly as it
// would have without Embed, and Embed adds nothing to it.
func TestOnlySyncAndFileBackTheWatcherOff(t *testing.T) {
	run := func(withEmbed bool) *rig {
		r := newRig(t, timers(6)...)
		r.noEmbed = !withEmbed
		r.embedDown(1, 7)
		r.fileErr[2] = fmt.Errorf("the mail app did not answer")
		r.fileErr[3] = r.fileErr[2]
		r.syncErr[5] = fmt.Errorf("the index is busy")
		if err := r.run(Options{}); err != nil {
			t.Fatal(err)
		}
		return r
	}
	with, without := run(true), run(false)
	want := []time.Duration{poll, 30 * time.Second, time.Minute, poll, 30 * time.Second, poll, poll}
	if !reflect.DeepEqual(with.clock.waits, want) {
		t.Errorf("waits = %v\nwant    %v", with.clock.waits, want)
	}
	if !reflect.DeepEqual(with.clock.waits, without.clock.waits) || !reflect.DeepEqual(with.fileAt, without.fileAt) {
		t.Errorf("with a failing Embed the watcher waited %v and filed at %v;\nwithout an Embed step  %v and %v",
			with.clock.waits, with.fileAt, without.clock.waits, without.fileAt)
	}
	if with.logged("could not file mail") != 1 || with.logged("could not check for new mail") != 1 || with.logged("could not prepare new mail for search") != 1 {
		t.Errorf("logs = %q", with.logs)
	}
}

// The watcher does not wake up just to embed: with a slow pace the try waits for the next check.
func TestEmbedIsTriedInTheFirstCheckAfterItsPause(t *testing.T) {
	r := newRig(t, timers(4)...)
	r.embedDown(1, 5)
	if err := r.run(Options{IdlePoll: time.Hour, IdleAfter: 30 * time.Second}); err != nil {
		t.Fatal(err)
	}
	// Checks at 0s, 15s and 30s, then one an hour.
	if want := []time.Duration{poll, poll, time.Hour, time.Hour, time.Hour}; !reflect.DeepEqual(r.clock.waits, want) {
		t.Fatalf("waits = %v, want %v", r.clock.waits, want)
	}
	late := 30 * time.Second
	if want := []time.Duration{0, time.Hour + late, 2*time.Hour + late}; !reflect.DeepEqual(r.embedAt, want) {
		t.Errorf("Embed ran at %v, want %v", r.embedAt, want)
	}
}

// A bug in the Embed step is one more way for it to fail: said once, and nothing else is held up.
func TestAPanickingEmbedStepHoldsNothingUp(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	clock := &fakeClock{now: time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC), script: timers(24), stop: cancel}
	var logs []string
	files, embeds := 0, 0
	err := Run(ctx, Steps{
		Sync:  func(context.Context) (int, error) { return 1, nil },
		File:  func(context.Context) error { files++; return nil },
		Embed: func(context.Context) error { embeds++; panic("a bug in the step") },
	}, Options{Clock: clock, Log: func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) }})
	if err != nil {
		t.Fatal(err)
	}
	if files != 25 || embeds != 2 { // 25 checks in 6 minutes; Embed at the start and after 5 minutes
		t.Errorf("File ran %d times and Embed %d times, want 25 and 2", files, embeds)
	}
	for _, wait := range clock.waits {
		if wait != poll {
			t.Fatalf("waits = %v, want %v every time", clock.waits, poll)
		}
	}
	told := 0
	for _, line := range logs {
		if strings.Contains(line, "could not prepare new mail for search: it stopped unexpectedly") {
			told++
		}
	}
	if told != 1 {
		t.Errorf("the panic was logged %d times, want once: %q", told, logs)
	}
}
