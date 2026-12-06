package brief

import (
	"fmt"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/config"
)

// The scheduler (launchd or systemd, see internal/schedule) starts `sully brief --scheduled` at fixed
// times of day. Whether that run writes a brief is decided here, by pure functions of the clock, the
// end of the last brief and the settings, so that the rules can be tested without waiting for morning.
//
// Three kinds of interval, the same three the scheduler knows:
//
//   - A day or longer ("24h", "7d"): one brief at brief.at, every so many days. Days are counted on
//     the calendar, never as hours gone by, so a day with 23 or 25 hours changes nothing, and a brief
//     written a few seconds late does not push the next one back by a day.
//   - An interval that divides a day ("12h", "4h", "1h", "30m"): one brief for each slot, the slots
//     counted from midnight by the clock on the wall.
//   - Any other interval ("7h", "50m"): a brief when that much time has gone by.
//
// An interval of several days is counted from the last brief Due is told about. Run tells it about the
// last brief the timer wrote when it knows which that was (Deps.LastScheduled): a weekly brief written
// by hand on a Wednesday then leaves Saturday's brief where it was, and Saturday's brief starts where
// Wednesday's ended. Without that, and until the timer's first brief is noted, the count runs from the
// last brief, whoever asked for it: the first weekly brief comes a week after the one written by hand
// during setup, and that weekday becomes the day. Either way a brief the
// timer wrote late, on a Sunday because the computer was asleep, makes Sunday the day of the next one.
// No mail is lost in any of these, because each brief starts where the last one ended.
//
// brief.days applies to all three. brief.quiet applies to intervals shorter than a day: a brief that
// comes once a day at a set time is not held back by quiet hours. A brief that was missed (the computer
// was asleep, or it was quiet time) is not written late many times over: the next one that is due
// covers everything since the last, because the window starts where the last one ended.
//
// Adapted from willy's scheduling rules (MIT, same owner).

const day = 24 * time.Hour

// tolerance is how early a timer may fire and still count as on time.
const tolerance = time.Minute

// Due reports whether a scheduled brief should be written at now, and says why or why not in plain
// words. last is where the last brief's window ended; the zero time means no brief was written yet.
// The clock is read in now's time zone.
func Due(now, last time.Time, b config.Brief) (bool, string) {
	every := b.Every.Std()
	if every <= 0 {
		every = day
	}
	days, err := config.ParseDays(b.Days)
	if err != nil {
		days, _ = config.ParseDays("")
	}
	loc := now.Location()
	if last.After(now.Add(tolerance)) {
		// A last brief that lies ahead of the clock (the clock was set back) says nothing about now.
		last = time.Time{}
	}
	if !last.IsZero() {
		last = last.In(loc)
	}

	if every >= day {
		hour, minute, err := config.ParseClock(b.At)
		if err != nil {
			hour, minute = 6, 0
		}
		slot := lastClock(now.Add(tolerance), hour, minute)
		at := fmt.Sprintf("%02d:%02d", hour, minute)
		if !days.Has(slot.Weekday()) {
			return false, fmt.Sprintf("%s is not one of the brief's days (%s)", slot.Weekday(), b.Days)
		}
		if last.IsZero() {
			return true, "no brief has been written yet"
		}
		step := int((every + day - 1) / day) // whole days between briefs
		gone := calendarDays(lastClock(last.Add(tolerance), hour, minute), slot)
		if gone >= step {
			return true, fmt.Sprintf("the last brief covered up to %s, and one is due every %s at %s", last.Format("Mon 2 Jan 15:04"), plainEvery(every), at)
		}
		next := slot.AddDate(0, 0, step-gone)
		return false, fmt.Sprintf("the last brief covered up to %s; the next one is due on %s at %s", last.Format("Mon 2 Jan 15:04"), next.Format("Mon 2 Jan"), at)
	}

	// A timer that fires a few seconds before the hour is on time for that hour.
	t := now.Add(tolerance)
	if !days.Has(t.Weekday()) {
		return false, fmt.Sprintf("%s is not one of the brief's days (%s)", t.Weekday(), b.Days)
	}
	if quiet, err := config.ParseQuiet(b.Quiet); err == nil && quiet.Contains(t) {
		return false, fmt.Sprintf("it is quiet time (%s); the next brief covers what arrives until then", b.Quiet)
	}
	if last.IsZero() {
		return true, "no brief has been written yet"
	}
	if minutes := int(every / time.Minute); every%time.Minute == 0 && (24*60)%minutes == 0 {
		// Slots by the clock on the wall, counted from midnight.
		slotMinute := (t.Hour()*60 + t.Minute()) / minutes * minutes
		slot := time.Date(t.Year(), t.Month(), t.Day(), slotMinute/60, slotMinute%60, 0, 0, loc)
		if last.Add(tolerance).Before(slot) {
			return true, fmt.Sprintf("no brief has been written since %s, and one is due every %s", slot.Format("15:04"), plainEvery(every))
		}
		return false, fmt.Sprintf("a brief was already written for %s; the next one is due at %s", slot.Format("15:04"), slot.Add(every).Format("15:04"))
	}
	early := min(every/10, tolerance)
	if gone := now.Sub(last); gone >= every-early {
		return true, fmt.Sprintf("the last brief covered up to %s, and one is due every %s", last.Format("Mon 2 Jan 15:04"), plainEvery(every))
	}
	return false, fmt.Sprintf("the last brief covered up to %s; the next one is due at %s", last.Format("15:04"), last.Add(every).Format("15:04"))
}

// lastClock is the latest moment at or before t when the clock on the wall showed hour:minute.
func lastClock(t time.Time, hour, minute int) time.Time {
	at := time.Date(t.Year(), t.Month(), t.Day(), hour, minute, 0, 0, t.Location())
	if at.After(t) {
		at = time.Date(t.Year(), t.Month(), t.Day()-1, hour, minute, 0, 0, t.Location())
	}
	return at
}

// calendarDays is how many dates lie between two moments, by the calendar: Saturday to Sunday is 1,
// whether that day had 23, 24 or 25 hours.
func calendarDays(from, to time.Time) int {
	a := time.Date(from.Year(), from.Month(), from.Day(), 12, 0, 0, 0, time.UTC)
	b := time.Date(to.Year(), to.Month(), to.Day(), 12, 0, 0, 0, time.UTC)
	return int(b.Sub(a) / day)
}

// plainEvery says an interval after the word "every": "day", "7 days", "hour", "4 hours", "30 minutes".
func plainEvery(d time.Duration) string {
	return strings.TrimPrefix(config.Duration(d).Words(), "1 ")
}

// WindowFor is the span of time a brief written at now covers: from where the last brief ended up to
// now, so that briefs follow one another with no gap and no overlap, however late one runs. The first
// brief, with no last one to go by, covers one interval.
func WindowFor(now, last time.Time, b config.Brief) (start, end time.Time) {
	if !last.IsZero() && last.Before(now) {
		return last.In(now.Location()), now
	}
	every := b.Every.Std()
	if every <= 0 {
		every = day
	}
	return now.Add(-every), now
}
