package brief

import (
	"strings"
	"testing"
	"time"
	_ "time/tzdata" // the tests need a zone with daylight saving time on every computer

	"github.com/agentic-incubator/sully/internal/config"
)

// la is a zone with daylight saving time: in 2026 the clocks go forward on 8 March and back on
// 1 November.
func la(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// at reads "2026-12-05 06:00:00" as the clock on the wall in Los Angeles. "" is the zero time.
func at(t *testing.T, s string) time.Time {
	t.Helper()
	if s == "" {
		return time.Time{}
	}
	when, err := time.ParseInLocation("2006-01-02 15:04:05", s, la(t))
	if err != nil {
		t.Fatal(err)
	}
	return when
}

func schedule(every time.Duration, clock, days, quiet string) config.Brief {
	return config.Brief{Every: config.Duration(every), At: clock, Days: days, Quiet: quiet}
}

func TestDue(t *testing.T) {
	daily := schedule(24*time.Hour, "06:00", "mon-sun", "22:00-06:00")
	weekly := schedule(7*24*time.Hour, "06:00", "mon-sun", "")
	weekdays := schedule(24*time.Hour, "06:00", "mon-fri", "")
	hourly := schedule(time.Hour, "06:00", "mon-sun", "22:00-06:00")
	fourHours := schedule(4*time.Hour, "", "mon-sun", "")
	sevenHours := schedule(7*time.Hour, "", "mon-sun", "")

	tests := []struct {
		name      string
		b         config.Brief
		now, last string
		want      bool
		reason    string // a part of the reason
	}{
		// Once a day at 06:00. 5 December 2026 is a Saturday.
		{"the first brief", daily, "2026-12-05 06:00:00", "", true, "no brief has been written yet"},
		{"the first brief waits for no clock", daily, "2026-12-05 14:20:00", "", true, "no brief"},
		{"a second start on the same morning", daily, "2026-12-05 06:00:30", "2026-12-05 06:00:05", false, "next one is due on Sun 6 Dec at 06:00"},
		{"a start later the same day", daily, "2026-12-05 19:00:00", "2026-12-05 06:00:05", false, "Sun 6 Dec"},
		{"the next morning", daily, "2026-12-06 06:00:00", "2026-12-05 06:00:05", true, "every day at 06:00"},
		{"a timer that fires half a minute early", daily, "2026-12-06 05:59:30", "2026-12-05 06:00:05", true, ""},
		{"a brief that was written a little early", daily, "2026-12-06 06:00:00", "2026-12-05 05:59:40", true, ""},
		{"two minutes before the time is too early", daily, "2026-12-06 05:58:00", "2026-12-05 06:00:05", false, ""},
		{"quiet hours do not hold back a daily brief", schedule(24*time.Hour, "05:00", "mon-sun", "22:00-06:00"), "2026-12-06 05:00:00", "2026-12-05 05:00:02", true, ""},

		// Missed runs: the computer was asleep at 06:00.
		{"woke at 09:30", daily, "2026-12-06 09:30:00", "2026-12-05 06:00:05", true, ""},
		{"the morning after a late brief", daily, "2026-12-07 06:00:00", "2026-12-06 09:30:10", true, ""},
		{"asleep for four days", daily, "2026-12-06 09:30:00", "2026-12-02 06:00:05", true, ""},
		{"and no second brief after catching up", daily, "2026-12-06 11:00:00", "2026-12-06 09:30:10", false, "Mon 7 Dec"},

		// A brief written by hand does not cancel the next scheduled one.
		{"06:00 after a brief by hand at 14:00", daily, "2026-12-06 06:00:00", "2026-12-05 14:00:00", true, ""},
		{"06:00 after a brief by hand at 03:00", daily, "2026-12-06 06:00:00", "2026-12-06 03:00:00", true, ""},
		{"a start after a brief by hand at 07:00", daily, "2026-12-06 08:00:00", "2026-12-06 07:00:00", false, ""},

		// Daylight saving time. A day is a date on the calendar, not 24 hours.
		{"the 23-hour day", daily, "2026-03-08 06:00:00", "2026-03-07 06:00:03", true, ""},
		{"the day after the 23-hour day", daily, "2026-03-09 06:00:00", "2026-03-08 06:00:03", true, ""},
		{"the 25-hour day", daily, "2026-11-01 06:00:00", "2026-10-31 06:00:02", true, ""},
		{"the 25-hour day, 24 hours on", daily, "2026-11-01 05:00:02", "2026-10-31 06:00:02", false, ""},
		{"the day after the 25-hour day", daily, "2026-11-02 06:00:00", "2026-11-01 06:00:02", true, ""},
		{"a time the clocks skip", schedule(24*time.Hour, "02:30", "mon-sun", ""), "2026-03-08 03:30:00", "2026-03-07 02:30:04", true, ""},
		{"and the day after it", schedule(24*time.Hour, "02:30", "mon-sun", ""), "2026-03-09 02:30:00", "2026-03-08 03:30:04", true, ""},

		// Once a week.
		{"six days on", weekly, "2026-12-11 06:00:00", "2026-12-05 06:00:05", false, "Sat 12 Dec"},
		{"a week on, although the last one ran five seconds late", weekly, "2026-12-12 06:00:00", "2026-12-05 06:00:05", true, "every 7 days at 06:00"},
		{"a week across the clock change", weekly, "2026-03-14 06:00:00", "2026-03-07 06:00:05", true, ""},
		// The week is counted from the last brief, also one written by hand: the day of the week moves.
		{"the usual Saturday after a brief by hand on Wednesday", weekly, "2026-12-12 06:00:00", "2026-12-09 14:00:00", false, "Wed 16 Dec"},
		{"a week after the brief by hand", weekly, "2026-12-16 06:00:00", "2026-12-09 14:00:00", true, ""},
		{"a weekly brief that ran a day late", weekly, "2026-12-13 08:00:00", "2026-12-05 06:00:05", true, ""},
		{"the Saturday after the late one", weekly, "2026-12-19 06:00:00", "2026-12-13 08:00:10", false, "Sun 20 Dec"},

		// Only on some days.
		{"Saturday is not a day", weekdays, "2026-12-05 06:00:00", "2026-12-04 06:00:05", false, "Saturday is not one of the brief's days (mon-fri)"},
		{"Sunday is not a day", weekdays, "2026-12-06 06:00:00", "2026-12-04 06:00:05", false, "Sunday"},
		{"Monday is", weekdays, "2026-12-07 06:00:00", "2026-12-04 06:00:05", true, ""},
		{"a first brief waits for a day too", weekdays, "2026-12-05 06:00:00", "", false, "Saturday"},

		// Every hour, with quiet hours from 22:00 to 06:00.
		{"the next hour", hourly, "2026-12-05 15:00:00", "2026-12-05 14:00:03", true, "every hour"},
		{"the same hour again", hourly, "2026-12-05 15:20:00", "2026-12-05 15:00:03", false, "next one is due at 16:00"},
		{"a timer a few seconds early", hourly, "2026-12-05 15:59:57", "2026-12-05 15:00:03", true, ""},
		{"quiet at 23:00", hourly, "2026-12-05 23:00:00", "2026-12-05 21:00:04", false, "quiet time (22:00-06:00)"},
		{"quiet at 05:00", hourly, "2026-12-06 05:00:00", "2026-12-05 21:00:04", false, "quiet"},
		{"the first one after the quiet", hourly, "2026-12-06 06:00:00", "2026-12-05 21:00:04", true, ""},
		{"the first one after the quiet, a few seconds early", hourly, "2026-12-06 05:59:58", "2026-12-05 21:00:04", true, ""},
		{"a first brief is held back by quiet time", hourly, "2026-12-05 23:00:00", "", false, "quiet"},
		{"woke at 09:40 after hours asleep", hourly, "2026-12-05 09:40:00", "2026-12-05 06:00:03", true, ""},
		{"the hour that comes twice is one slot each time", schedule(time.Hour, "", "mon-sun", ""), "2026-11-01 01:00:00", "2026-11-01 00:00:03", true, ""},

		// Every four hours: slots at 00:00, 04:00, 08:00 and so on.
		{"the 12:00 slot", fourHours, "2026-12-05 12:00:00", "2026-12-05 08:00:10", true, "since 12:00"},
		{"between two slots", fourHours, "2026-12-05 10:00:00", "2026-12-05 08:00:10", false, "next one is due at 12:00"},
		{"a slot was missed", fourHours, "2026-12-05 17:20:00", "2026-12-05 08:00:10", true, "since 16:00"},
		{"a brief by hand in the slot counts for it", fourHours, "2026-12-05 12:00:00", "2026-12-05 11:00:00", true, ""},
		{"a brief by hand after the slot began", fourHours, "2026-12-05 13:00:00", "2026-12-05 12:30:00", false, ""},

		// Every seven hours does not divide a day: time gone by decides.
		{"seven hours on", sevenHours, "2026-12-05 13:00:00", "2026-12-05 06:00:00", true, "every 7 hours"},
		{"a second short of seven hours", sevenHours, "2026-12-05 12:59:59", "2026-12-05 06:00:00", true, ""},
		{"six hours on", sevenHours, "2026-12-05 12:00:00", "2026-12-05 06:00:00", false, "next one is due at 13:00"},

		// Settings and clocks that make no sense still give an answer.
		{"no interval means once a day", schedule(0, "06:00", "", ""), "2026-12-06 06:00:00", "2026-12-05 06:00:05", true, ""},
		{"a time that cannot be read means 06:00", schedule(24*time.Hour, "sunrise", "", ""), "2026-12-06 06:00:00", "2026-12-05 06:00:05", true, ""},
		{"a last brief ahead of the clock is not believed", daily, "2026-12-05 06:00:00", "2026-12-09 06:00:00", true, "no brief"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, reason := Due(at(t, tt.now), at(t, tt.last), tt.b)
			if got != tt.want {
				t.Errorf("Due(now %s, last %q) = %v (%s), want %v", tt.now, tt.last, got, reason, tt.want)
			}
			if reason == "" {
				t.Error("no reason given")
			}
			if !strings.Contains(reason, tt.reason) {
				t.Errorf("reason = %q, want it to hold %q", reason, tt.reason)
			}
		})
	}
}

// The last brief is stored in UTC; the clock that decides is the one on the wall.
func TestDueReadsTheLastBriefInTheLocalZone(t *testing.T) {
	daily := schedule(24*time.Hour, "06:00", "mon-sun", "")
	last := at(t, "2026-12-05 06:00:05").UTC() // 14:00:05 UTC, the same day
	if due, reason := Due(at(t, "2026-12-05 21:00:00"), last, daily); due {
		t.Errorf("due again on the same day: %s", reason)
	}
	last = at(t, "2026-12-04 20:00:00").UTC() // already 5 December in UTC
	if due, reason := Due(at(t, "2026-12-05 06:00:00"), last, daily); !due {
		t.Errorf("not due the morning after: %s", reason)
	}
}

// One brief a day, whatever happens: start a scheduled run every ten minutes for a year and count.
func TestDueOnceADayAllYear(t *testing.T) {
	daily := schedule(24*time.Hour, "06:00", "mon-sun", "")
	now := at(t, "2026-01-01 06:00:00")
	end := at(t, "2027-01-01 00:00:00")
	var last time.Time
	written := 0
	for ; now.Before(end); now = now.Add(10 * time.Minute) {
		if due, _ := Due(now, last, daily); due {
			if written > 0 && (now.Hour() != 6 || now.Minute() != 0) {
				t.Fatalf("a brief at %s", now)
			}
			written++
			last = now.Add(4 * time.Second) // writing takes a moment
		}
	}
	if written != 365 {
		t.Errorf("%d briefs in 2026, want 365", written)
	}
}

func TestWindowFor(t *testing.T) {
	daily := schedule(24*time.Hour, "06:00", "mon-sun", "")
	tests := []struct {
		name      string
		b         config.Brief
		now, last string
		start     string
	}{
		{"no brief yet: one interval", daily, "2026-12-05 06:00:00", "", "2026-12-04 06:00:00"},
		{"no brief yet, every hour", schedule(time.Hour, "", "", ""), "2026-12-05 06:00:00", "", "2026-12-05 05:00:00"},
		{"no interval: one day", schedule(0, "", "", ""), "2026-12-05 06:00:00", "", "2026-12-04 06:00:00"},
		{"from where the last one ended", daily, "2026-12-06 06:00:00", "2026-12-05 06:00:05", "2026-12-05 06:00:05"},
		{"a late brief covers the whole gap", daily, "2026-12-06 09:30:00", "2026-12-02 06:00:05", "2026-12-02 06:00:05"},
		{"after quiet hours: since the evening", schedule(time.Hour, "", "", "22:00-06:00"), "2026-12-06 06:00:00", "2026-12-05 21:00:04", "2026-12-05 21:00:04"},
		{"after a brief by hand", daily, "2026-12-06 06:00:00", "2026-12-05 14:00:00", "2026-12-05 14:00:00"},
		{"a last brief ahead of the clock", daily, "2026-12-05 06:00:00", "2026-12-09 06:00:00", "2026-12-04 06:00:00"},
		{"a last brief at this very moment", daily, "2026-12-05 06:00:00", "2026-12-05 06:00:00", "2026-12-04 06:00:00"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			now := at(t, tt.now)
			start, end := WindowFor(now, at(t, tt.last).UTC(), tt.b)
			if !end.Equal(now) {
				t.Errorf("end = %s, want now (%s)", end, now)
			}
			if want := at(t, tt.start); !start.Equal(want) {
				t.Errorf("start = %s, want %s", start, want)
			}
			if start.Location() != now.Location() {
				t.Errorf("start is in %s, want the zone of now (%s)", start.Location(), now.Location())
			}
			if !start.Before(end) {
				t.Errorf("the window is empty: %s to %s", start, end)
			}
		})
	}
}

// Briefs follow one another with no gap and no overlap: each starts where the last one ended.
func TestWindowsJoin(t *testing.T) {
	daily := schedule(24*time.Hour, "06:00", "mon-sun", "")
	var last time.Time
	for _, now := range []string{"2026-12-05 06:00:00", "2026-12-06 09:30:00", "2026-12-07 06:00:00"} {
		start, end := WindowFor(at(t, now), last, daily)
		if !last.IsZero() && !start.Equal(last) {
			t.Errorf("the brief at %s starts at %s, want %s", now, start, last)
		}
		last = end
	}
}
