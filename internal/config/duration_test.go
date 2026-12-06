package config

import (
	"testing"
	"time"
)

func TestParseDuration(t *testing.T) {
	cases := []struct {
		in   string
		want time.Duration
		text string // how it is written back
	}{
		{"0", 0, "0"},
		{"0s", 0, "0"},
		{"90s", 90 * time.Second, "90s"},
		{"1m", time.Minute, "1m"},
		{"15m", 15 * time.Minute, "15m"},
		{"4h", 4 * time.Hour, "4h"},
		{"24h", 24 * time.Hour, "24h"},
		{"1d", 24 * time.Hour, "24h"},
		{"7d", 7 * 24 * time.Hour, "7d"},
		{"2w", 14 * 24 * time.Hour, "14d"},
		{"1h30m", 90 * time.Minute, "90m"},
		{"1.5h", 90 * time.Minute, "90m"},
		{" 7D ", 7 * 24 * time.Hour, "7d"},
		{"36h", 36 * time.Hour, "36h"},
	}
	for _, tc := range cases {
		got, err := ParseDuration(tc.in)
		if err != nil {
			t.Errorf("ParseDuration(%q): %v", tc.in, err)
			continue
		}
		if got.Std() != tc.want {
			t.Errorf("ParseDuration(%q) = %v, want %v", tc.in, got.Std(), tc.want)
		}
		if got.String() != tc.text {
			t.Errorf("ParseDuration(%q).String() = %q, want %q", tc.in, got.String(), tc.text)
		}
		again, err := ParseDuration(got.String())
		if err != nil || again != got {
			t.Errorf("%q does not read back as itself: %v, %v", got.String(), again, err)
		}
		text, err := got.MarshalText()
		if err != nil || string(text) != tc.text {
			t.Errorf("MarshalText(%q) = %q, %v", tc.in, text, err)
		}
	}
	for _, bad := range []string{"", " ", "soon", "5", "-1m", "1x", "m", "1h-30m", "1 hour", "1..5h", "99999999999999w"} {
		if d, err := ParseDuration(bad); err == nil {
			t.Errorf("ParseDuration(%q) = %v, want an error", bad, d)
		}
	}
}

func TestDurationUnmarshalText(t *testing.T) {
	var d Duration
	if err := d.UnmarshalText([]byte("7d")); err != nil || d.Std() != 7*24*time.Hour {
		t.Errorf("UnmarshalText = %v, %v", d, err)
	}
	if err := d.UnmarshalText([]byte("whenever")); err == nil {
		t.Error("a bad duration must be refused")
	}
	if d.Std() != 7*24*time.Hour {
		t.Error("a refused value must not change the duration")
	}
}

func TestParseClock(t *testing.T) {
	good := []struct {
		in   string
		h, m int
	}{{"06:00", 6, 0}, {"17:30", 17, 30}, {"00:00", 0, 0}, {"23:59", 23, 59}, {" 06:00 ", 6, 0}}
	for _, tc := range good {
		h, m, err := ParseClock(tc.in)
		if err != nil || h != tc.h || m != tc.m {
			t.Errorf("ParseClock(%q) = %d:%d, %v", tc.in, h, m, err)
		}
	}
	for _, bad := range []string{"", "6am", "24:00", "06:60", "0600", "06:00:00"} {
		if _, _, err := ParseClock(bad); err == nil {
			t.Errorf("ParseClock(%q) should fail", bad)
		}
	}
}

func TestParseDays(t *testing.T) {
	const (
		sun = 1 << iota
		mon
		tue
		wed
		thu
		fri
		sat
	)
	cases := []struct {
		in   string
		want int
	}{
		{"mon-sun", sun | mon | tue | wed | thu | fri | sat},
		{"mon-fri", mon | tue | wed | thu | fri},
		{"mon,wed,fri", mon | wed | fri},
		{"sat-sun", sat | sun},
		{"fri-mon", fri | sat | sun | mon},
		{"mon-wed, sat", mon | tue | wed | sat},
		{"Monday-Friday", mon | tue | wed | thu | fri},
		{"tue", tue},
		{"", sun | mon | tue | wed | thu | fri | sat},
		{"daily", sun | mon | tue | wed | thu | fri | sat},
	}
	for _, tc := range cases {
		got, err := ParseDays(tc.in)
		if err != nil {
			t.Errorf("ParseDays(%q): %v", tc.in, err)
			continue
		}
		mask := 0
		for day := time.Sunday; day <= time.Saturday; day++ {
			if got.Has(day) {
				mask |= 1 << int(day)
			}
		}
		if mask != tc.want {
			t.Errorf("ParseDays(%q) = %07b, want %07b", tc.in, mask, tc.want)
		}
	}
	for _, bad := range []string{"weekdays", "mon-", "-fri", "mon--fri", "mon;fri", "funday", "mon,,fri"} {
		if _, err := ParseDays(bad); err == nil {
			t.Errorf("ParseDays(%q) should fail", bad)
		}
	}
	if (Days{}).Has(time.Weekday(9)) {
		t.Error("a day outside the week is never included")
	}
}

func TestParseQuiet(t *testing.T) {
	at := func(clock string) time.Time {
		tm, err := time.Parse("15:04", clock)
		if err != nil {
			t.Fatal(err)
		}
		return tm
	}
	cases := []struct {
		in       string
		quiet    []string
		notQuiet []string
	}{
		{"22:00-06:00", []string{"22:00", "23:59", "00:00", "05:59"}, []string{"06:00", "12:00", "21:59"}},
		{"13:00-14:30", []string{"13:00", "14:29"}, []string{"12:59", "14:30", "00:00"}},
		{"", nil, []string{"00:00", "03:00", "23:00"}},
	}
	for _, tc := range cases {
		q, err := ParseQuiet(tc.in)
		if err != nil {
			t.Errorf("ParseQuiet(%q): %v", tc.in, err)
			continue
		}
		for _, c := range tc.quiet {
			if !q.Contains(at(c)) {
				t.Errorf("%s should be quiet in %q", c, tc.in)
			}
		}
		for _, c := range tc.notQuiet {
			if q.Contains(at(c)) {
				t.Errorf("%s should not be quiet in %q", c, tc.in)
			}
		}
	}
	for _, bad := range []string{"night", "22:00", "22:00-", "22:00-25:00", "06:00-06:00", "22-06"} {
		if _, err := ParseQuiet(bad); err == nil {
			t.Errorf("ParseQuiet(%q) should fail", bad)
		}
	}
}

func TestValidateFolders(t *testing.T) {
	for _, good := range []string{"{yyyy}/{mm}", "{yyyy}/{mm} {Mon}", "{yyyy}/{Month}", "Filed/{yyyy}/{mm}", "{yyyy}-{mm}"} {
		if err := ValidateFolders(good); err != nil {
			t.Errorf("ValidateFolders(%q): %v", good, err)
		}
	}
	for _, bad := range []string{"", "  ", "{mm}", "{yyyy}", "{yyyy}/{dd}", "{yyyy}/{mm", "/{yyyy}/{mm}", "{yyyy}/{mm}/", "{YYYY}/{MM}", "{yyyy}/ /{mm}"} {
		if err := ValidateFolders(bad); err == nil {
			t.Errorf("ValidateFolders(%q) should fail", bad)
		}
	}
}

func TestDurationWords(t *testing.T) {
	for d, want := range map[time.Duration]string{
		0:                       "0 seconds",
		time.Second:             "1 second",
		15 * time.Second:        "15 seconds",
		90 * time.Second:        "90 seconds",
		1500 * time.Millisecond: "2 seconds",
		time.Minute:             "1 minute",
		30 * time.Minute:        "30 minutes",
		time.Hour:               "1 hour",
		36 * time.Hour:          "36 hours",
		24 * time.Hour:          "1 day",
		14 * 24 * time.Hour:     "14 days",
	} {
		if got := Duration(d).Words(); got != want {
			t.Errorf("Duration(%v).Words() = %q, want %q", d, got, want)
		}
	}
}
