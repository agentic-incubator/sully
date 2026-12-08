package brief

import (
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/config"
)

func rhythms(weekly, monthly, yearly bool) config.Rhythms {
	return config.Rhythms{
		Weekly:  config.Weekly{Enabled: weekly, Day: "mon"},
		Monthly: config.Monthly{Enabled: monthly},
		Yearly:  config.Yearly{Enabled: yearly},
	}
}

func TestWeeklyDue(t *testing.T) {
	main := schedule(24*time.Hour, "06:00", "mon-fri", "")
	on := rhythms(true, false, false)
	// 7 Dec 2026 is a Monday.
	cases := []struct {
		name, now, last string
		r               config.Rhythms
		due             bool
		start           string // the window's start when due
		why             string
	}{
		{"off", "2026-12-07 06:00:00", "", rhythms(false, false, false), false, "", "is off"},
		{"first ever, on time", "2026-12-07 06:00:00", "", on, true, "2026-11-30 06:00:00", "no weekly brief has been written yet"},
		{"before its time on Monday", "2026-12-07 05:30:00", "2026-11-30 06:00:00", on, false, "", "next one is due on Mon 7 Dec at 06:00"},
		{"a timer a few seconds early is on time", "2026-12-07 05:59:30", "2026-11-30 06:00:00", on, true, "2026-11-30 06:00:00", "covered up to Mon 30 Nov"},
		{"already written this week", "2026-12-09 10:00:00", "2026-12-07 06:00:20", on, false, "", "next one is due on Mon 14 Dec"},
		{"the Mac slept through Monday", "2026-12-08 09:00:00", "2026-11-30 06:00:00", on, true, "2026-11-30 06:00:00", ""},
		{"three weeks off: one brief for all three", "2026-12-21 08:00:00", "2026-11-30 06:00:00", on, true, "2026-11-30 06:00:00", ""},
		{"off for months: the last 7 days only", "2026-12-07 06:00:00", "2026-08-03 06:00:00", on, true, "2026-11-30 06:00:00", ""},
		{"a last brief ahead of the clock counts as none", "2026-12-07 06:00:00", "2027-01-04 06:00:00", on, true, "2026-11-30 06:00:00", "no weekly brief"},
		{"its own time and day", "2026-12-11 07:00:00", "2026-12-04 07:00:00",
			config.Rhythms{Weekly: config.Weekly{Enabled: true, Day: "fri", At: "07:00"}}, true, "2026-12-04 07:00:00", ""},
		// The clocks went back on Sunday 1 Nov 2026: a week of 169 hours changes nothing.
		{"across the end of daylight saving time", "2026-11-02 06:00:00", "2026-10-26 06:00:00", on, true, "2026-10-26 06:00:00", ""},
	}
	// Like a daily brief at a set time, a rhythm is held back neither by quiet hours nor by brief.days:
	// its own day and time say when.
	t.Run("on a Saturday inside quiet hours, with briefs on weekdays only", func(t *testing.T) {
		quiet := schedule(24*time.Hour, "09:00", "mon-fri", "22:00-08:00")
		r := config.Rhythms{Weekly: config.Weekly{Enabled: true, Day: "sat", At: "07:00"}}
		if _, due, why := WeeklyDue(at(t, "2026-12-12 07:00:00"), at(t, "2026-12-05 07:00:00"), r, quiet); !due {
			t.Errorf("not due: %s", why)
		}
	})
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			run, due, why := WeeklyDue(at(t, c.now), at(t, c.last), c.r, main)
			if due != c.due || !strings.Contains(why, c.why) {
				t.Fatalf("WeeklyDue = %v, %q; want %v and %q", due, why, c.due, c.why)
			}
			if !due {
				return
			}
			if !run.Window.Start.Equal(at(t, c.start)) || !run.Window.End.Equal(at(t, c.now)) || run.Rhythm != config.RhythmWeekly {
				t.Errorf("window %v to %v (%s), want %s to now", run.Window.Start, run.Window.End, run.Rhythm, c.start)
			}
		})
	}
}

func TestMonthlyDue(t *testing.T) {
	main := schedule(24*time.Hour, "06:00", "mon-fri", "")
	on := rhythms(false, true, false)
	type month = string
	cases := []struct {
		name, now, last string
		r               config.Rhythms
		written         []month
		want            []month
		why             string
	}{
		{"off", "2026-12-01 06:00:00", "", rhythms(false, false, false), nil, nil, "is off"},
		{"the 1st, on time, first ever", "2026-12-01 06:00:00", "", on, nil, []month{"2026-11"}, "November 2026 is due"},
		{"the 1st, before its time", "2026-12-01 05:00:00", "", on, nil, []month{"2026-10"}, ""},
		{"already written", "2026-12-15 06:00:00", "2026-12-01 00:00:00", on, []month{"2026-11"}, nil, "next one is due on Fri 1 Jan"},
		{"the Mac was off on the 1st", "2026-12-04 09:00:00", "2026-11-01 00:00:00", on, []month{"2026-10"}, []month{"2026-11"}, ""},
		{"off across two month ends", "2026-12-03 09:00:00", "2026-10-01 00:00:00", on, []month{"2026-09"}, []month{"2026-10", "2026-11"}, ""},
		{"no more than a year back", "2026-12-01 06:00:00", "2024-01-01 00:00:00", on, nil,
			[]month{"2025-12", "2026-01", "2026-02", "2026-03", "2026-04", "2026-05", "2026-06", "2026-07", "2026-08", "2026-09", "2026-10", "2026-11"}, ""},
		{"a month asked for, once", "2026-12-10 06:00:00", "2026-12-01 00:00:00",
			config.Rhythms{Monthly: config.Monthly{Enabled: true, Month: "2025-02"}}, []month{"2026-11"}, []month{"2025-02"}, ""},
		{"a month asked for, already written", "2026-12-10 06:00:00", "2026-12-01 00:00:00",
			config.Rhythms{Monthly: config.Monthly{Enabled: true, Month: "2025-02"}}, []month{"2026-11", "2025-02"}, nil, ""},
		{"a month asked for that has not ended", "2026-12-10 06:00:00", "2026-12-01 00:00:00",
			config.Rhythms{Monthly: config.Monthly{Enabled: true, Month: "2026-12"}}, []month{"2026-11"}, nil, ""},
		{"its own time", "2026-12-01 07:30:00", "2026-11-01 00:00:00",
			config.Rhythms{Monthly: config.Monthly{Enabled: true, At: "08:00"}}, []month{"2026-10"}, nil, "next one is due on Tue 1 Dec at 08:00"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			written := func(start time.Time) (bool, error) {
				for _, m := range c.written {
					if start.Format("2006-01") == m {
						return true, nil
					}
				}
				return false, nil
			}
			runs, why, err := MonthlyDue(at(t, c.now), at(t, c.last), c.r, main, written)
			if err != nil || !strings.Contains(why, c.why) {
				t.Fatalf("MonthlyDue: %q, %v; want %q", why, err, c.why)
			}
			var got []month
			for _, r := range runs {
				got = append(got, r.Label)
				w := MonthWindow(r.Window.Start)
				if !r.Window.Start.Equal(w.Start) || !r.Window.End.Equal(w.End) || r.Window.Start.Day() != 1 || r.Window.Start.Hour() != 0 {
					t.Errorf("%s: window %v to %v is not the calendar month", r.Label, r.Window.Start, r.Window.End)
				}
			}
			if strings.Join(got, ",") != strings.Join(c.want, ",") {
				t.Errorf("due months %q, want %q", got, c.want)
			}
		})
	}
}

// A calendar month is however many days it has, and starts at midnight even in a month whose clocks
// change.
func TestMonthWindow(t *testing.T) {
	for _, c := range []struct {
		month string
		days  int
	}{{"2026-02", 28}, {"2028-02", 29}, {"2026-04", 30}, {"2026-12", 31}, {"2026-11", 30}, {"2026-03", 31}} {
		start := at(t, c.month+"-15 12:00:00")
		w := MonthWindow(start)
		if got := calendarDays(w.Start, w.End); got != c.days || w.Start.Format("2006-01-02 15:04") != c.month+"-01 00:00" {
			t.Errorf("%s: %v to %v, %d days; want %d from the 1st at midnight", c.month, w.Start, w.End, got, c.days)
		}
	}
}

func TestYearlyDue(t *testing.T) {
	main := schedule(24*time.Hour, "06:00", "mon-fri", "")
	on := rhythms(false, false, true)
	cases := []struct {
		name, now string
		r         config.Rhythms
		written   []int
		want      []int
		why       string
	}{
		{"off", "2027-01-01 06:00:00", rhythms(false, false, false), nil, nil, "is off"},
		{"1 January, on time", "2027-01-01 06:00:00", on, nil, []int{2026}, "review of 2026 is due"},
		{"1 January, before its time", "2027-01-01 05:00:00", on, []int{2025}, nil, "next one is due on Fri 1 Jan 2027 at 06:00"},
		{"the Mac was away over New Year", "2027-01-09 10:00:00", on, []int{2025}, []int{2026}, ""},
		{"written already", "2027-03-01 06:00:00", on, []int{2026}, nil, "next one is due on Sat 1 Jan 2028"},
		{"a year asked for, and the year just ended", "2027-01-01 06:00:00",
			config.Rhythms{Yearly: config.Yearly{Enabled: true, Year: 2024}}, nil, []int{2024, 2026}, ""},
		{"a year asked for, once", "2027-02-01 06:00:00",
			config.Rhythms{Yearly: config.Yearly{Enabled: true, Year: 2024}}, []int{2024, 2026}, nil, ""},
		{"a year asked for that has not ended", "2026-12-10 06:00:00",
			config.Rhythms{Yearly: config.Yearly{Enabled: true, Year: 2026}}, []int{2025}, nil, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			written := func(y int) (bool, error) {
				for _, w := range c.written {
					if w == y {
						return true, nil
					}
				}
				return false, nil
			}
			runs, why, err := YearlyDue(at(t, c.now), c.r, main, written)
			if err != nil || !strings.Contains(why, c.why) {
				t.Fatalf("YearlyDue: %q, %v; want %q", why, err, c.why)
			}
			var got []int
			for _, r := range runs {
				got = append(got, r.Year)
				if w := YearWindow(r.Year, r.Window.Start.Location()); !r.Window.Start.Equal(w.Start) || !r.Window.End.Equal(w.End) {
					t.Errorf("%d: window %v to %v", r.Year, r.Window.Start, r.Window.End)
				}
			}
			if len(got) != len(c.want) || (len(got) > 0 && (got[0] != c.want[0] || got[len(got)-1] != c.want[len(c.want)-1])) {
				t.Errorf("due years %v, want %v", got, c.want)
			}
		})
	}
}

func TestNextRhythm(t *testing.T) {
	main := schedule(24*time.Hour, "06:00", "mon-fri", "")
	r := config.Rhythms{Weekly: config.Weekly{Enabled: true, Day: "fri", At: "07:00"}, Monthly: config.Monthly{Enabled: true}, Yearly: config.Yearly{Enabled: true}}
	now := at(t, "2026-12-07 10:00:00") // a Monday
	for name, want := range map[string]string{
		config.RhythmWeekly:  "2026-12-11 07:00:00",
		config.RhythmMonthly: "2027-01-01 06:00:00",
		config.RhythmYearly:  "2027-01-01 06:00:00",
	} {
		got, err := NextRhythm(now, name, r, main)
		if err != nil || !got.Equal(at(t, want)) {
			t.Errorf("NextRhythm(%s) = %v, %v; want %s", name, got, err, want)
		}
	}
	if _, err := NextRhythm(now, "daily", r, main); err == nil {
		t.Error("NextRhythm(daily) should be refused: daily is the main brief")
	}
}
