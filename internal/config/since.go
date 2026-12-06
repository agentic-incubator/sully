package config

import (
	"fmt"
	"strings"
	"time"
)

// ParseSince reads a moment in the past the way a person types it after --since: a length of time
// counted back from now ("7d", "24h", "90m": anything ParseDuration reads, longer than nothing), a day
// ("2026-12-01": its first minute in zone), or a full timestamp ("2026-12-01T08:30:00Z"). With a nil
// zone a day starts in the zone of now.
//
// It is the one reading of "since" for what a person types on the command line. The tools a model
// calls read their dates with their own, wider grammar in package query ("yesterday", "3mo", "1 year",
// whole numbers only), which this one deliberately does not take.
func ParseSince(text string, now time.Time, zone *time.Location) (time.Time, error) {
	text = strings.TrimSpace(text)
	if zone == nil {
		zone = now.Location()
	}
	if day, err := time.ParseInLocation("2006-01-02", text, zone); err == nil {
		return day, nil
	}
	if moment, err := time.Parse(time.RFC3339, text); err == nil {
		return moment, nil
	}
	back, err := ParseDuration(text)
	if err != nil || back <= 0 {
		return time.Time{}, fmt.Errorf("%q is not a moment sully understands: write a length of time like 7d or 24h (that long ago), or a date like 2026-12-01", text)
	}
	return now.Add(-back.Std()), nil
}
