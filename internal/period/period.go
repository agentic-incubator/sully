// Package period turns the words a person writes for a stretch of time ("last week", "2026-12",
// "last 7d") into one start moment and one end moment in their time zone, and names the year, month,
// week or day a moment falls in. Views, `sully find --when` and the model's tools all read periods
// here, so they cannot disagree about what "this week" means.
//
// Calendar periods are counted in calendar days in the zone of now, so a day with a clock change is
// still one day. "last 7d" is counted back from this minute: 168 hours, the meaning --since 7d has.
// A week is named by its first day, never by a week number.
package period

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Days marks which days of the week are on, indexed by time.Weekday.
type Days [7]bool

// MonToFri is the usual work week.
var MonToFri = Days{time.Monday: true, time.Tuesday: true, time.Wednesday: true, time.Thursday: true, time.Friday: true}

// Calendar is how a person counts weeks: the day a week starts on, and the days they work.
type Calendar struct {
	WeekStart time.Weekday
	WorkDays  Days
}

// Default is the calendar sully uses when nothing else is known: weeks start on Monday, and the work
// days are Monday to Friday.
func Default() Calendar { return Calendar{WeekStart: time.Monday, WorkDays: MonToFri} }

// Period is one stretch of time: at or after Start, before End. Label says it in plain words.
type Period struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
	Label string    `json:"label"`
}

// Contains reports whether t falls in the period.
func (p Period) Contains(t time.Time) bool { return !t.Before(p.Start) && t.Before(p.End) }

// Examples is how the error for words sully cannot read ends, so the person sees what works.
const Examples = `Try "last week" or "2026-12".`

// notAPeriod is the one error Parse gives for words it cannot read.
func notAPeriod(text string) error {
	return fmt.Errorf("%q is not a period. %s", strings.TrimSpace(text), Examples)
}

// Parse reads a period. now is this moment, in the person's time zone: every calendar period starts
// and ends at midnight there.
//
//	2026, 2026-12, 2026-12-10              the calendar year, month or day
//	2026-12-01..2026-12-07                 from the first day through the last, both included
//	today, yesterday                       that calendar day
//	this week, last week                   a week that starts on cal.WeekStart
//	week of 2026-12-07                     seven days starting that day
//	work week, last work week              the work days of this or last week
//	this month, last month, this year, last year
//	last 7d, last 24h, last 2w             counted back from now
func Parse(text string, now time.Time, cal Calendar) (Period, error) {
	words := strings.ToLower(strings.Join(strings.Fields(text), " "))
	if words == "" {
		return Period{}, errors.New(`no period was given: write one like "last week" or "2026-12"`)
	}
	loc := now.Location()
	today := dayOf(now)
	switch words {
	case "today":
		return days(today, 1, "today"), nil
	case "yesterday":
		return days(today.AddDate(0, 0, -1), 1, "yesterday"), nil
	case "this week":
		return week(WeekOf(now, cal)), nil
	case "last week":
		return week(WeekOf(now, cal).AddDate(0, 0, -7)), nil
	case "work week":
		return workWeek(WeekOf(now, cal), cal)
	case "last work week":
		return workWeek(WeekOf(now, cal).AddDate(0, 0, -7), cal)
	case "this month":
		return month(now.Year(), now.Month(), loc), nil
	case "last month":
		return month(now.Year(), now.Month()-1, loc), nil
	case "this year":
		return year(now.Year(), loc), nil
	case "last year":
		return year(now.Year()-1, loc), nil
	}
	if rest, ok := strings.CutPrefix(words, "last "); ok {
		return counted(rest, now, text)
	}
	if rest, ok := strings.CutPrefix(words, "week of "); ok {
		first, err := time.ParseInLocation("2006-01-02", rest, loc)
		if err != nil {
			return Period{}, notAPeriod(text)
		}
		return week(first), nil
	}
	if from, to, ok := strings.Cut(words, ".."); ok {
		first, err1 := time.ParseInLocation("2006-01-02", strings.TrimSpace(from), loc)
		last, err2 := time.ParseInLocation("2006-01-02", strings.TrimSpace(to), loc)
		if err1 != nil || err2 != nil {
			return Period{}, notAPeriod(text)
		}
		if last.Before(first) {
			return Period{}, fmt.Errorf("%q is not a period: it ends before it starts. Write the earlier day first, like 2026-12-01..2026-12-07", strings.TrimSpace(text))
		}
		n := calendarDaysBetween(first, last) + 1
		return days(first, n, dayName(first)+" to "+dayName(last)), nil
	}
	if d, err := time.ParseInLocation("2006-01-02", words, loc); err == nil {
		return days(d, 1, dayName(d)), nil
	}
	if m, err := time.ParseInLocation("2006-01", words, loc); err == nil {
		return month(m.Year(), m.Month(), loc), nil
	}
	if len(words) == 4 {
		if y, err := strconv.Atoi(words); err == nil && y > 0 {
			return year(y, loc), nil
		}
	}
	return Period{}, notAPeriod(text)
}

// countedUnits are the lengths "last N..." may count in.
var countedUnits = map[string]struct {
	d    time.Duration
	name string
}{
	"h": {time.Hour, "hour"},
	"d": {24 * time.Hour, "day"},
	"w": {7 * 24 * time.Hour, "week"},
}

// counted reads the "7d" of "last 7d": a whole number and h, d or w, counted back from now.
func counted(rest string, now time.Time, text string) (Period, error) {
	if len(rest) < 2 {
		return Period{}, notAPeriod(text)
	}
	unit, ok := countedUnits[rest[len(rest)-1:]]
	n, err := strconv.Atoi(rest[:len(rest)-1])
	if !ok || err != nil || n <= 0 || n > 100*366 {
		return Period{}, notAPeriod(text)
	}
	name := unit.name
	if n != 1 {
		name += "s"
	}
	return Period{Start: now.Add(-time.Duration(n) * unit.d), End: now, Label: fmt.Sprintf("last %d %s", n, name)}, nil
}

// dayOf is the midnight that starts t's calendar day, in t's zone.
func dayOf(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

// WeekOf is the first day of the week t falls in, at midnight.
func WeekOf(t time.Time, cal Calendar) time.Time {
	d := dayOf(t)
	back := (int(d.Weekday()) - int(cal.WeekStart) + 7) % 7
	return d.AddDate(0, 0, -back)
}

// calendarDaysBetween counts calendar days from a to b, both midnights in one zone. It counts dates,
// not hours, so a clock change cannot make it come out a day short.
func calendarDaysBetween(a, b time.Time) int {
	ua := time.Date(a.Year(), a.Month(), a.Day(), 0, 0, 0, 0, time.UTC)
	ub := time.Date(b.Year(), b.Month(), b.Day(), 0, 0, 0, 0, time.UTC)
	return int(ub.Sub(ua).Hours() / 24)
}

func days(first time.Time, n int, label string) Period {
	return Period{Start: first, End: first.AddDate(0, 0, n), Label: label}
}

func week(first time.Time) Period { return days(first, 7, WeekName(first)) }

func workWeek(first time.Time, cal Calendar) (Period, error) {
	lo, hi := -1, -1
	for i := range 7 {
		if cal.WorkDays[(int(cal.WeekStart)+i)%7] {
			if lo < 0 {
				lo = i
			}
			hi = i
		}
	}
	if lo < 0 {
		return Period{}, errors.New("no work days are set, so there is no work week. Set calendar.work_days, like mon-fri")
	}
	return Period{
		Start: first.AddDate(0, 0, lo),
		End:   first.AddDate(0, 0, hi+1),
		Label: "work " + WeekName(first),
	}, nil
}

func month(y int, m time.Month, loc *time.Location) Period {
	first := time.Date(y, m, 1, 0, 0, 0, 0, loc) // time.Date carries a month of 0 into last December
	return Period{Start: first, End: first.AddDate(0, 1, 0), Label: first.Format("January 2006")}
}

func year(y int, loc *time.Location) Period {
	first := time.Date(y, 1, 1, 0, 0, 0, 0, loc)
	return Period{Start: first, End: first.AddDate(1, 0, 0), Label: strconv.Itoa(y)}
}

// dayName is a day as a person says it: "7 December 2026".
func dayName(t time.Time) string { return t.Format("2 January 2006") }

// WeekName names a week by its first day: "week of 7 December 2026".
func WeekName(first time.Time) string { return "week of " + dayName(first) }

// Groupings Group knows.
const (
	ByYear  = "year"
	ByMonth = "month"
	ByWeek  = "week"
	ByDay   = "day"
)

// Group names the year, month, week or day t falls in, in t's zone: a key that sorts in time order
// ("2026-12-07") and a name for people ("week of 7 December 2026").
func Group(t time.Time, by string, cal Calendar) (key, name string, err error) {
	switch by {
	case ByYear:
		return t.Format("2006"), t.Format("2006"), nil
	case ByMonth:
		return t.Format("2006-01"), t.Format("January 2006"), nil
	case ByWeek:
		first := WeekOf(t, cal)
		return first.Format("2006-01-02"), WeekName(first), nil
	case ByDay:
		return t.Format("2006-01-02"), t.Format("Monday 2 January 2006"), nil
	}
	return "", "", fmt.Errorf("%q is not a way to group by time: use year, month, week or day", by)
}

// dayNames are the ways a day may be written: "mon" or "monday", in any letter case.
var dayNames = map[string]time.Weekday{
	"sun": time.Sunday, "mon": time.Monday, "tue": time.Tuesday, "wed": time.Wednesday,
	"thu": time.Thursday, "fri": time.Friday, "sat": time.Saturday,
	"sunday": time.Sunday, "monday": time.Monday, "tuesday": time.Tuesday, "wednesday": time.Wednesday,
	"thursday": time.Thursday, "friday": time.Friday, "saturday": time.Saturday,
}

// ParseWeekday reads a day of the week: "sunday", "Mon".
func ParseWeekday(text string) (time.Weekday, error) {
	d, ok := dayNames[strings.ToLower(strings.TrimSpace(text))]
	if !ok {
		return 0, fmt.Errorf("%q is not a day of the week: write sunday, monday ... saturday", strings.TrimSpace(text))
	}
	return d, nil
}

// ParseWorkDays reads the days someone works: a range ("mon-fri", "sun-thu", or "fri-mon" across the
// weekend), a list ("mon,wed,fri"), or both ("mon-wed,fri").
func ParseWorkDays(text string) (Days, error) {
	var on Days
	bad := fmt.Errorf("%q is not a set of work days: write a range like mon-fri, or a list like sun,mon,tue,wed,thu", strings.TrimSpace(text))
	if strings.TrimSpace(text) == "" {
		return on, bad
	}
	for part := range strings.SplitSeq(text, ",") {
		from, to, isRange := strings.Cut(part, "-")
		first, err := ParseWeekday(from)
		if err != nil {
			return on, bad
		}
		if !isRange {
			on[first] = true
			continue
		}
		last, err := ParseWeekday(to)
		if err != nil {
			return on, bad
		}
		for d := first; ; d = (d + 1) % 7 {
			on[d] = true
			if d == last {
				break
			}
		}
	}
	return on, nil
}

// sundayRegions and saturdayRegions are the regions whose weeks start on Sunday or Saturday, from the
// Unicode Common Locale Data Repository's first-day table. Every other region starts on Monday.
var (
	sundayRegions = strings.Fields(`AG AS BD BR BS BT BW BZ CA CN CO DM DO ET GT GU HK HN ID IL IN JM JP KE
		KH KR LA MH MM MO MT MX MZ NI NP PA PE PH PK PR PT PY SA SG SV TH TT TW UM US VE VI WS YE ZA ZW`)
	saturdayRegions = strings.Fields(`AE AF BH DJ DZ EG IQ IR JO KW LY OM QA SD SY`)
)

// RegionWeekStart is the day weeks start on in a locale's region: "en_US.UTF-8" gives Sunday,
// "en_GB" Monday. A locale with no region gives Monday.
func RegionWeekStart(locale string) time.Weekday {
	locale, _, _ = strings.Cut(locale, ".")
	locale, _, _ = strings.Cut(locale, "@")
	_, region, ok := strings.Cut(strings.ReplaceAll(locale, "-", "_"), "_")
	if !ok {
		return time.Monday
	}
	if i := strings.LastIndex(region, "_"); i >= 0 {
		region = region[i+1:] // zh_Hant_TW
	}
	region = strings.ToUpper(region)
	for _, r := range sundayRegions {
		if r == region {
			return time.Sunday
		}
	}
	for _, r := range saturdayRegions {
		if r == region {
			return time.Saturday
		}
	}
	return time.Monday
}
