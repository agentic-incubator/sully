package schedule

import (
	"fmt"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/config"
)

// clock is a time of day. hour is -1 for "every hour".
type clock struct{ hour, minute int }

const everyHour = -1

// parseAt reads "06:00" (or "6:00"). Empty means 06:00. The reading is config.ParseClock's; the words of
// the error are this package's, because they name the setting.
func parseAt(s string) (clock, error) {
	if strings.TrimSpace(s) == "" {
		return clock{6, 0}, nil
	}
	hour, minute, err := config.ParseClock(s)
	if err != nil {
		return clock{}, fmt.Errorf("the brief time %q is not a time of day; write it like 06:00 or 18:30", s)
	}
	return clock{hour, minute}, nil
}

// parseEmbedAt reads the time the nightly job starts (embed.at). Empty means 02:00.
func parseEmbedAt(s string) (clock, error) {
	if strings.TrimSpace(s) == "" {
		return clock{2, 0}, nil
	}
	hour, minute, err := config.ParseClock(s)
	if err != nil {
		return clock{}, fmt.Errorf("the time the nightly job starts (embed.at) %q is not a time of day; write it like 02:00", s)
	}
	return clock{hour, minute}, nil
}

// cadence is when the brief job starts. Exactly one of the three shapes is used:
//
//   - daily: once a day at a time of day. Used for 24h and for anything longer (see the package comment:
//     `sully brief --scheduled` skips the days in between).
//   - slots: fixed times of day, for intervals that divide a day evenly (12h, 8h, 6h, 4h, 3h, 2h, 1h, 30m,
//     20m, 15m, 10m ...). Fixed times, unlike a plain interval, are caught up after the computer sleeps.
//   - interval: a plain "every N seconds", for everything else (7h, 50m, 25m ...). A run that falls
//     while the computer sleeps is missed; the next brief still covers the whole gap.
type cadence struct {
	every    time.Duration
	daily    bool
	at       clock   // for daily
	slots    []clock // for slots; all hours are everyHour, or none is
	interval bool
}

const day = 24 * time.Hour

func cadenceFor(every time.Duration, at clock) (cadence, error) {
	if every == 0 {
		every = day
	}
	if every < time.Minute {
		return cadence{}, fmt.Errorf("a brief every %s is too often; the shortest interval is 1m", every)
	}
	if every%time.Second != 0 {
		return cadence{}, fmt.Errorf("the brief interval %s must be in whole seconds", every)
	}
	c := cadence{every: every}
	if every >= day {
		c.daily, c.at = true, at
		return c, nil
	}
	minutes := int(every / time.Minute)
	if every%time.Minute != 0 || (24*60)%minutes != 0 {
		c.interval = true
		return c, nil
	}
	if 60%minutes == 0 { // the same minutes in every hour
		for m := 0; m < 60; m += minutes {
			c.slots = append(c.slots, clock{everyHour, m})
		}
		return c, nil
	}
	for m := 0; m < 24*60; m += minutes {
		c.slots = append(c.slots, clock{m / 60, m % 60})
	}
	return c, nil
}

// describe says the cadence in plain words, for the unit's description line.
func (c cadence) describe() string {
	switch {
	case c.daily && c.every == day:
		return fmt.Sprintf("every day at %02d:%02d", c.at.hour, c.at.minute)
	case c.daily:
		return fmt.Sprintf("every %s, checked each day at %02d:%02d", plain(c.every), c.at.hour, c.at.minute)
	default:
		return "every " + plain(c.every)
	}
}

// plain writes a duration the way a person says it: "4 hours", "30 minutes", "2 days".
func plain(d time.Duration) string { return config.Duration(d).Words() }

// archiveWhen is when the archive pass starts: at a time of day, every night, on one weekday, or on
// one day of each month.
type archiveWhen struct {
	at      clock
	weekday int // launchd's Weekday, 0 (Sunday) to 6; -1 when not weekly
	day     int // launchd's Day of the month, 1 to 28; 0 when not monthly
}

// archiveWhenOf reads the archive settings. config has checked them; the errors here only guard a
// Plan made by hand.
func archiveWhenOf(a config.Archive) (*archiveWhen, error) {
	hour, minute, err := a.Clock()
	if err != nil {
		return nil, fmt.Errorf("the time the archive pass starts (archive.at) %q is not a time of day; write it like 02:30", a.At)
	}
	w := &archiveWhen{at: clock{hour, minute}, weekday: -1}
	switch strings.ToLower(strings.TrimSpace(a.Every)) {
	case config.ArchiveNightly:
	case config.ArchiveWeekly:
		wd, err := a.Weekday()
		if err != nil {
			return nil, err
		}
		w.weekday = int(wd)
	case config.ArchiveMonthly:
		if w.day, err = a.MonthDay(); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("archive.every %q is not nightly, weekly or monthly", a.Every)
	}
	return w, nil
}
