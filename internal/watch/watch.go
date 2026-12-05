// Package watch is the loop behind `sully watch`, the background service: notice new mail, record it,
// embed it, file what is due, wait, and go round again.
//
// It knows nothing about mail itself. The caller hands it the steps; this package decides when to run
// them: every 15 seconds while mail is arriving, every 5 minutes when it is quiet, the computer is on
// battery or a check runs long, and at once when the mail client says something arrived. A step that
// fails is logged and tried again later, a little later each time. Nothing a step does can stop the
// loop.
package watch

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Steps are what one check does, in this order.
type Steps struct {
	// Sync records the metadata of mail that arrived since the last check and returns how many
	// messages were new. It is the check that is timed: when it takes longer than Poll, the watcher
	// slows down.
	Sync func(ctx context.Context) (newMessages int, err error)
	// Embed works through the mail still waiting for an embedding, all of it. It runs only when
	// something is new or the last attempt failed. nil means there is nothing to embed.
	Embed func(ctx context.Context) error
	// File files the mail that is due. It runs on every check, because mail becomes due as its delay
	// passes, not when it arrives.
	File func(ctx context.Context) error
}

// Options sets the pace. The zero value gives the defaults of the settings file.
type Options struct {
	Poll      time.Duration // how often to check while mail is arriving; default 15s
	IdlePoll  time.Duration // how often to check when backing off; default 5m
	IdleAfter time.Duration // how long without new mail counts as quiet; default 1h
	// Notify, when the mail client can say so (Thunderbird), delivers a value whenever mail arrives.
	// The watcher then checks at once instead of waiting.
	Notify <-chan struct{}
	// OnBattery reports whether the computer runs on battery; the watcher then checks at the slower
	// pace. nil means never. Pass watch.OnBattery for the real check on macOS and Linux.
	OnBattery func() bool
	// Now tells the time; nil means time.Now.
	Now func() time.Time
	// Log receives one line per event worth telling the person about; nil means say nothing.
	Log func(format string, a ...any)
	// Clock replaces both telling the time and waiting. Tests use it to run a day of checks in an
	// instant. When it is set, Now is ignored.
	Clock Clock
}

// Wake says why a wait ended.
type Wake int

// Why a wait ended.
const (
	WakeTimer  Wake = iota // the time was up
	WakeNotify             // the mail client said mail arrived
	WakeStop               // the watcher was told to stop
)

// Clock tells the time and waits. The watcher never sleeps any other way.
type Clock interface {
	Now() time.Time
	// Wait returns when d has passed, a value arrived on notify, or ctx is done, and says which.
	Wait(ctx context.Context, d time.Duration, notify <-chan struct{}) Wake
}

// Run runs every step once to catch up, then keeps checking until ctx is cancelled. It returns nil
// when it is stopped that way, and an error only when it was set up wrongly.
func Run(ctx context.Context, s Steps, o Options) error {
	if s.Sync == nil || s.File == nil {
		return errors.New("watch needs a Sync step and a File step")
	}
	o = o.withDefaults()
	clock := o.Clock
	notify := coalesce(ctx, o.Notify)
	w := &watcher{steps: s, opts: o, clock: clock, pace: newPacer(o, clock.Now()), embedPending: s.Embed != nil, lastError: map[string]string{}}
	for {
		result, stopped := w.check(ctx)
		if stopped {
			return nil
		}
		result.onBattery = o.OnBattery != nil && o.OnBattery()
		wait, why := w.pace.next(clock.Now(), result)
		w.announce(wait, why)
		if clock.Wait(ctx, wait, notify) == WakeStop {
			return nil
		}
	}
}

func (o Options) withDefaults() Options {
	if o.Poll <= 0 {
		o.Poll = 15 * time.Second
	}
	if o.IdlePoll <= 0 {
		o.IdlePoll = 5 * time.Minute
	}
	if o.IdlePoll < o.Poll {
		o.IdlePoll = o.Poll
	}
	if o.IdleAfter <= 0 {
		o.IdleAfter = time.Hour
	}
	if o.Log == nil {
		o.Log = func(string, ...any) {}
	}
	if o.Clock == nil {
		now := o.Now
		if now == nil {
			now = time.Now
		}
		o.Clock = systemClock{now: now}
	}
	return o
}

// watcher is the state of one Run.
type watcher struct {
	steps        Steps
	opts         Options
	clock        Clock
	pace         *pacer
	embedPending bool              // something is new, or the last embedding attempt failed
	lastError    map[string]string // by step: the failure last logged, so it is said once, not every check
	lastWhy      string            // the pace last announced
}

// check runs the steps once. stopped is true when the watcher was told to stop meanwhile.
func (w *watcher) check(ctx context.Context) (result checkResult, stopped bool) {
	started := w.clock.Now()
	var found int
	err := w.run(ctx, "check for new mail", func() (err error) {
		found, err = w.steps.Sync(ctx)
		return err
	})
	result.took = w.clock.Now().Sub(started)
	if ctx.Err() != nil {
		return result, true
	}
	if err != nil {
		result.failed = true
	} else if found > 0 {
		result.newMail = found
		w.embedPending = w.steps.Embed != nil
	}

	if w.steps.Embed != nil && w.embedPending {
		err := w.run(ctx, "prepare new mail for search", func() error { return w.steps.Embed(ctx) })
		if ctx.Err() != nil {
			return result, true
		}
		if err != nil {
			result.failed = true
		} else {
			w.embedPending = false
		}
	}

	err = w.run(ctx, "file mail", func() error { return w.steps.File(ctx) })
	if ctx.Err() != nil {
		return result, true
	}
	if err != nil {
		result.failed = true
	}
	return result, false
}

// run runs one step. A panic in a step becomes an error, so no step can take the watcher down. A
// failure is logged when it is new, and so is the recovery; the same failure is not repeated on every
// check.
func (w *watcher) run(ctx context.Context, doing string, step func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("it stopped unexpectedly: %v", r)
		}
		if ctx.Err() != nil {
			return // being told to stop is not a failure
		}
		switch {
		case err != nil && w.lastError[doing] != err.Error():
			w.lastError[doing] = err.Error()
			w.opts.Log("could not %s: %v. sully will keep trying", doing, err)
		case err == nil && w.lastError[doing] != "":
			delete(w.lastError, doing)
			w.opts.Log("sully can %s again", doing)
		}
	}()
	return step()
}

// announce logs the pace when it changes.
func (w *watcher) announce(wait time.Duration, why string) {
	if why == w.lastWhy {
		return
	}
	w.lastWhy = why
	w.opts.Log("checking for new mail every %s: %s", plain(wait), why)
}

// plain writes a wait the way a person would say it: "15 seconds", "5 minutes", "1 hour".
func plain(d time.Duration) string {
	unit, n := "second", int64(d.Round(time.Second)/time.Second)
	switch {
	case d >= time.Hour && d%time.Hour == 0:
		unit, n = "hour", int64(d/time.Hour)
	case d >= time.Minute && d%time.Minute == 0:
		unit, n = "minute", int64(d/time.Minute)
	}
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}

// coalesce passes values from the caller's channel on to one that is never closed and never holds
// more than one value, so a burst of new mail causes one check and a closed channel causes none.
func coalesce(ctx context.Context, in <-chan struct{}) <-chan struct{} {
	if in == nil {
		return nil
	}
	out := make(chan struct{}, 1)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case _, ok := <-in:
				if !ok {
					return
				}
				select {
				case out <- struct{}{}:
				default:
				}
			}
		}
	}()
	return out
}

// systemClock is the real clock.
type systemClock struct{ now func() time.Time }

func (c systemClock) Now() time.Time { return c.now() }

func (systemClock) Wait(ctx context.Context, d time.Duration, notify <-chan struct{}) Wake {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return WakeStop
	case <-notify:
		return WakeNotify
	case <-timer.C:
		return WakeTimer
	}
}
