package config

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// The names of the brief's extra rhythms, beside the main one that [brief] sets.
const (
	RhythmWeekly  = "weekly"
	RhythmMonthly = "monthly"
	RhythmYearly  = "yearly"
)

// AllRhythms lists the extra rhythms in the order a scheduled run looks at them.
var AllRhythms = []string{RhythmWeekly, RhythmMonthly, RhythmYearly}

// Rhythms are the briefs written beside the main one, each on its own clock: a weekly brief, a monthly
// brief that covers the calendar month just ended, and a yearly review of the year just ended. Each is
// off until the person turns it on. They share the main brief's recipe, length and places to go.
type Rhythms struct {
	Weekly  Weekly  `toml:"weekly"`
	Monthly Monthly `toml:"monthly"`
	Yearly  Yearly  `toml:"yearly"`
}

// Weekly is the weekly brief: on one day of the week, it covers the mail since the last weekly brief.
type Weekly struct {
	Enabled bool   `toml:"enabled"`
	Day     string `toml:"day"` // mon to sun; mon when empty
	At      string `toml:"at"`  // the time of day; brief.at when empty
}

// Monthly is the monthly brief: on the 1st, it covers the calendar month just ended. Month, when set,
// asks for the brief of that one past month as well, once.
type Monthly struct {
	Enabled bool   `toml:"enabled"`
	Month   string `toml:"month,omitempty"` // "2026-11"
	At      string `toml:"at"`
}

// Yearly is the yearly review: on 1 January, the review of the year just ended, after reading the
// receipts of that year not read yet. Year, when set, asks for the review of that one past year as
// well, once.
type Yearly struct {
	Enabled bool   `toml:"enabled"`
	Year    int    `toml:"year,omitempty"`
	At      string `toml:"at"`
}

// Any reports whether at least one extra rhythm is on.
func (r Rhythms) Any() bool { return r.Weekly.Enabled || r.Monthly.Enabled || r.Yearly.Enabled }

// On reports whether the named rhythm is on.
func (r Rhythms) On(name string) bool {
	switch name {
	case RhythmWeekly:
		return r.Weekly.Enabled
	case RhythmMonthly:
		return r.Monthly.Enabled
	case RhythmYearly:
		return r.Yearly.Enabled
	}
	return false
}

// Clock is the time of day the named rhythm runs: its own `at`, or brief.at when that is empty.
func (r Rhythms) Clock(name string, b Brief) (hour, minute int, err error) {
	at := ""
	switch name {
	case RhythmWeekly:
		at = r.Weekly.At
	case RhythmMonthly:
		at = r.Monthly.At
	case RhythmYearly:
		at = r.Yearly.At
	}
	if strings.TrimSpace(at) == "" {
		at = b.At
	}
	if strings.TrimSpace(at) == "" {
		return 6, 0, nil
	}
	return ParseClock(at)
}

// Weekday is the day of the week the weekly brief is written.
func (w Weekly) Weekday() (time.Weekday, error) {
	d := strings.ToLower(strings.TrimSpace(w.Day))
	if d == "" {
		return time.Monday, nil
	}
	day, ok := parseDay(d)
	if !ok {
		return 0, fmt.Errorf("rhythms.weekly.day must be a day of the week (mon, tue ... sun), got %q", w.Day)
	}
	return day, nil
}

// ParseMonth reads a month written as a 4-digit year and a 2-digit month, "2026-11". It returns the
// first day of that month in loc.
func ParseMonth(s string, loc *time.Location) (time.Time, error) {
	t, err := time.ParseInLocation("2006-01", strings.TrimSpace(s), loc)
	if err != nil || len(strings.TrimSpace(s)) != len("2006-01") {
		return time.Time{}, fmt.Errorf("%q is not a month sully understands: write a 4-digit year and a 2-digit month, like 2026-11", s)
	}
	return t, nil
}

func (r Rhythms) validate(b Brief) error {
	if _, err := r.Weekly.Weekday(); err != nil {
		return err
	}
	for _, name := range AllRhythms {
		if _, _, err := r.Clock(name, b); err != nil {
			return fmt.Errorf("rhythms.%s.at: %w", name, err)
		}
	}
	if m := strings.TrimSpace(r.Monthly.Month); m != "" {
		if _, err := ParseMonth(m, time.UTC); err != nil {
			return fmt.Errorf("rhythms.monthly.month: %w", err)
		}
	}
	if y := r.Yearly.Year; y != 0 && (y < 1970 || y > 9999) {
		return fmt.Errorf("rhythms.yearly.year must be a 4-digit year, like 2025, got %d", y)
	}
	if r.Weekly.Enabled && b.Every.Std() == 7*24*time.Hour {
		return fmt.Errorf("rhythms.weekly can't be on while brief.every is 7d: the main brief is already weekly, so both would write the same brief. Turn one off")
	}
	return nil
}

// Describe says when the named rhythm runs, in plain words.
func (r Rhythms) Describe(name string, b Brief) string {
	hour, minute, err := r.Clock(name, b)
	if err != nil {
		return "never (its time needs a fix)"
	}
	at := fmt.Sprintf("%02d:%02d", hour, minute)
	switch name {
	case RhythmWeekly:
		day, err := r.Weekly.Weekday()
		if err != nil {
			return "never (its day needs a fix)"
		}
		return "every " + day.String() + " at " + at + ", for the week before"
	case RhythmMonthly:
		return "on the 1st of each month at " + at + ", for the month just ended"
	case RhythmYearly:
		return "on 1 January at " + at + ", for the year just ended"
	}
	return ""
}

// yearKey is rhythms.yearly.year: a 4-digit year, or empty for none.
func yearKey(key string, field func(c *Config) *int) setting {
	return setting{key,
		func(c *Config) string {
			if *field(c) == 0 {
				return ""
			}
			return strconv.Itoa(*field(c))
		},
		func(c *Config, v string) error {
			v = strings.TrimSpace(v)
			if v == "" {
				*field(c) = 0
				return nil
			}
			n, err := strconv.Atoi(v)
			if err != nil || len(v) != 4 {
				return fmt.Errorf("must be a 4-digit year, like 2025, or empty, got %q", v)
			}
			*field(c) = n
			return nil
		},
	}
}
