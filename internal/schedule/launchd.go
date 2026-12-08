package schedule

import (
	"bytes"
	"encoding/xml"
	"strconv"
	"strings"
)

// plist writes a launchd property list, one element per line. Every string goes through xmlText, so a
// path with a space, an ampersand or a "<" comes out intact.
type plist struct {
	b     bytes.Buffer
	depth int
}

func xmlText(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s)) // a bytes.Buffer never fails to write
	return b.String()
}

func (p *plist) line(s string) {
	p.b.WriteString(strings.Repeat("\t", p.depth))
	p.b.WriteString(s)
	p.b.WriteByte('\n')
}

func (p *plist) open(tag string)  { p.line("<" + tag + ">"); p.depth++ }
func (p *plist) close(tag string) { p.depth--; p.line("</" + tag + ">") }
func (p *plist) key(k string)     { p.line("<key>" + xmlText(k) + "</key>") }
func (p *plist) str(s string)     { p.line("<string>" + xmlText(s) + "</string>") }
func (p *plist) num(n int)        { p.line("<integer>" + strconv.Itoa(n) + "</integer>") }

func (p *plist) flag(v bool) {
	if v {
		p.line("<true/>")
	} else {
		p.line("<false/>")
	}
}

// plistNote sits at the top of each plist. It must not contain two hyphens in a row: XML comments forbid it.
const plistNote = "<!-- Written by sully (schedule install). Change the schedule in sully's settings and run that again; edits here are overwritten. Quiet hours and days off are not in this file: sully checks them each time the brief job starts. -->"

func (j job) plistStart(label string, args []string) *plist {
	p := &plist{}
	p.line(`<?xml version="1.0" encoding="UTF-8"?>`)
	p.line(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">`)
	p.line(plistNote)
	p.line(`<plist version="1.0">`)
	p.open("dict")
	p.key("Label")
	p.str(label)
	p.key("ProgramArguments")
	p.open("array")
	for _, a := range args {
		p.str(a)
	}
	p.close("array")
	p.key("EnvironmentVariables")
	p.open("dict")
	for _, e := range j.env {
		p.key(e.name)
		p.str(e.value)
	}
	p.close("dict")
	return p
}

func (p *plist) finish(logPath string) string {
	// Background: work the person did not ask for just now, so it must not slow down what they are doing.
	p.key("ProcessType")
	p.str("Background")
	p.key("StandardOutPath")
	p.str(logPath)
	p.key("StandardErrorPath")
	p.str(logPath)
	p.close("dict")
	p.line("</plist>")
	return p.b.String()
}

// watchPlist is the watcher: started at sign-in, restarted after a crash (not after a clean exit, which
// means "I was told to stop"), at most once a minute so a crash loop stays gentle, with low-priority disk
// access.
func (j job) watchPlist() string {
	p := j.plistStart(WatchLabel, j.watchArgs())
	p.key("RunAtLoad")
	p.flag(true)
	p.key("KeepAlive")
	p.open("dict")
	p.key("SuccessfulExit")
	p.flag(false)
	p.close("dict")
	p.key("ThrottleInterval")
	p.num(60)
	p.key("LowPriorityIO")
	p.flag(true)
	return p.finish(j.watchLog())
}

// briefPlist is the brief job. Fixed times (StartCalendarInterval) are used wherever the interval allows,
// because launchd runs a missed calendar start once when the Mac wakes, and misses a plain StartInterval.
func (j job) briefPlist() string {
	p := j.plistStart(BriefLabel, j.briefArgs())
	c := j.cadence
	extra := j.extraStarts()
	switch {
	case c.daily && len(extra) == 0:
		p.key("StartCalendarInterval")
		p.calendar(c.at)
	case c.interval:
		p.key("StartInterval")
		p.num(int(c.every.Seconds()))
		if len(extra) > 0 {
			p.key("StartCalendarInterval")
			p.open("array")
			for _, s := range extra {
				p.rhythmCalendar(s)
			}
			p.close("array")
		}
	default:
		p.key("StartCalendarInterval")
		p.open("array")
		if c.daily {
			p.calendar(c.at)
		}
		for _, s := range c.slots {
			p.calendar(s)
		}
		for _, s := range extra {
			p.rhythmCalendar(s)
		}
		p.close("array")
	}
	return p.finish(j.briefLog())
}

// embedPlist is the nightly job: started once a day at embed.at, at a low priority so that it does not
// slow down anything the person is doing if they are still up. A Mac that sleeps through that time
// starts it on waking; `sully embed --scheduled` then does nothing unless it is still the night.
func (j job) embedPlist() string {
	p := j.plistStart(EmbedLabel, j.embedArgs())
	p.key("StartCalendarInterval")
	p.calendar(j.embedAt)
	p.key("LowPriorityIO")
	p.flag(true)
	p.key("Nice")
	p.num(10)
	return p.finish(j.embedLog())
}

// archivePlist is the archive pass: started at archive.at every night, on one weekday, or on one day
// of each month. A Mac asleep at that time starts it on waking, as launchd does for any calendar start.
func (j job) archivePlist() string {
	p := j.plistStart(ArchiveLabel, j.archiveArgs())
	w := j.archive
	p.key("StartCalendarInterval")
	p.open("dict")
	if w.day > 0 {
		p.key("Day")
		p.num(w.day)
	}
	if w.weekday >= 0 {
		p.key("Weekday")
		p.num(w.weekday)
	}
	p.key("Hour")
	p.num(w.at.hour)
	p.key("Minute")
	p.num(w.at.minute)
	p.close("dict")
	p.key("LowPriorityIO")
	p.flag(true)
	return p.finish(j.archiveLog())
}

// extraStarts are the rhythms' starts that the main brief's own starts do not already cover: a daily
// brief at 06:00 already starts the job at 06:00 on every day of the week, month and year.
func (j job) extraStarts() []rhythmStart {
	var out []rhythmStart
	for _, s := range j.rhythms {
		if j.cadence.daily && s.at == j.cadence.at {
			continue
		}
		out = append(out, s)
	}
	return out
}

// rhythmCalendar writes one StartCalendarInterval entry for a rhythm's start.
func (p *plist) rhythmCalendar(s rhythmStart) {
	p.open("dict")
	if s.month > 0 {
		p.key("Month")
		p.num(s.month)
	}
	if s.day > 0 {
		p.key("Day")
		p.num(s.day)
	}
	if s.weekday >= 0 {
		p.key("Weekday")
		p.num(s.weekday)
	}
	p.key("Hour")
	p.num(s.at.hour)
	p.key("Minute")
	p.num(s.at.minute)
	p.close("dict")
}

// calendar writes one StartCalendarInterval entry. A key that is left out means "every": no Hour key
// starts the job at that minute of every hour.
func (p *plist) calendar(c clock) {
	p.open("dict")
	if c.hour != everyHour {
		p.key("Hour")
		p.num(c.hour)
	}
	p.key("Minute")
	p.num(c.minute)
	p.close("dict")
}
