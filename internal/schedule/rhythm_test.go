package schedule

import (
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/config"
)

// every rhythm on: weekly on Saturday at 07:30, monthly and yearly at the brief's own time.
func allRhythms() config.Rhythms {
	return config.Rhythms{
		Weekly:  config.Weekly{Enabled: true, Day: "sat", At: "07:30"},
		Monthly: config.Monthly{Enabled: true, At: "08:00"},
		Yearly:  config.Yearly{Enabled: true},
	}
}

// With no rhythm on, the unit files are exactly what they were before rhythms existed.
func TestRhythmsOffChangeNothing(t *testing.T) {
	for _, tg := range []target{mac, linux} {
		before := fileMap(t, tg, both())
		p := both()
		p.Rhythms, p.BriefAt = config.Rhythms{Weekly: config.Weekly{Day: "mon"}}, "06:00"
		after := fileMap(t, tg, p)
		for name, want := range before {
			if after[name] != want {
				t.Errorf("%s changed with every rhythm off:\n%s\nwant:\n%s", name, after[name], want)
			}
		}
	}
}

func TestRhythmStartsInTheBriefJob(t *testing.T) {
	p := both()
	p.Rhythms, p.BriefAt = allRhythms(), "06:00"

	plist := fileMap(t, mac, p)[BriefLabel+".plist"]
	for _, want := range []string{
		// the daily brief at 06:00
		"<key>Hour</key>\n\t\t\t<integer>6</integer>\n\t\t\t<key>Minute</key>\n\t\t\t<integer>0</integer>",
		// weekly: Saturday (6) at 07:30
		"<key>Weekday</key>\n\t\t\t<integer>6</integer>\n\t\t\t<key>Hour</key>\n\t\t\t<integer>7</integer>\n\t\t\t<key>Minute</key>\n\t\t\t<integer>30</integer>",
		// monthly: the 1st at 08:00
		"<key>Day</key>\n\t\t\t<integer>1</integer>\n\t\t\t<key>Hour</key>\n\t\t\t<integer>8</integer>",
	} {
		if !strings.Contains(plist, want) {
			t.Errorf("brief plist is missing\n%s\nin\n%s", want, plist)
		}
	}
	// yearly runs at 06:00 like the daily brief, whose start already covers 1 January.
	if strings.Contains(plist, "<key>Month</key>") {
		t.Errorf("the yearly start duplicates the daily 06:00 start:\n%s", plist)
	}
	if n := strings.Count(plist, "<key>Minute</key>"); n != 3 {
		t.Errorf("%d starts, want 3 (daily, weekly, monthly):\n%s", n, plist)
	}

	timer := fileMap(t, linux, p)[BriefTimer]
	want := "OnCalendar=*-*-* 06:00:00\nPersistent=true\nOnCalendar=Sat *-*-* 07:30:00\nOnCalendar=*-*-01 08:00:00\n"
	if got := between(t, timer, "On", "\n[Install]"); got != want {
		t.Errorf("timer:\n%s\nwant:\n%s", got, want)
	}
}

// A brief every 4 hours: no start is skipped, and the yearly one gets Month and Day.
func TestRhythmStartsBesideAnInterval(t *testing.T) {
	p := both()
	p.Every = 7 * time.Hour // a plain interval: StartInterval in launchd, OnUnitActiveSec in systemd
	p.Rhythms, p.BriefAt = config.Rhythms{Yearly: config.Yearly{Enabled: true}}, "06:00"

	plist := fileMap(t, mac, p)[BriefLabel+".plist"]
	for _, want := range []string{
		"<key>StartInterval</key>\n\t<integer>25200</integer>",
		"<key>StartCalendarInterval</key>",
		"<key>Month</key>\n\t\t\t<integer>1</integer>\n\t\t\t<key>Day</key>\n\t\t\t<integer>1</integer>",
	} {
		if !strings.Contains(plist, want) {
			t.Errorf("brief plist is missing\n%s\nin\n%s", want, plist)
		}
	}
	timer := fileMap(t, linux, p)[BriefTimer]
	want := "OnActiveSec=25200s\nOnUnitActiveSec=25200s\nOnCalendar=*-01-01 06:00:00\nPersistent=true\n"
	if got := between(t, timer, "On", "\n[Install]"); got != want {
		t.Errorf("timer:\n%s\nwant:\n%s", got, want)
	}
}

func TestOnCalendarForEachRhythm(t *testing.T) {
	starts, err := rhythmStarts(allRhythms(), config.Brief{At: "06:00"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Sat *-*-* 07:30:00", "*-*-01 08:00:00", "*-01-01 06:00:00"}
	if len(starts) != len(want) {
		t.Fatalf("%d starts, want %d", len(starts), len(want))
	}
	analyze, _ := exec.LookPath("systemd-analyze")
	for i, s := range starts {
		if got := s.onCalendar(); got != want[i] {
			t.Errorf("%s: OnCalendar=%s, want %s", s.name, got, want[i])
		}
		if analyze != "" {
			if out, err := exec.Command(analyze, "calendar", s.onCalendar()).CombinedOutput(); err != nil {
				t.Errorf("systemd rejects %q: %s", s.onCalendar(), out)
			}
		}
	}
}
