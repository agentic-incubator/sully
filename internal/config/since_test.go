package config

import (
	"testing"
	"time"
)

func TestParseSince(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	zone := time.FixedZone("made-up", -5*3600)
	for text, want := range map[string]time.Time{
		"7d":                   now.Add(-7 * 24 * time.Hour),
		"24h":                  now.Add(-24 * time.Hour),
		" 90m ":                now.Add(-90 * time.Minute),
		"1h30m":                now.Add(-90 * time.Minute),
		"2w":                   now.Add(-14 * 24 * time.Hour),
		"2026-12-01":           time.Date(2026, 12, 1, 0, 0, 0, 0, zone),
		"2026-12-01T08:30:00Z": time.Date(2026, 12, 1, 8, 30, 0, 0, time.UTC),
	} {
		got, err := ParseSince(text, now, zone)
		if err != nil || !got.Equal(want) {
			t.Errorf("ParseSince(%q) = %v, %v; want %v", text, got, err, want)
		}
	}
	for _, text := range []string{"", "0", "yesterday", "2026-13-01", "-3h", "12/01/2026", "3mo"} {
		if got, err := ParseSince(text, now, zone); err == nil {
			t.Errorf("ParseSince(%q) = %v, want an error", text, got)
		}
	}
	// With no zone given, a day starts in the zone of now.
	local := now.In(zone)
	if got, err := ParseSince("2026-12-01", local, nil); err != nil || !got.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, zone)) {
		t.Errorf("ParseSince with no zone = %v, %v", got, err)
	}
}
