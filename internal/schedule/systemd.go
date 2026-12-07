package schedule

import (
	"fmt"
	"strings"
)

// unitNote sits at the top of each systemd unit.
const unitNote = "# Written by `sully schedule install`. Change the schedule in sully's settings and run that again;\n" +
	"# edits here are overwritten. Quiet hours and days off are not in this file: sully checks them each\n" +
	"# time the brief job starts.\n"

// systemdSafe reports whether an argument can stand in an ExecStart line without quotes.
func systemdSafe(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		ok := r == '_' || r == '-' || r == '.' || r == '/' || r == ':' || r == '=' || r == ',' || r == '+' || r == '@' ||
			(r >= '0' && r <= '9') || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z')
		if !ok {
			return false
		}
	}
	return true
}

// quoteExec writes a command line for ExecStart. systemd splits it on spaces, reads "%" as the start of
// a specifier and "$" as the start of a variable, so those are doubled, and anything else unusual goes
// inside double quotes with backslashes and quotes escaped. The first word, the program, is the one
// place where systemd does not look for variables, so its "$" stays single.
//
// UNVERIFIED: written from the systemd.service manual, not run on a Linux computer. In particular the
// single "$" in the program path (a path with "$" in it is very rare) has not been tried.
func quoteExec(args []string) string {
	out := make([]string, len(args))
	for i, a := range args {
		if systemdSafe(a) {
			out[i] = a
			continue
		}
		a = strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`).Replace(a)
		if i > 0 {
			a = strings.ReplaceAll(a, `$`, `$$`)
		}
		out[i] = `"` + a + `"`
	}
	return strings.Join(out, " ")
}

// quoteEnv writes one Environment= assignment. "$" is not special there; "%" still is.
func quoteEnv(e envVar) string {
	v := e.name + "=" + e.value
	if systemdSafe(v) {
		return v
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`).Replace(v) + `"`
}

// logLines send stdout and stderr to a file. The path runs to the end of the line, so spaces are fine;
// only "%" needs doubling. Needs systemd 240 or newer (2018).
//
// UNVERIFIED: a log path with spaces after "append:" has not been tried on a real systemd.
func logLines(path string) string {
	path = strings.ReplaceAll(path, "%", "%%")
	return "StandardOutput=append:" + path + "\nStandardError=append:" + path + "\n"
}

func (j job) envLines() string {
	var b strings.Builder
	for _, e := range j.env {
		b.WriteString("Environment=" + quoteEnv(e) + "\n")
	}
	return b.String()
}

// watchUnit is the watcher: started at sign-in, restarted a minute after a crash, left alone after a
// clean exit.
func (j job) watchUnit() string {
	return unitNote + `
[Unit]
Description=sully: watch for new mail, index it and file it into month folders

[Service]
ExecStart=` + quoteExec(j.watchArgs()) + "\n" + j.envLines() + `Restart=on-failure
RestartSec=60
` + logLines(j.watchLog()) + `
[Install]
WantedBy=default.target
`
}

// briefUnit writes one brief and exits. The timer starts it.
func (j job) briefUnit() string {
	return unitNote + `
[Unit]
Description=sully: write the mail brief

[Service]
Type=oneshot
ExecStart=` + quoteExec(j.briefArgs()) + "\n" + j.envLines() + logLines(j.briefLog())
}

// timerUnit starts the brief. Calendar times are used wherever the interval allows: with
// Persistent=true systemd runs a start that was missed while the computer was off or asleep. Persistent
// has no effect on a plain interval, so odd intervals (7h, 50m) are not caught up.
func (j job) timerUnit() string {
	return unitNote + `
[Unit]
Description=sully: start the mail brief ` + j.cadence.describe() + `

[Timer]
` + j.cadence.timerLines() + j.rhythmTimerLines() + `
[Install]
WantedBy=timers.target
`
}

// embedUnit runs one night of preparing mail for search by meaning, at a low priority, and exits.
func (j job) embedUnit() string {
	return unitNote + `
[Unit]
Description=sully: prepare mail for search by meaning, at night

[Service]
Type=oneshot
ExecStart=` + quoteExec(j.embedArgs()) + "\n" + j.envLines() + `Nice=10
IOSchedulingClass=idle
` + logLines(j.embedLog())
}

// embedTimerUnit starts the nightly job at embed.at. A start missed while the computer was off runs at
// the next boot; `sully embed --scheduled` then does nothing unless it is still the night.
func (j job) embedTimerUnit() string {
	at := fmt.Sprintf("%02d:%02d", j.embedAt.hour, j.embedAt.minute)
	return unitNote + `
[Unit]
Description=sully: start preparing mail for search by meaning every day at ` + at + `

[Timer]
OnCalendar=*-*-* ` + at + `:00
Persistent=true

[Install]
WantedBy=timers.target
`
}

// rhythmTimerLines adds the rhythms' starts to the brief's timer. Persistent=true, which the calendar
// lines need to catch up after sleep, is added here only for an interval, whose lines have none.
func (j job) rhythmTimerLines() string {
	extra := j.extraStarts()
	if len(extra) == 0 {
		return ""
	}
	var b strings.Builder
	for _, s := range extra {
		b.WriteString("OnCalendar=" + s.onCalendar() + "\n")
	}
	if j.cadence.interval {
		b.WriteString("Persistent=true\n")
	}
	return b.String()
}

func (c cadence) timerLines() string {
	switch {
	case c.daily:
		return fmt.Sprintf("OnCalendar=*-*-* %02d:%02d:00\nPersistent=true\n", c.at.hour, c.at.minute)
	case c.interval:
		// OnActiveSec starts the first run one interval after the timer is switched on (at sign-in);
		// OnUnitActiveSec repeats it. Without the first line the timer would never fire.
		// UNVERIFIED: this pair is from the systemd.timer manual and has not been run on Linux.
		secs := int(c.every.Seconds())
		return fmt.Sprintf("OnActiveSec=%ds\nOnUnitActiveSec=%ds\n", secs, secs)
	}
	return c.calendarLines() + "Persistent=true\n"
}

// calendarLines writes the slots as OnCalendar lines, using only plain lists ("00,04,08") and "*".
// Slots that share a minute share a line.
//
// UNVERIFIED: the expressions follow the systemd.time manual but were written on a Mac, which has no
// systemd. TestSystemdAcceptsTheCalendarLines asks `systemd-analyze calendar` on any computer that has
// it, so the Linux legs of CI are the first real check.
func (c cadence) calendarLines() string {
	if c.slots[0].hour == everyHour {
		minutes := make([]string, len(c.slots))
		for i, s := range c.slots {
			minutes[i] = fmt.Sprintf("%02d", s.minute)
		}
		return "OnCalendar=*-*-* *:" + strings.Join(minutes, ",") + ":00\n"
	}
	var order []int
	hours := map[int][]string{}
	for _, s := range c.slots {
		if _, seen := hours[s.minute]; !seen {
			order = append(order, s.minute)
		}
		hours[s.minute] = append(hours[s.minute], fmt.Sprintf("%02d", s.hour))
	}
	var b strings.Builder
	for _, m := range order {
		fmt.Fprintf(&b, "OnCalendar=*-*-* %s:%02d:00\n", strings.Join(hours[m], ","), m)
	}
	return b.String()
}
