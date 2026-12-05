package watch

import (
	"testing"
	"time"
)

const (
	poll = 15 * time.Second
	idle = 5 * time.Minute
)

func TestPacer(t *testing.T) {
	start := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	type step struct {
		after time.Duration // time since the watcher started
		r     checkResult
		want  time.Duration
	}
	cases := []struct {
		name  string
		steps []step
	}{
		{"fast while the watcher is young", []step{
			{0, checkResult{}, poll},
			{30 * time.Minute, checkResult{}, poll},
			{59*time.Minute + 59*time.Second, checkResult{}, poll},
		}},
		{"quiet for an hour: slow down", []step{
			{time.Hour, checkResult{}, idle},
			{2 * time.Hour, checkResult{}, idle},
		}},
		{"new mail brings the fast pace back for another hour", []step{
			{90 * time.Minute, checkResult{}, idle},
			{95 * time.Minute, checkResult{newMail: 2}, poll},
			{154 * time.Minute, checkResult{}, poll},
			{155 * time.Minute, checkResult{}, idle},
		}},
		{"on battery: slow, even with new mail; fast again when plugged in", []step{
			{time.Minute, checkResult{onBattery: true}, idle},
			{6 * time.Minute, checkResult{onBattery: true, newMail: 1}, idle},
			{11 * time.Minute, checkResult{}, poll},
		}},
		{"a check that runs long: slow for one round", []step{
			{time.Minute, checkResult{took: 16 * time.Second}, idle},
			{6 * time.Minute, checkResult{took: 15 * time.Second}, poll},
			{7 * time.Minute, checkResult{took: time.Second}, poll},
		}},
		{"failures double the wait up to the slow pace, and one success resets it", []step{
			{1 * time.Minute, checkResult{failed: true}, 30 * time.Second},
			{2 * time.Minute, checkResult{failed: true}, time.Minute},
			{3 * time.Minute, checkResult{failed: true}, 2 * time.Minute},
			{5 * time.Minute, checkResult{failed: true}, 4 * time.Minute},
			{9 * time.Minute, checkResult{failed: true}, idle},
			{14 * time.Minute, checkResult{failed: true}, idle},
			{19 * time.Minute, checkResult{}, poll},
			{20 * time.Minute, checkResult{failed: true}, 30 * time.Second},
		}},
		{"a failure never shortens a slow pace", []step{
			{2 * time.Hour, checkResult{failed: true}, idle},
			{2*time.Hour + 5*time.Minute, checkResult{failed: true, onBattery: true}, idle},
		}},
		{"new mail in a check where a later step failed still counts as new mail", []step{
			{2 * time.Hour, checkResult{newMail: 1, failed: true}, 30 * time.Second},
			{2*time.Hour + time.Minute, checkResult{}, poll},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := newPacer(Options{}.withDefaults(), start)
			for i, s := range tc.steps {
				got, why := p.next(start.Add(s.after), s.r)
				if got != s.want {
					t.Errorf("step %d (%v in): wait %v (%s), want %v", i+1, s.after, got, why, s.want)
				}
				if why == "" {
					t.Errorf("step %d: no reason given", i+1)
				}
			}
		})
	}
}

func TestPacerNeverOverflows(t *testing.T) {
	p := newPacer(Options{}.withDefaults(), time.Now())
	for i := 0; i < 10_000; i++ {
		if got, _ := p.next(time.Now(), checkResult{failed: true}); got <= 0 || got > idle {
			t.Fatalf("after %d failures the wait is %v", i+1, got)
		}
	}
}

func TestDefaults(t *testing.T) {
	cases := []struct {
		name                            string
		in                              Options
		wantPoll, wantIdle, wantIdleAft time.Duration
	}{
		{"zero value", Options{}, 15 * time.Second, 5 * time.Minute, time.Hour},
		{"negative values", Options{Poll: -1, IdlePoll: -1, IdleAfter: -1}, 15 * time.Second, 5 * time.Minute, time.Hour},
		{"given values are kept", Options{Poll: time.Second, IdlePoll: time.Minute, IdleAfter: 10 * time.Minute}, time.Second, time.Minute, 10 * time.Minute},
		{"the slow pace is never faster than the fast one", Options{Poll: 10 * time.Minute}, 10 * time.Minute, 10 * time.Minute, time.Hour},
	}
	for _, tc := range cases {
		got := tc.in.withDefaults()
		if got.Poll != tc.wantPoll || got.IdlePoll != tc.wantIdle || got.IdleAfter != tc.wantIdleAft {
			t.Errorf("%s: poll %v, idle poll %v, idle after %v", tc.name, got.Poll, got.IdlePoll, got.IdleAfter)
		}
		if got.Log == nil || got.Clock == nil {
			t.Errorf("%s: Log and Clock must be filled in", tc.name)
		}
	}
}
