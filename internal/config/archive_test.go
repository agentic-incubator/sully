package config

import (
	"strings"
	"testing"
	"time"
)

func TestArchiveIsOffByDefault(t *testing.T) {
	c := Default()
	if c.Archive.Scheduled() {
		t.Error("the archive pass must not run by itself unless the person turns it on")
	}
	if c.Archive.Every != ArchiveOnDemand || c.Archive.At != "02:30" || c.Archive.Day != "" || c.Archive.Batch != 50 {
		t.Errorf("defaults: %+v", c.Archive)
	}
	if got := c.Archive.Describe(); !strings.Contains(got, "sully archive") {
		t.Errorf("on-demand described as %q", got)
	}
	// An old settings file with no [archive] table gets the defaults.
	old, err := Parse([]byte("[file]\ndelay = \"1m\"\n"))
	if err != nil || old.Archive != c.Archive {
		t.Errorf("an old settings file: %+v %v", old.Archive, err)
	}
}

func TestArchiveSettingsParseAndRoundTrip(t *testing.T) {
	c, err := Parse([]byte("[archive]\nevery = \"weekly\"\nat = \"03:15\"\nday = \"fri\"\nbatch = 20\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !c.Archive.Scheduled() || c.Archive.Describe() != "every Friday at 03:15" {
		t.Errorf("weekly: %+v, %q", c.Archive, c.Archive.Describe())
	}
	data, err := Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Parse(data)
	if err != nil || again.Archive != c.Archive {
		t.Errorf("round trip: %+v %v\n%s", again.Archive, err, data)
	}
}

func TestArchiveCadences(t *testing.T) {
	cases := []struct {
		every, day string
		describe   string
		weekday    time.Weekday
		monthDay   int
	}{
		{ArchiveNightly, "", "every night at 02:30", 0, 0},
		{ArchiveWeekly, "", "every Monday at 02:30", time.Monday, 0},
		{ArchiveWeekly, "sun", "every Sunday at 02:30", time.Sunday, 0},
		{ArchiveWeekly, "wednesday", "every Wednesday at 02:30", time.Wednesday, 0},
		{ArchiveMonthly, "", "on day 1 of each month at 02:30", 0, 1},
		{ArchiveMonthly, "28", "on day 28 of each month at 02:30", 0, 28},
	}
	for _, tc := range cases {
		c := Default()
		if err := c.Set("archive.every", tc.every); err != nil {
			t.Fatal(err)
		}
		if err := c.Set("archive.day", tc.day); err != nil {
			t.Fatalf("%s %q: %v", tc.every, tc.day, err)
		}
		if got := c.Archive.Describe(); got != tc.describe {
			t.Errorf("%s %q described as %q, want %q", tc.every, tc.day, got, tc.describe)
		}
		if tc.every == ArchiveWeekly {
			if d, _ := c.Archive.Weekday(); d != tc.weekday {
				t.Errorf("%s %q: weekday %v", tc.every, tc.day, d)
			}
		}
		if tc.every == ArchiveMonthly {
			if d, _ := c.Archive.MonthDay(); d != tc.monthDay {
				t.Errorf("%s %q: day %d", tc.every, tc.day, d)
			}
		}
	}
}

func TestArchiveRejectsBadValues(t *testing.T) {
	bad := []struct {
		steps [][2]string
		want  string
	}{
		{[][2]string{{"archive.every", "hourly"}}, "archive.every must be one of on-demand, nightly, weekly, monthly"},
		{[][2]string{{"archive.at", "25:00"}}, "archive.at"},
		{[][2]string{{"archive.at", "late"}}, "archive.at"},
		{[][2]string{{"archive.day", "mon"}}, "only for a weekly or monthly pass"},
		{[][2]string{{"archive.every", "nightly"}, {"archive.day", "1"}}, "only for a weekly or monthly pass"},
		{[][2]string{{"archive.every", "weekly"}, {"archive.day", "15"}}, "a day of the week"},
		{[][2]string{{"archive.every", "monthly"}, {"archive.day", "31"}}, "from 1 to 28"},
		{[][2]string{{"archive.every", "monthly"}, {"archive.day", "0"}}, "from 1 to 28"},
		{[][2]string{{"archive.every", "monthly"}, {"archive.day", "tue"}}, "from 1 to 28"},
		{[][2]string{{"archive.batch", "0"}}, "archive.batch must be between 1 and 500"},
		{[][2]string{{"archive.batch", "501"}}, "archive.batch must be between 1 and 500"},
		{[][2]string{{"archive.batch", "lots"}}, "whole number"},
	}
	for _, b := range bad {
		c := Default()
		var err error
		for _, s := range b.steps {
			if err = c.Set(s[0], s[1]); err != nil {
				break
			}
		}
		if err == nil || !strings.Contains(err.Error(), b.want) {
			t.Errorf("%v: got %v, want an error containing %q", b.steps, err, b.want)
		}
		if err != nil && c.Archive.Every != Default().Archive.Every && len(b.steps) == 1 {
			t.Errorf("%v: a refused value changed the settings: %+v", b.steps, c.Archive)
		}
	}
	if _, err := Parse([]byte("[archive]\nevery = \"nightly\"\nday = \"mon\"\n")); err == nil {
		t.Error("a hand-written day for a nightly pass was accepted")
	}
	if _, err := Parse([]byte("[archive]\nwhen = \"nightly\"\n")); err == nil {
		t.Error("an unknown archive setting was accepted")
	}
}

// Changing the cadence one setting at a time never gets stuck on a day that only fit the old one.
func TestArchiveCadenceChangeOneKeyAtATime(t *testing.T) {
	c := Default()
	steps := [][2]string{
		{"archive.every", "weekly"}, {"archive.day", "tue"},
		{"archive.every", "monthly"}, // "tue" does not fit: back to the 1st
		{"archive.day", "15"},
		{"archive.every", "weekly"}, // "15" does not fit: back to Monday
		{"archive.day", "fri"},
		{"archive.every", "weekly"}, // the same cadence keeps the day
		{"archive.every", "nightly"},
		{"archive.every", "on-demand"},
	}
	want := []string{
		"every Monday at 02:30", "every Tuesday at 02:30",
		"on day 1 of each month at 02:30", "on day 15 of each month at 02:30",
		"every Monday at 02:30", "every Friday at 02:30", "every Friday at 02:30",
		"every night at 02:30", "only when you run `sully archive`",
	}
	for i, s := range steps {
		if err := c.Set(s[0], s[1]); err != nil {
			t.Fatalf("step %d %v: %v", i, s, err)
		}
		if got := c.Archive.Describe(); got != want[i] {
			t.Errorf("after %v: %q, want %q", s, got, want[i])
		}
	}
	if c.Archive.Day != "" || c.Archive.Scheduled() {
		t.Errorf("back to on-demand: %+v", c.Archive)
	}
	if got, _ := c.Get("archive.every"); got != ArchiveOnDemand {
		t.Errorf("archive.every = %q", got)
	}
}
