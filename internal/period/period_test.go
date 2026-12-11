package period

import (
	"strings"
	"testing"
	"time"
)

// newYork has a clock change: on Sunday 8 March 2026 the clocks go forward an hour, and on Sunday
// 1 November 2026 they go back.
func newYork(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skipf("no time zone data on this computer: %v", err)
	}
	return loc
}

// at is a moment in loc.
func at(loc *time.Location, y int, m time.Month, d, hh, mm int) time.Time {
	return time.Date(y, m, d, hh, mm, 0, 0, loc)
}

func midnight(loc *time.Location, y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 0, 0, 0, 0, loc)
}

func TestEveryRowOfThePeriodTable(t *testing.T) {
	loc := newYork(t)
	// Thursday 10 December 2026, 15:30 in New York. The week starts on Monday unless a test says.
	now := at(loc, 2026, 12, 10, 15, 30)
	mon := Calendar{WeekStart: time.Monday, WorkDays: MonToFri}

	cases := []struct {
		text       string
		start, end time.Time
		label      string
	}{
		{"2026", midnight(loc, 2026, 1, 1), midnight(loc, 2027, 1, 1), "2026"},
		{"2026-12", midnight(loc, 2026, 12, 1), midnight(loc, 2027, 1, 1), "December 2026"},
		{"2026-12-10", midnight(loc, 2026, 12, 10), midnight(loc, 2026, 12, 11), "10 December 2026"},
		{"2026-12-01..2026-12-07", midnight(loc, 2026, 12, 1), midnight(loc, 2026, 12, 8), "1 December 2026 to 7 December 2026"},
		{"today", midnight(loc, 2026, 12, 10), midnight(loc, 2026, 12, 11), "today"},
		{"yesterday", midnight(loc, 2026, 12, 9), midnight(loc, 2026, 12, 10), "yesterday"},
		{"this week", midnight(loc, 2026, 12, 7), midnight(loc, 2026, 12, 14), "week of 7 December 2026"},
		{"last week", midnight(loc, 2026, 11, 30), midnight(loc, 2026, 12, 7), "week of 30 November 2026"},
		{"week of 2026-12-07", midnight(loc, 2026, 12, 7), midnight(loc, 2026, 12, 14), "week of 7 December 2026"},
		{"work week", midnight(loc, 2026, 12, 7), midnight(loc, 2026, 12, 12), "work week of 7 December 2026"},
		{"last work week", midnight(loc, 2026, 11, 30), midnight(loc, 2026, 12, 5), "work week of 30 November 2026"},
		{"this month", midnight(loc, 2026, 12, 1), midnight(loc, 2027, 1, 1), "December 2026"},
		{"last month", midnight(loc, 2026, 11, 1), midnight(loc, 2026, 12, 1), "November 2026"},
		{"this year", midnight(loc, 2026, 1, 1), midnight(loc, 2027, 1, 1), "2026"},
		{"last year", midnight(loc, 2025, 1, 1), midnight(loc, 2026, 1, 1), "2025"},
		{"last 7d", now.Add(-168 * time.Hour), now, "last 7 days"},
		{"last 24h", now.Add(-24 * time.Hour), now, "last 24 hours"},
		{"last 30d", now.Add(-30 * 24 * time.Hour), now, "last 30 days"},
		{"last 2w", now.Add(-14 * 24 * time.Hour), now, "last 2 weeks"},
	}
	for _, c := range cases {
		t.Run(c.text, func(t *testing.T) {
			p, err := Parse(c.text, now, mon)
			if err != nil {
				t.Fatalf("Parse(%q): %v", c.text, err)
			}
			if !p.Start.Equal(c.start) || !p.End.Equal(c.end) {
				t.Errorf("Parse(%q) = %s .. %s, want %s .. %s", c.text, p.Start, p.End, c.start, c.end)
			}
			if p.Label != c.label {
				t.Errorf("Parse(%q).Label = %q, want %q", c.text, p.Label, c.label)
			}
			if p.Start.Location() != loc || p.End.Location() != loc {
				t.Errorf("Parse(%q) left the person's time zone: %s, %s", c.text, p.Start.Location(), p.End.Location())
			}
		})
	}
}

func TestLetterCaseAndSpacesDoNotMatter(t *testing.T) {
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	for _, text := range []string{"  Last Week ", "LAST WEEK", "last  week"} {
		p, err := Parse(text, now, Calendar{WeekStart: time.Monday, WorkDays: MonToFri})
		if err != nil {
			t.Fatalf("Parse(%q): %v", text, err)
		}
		if want := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC); !p.Start.Equal(want) {
			t.Errorf("Parse(%q).Start = %s, want %s", text, p.Start, want)
		}
	}
}

// R-TIME-3: a day with a clock change is still one calendar day, not 24 hours.
func TestADayWithAClockChangeIsOneCalendarDay(t *testing.T) {
	loc := newYork(t)
	cal := Calendar{WeekStart: time.Monday, WorkDays: MonToFri}
	for _, c := range []struct {
		text  string
		hours float64
	}{
		{"2026-03-08", 23}, // clocks go forward
		{"2026-11-01", 25}, // clocks go back
	} {
		p, err := Parse(c.text, at(loc, 2026, 12, 10, 12, 0), cal)
		if err != nil {
			t.Fatal(err)
		}
		if got := p.End.Sub(p.Start).Hours(); got != c.hours {
			t.Errorf("%s lasts %v hours, want %v", c.text, got, c.hours)
		}
		if p.Start.Hour() != 0 || p.End.Hour() != 0 {
			t.Errorf("%s runs %s .. %s, want midnight to midnight", c.text, p.Start, p.End)
		}
	}
	// "yesterday" on the Monday after the clocks went forward is the short Sunday.
	p, err := Parse("yesterday", at(loc, 2026, 3, 9, 8, 0), cal)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Start.Equal(midnight(loc, 2026, 3, 8)) || !p.End.Equal(midnight(loc, 2026, 3, 9)) {
		t.Errorf("yesterday = %s .. %s", p.Start, p.End)
	}
	// The week holding the change still has seven calendar days.
	p, err = Parse("week of 2026-03-02", at(loc, 2026, 12, 10, 12, 0), cal)
	if err != nil {
		t.Fatal(err)
	}
	if !p.End.Equal(midnight(loc, 2026, 3, 9)) {
		t.Errorf("week of 2 March ends %s, want midnight on 9 March", p.End)
	}
}

// A week that starts in one year and ends in the next.
func TestAWeekThatCrossesTheYearEnd(t *testing.T) {
	loc := newYork(t)
	// Friday 1 January 2027.
	now := at(loc, 2027, 1, 1, 10, 0)
	p, err := Parse("this week", now, Calendar{WeekStart: time.Monday, WorkDays: MonToFri})
	if err != nil {
		t.Fatal(err)
	}
	if !p.Start.Equal(midnight(loc, 2026, 12, 28)) || !p.End.Equal(midnight(loc, 2027, 1, 4)) {
		t.Errorf("this week = %s .. %s, want 28 December 2026 .. 4 January 2027", p.Start, p.End)
	}
	if p.Label != "week of 28 December 2026" {
		t.Errorf("label = %q", p.Label)
	}
	p, err = Parse("week of 2026-12-30", now, Calendar{WeekStart: time.Monday, WorkDays: MonToFri})
	if err != nil {
		t.Fatal(err)
	}
	if !p.End.Equal(midnight(loc, 2027, 1, 6)) {
		t.Errorf("week of 30 December ends %s", p.End)
	}
}

// R-TIME-2: the week may start on any day.
func TestEachFirstDayOfTheWeek(t *testing.T) {
	// Thursday 10 December 2026.
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	want := map[time.Weekday]int{ // the day of December "this week" starts on
		time.Sunday: 6, time.Monday: 7, time.Tuesday: 8, time.Wednesday: 9,
		time.Thursday: 10, time.Friday: 4, time.Saturday: 5,
	}
	for wd := time.Sunday; wd <= time.Saturday; wd++ {
		cal := Calendar{WeekStart: wd, WorkDays: MonToFri}
		p, err := Parse("this week", now, cal)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Date(2026, 12, want[wd], 0, 0, 0, 0, time.UTC)
		if !p.Start.Equal(start) || !p.End.Equal(start.AddDate(0, 0, 7)) {
			t.Errorf("week starting %s: this week = %s .. %s, want from %s", wd, p.Start, p.End, start)
		}
		if p.Start.Weekday() != wd {
			t.Errorf("week starting %s starts on a %s", wd, p.Start.Weekday())
		}
		last, err := Parse("last week", now, cal)
		if err != nil {
			t.Fatal(err)
		}
		if !last.End.Equal(p.Start) {
			t.Errorf("week starting %s: last week ends %s, this week starts %s", wd, last.End, p.Start)
		}
	}
}

func TestWorkWeekFollowsTheWorkDays(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC) // a Thursday
	days, err := ParseWorkDays("sun,mon,tue,wed,thu")
	if err != nil {
		t.Fatal(err)
	}
	p, err := Parse("work week", now, Calendar{WeekStart: time.Sunday, WorkDays: days})
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC); !p.Start.Equal(want) || !p.End.Equal(want.AddDate(0, 0, 5)) {
		t.Errorf("work week = %s .. %s, want Sunday 6 to Friday 11 December", p.Start, p.End)
	}
}

func TestParseWorkDays(t *testing.T) {
	cases := map[string][]time.Weekday{
		"mon-fri":             {time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday},
		"sun-thu":             {time.Sunday, time.Monday, time.Tuesday, time.Wednesday, time.Thursday},
		"fri-mon":             {time.Friday, time.Saturday, time.Sunday, time.Monday},
		"mon,wed,fri":         {time.Monday, time.Wednesday, time.Friday},
		"Monday, Tuesday":     {time.Monday, time.Tuesday},
		"sat":                 {time.Saturday},
		"mon-wed, fri":        {time.Monday, time.Tuesday, time.Wednesday, time.Friday},
		" sun , mon-tue ,sat": {time.Sunday, time.Monday, time.Tuesday, time.Saturday},
	}
	for text, want := range cases {
		got, err := ParseWorkDays(text)
		if err != nil {
			t.Errorf("ParseWorkDays(%q): %v", text, err)
			continue
		}
		var on Days
		for _, d := range want {
			on[d] = true
		}
		if got != on {
			t.Errorf("ParseWorkDays(%q) = %v, want %v", text, got, on)
		}
	}
	for _, bad := range []string{"", "funday", "mon-", "mon--fri", ","} {
		if _, err := ParseWorkDays(bad); err == nil {
			t.Errorf("ParseWorkDays(%q) should be refused", bad)
		}
	}
}

func TestParseWeekday(t *testing.T) {
	for text, want := range map[string]time.Weekday{"sunday": time.Sunday, "Mon": time.Monday, "SAT": time.Saturday, "thursday": time.Thursday} {
		got, err := ParseWeekday(text)
		if err != nil || got != want {
			t.Errorf("ParseWeekday(%q) = %v, %v; want %v", text, got, err, want)
		}
	}
	if _, err := ParseWeekday("someday"); err == nil {
		t.Error("ParseWeekday should refuse a day that is not a day")
	}
}

func TestWordsThatAreNotAPeriod(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	cal := Calendar{WeekStart: time.Monday, WorkDays: MonToFri}
	for _, bad := range []string{
		"", "lats week", "2026-13", "2026-12-32", "next week", "last 0d", "last d", "last 7y",
		"2026-12-07..2026-12-01", "week of tuesday", "12/10/2026", "last -3d", "2026-12-01..",
	} {
		_, err := Parse(bad, now, cal)
		if err == nil {
			t.Errorf("Parse(%q) should be refused", bad)
			continue
		}
		if !strings.Contains(err.Error(), "is not a period") && bad != "" {
			t.Errorf("Parse(%q) error %q should say it is not a period", bad, err)
		}
	}
	_, err := Parse("lats week", now, cal)
	if err == nil || !strings.Contains(err.Error(), `Try "last week" or "2026-12".`) {
		t.Errorf("the message for a typing mistake should offer examples, got %v", err)
	}
}

// R-TIME-4 and R-TIME-6: groups are named by their first day and follow the same zone and week start.
func TestGroupKeys(t *testing.T) {
	loc := newYork(t)
	// 23:30 on Sunday 6 December in New York is already Monday in UTC.
	moment := at(loc, 2026, 12, 6, 23, 30)
	sun := Calendar{WeekStart: time.Sunday, WorkDays: MonToFri}
	mon := Calendar{WeekStart: time.Monday, WorkDays: MonToFri}
	cases := []struct {
		by        string
		cal       Calendar
		key, name string
	}{
		{"year", mon, "2026", "2026"},
		{"month", mon, "2026-12", "December 2026"},
		{"day", mon, "2026-12-06", "Sunday 6 December 2026"},
		{"week", sun, "2026-12-06", "week of 6 December 2026"},
		{"week", mon, "2026-11-30", "week of 30 November 2026"},
	}
	for _, c := range cases {
		key, name, err := Group(moment, c.by, c.cal)
		if err != nil {
			t.Fatal(err)
		}
		if key != c.key || name != c.name {
			t.Errorf("Group(%s, week starting %s) = %q, %q; want %q, %q", c.by, c.cal.WeekStart, key, name, c.key, c.name)
		}
	}
	if _, _, err := Group(moment, "fortnight", mon); err == nil {
		t.Error("an unknown grouping should be refused")
	}
}

func TestRegionWeekStart(t *testing.T) {
	cases := map[string]time.Weekday{
		"en_US.UTF-8": time.Sunday, "en_GB.UTF-8": time.Monday, "de_DE": time.Monday, "ar_AE": time.Saturday,
		"ja_JP": time.Sunday, "pt_BR.UTF-8": time.Sunday, "fr_FR@euro": time.Monday, "": time.Monday, "C": time.Monday,
		"zh_Hant_TW": time.Sunday, "en-CA": time.Sunday,
	}
	for locale, want := range cases {
		if got := RegionWeekStart(locale); got != want {
			t.Errorf("RegionWeekStart(%q) = %s, want %s", locale, got, want)
		}
	}
}
