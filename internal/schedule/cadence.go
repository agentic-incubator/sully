package schedule

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// clock is a time of day. hour is -1 for "every hour".
type clock struct{ hour, minute int }

const everyHour = -1

// parseAt reads "06:00" (or "6:00"). Empty means 06:00.
func parseAt(s string) (clock, error) {
	if strings.TrimSpace(s) == "" {
		return clock{6, 0}, nil
	}
	bad := fmt.Errorf("the brief time %q is not a time of day; write it like 06:00 or 18:30", s)
	h, m, ok := strings.Cut(strings.TrimSpace(s), ":")
	if !ok || len(m) != 2 || len(h) == 0 || len(h) > 2 {
		return clock{}, bad
	}
	hour, err1 := strconv.Atoi(h)
	minute, err2 := strconv.Atoi(m)
	if err1 != nil || err2 != nil || hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return clock{}, bad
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
func plain(d time.Duration) string {
	unit := func(n time.Duration, name string) string {
		if n == 1 {
			return "1 " + name
		}
		return strconv.FormatInt(int64(n), 10) + " " + name + "s"
	}
	switch {
	case d%day == 0:
		return unit(d/day, "day")
	case d%time.Hour == 0:
		return unit(d/time.Hour, "hour")
	case d%time.Minute == 0:
		return unit(d/time.Minute, "minute")
	default:
		return unit(d/time.Second, "second")
	}
}
