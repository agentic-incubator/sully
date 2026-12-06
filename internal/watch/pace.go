package watch

import "time"

// checkResult is what the pacer needs to know about the check that just ran.
type checkResult struct {
	newMail   int           // messages that were new
	failed    bool          // looking for mail or filing failed (embedding keeps its own time)
	took      time.Duration // how long looking for new mail took
	onBattery bool
}

// pacer decides how long to wait before the next check. It is the whole interval state machine, kept
// free of clocks and channels so it can be tested on its own.
type pacer struct {
	poll, idlePoll, idleAfter time.Duration
	lastNew                   time.Time // when mail last arrived, or when the watcher started
	failures                  int       // checks in a row in which a step failed
}

func newPacer(o Options, start time.Time) *pacer {
	return &pacer{poll: o.Poll, idlePoll: o.IdlePoll, idleAfter: o.IdleAfter, lastNew: start}
}

// next returns the wait before the next check, and why in a few words.
//
// The pace is fast (poll) while mail is arriving. It drops to idlePoll when nothing has arrived for
// idleAfter, when the computer is on battery, or when looking for new mail took longer than poll. New
// mail brings back the fast pace. After a failed step the wait doubles with each failure in a row, up
// to idlePoll, and returns to normal after the first check that works.
func (p *pacer) next(now time.Time, r checkResult) (wait time.Duration, why string) {
	if r.newMail > 0 {
		p.lastNew = now
	}
	if r.failed {
		p.failures++
	} else {
		p.failures = 0
	}

	wait, why = p.poll, "the usual pace"
	switch {
	case r.onBattery:
		wait, why = p.idlePoll, "the computer is on battery"
	case r.took > p.poll:
		wait, why = p.idlePoll, "the last check took a long time"
	case now.Sub(p.lastNew) >= p.idleAfter:
		wait, why = p.idlePoll, "no new mail for a while"
	}
	if p.failures > 0 {
		if backoff := p.backoff(); backoff > wait {
			wait, why = backoff, "a step failed; trying again later"
		}
	}
	return wait, why
}

// backoff is poll doubled once per failure in a row, capped at idlePoll.
func (p *pacer) backoff() time.Duration {
	d := p.poll
	for i := 0; i < p.failures && d < p.idlePoll; i++ {
		d *= 2
	}
	return min(d, p.idlePoll)
}
