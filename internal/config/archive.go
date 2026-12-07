package config

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// How often the archive pass runs by itself (archive.every). ArchiveOnDemand, the default, means
// never by itself: only when the person runs `sully archive`.
const (
	ArchiveOnDemand = "on-demand"
	ArchiveNightly  = "nightly"
	ArchiveWeekly   = "weekly"
	ArchiveMonthly  = "monthly"
)

// AllArchiveEvery lists the values of archive.every.
var AllArchiveEvery = []string{ArchiveOnDemand, ArchiveNightly, ArchiveWeekly, ArchiveMonthly}

// Archive is the archive pass: on Gmail accounts in Apple Mail, it takes the mail sully filed (which
// Mail can only label) out of the Inbox, one message at a time, through Mail's own Archive command.
// It is off unless the person runs `sully archive` or picks a schedule here.
type Archive struct {
	Every string `toml:"every"` // on-demand, nightly, weekly or monthly
	At    string `toml:"at"`    // the time of day on this computer, "02:30"
	// Day is the day the pass runs: mon to sun for weekly (mon when empty), 1 to 28 for monthly (1 when
	// empty). It is empty for on-demand and nightly.
	Day   string `toml:"day"`
	Batch int    `toml:"batch"` // the most messages one run archives
}

// archiveMaxBatch caps archive.batch: each message takes Mail several seconds, and the person may be
// at the computer while it runs.
const archiveMaxBatch = 500

// Scheduled reports whether the pass runs by itself.
func (a Archive) Scheduled() bool { return a.every() != ArchiveOnDemand }

func (a Archive) every() string {
	e := strings.ToLower(strings.TrimSpace(a.Every))
	if e == "" {
		return ArchiveOnDemand
	}
	return e
}

// Clock returns the time of day the pass runs.
func (a Archive) Clock() (hour, minute int, err error) {
	return ParseClock(a.At)
}

// Weekday returns the day of the week a weekly pass runs on.
func (a Archive) Weekday() (time.Weekday, error) {
	d := strings.ToLower(strings.TrimSpace(a.Day))
	if d == "" {
		return time.Monday, nil
	}
	day, ok := parseDay(d)
	if !ok {
		return 0, fmt.Errorf("archive.day must be a day of the week for a weekly pass (mon, tue ... sun), got %q", a.Day)
	}
	return day, nil
}

// MonthDay returns the day of the month a monthly pass runs on: 1 to 28, so that every month has it.
func (a Archive) MonthDay() (int, error) {
	d := strings.TrimSpace(a.Day)
	if d == "" {
		return 1, nil
	}
	n, err := strconv.Atoi(d)
	if err != nil || n < 1 || n > 28 {
		return 0, fmt.Errorf("archive.day must be a day of the month from 1 to 28 for a monthly pass (29 to 31 are missing from some months), got %q", a.Day)
	}
	return n, nil
}

// Describe says when the pass runs, in plain words.
func (a Archive) Describe() string {
	at := strings.TrimSpace(a.At)
	switch a.every() {
	case ArchiveNightly:
		return "every night at " + at
	case ArchiveWeekly:
		if day, err := a.Weekday(); err == nil {
			return "every " + day.String() + " at " + at
		}
	case ArchiveMonthly:
		if day, err := a.MonthDay(); err == nil {
			return "on day " + strconv.Itoa(day) + " of each month at " + at
		}
	}
	return "only when you run `sully archive`"
}

func (a Archive) validate() error {
	switch a.every() {
	case ArchiveOnDemand, ArchiveNightly, ArchiveWeekly, ArchiveMonthly:
	default:
		return fmt.Errorf("archive.every must be one of %s, got %q", strings.Join(AllArchiveEvery, ", "), a.Every)
	}
	if _, _, err := a.Clock(); err != nil {
		return fmt.Errorf("archive.at: %w", err)
	}
	switch a.every() {
	case ArchiveWeekly:
		if _, err := a.Weekday(); err != nil {
			return err
		}
	case ArchiveMonthly:
		if _, err := a.MonthDay(); err != nil {
			return err
		}
	default:
		if strings.TrimSpace(a.Day) != "" {
			return fmt.Errorf("archive.day is only for a weekly or monthly pass, but archive.every is %s: leave archive.day empty", a.every())
		}
	}
	if a.Batch < 1 || a.Batch > archiveMaxBatch {
		return fmt.Errorf("archive.batch must be between 1 and %d, got %d (50 is the usual value)", archiveMaxBatch, a.Batch)
	}
	return nil
}

// dayFits reports whether archive.day can stay as it is under a new archive.every.
func (a Archive) dayFits() bool {
	if strings.TrimSpace(a.Day) == "" {
		return true
	}
	switch a.every() {
	case ArchiveWeekly:
		_, err := a.Weekday()
		return err == nil
	case ArchiveMonthly:
		_, err := a.MonthDay()
		return err == nil
	}
	return false
}
