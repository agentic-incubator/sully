package brief

import (
	"fmt"
	"slices"
	"time"

	"github.com/agentic-incubator/sully/internal/config"
)

// The extra rhythms ([rhythms] in the settings) are briefs written beside the main one, each on its own
// clock: weekly, monthly and the yearly review. Like Due, whether one is due is worked out here by pure
// functions of the clock, the rhythm's own last scheduled brief and the settings.
//
//   - Weekly: on its day at its time. It covers the mail since the last weekly brief ended, so a week
//     the computer slept through is in the next one. After a long gap (the rhythm was off, or the
//     computer was away for more than four weeks) it covers the last 7 days only.
//   - Monthly: on the 1st at its time. It covers the calendar month just ended, from its 1st to its last
//     day, however many days it had. A month missed while the computer was off gets its own brief
//     later, oldest first, up to a year back. A month with no mail gets a short page that says so
//     (EmptyMonth), so it is done and not checked again.
//   - Yearly: on 1 January at its time, the review of the year just ended.
//
// Monthly and yearly can also be asked, in the settings, for one past month or year (rhythms.monthly.month,
// rhythms.yearly.year). That brief is written by the next scheduled run, once.
//
// Like a daily brief at a set time, a rhythm is held back neither by brief.quiet nor by brief.days: its
// own day and time say when it comes.
//
// A brief written by hand never counts as a rhythm's scheduled one, so it moves none of them.

// RhythmRun is one brief of an extra rhythm that is due.
type RhythmRun struct {
	Rhythm string
	Window Window
	// Label names a monthly brief's month ("2026-11") or a review's year ("2025"); "" for weekly.
	Label string
	// Year is the year a yearly review covers.
	Year int
}

// longGap is how far back a weekly brief reaches at most: past it, it covers the last 7 days only.
const longGap = 28 * day

// maxMonthsBack is how many missed months a scheduled run catches up on at most.
const maxMonthsBack = 12

// WeeklyDue reports whether the weekly brief is due at now, and the window it covers. last is where
// the last scheduled weekly brief's window ended; the zero time means there was none.
func WeeklyDue(now, last time.Time, r config.Rhythms, b config.Brief) (RhythmRun, bool, string) {
	if !r.Weekly.Enabled {
		return RhythmRun{}, false, "the weekly brief is off"
	}
	slot, err := weeklySlot(now, r, b)
	if err != nil {
		return RhythmRun{}, false, err.Error()
	}
	last = sane(now, last)
	if !last.IsZero() && !last.Add(tolerance).Before(slot) {
		return RhythmRun{}, false, fmt.Sprintf("the weekly brief for %s is written; the next one is due on %s",
			slot.Format("Mon 2 Jan"), slot.AddDate(0, 0, 7).Format("Mon 2 Jan at 15:04"))
	}
	start := WeeklyWindow(now, last).Start
	reason := "no weekly brief has been written yet"
	if !last.IsZero() {
		reason = fmt.Sprintf("the last weekly brief covered up to %s, and one is due every %s", last.Format("Mon 2 Jan 15:04"), slot.Format("Monday at 15:04"))
	}
	return RhythmRun{Rhythm: config.RhythmWeekly, Window: Window{Start: start, End: now}}, true, reason
}

// WeeklyWindow is what a weekly brief written at now covers: the mail since last, the end of the last
// scheduled weekly brief, or the last 7 days when there was none or it is more than four weeks old.
func WeeklyWindow(now, last time.Time) Window {
	last = sane(now, last)
	if !last.IsZero() && last.Before(now) && now.Sub(last) <= longGap {
		return Window{Start: last, End: now}
	}
	return Window{Start: now.Add(-7 * day), End: now}
}

// weeklySlot is the latest moment at or before now (give or take tolerance) that is the weekly brief's
// day and time.
func weeklySlot(now time.Time, r config.Rhythms, b config.Brief) (time.Time, error) {
	weekday, err := r.Weekly.Weekday()
	if err != nil {
		return time.Time{}, err
	}
	hour, minute, err := r.Clock(config.RhythmWeekly, b)
	if err != nil {
		return time.Time{}, err
	}
	slot := lastClock(now.Add(tolerance), hour, minute)
	for slot.Weekday() != weekday {
		slot = time.Date(slot.Year(), slot.Month(), slot.Day()-1, hour, minute, 0, 0, slot.Location())
	}
	return slot, nil
}

// MonthWindow is the calendar month that starts on the 1st of start's month: from that 1st at
// midnight up to the next 1st at midnight, in start's time zone.
func MonthWindow(start time.Time) Window {
	first := time.Date(start.Year(), start.Month(), 1, 0, 0, 0, 0, start.Location())
	return Window{Start: first, End: first.AddDate(0, 1, 0)}
}

// YearWindow is the calendar year y in loc.
func YearWindow(y int, loc *time.Location) Window {
	first := time.Date(y, time.January, 1, 0, 0, 0, 0, loc)
	return Window{Start: first, End: first.AddDate(1, 0, 0)}
}

// MonthlyDue lists the monthly briefs due at now, oldest first. last is where the last scheduled monthly
// brief's window ended (the zero time when there was none); written reports whether the brief of the
// month starting at a given 1st was already written on the schedule.
func MonthlyDue(now, last time.Time, r config.Rhythms, b config.Brief, written func(start time.Time) (bool, error)) ([]RhythmRun, string, error) {
	if !r.Monthly.Enabled {
		return nil, "the monthly brief is off", nil
	}
	hour, minute, err := r.Clock(config.RhythmMonthly, b)
	if err != nil {
		return nil, err.Error(), nil //nolint:nilerr // a time that needs a fix is a reason to skip, as in WeeklyDue
	}
	loc := now.Location()
	thisMonth := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc)
	// end is the 1st that closes the latest month whose brief is due: this month's 1st once its time
	// has come, last month's before.
	end := thisMonth
	if now.Add(tolerance).Before(time.Date(now.Year(), now.Month(), 1, hour, minute, 0, 0, loc)) {
		end = thisMonth.AddDate(0, -1, 0)
	}
	first := end.AddDate(0, -1, 0)
	if last = sane(now, last); !last.IsZero() {
		l := last.In(loc)
		if from := time.Date(l.Year(), l.Month(), 1, 0, 0, 0, 0, loc); from.Before(first) {
			first = from
		}
	}
	if oldest := end.AddDate(0, -maxMonthsBack, 0); first.Before(oldest) {
		first = oldest
	}
	months := map[int64]time.Time{} // by Unix time, so the same 1st is listed once
	for m := first; m.Before(end); m = m.AddDate(0, 1, 0) {
		months[m.Unix()] = m
	}
	if s := r.Monthly.Month; s != "" {
		// The month the settings ask for, once it has ended, however long ago.
		if m, err := config.ParseMonth(s, loc); err == nil && !MonthWindow(m).End.After(now) {
			months[m.Unix()] = m
		}
	}
	var due []RhythmRun
	for _, m := range sortedMonths(months) {
		done, err := written(m)
		if err != nil {
			return nil, "", err
		}
		if done {
			continue
		}
		w := MonthWindow(m)
		due = append(due, RhythmRun{Rhythm: config.RhythmMonthly, Window: w, Label: m.Format("2006-01")})
	}
	if len(due) == 0 {
		next := time.Date(now.Year(), now.Month(), 1, hour, minute, 0, 0, loc)
		if !next.After(now.Add(tolerance)) {
			next = next.AddDate(0, 1, 0)
		}
		return nil, fmt.Sprintf("the monthly brief for %s is written; the next one is due on %s", end.AddDate(0, -1, 0).Format("January 2006"), next.Format("Mon 2 Jan at 15:04")), nil
	}
	return due, fmt.Sprintf("the monthly brief for %s is due", due[len(due)-1].Window.Start.Format("January 2006")), nil
}

// sortedMonths lists the months oldest first.
func sortedMonths(set map[int64]time.Time) []time.Time {
	out := make([]time.Time, 0, len(set))
	for _, m := range set {
		out = append(out, m)
	}
	slices.SortFunc(out, func(a, b time.Time) int { return a.Compare(b) })
	return out
}

// YearlyDue lists the yearly reviews due at now, oldest first: the year just ended once 1 January's
// time has come, and the year asked for by rhythms.yearly.year. written reports whether the review of
// a year was already written on the schedule.
func YearlyDue(now time.Time, r config.Rhythms, b config.Brief, written func(year int) (bool, error)) ([]RhythmRun, string, error) {
	if !r.Yearly.Enabled {
		return nil, "the yearly review is off", nil
	}
	hour, minute, err := r.Clock(config.RhythmYearly, b)
	if err != nil {
		return nil, err.Error(), nil //nolint:nilerr // a time that needs a fix is a reason to skip, as in WeeklyDue
	}
	loc := now.Location()
	justEnded := now.Year() - 1
	if now.Add(tolerance).Before(time.Date(now.Year(), time.January, 1, hour, minute, 0, 0, loc)) {
		justEnded--
	}
	years := []int{}
	if y := r.Yearly.Year; y != 0 && y < now.Year() && y != justEnded {
		years = append(years, y)
	}
	years = append(years, justEnded)
	if len(years) == 2 && years[0] > years[1] {
		years[0], years[1] = years[1], years[0]
	}
	var due []RhythmRun
	for _, y := range years {
		done, err := written(y)
		if err != nil {
			return nil, "", err
		}
		if !done {
			due = append(due, RhythmRun{Rhythm: config.RhythmYearly, Window: YearWindow(y, loc), Label: fmt.Sprint(y), Year: y})
		}
	}
	if len(due) == 0 {
		next := time.Date(justEnded+2, time.January, 1, hour, minute, 0, 0, loc)
		return nil, fmt.Sprintf("the review of %d is written; the next one is due on %s", justEnded, next.Format("Mon 2 Jan 2006 at 15:04")), nil
	}
	return due, fmt.Sprintf("the review of %d is due", due[len(due)-1].Year), nil
}

// NextRhythm says when the named rhythm is next due after now, for `sully brief --next` and doctor.
func NextRhythm(now time.Time, name string, r config.Rhythms, b config.Brief) (time.Time, error) {
	hour, minute, err := r.Clock(name, b)
	if err != nil {
		return time.Time{}, err
	}
	loc := now.Location()
	switch name {
	case config.RhythmWeekly:
		slot, err := weeklySlot(now, r, b)
		if err != nil {
			return time.Time{}, err
		}
		return time.Date(slot.Year(), slot.Month(), slot.Day()+7, hour, minute, 0, 0, loc), nil
	case config.RhythmMonthly:
		next := time.Date(now.Year(), now.Month(), 1, hour, minute, 0, 0, loc)
		if !next.After(now) {
			next = time.Date(now.Year(), now.Month()+1, 1, hour, minute, 0, 0, loc)
		}
		return next, nil
	case config.RhythmYearly:
		next := time.Date(now.Year(), time.January, 1, hour, minute, 0, 0, loc)
		if !next.After(now) {
			next = time.Date(now.Year()+1, time.January, 1, hour, minute, 0, 0, loc)
		}
		return next, nil
	}
	return time.Time{}, fmt.Errorf("%q is not a rhythm: the rhythms are weekly, monthly and yearly", name)
}

// sane drops a last brief that lies ahead of the clock (the clock was set back): it says nothing about
// now.
func sane(now, last time.Time) time.Time {
	if last.After(now.Add(tolerance)) {
		return time.Time{}
	}
	if last.IsZero() {
		return last
	}
	return last.In(now.Location())
}
