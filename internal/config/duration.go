package config

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// Duration is a length of time written the way people write it in the settings file: "0", "90s", "1m",
// "4h", "7d" or "2w". Units can be combined ("1h30m"). It is never negative.
type Duration time.Duration

const (
	day  = 24 * time.Hour
	week = 7 * day
)

var durationUnits = map[string]time.Duration{
	"s": time.Second,
	"m": time.Minute,
	"h": time.Hour,
	"d": day,
	"w": week,
}

// ParseDuration reads a length of time such as "90s", "15m", "4h", "7d" or "2w". "0" means none.
func ParseDuration(s string) (Duration, error) {
	bad := func() (Duration, error) {
		return 0, fmt.Errorf("%q is not a length of time sully understands: write a number and a unit, like 90s, 15m, 4h, 7d or 2w (0 means no wait)", s)
	}
	rest := strings.ToLower(strings.TrimSpace(s))
	if rest == "" {
		return bad()
	}
	if strings.Trim(rest, "0") == "" {
		return 0, nil
	}
	var total float64
	for rest != "" {
		i := 0
		for i < len(rest) && (rest[i] >= '0' && rest[i] <= '9' || rest[i] == '.') {
			i++
		}
		if i == 0 {
			return bad()
		}
		n, err := strconv.ParseFloat(rest[:i], 64)
		if err != nil {
			return bad()
		}
		rest = rest[i:]
		j := 0
		for j < len(rest) && rest[j] >= 'a' && rest[j] <= 'z' {
			j++
		}
		unit, ok := durationUnits[rest[:j]]
		if !ok {
			return bad()
		}
		rest = rest[j:]
		total += n * float64(unit)
	}
	if total > math.MaxInt64/2 {
		return bad()
	}
	return Duration(math.Round(total)), nil
}

// Std returns the duration as a time.Duration.
func (d Duration) Std() time.Duration { return time.Duration(d) }

// String writes the duration with the largest unit that fits evenly: "0", "90s", "15m", "4h", "7d".
// One day stays "24h", the way the settings file usually has it. Weeks are written as days.
func (d Duration) String() string {
	t := time.Duration(d)
	switch {
	case t == 0:
		return "0"
	case t < 0:
		return t.String()
	case t >= 2*day && t%day == 0:
		return strconv.FormatInt(int64(t/day), 10) + "d"
	case t%time.Hour == 0:
		return strconv.FormatInt(int64(t/time.Hour), 10) + "h"
	case t%time.Minute == 0:
		return strconv.FormatInt(int64(t/time.Minute), 10) + "m"
	case t%time.Second == 0:
		return strconv.FormatInt(int64(t/time.Second), 10) + "s"
	}
	return t.String()
}

// Words writes the duration the way a person says it, in the largest unit that fits evenly: "1 day",
// "36 hours", "30 minutes", "90 seconds". A part of a second is rounded to the nearest whole one.
// It is the one place sully turns a length of time into words; String is for the settings file.
func (d Duration) Words() string {
	t := time.Duration(d)
	unit, n := "second", int64(t.Round(time.Second)/time.Second)
	switch {
	case t >= day && t%day == 0:
		unit, n = "day", int64(t/day)
	case t >= time.Hour && t%time.Hour == 0:
		unit, n = "hour", int64(t/time.Hour)
	case t >= time.Minute && t%time.Minute == 0:
		unit, n = "minute", int64(t/time.Minute)
	}
	if n == 1 {
		return "1 " + unit
	}
	return strconv.FormatInt(n, 10) + " " + unit + "s"
}

// UnmarshalText reads the duration from the settings file. An unquoted 0 works too.
func (d *Duration) UnmarshalText(b []byte) error {
	v, err := ParseDuration(string(b))
	if err != nil {
		return err
	}
	*d = v
	return nil
}

// MarshalText writes the duration to the settings file.
func (d Duration) MarshalText() ([]byte, error) { return []byte(d.String()), nil }
