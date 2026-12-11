package config

import (
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/period"
)

func TestCalendarSettings(t *testing.T) {
	c, err := Parse([]byte("[calendar]\nweek_starts = \"sunday\"\nwork_days = \"sun-thu\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	cal := c.Calendar.Resolve(time.Monday)
	if cal.WeekStart != time.Sunday {
		t.Errorf("week starts on %s, want Sunday", cal.WeekStart)
	}
	want, _ := period.ParseWorkDays("sun-thu")
	if cal.WorkDays != want {
		t.Errorf("work days = %v, want %v", cal.WorkDays, want)
	}
}

// R-TIME-2: left out, the week follows the computer's region and the work days are Monday to Friday.
func TestCalendarDefaults(t *testing.T) {
	c := Default()
	if c.Calendar.WeekStarts != "" || c.Calendar.WorkDays != "mon-fri" {
		t.Errorf("default calendar = %+v", c.Calendar)
	}
	for _, region := range []time.Weekday{time.Sunday, time.Monday, time.Saturday} {
		cal := c.Calendar.Resolve(region)
		if cal.WeekStart != region {
			t.Errorf("with no week_starts the week should start on the region's day %s, got %s", region, cal.WeekStart)
		}
		if cal.WorkDays != period.MonToFri {
			t.Errorf("default work days = %v", cal.WorkDays)
		}
	}
}

func TestCalendarSetAndRefuse(t *testing.T) {
	c := Default()
	if err := c.Set("calendar.week_starts", "Saturday"); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.Get("calendar.week_starts"); got != "saturday" {
		t.Errorf("calendar.week_starts = %q", got)
	}
	if err := c.Set("calendar.work_days", "mon,wed,fri"); err != nil {
		t.Fatal(err)
	}
	for key, bad := range map[string]string{"calendar.week_starts": "someday", "calendar.work_days": "weekdays"} {
		err := c.Set(key, bad)
		if err == nil || !strings.Contains(err.Error(), key) {
			t.Errorf("Set(%s, %q) = %v, want a refusal naming the setting", key, bad, err)
		}
	}
	if c.Calendar.WeekStarts != "saturday" || c.Calendar.WorkDays != "mon,wed,fri" {
		t.Errorf("a refused value changed the settings: %+v", c.Calendar)
	}
	if err := c.Set("calendar.week_starts", ""); err != nil {
		t.Errorf("an empty week_starts goes back to the region's day, got %v", err)
	}
}
