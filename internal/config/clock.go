package config

import (
	"fmt"
	"strings"
	"time"
)

// ParseClock reads a time of day written as "06:00" (24-hour).
func ParseClock(s string) (hour, minute int, err error) {
	t, err := time.Parse("15:04", strings.TrimSpace(s))
	if err != nil {
		return 0, 0, fmt.Errorf("%q is not a time of day sully understands: write it like 06:00 or 17:30", s)
	}
	return t.Hour(), t.Minute(), nil
}

// Days says on which days of the week something runs. It is indexed by time.Weekday.
type Days [7]bool

// Has reports whether the day is included.
func (d Days) Has(day time.Weekday) bool { return day >= 0 && int(day) < len(d) && d[day] }

// Count returns how many days are included.
func (d Days) Count() int {
	n := 0
	for _, on := range d {
		if on {
			n++
		}
	}
	return n
}

var dayNames = map[string]time.Weekday{
	"sun": time.Sunday, "mon": time.Monday, "tue": time.Tuesday, "wed": time.Wednesday,
	"thu": time.Thursday, "fri": time.Friday, "sat": time.Saturday,
}

// ParseDays reads days of the week: a range ("mon-fri"), a list ("mon,wed,fri") or both
// ("mon-wed,sat"). A range may wrap around the weekend ("fri-mon"). "" and "daily" mean every day.
func ParseDays(s string) (Days, error) {
	var out Days
	text := strings.ToLower(strings.TrimSpace(s))
	if text == "" || text == "daily" {
		for i := range out {
			out[i] = true
		}
		return out, nil
	}
	bad := func() (Days, error) {
		return Days{}, fmt.Errorf("%q is not a set of days sully understands: write it like mon-fri, mon-sun or mon,wed,fri", s)
	}
	for _, part := range strings.Split(text, ",") {
		part = strings.TrimSpace(part)
		from, to, isRange := strings.Cut(part, "-")
		start, ok := parseDay(from)
		if !ok {
			return bad()
		}
		end := start
		if isRange {
			if end, ok = parseDay(to); !ok {
				return bad()
			}
		}
		for d := start; ; d = (d + 1) % 7 {
			out[d] = true
			if d == end {
				break
			}
		}
	}
	return out, nil
}

func parseDay(s string) (time.Weekday, bool) {
	s = strings.TrimSpace(s)
	if d, ok := dayNames[s]; ok {
		return d, true
	}
	for _, d := range dayNames { // "monday" is as good as "mon"
		if s == strings.ToLower(d.String()) {
			return d, true
		}
	}
	return 0, false
}

// Quiet is a stretch of the day in which scheduled briefs are skipped. The zero value is never quiet.
type Quiet struct {
	Set   bool
	Start int // minutes after midnight, included
	End   int // minutes after midnight, not included
}

// ParseQuiet reads quiet hours written as "22:00-06:00". "" means there are none. The stretch may run
// past midnight. The start is quiet; the end is not, so a 06:00 brief still runs after "22:00-06:00".
func ParseQuiet(s string) (Quiet, error) {
	text := strings.TrimSpace(s)
	if text == "" {
		return Quiet{}, nil
	}
	bad := func() (Quiet, error) {
		return Quiet{}, fmt.Errorf("%q is not a stretch of the day sully understands: write it like 22:00-06:00, or leave it empty for no quiet hours", s)
	}
	from, to, ok := strings.Cut(text, "-")
	if !ok {
		return bad()
	}
	sh, sm, err := ParseClock(from)
	if err != nil {
		return bad()
	}
	eh, em, err := ParseClock(to)
	if err != nil {
		return bad()
	}
	q := Quiet{Set: true, Start: sh*60 + sm, End: eh*60 + em}
	if q.Start == q.End {
		return bad()
	}
	return q, nil
}

// Contains reports whether the time of day of t (in t's own time zone) falls in the quiet stretch.
func (q Quiet) Contains(t time.Time) bool {
	if !q.Set {
		return false
	}
	m := t.Hour()*60 + t.Minute()
	if q.Start < q.End {
		return m >= q.Start && m < q.End
	}
	return m >= q.Start || m < q.End
}
