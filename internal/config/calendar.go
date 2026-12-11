package config

import (
	"fmt"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/period"
)

// Calendar is how the person counts weeks, for periods such as "this week" and "work week" and for
// grouping mail by week.
type Calendar struct {
	WeekStarts string `toml:"week_starts"` // any day of the week; "" = the day the computer's region uses
	WorkDays   string `toml:"work_days"`   // a range such as "mon-fri", or a list such as "sun,mon,tue,wed,thu"
}

func (c Calendar) validate() error {
	if strings.TrimSpace(c.WeekStarts) != "" {
		if _, err := period.ParseWeekday(c.WeekStarts); err != nil {
			return fmt.Errorf("calendar.week_starts: %w", err)
		}
	}
	if _, err := period.ParseWorkDays(c.WorkDays); err != nil {
		return fmt.Errorf("calendar.work_days: %w", err)
	}
	return nil
}

// Resolve turns the settings into the calendar periods are counted with. region is the day weeks start
// on where the computer is set, used when week_starts is left out. Settings that passed Validate always
// resolve; anything else falls back to the default for that part.
func (c Calendar) Resolve(region time.Weekday) period.Calendar {
	cal := period.Calendar{WeekStart: region, WorkDays: period.MonToFri}
	if d, err := period.ParseWeekday(c.WeekStarts); err == nil {
		cal.WeekStart = d
	}
	if days, err := period.ParseWorkDays(c.WorkDays); err == nil {
		cal.WorkDays = days
	}
	return cal
}
