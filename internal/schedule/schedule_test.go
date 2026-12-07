package schedule

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Two made-up computers. Every test names the flavour it wants, so the launchd and systemd code are both
// tested on macOS and on Linux.
var (
	mac   = target{goos: "darwin", home: "/Users/dana", uid: 501}
	linux = target{goos: "linux", home: "/home/dana", uid: 1000}
)

func both() Plan {
	return Plan{Sully: "/opt/homebrew/bin/sully", Watch: true, Brief: true}
}

// all three jobs, the nightly one at its usual time.
func all3() Plan {
	p := both()
	p.Embed, p.EmbedAt = true, "02:00"
	return p
}

func fileMap(t *testing.T, tg target, p Plan) map[string]string {
	t.Helper()
	files, err := p.files(tg)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]string{}
	for _, f := range files {
		if f.Mode != 0o644 {
			t.Errorf("%s has mode %o, want 644", f.Path, f.Mode)
		}
		m[filepath.Base(f.Path)] = f.Content
	}
	return m
}

const wantWatchPlist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<!-- Written by sully (schedule install). Change the schedule in sully's settings and run that again; edits here are overwritten. Quiet hours and days off are not in this file: sully checks them each time the brief job starts. -->
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>io.github.agentic-incubator.sully.watch</string>
	<key>ProgramArguments</key>
	<array>
		<string>/opt/homebrew/bin/sully</string>
		<string>watch</string>
	</array>
	<key>EnvironmentVariables</key>
	<dict>
		<key>PATH</key>
		<string>/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin</string>
	</dict>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<dict>
		<key>SuccessfulExit</key>
		<false/>
	</dict>
	<key>ThrottleInterval</key>
	<integer>60</integer>
	<key>LowPriorityIO</key>
	<true/>
	<key>ProcessType</key>
	<string>Background</string>
	<key>StandardOutPath</key>
	<string>/Users/dana/Library/Logs/sully/watch.log</string>
	<key>StandardErrorPath</key>
	<string>/Users/dana/Library/Logs/sully/watch.log</string>
</dict>
</plist>
`

const wantBriefPlist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<!-- Written by sully (schedule install). Change the schedule in sully's settings and run that again; edits here are overwritten. Quiet hours and days off are not in this file: sully checks them each time the brief job starts. -->
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>io.github.agentic-incubator.sully.brief</string>
	<key>ProgramArguments</key>
	<array>
		<string>/opt/homebrew/bin/sully</string>
		<string>brief</string>
		<string>--scheduled</string>
	</array>
	<key>EnvironmentVariables</key>
	<dict>
		<key>PATH</key>
		<string>/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin</string>
	</dict>
	<key>StartCalendarInterval</key>
	<dict>
		<key>Hour</key>
		<integer>6</integer>
		<key>Minute</key>
		<integer>0</integer>
	</dict>
	<key>ProcessType</key>
	<string>Background</string>
	<key>StandardOutPath</key>
	<string>/Users/dana/Library/Logs/sully/brief.log</string>
	<key>StandardErrorPath</key>
	<string>/Users/dana/Library/Logs/sully/brief.log</string>
</dict>
</plist>
`

const wantNote = "# Written by `sully schedule install`. Change the schedule in sully's settings and run that again;\n" +
	"# edits here are overwritten. Quiet hours and days off are not in this file: sully checks them each\n" +
	"# time the brief job starts.\n"

const wantWatchUnit = wantNote + `
[Unit]
Description=sully: watch for new mail, index it and file it into month folders

[Service]
ExecStart=/opt/homebrew/bin/sully watch
Environment=PATH=/opt/homebrew/bin:/home/dana/.local/bin:/usr/local/bin:/usr/bin:/bin
Restart=on-failure
RestartSec=60
StandardOutput=append:/home/dana/.local/state/sully/watch.log
StandardError=append:/home/dana/.local/state/sully/watch.log

[Install]
WantedBy=default.target
`

const wantBriefUnit = wantNote + `
[Unit]
Description=sully: write the mail brief

[Service]
Type=oneshot
ExecStart=/opt/homebrew/bin/sully brief --scheduled
Environment=PATH=/opt/homebrew/bin:/home/dana/.local/bin:/usr/local/bin:/usr/bin:/bin
StandardOutput=append:/home/dana/.local/state/sully/brief.log
StandardError=append:/home/dana/.local/state/sully/brief.log
`

const wantTimerUnit = wantNote + `
[Unit]
Description=sully: start the mail brief every day at 06:00

[Timer]
OnCalendar=*-*-* 06:00:00
Persistent=true

[Install]
WantedBy=timers.target
`

func TestDefaultUnitsExact(t *testing.T) {
	m := fileMap(t, mac, both())
	check := func(name, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s is not what was expected.\n--- got\n%s\n--- want\n%s", name, got, want)
		}
	}
	if len(m) != 2 {
		t.Fatalf("macOS writes %d files, want 2", len(m))
	}
	check("watch plist", m[WatchLabel+".plist"], wantWatchPlist)
	check("brief plist", m[BriefLabel+".plist"], wantBriefPlist)

	l := fileMap(t, linux, both())
	if len(l) != 3 {
		t.Fatalf("Linux writes %d files, want 3", len(l))
	}
	check("watch unit", l[WatchService], wantWatchUnit)
	check("brief unit", l[BriefService], wantBriefUnit)
	check("timer unit", l[BriefTimer], wantTimerUnit)
}

func TestWhereFilesGo(t *testing.T) {
	paths := func(tg target) []string {
		files, err := both().files(tg)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, f := range files {
			out = append(out, f.Path)
		}
		return out
	}
	want := []string{
		"/Users/dana/Library/LaunchAgents/io.github.agentic-incubator.sully.watch.plist",
		"/Users/dana/Library/LaunchAgents/io.github.agentic-incubator.sully.brief.plist",
	}
	if got := paths(mac); !reflect.DeepEqual(got, want) {
		t.Errorf("macOS paths = %v, want %v", got, want)
	}
	want = []string{
		"/home/dana/.config/systemd/user/sully-watch.service",
		"/home/dana/.config/systemd/user/sully-brief.service",
		"/home/dana/.config/systemd/user/sully-brief.timer",
	}
	if got := paths(linux); !reflect.DeepEqual(got, want) {
		t.Errorf("Linux paths = %v, want %v", got, want)
	}
	xdg := linux
	xdg.configHome, xdg.stateHome = "/data/config", "/data/state"
	if got := paths(xdg)[0]; got != "/data/config/systemd/user/sully-watch.service" {
		t.Errorf("XDG_CONFIG_HOME ignored: %s", got)
	}
	if got := fileMap(t, xdg, both())[WatchService]; !strings.Contains(got, "StandardOutput=append:/data/state/sully/watch.log\n") {
		t.Errorf("XDG_STATE_HOME ignored:\n%s", got)
	}
}

// between returns the part of s from the first line containing from up to (not including) the line
// containing to.
func between(t *testing.T, s, from, to string) string {
	t.Helper()
	i := strings.Index(s, from)
	if i < 0 {
		t.Fatalf("%q not found in:\n%s", from, s)
	}
	j := strings.Index(s[i:], to)
	if j < 0 {
		t.Fatalf("%q not found after %q in:\n%s", to, from, s)
	}
	return s[i : i+j]
}

func TestCadenceTable(t *testing.T) {
	dict := func(hour, minute int) string {
		s := "\t<dict>\n"
		if hour >= 0 {
			s += fmt.Sprintf("\t\t<key>Hour</key>\n\t\t<integer>%d</integer>\n", hour)
		}
		return s + fmt.Sprintf("\t\t<key>Minute</key>\n\t\t<integer>%d</integer>\n\t</dict>\n", minute)
	}
	list := func(dicts ...string) string {
		s := "\t<key>StartCalendarInterval</key>\n\t<array>\n"
		for _, d := range dicts {
			s += strings.ReplaceAll(d, "\t<", "\t\t<")
		}
		return s + "\t</array>\n"
	}
	cases := []struct {
		name    string
		every   time.Duration
		at      string
		launchd string // the schedule keys of the brief plist
		timer   string // the [Timer] section
		desc    string
	}{
		{"default is daily at 06:00", 0, "", "\t<key>StartCalendarInterval</key>\n" + dict(6, 0),
			"OnCalendar=*-*-* 06:00:00\nPersistent=true\n", "every day at 06:00"},
		{"daily at 18:30", 24 * time.Hour, "18:30", "\t<key>StartCalendarInterval</key>\n" + dict(18, 30),
			"OnCalendar=*-*-* 18:30:00\nPersistent=true\n", "every day at 18:30"},
		{"weekly still starts daily; sully skips the days between", 7 * 24 * time.Hour, "7:05", "\t<key>StartCalendarInterval</key>\n" + dict(7, 5),
			"OnCalendar=*-*-* 07:05:00\nPersistent=true\n", "every 7 days, checked each day at 07:05"},
		{"36h is daily too", 36 * time.Hour, "06:00", "\t<key>StartCalendarInterval</key>\n" + dict(6, 0),
			"OnCalendar=*-*-* 06:00:00\nPersistent=true\n", "every 36 hours, checked each day at 06:00"},
		{"12h", 12 * time.Hour, "", list(dict(0, 0), dict(12, 0)),
			"OnCalendar=*-*-* 00,12:00:00\nPersistent=true\n", "every 12 hours"},
		{"4h ignores at", 4 * time.Hour, "09:15", list(dict(0, 0), dict(4, 0), dict(8, 0), dict(12, 0), dict(16, 0), dict(20, 0)),
			"OnCalendar=*-*-* 00,04,08,12,16,20:00:00\nPersistent=true\n", "every 4 hours"},
		{"1h", time.Hour, "", list(dict(-1, 0)),
			"OnCalendar=*-*-* *:00:00\nPersistent=true\n", "every 1 hour"},
		{"30m", 30 * time.Minute, "", list(dict(-1, 0), dict(-1, 30)),
			"OnCalendar=*-*-* *:00,30:00\nPersistent=true\n", "every 30 minutes"},
		{"20m", 20 * time.Minute, "", list(dict(-1, 0), dict(-1, 20), dict(-1, 40)),
			"OnCalendar=*-*-* *:00,20,40:00\nPersistent=true\n", "every 20 minutes"},
		{"10m", 10 * time.Minute, "", list(dict(-1, 0), dict(-1, 10), dict(-1, 20), dict(-1, 30), dict(-1, 40), dict(-1, 50)),
			"OnCalendar=*-*-* *:00,10,20,30,40,50:00\nPersistent=true\n", "every 10 minutes"},
		{"8h", 8 * time.Hour, "", list(dict(0, 0), dict(8, 0), dict(16, 0)),
			"OnCalendar=*-*-* 00,08,16:00:00\nPersistent=true\n", "every 8 hours"},
		{"7h does not divide a day: plain interval", 7 * time.Hour, "", "\t<key>StartInterval</key>\n\t<integer>25200</integer>\n",
			"OnActiveSec=25200s\nOnUnitActiveSec=25200s\n", "every 7 hours"},
		{"50m: plain interval", 50 * time.Minute, "", "\t<key>StartInterval</key>\n\t<integer>3000</integer>\n",
			"OnActiveSec=3000s\nOnUnitActiveSec=3000s\n", "every 50 minutes"},
		{"90s: plain interval", 90 * time.Second, "", "\t<key>StartInterval</key>\n\t<integer>90</integer>\n",
			"OnActiveSec=90s\nOnUnitActiveSec=90s\n", "every 90 seconds"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := both()
			p.Every, p.At = c.every, c.at
			plist := fileMap(t, mac, p)[BriefLabel+".plist"]
			if got := between(t, plist, "\t<key>Start", "\t<key>ProcessType"); got != c.launchd {
				t.Errorf("launchd schedule:\n%s\nwant:\n%s", got, c.launchd)
			}
			timer := fileMap(t, linux, p)[BriefTimer]
			if got := between(t, timer, "On", "\n[Install]"); got != c.timer {
				t.Errorf("timer:\n%s\nwant:\n%s", got, c.timer)
			}
			if want := "Description=sully: start the mail brief " + c.desc + "\n"; !strings.Contains(timer, want) {
				t.Errorf("timer description missing %q:\n%s", want, timer)
			}
		})
	}
}

func TestNinetyMinutesGroupsHoursByMinute(t *testing.T) {
	p := both()
	p.Every = 90 * time.Minute
	timer := fileMap(t, linux, p)[BriefTimer]
	want := "OnCalendar=*-*-* 00,03,06,09,12,15,18,21:00:00\nOnCalendar=*-*-* 01,04,07,10,13,16,19,22:30:00\nPersistent=true\n"
	if got := between(t, timer, "On", "\n[Install]"); got != want {
		t.Errorf("timer:\n%s\nwant:\n%s", got, want)
	}
	plist := fileMap(t, mac, p)[BriefLabel+".plist"]
	if n := strings.Count(plist, "<key>Minute</key>"); n != 16 {
		t.Errorf("90m gives %d start times a day, want 16", n)
	}
	if !strings.Contains(plist, "<key>Hour</key>\n\t\t\t<integer>22</integer>\n\t\t\t<key>Minute</key>\n\t\t\t<integer>30</integer>") {
		t.Errorf("22:30 is missing:\n%s", plist)
	}
}

func TestOnlyTheJobsAskedFor(t *testing.T) {
	p := both()
	p.Brief = false
	if m := fileMap(t, mac, p); len(m) != 1 || m[WatchLabel+".plist"] == "" {
		t.Errorf("watch only on macOS wrote %v", keys(m))
	}
	if m := fileMap(t, linux, p); len(m) != 1 || m[WatchService] == "" {
		t.Errorf("watch only on Linux wrote %v", keys(m))
	}
	p = both()
	p.Watch = false
	if m := fileMap(t, linux, p); len(m) != 2 || m[BriefService] == "" || m[BriefTimer] == "" {
		t.Errorf("brief only on Linux wrote %v", keys(m))
	}
}

func keys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestRefusesBadPlans(t *testing.T) {
	cases := []struct {
		name string
		edit func(*Plan)
		want string
	}{
		{"nothing chosen", func(p *Plan) { p.Watch, p.Brief = false, false }, "nothing to schedule"},
		{"no binary", func(p *Plan) { p.Sully = "" }, "full path"},
		{"relative binary", func(p *Plan) { p.Sully = "bin/sully" }, "full path"},
		{"newline in binary", func(p *Plan) { p.Sully = "/opt/sully\nExecStart=/bin/false" }, "line break"},
		{"relative log folder", func(p *Plan) { p.LogDir = "logs" }, "log folder"},
		{"bad time", func(p *Plan) { p.At = "6am" }, "time of day"},
		{"hour 24", func(p *Plan) { p.At = "24:00" }, "time of day"},
		{"too often", func(p *Plan) { p.Every = 10 * time.Second }, "too often"},
		{"negative", func(p *Plan) { p.Every = -time.Hour }, "too often"},
		{"fractions of a second", func(p *Plan) { p.Every = 90*time.Second + time.Millisecond }, "whole seconds"},
		{"bad env name", func(p *Plan) { p.Env = map[string]string{"SULLY CONFIG": "x"} }, "environment variable name"},
		{"env name starting with a digit", func(p *Plan) { p.Env = map[string]string{"1X": "x"} }, "environment variable name"},
		{"newline in env value", func(p *Plan) { p.Env = map[string]string{"SULLY_CONFIG": "a\nb"} }, "line break"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for _, tg := range []target{mac, linux} {
				p := both()
				c.edit(&p)
				_, err := p.files(tg)
				if err == nil || !strings.Contains(err.Error(), c.want) {
					t.Errorf("%s: error = %v, want one mentioning %q", tg.goos, err, c.want)
				}
			}
		})
	}
}

// TestOnlyWatchAndBrief guards the rules: a scheduled job runs `sully watch` or `sully brief --scheduled`
// and nothing else. No job may ever send, reply or delete.
func TestOnlyWatchAndBrief(t *testing.T) {
	j, err := both().resolve(mac)
	if err != nil {
		t.Fatal(err)
	}
	if got := j.watchArgs(); !reflect.DeepEqual(got, []string{"/opt/homebrew/bin/sully", "watch"}) {
		t.Errorf("watch runs %v", got)
	}
	if got := j.briefArgs(); !reflect.DeepEqual(got, []string{"/opt/homebrew/bin/sully", "brief", "--scheduled"}) {
		t.Errorf("brief runs %v", got)
	}
}

func TestCommands(t *testing.T) {
	got := both().commands(mac)
	want := [][]string{
		{"launchctl", "bootout", "gui/501/io.github.agentic-incubator.sully.archive"},
		{"launchctl", "bootout", "gui/501/io.github.agentic-incubator.sully.embed"},
		{"launchctl", "bootout", "gui/501/io.github.agentic-incubator.sully.brief"},
		{"launchctl", "bootout", "gui/501/io.github.agentic-incubator.sully.watch"},
		{"launchctl", "bootstrap", "gui/501", "/Users/dana/Library/LaunchAgents/io.github.agentic-incubator.sully.watch.plist"},
		{"launchctl", "bootstrap", "gui/501", "/Users/dana/Library/LaunchAgents/io.github.agentic-incubator.sully.brief.plist"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("macOS commands:\n%v\nwant:\n%v", got, want)
	}
	got = all3().commands(mac)
	want = append(want, []string{"launchctl", "bootstrap", "gui/501", "/Users/dana/Library/LaunchAgents/io.github.agentic-incubator.sully.embed.plist"})
	if !reflect.DeepEqual(got, want) {
		t.Errorf("macOS commands with the nightly job:\n%v\nwant:\n%v", got, want)
	}
	got = both().commands(linux)
	want = [][]string{
		{"systemctl", "--user", "disable", "--now", "sully-embed.timer"},
		{"systemctl", "--user", "stop", "sully-embed.service"},
		{"systemctl", "--user", "disable", "--now", "sully-brief.timer"},
		{"systemctl", "--user", "disable", "--now", "sully-watch.service"},
		{"systemctl", "--user", "daemon-reload"},
		{"systemctl", "--user", "enable", "--now", "sully-watch.service"},
		{"systemctl", "--user", "enable", "--now", "sully-brief.timer"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Linux commands:\n%v\nwant:\n%v", got, want)
	}
	if got := all3().commands(linux); !reflect.DeepEqual(got, append(want, []string{"systemctl", "--user", "enable", "--now", "sully-embed.timer"})) {
		t.Errorf("Linux commands with the nightly job: %v", got)
	}
	watchOnly := Plan{Sully: "/usr/bin/sully", Watch: true}
	if got := watchOnly.commands(linux); len(got) != 6 || got[5][4] != "sully-watch.service" {
		t.Errorf("watch-only Linux commands: %v", got)
	}
	wantStop := [][]string{
		{"systemctl", "--user", "disable", "--now", "sully-embed.timer"},
		{"systemctl", "--user", "stop", "sully-embed.service"},
		{"systemctl", "--user", "disable", "--now", "sully-brief.timer"},
		{"systemctl", "--user", "disable", "--now", "sully-watch.service"},
		{"systemctl", "--user", "daemon-reload"},
	}
	if got := argvs(linux.uninstallSteps()); !reflect.DeepEqual(got, wantStop) {
		t.Errorf("Linux uninstall commands: %v", got)
	}
	if got := argvs(mac.uninstallSteps()); len(got) != 4 || got[0][1] != "bootout" || got[1][1] != "bootout" || got[2][1] != "bootout" || got[3][1] != "bootout" {
		t.Errorf("macOS uninstall commands: %v", got)
	}
}

// recorder stands in for launchctl and systemctl. It never starts a real command.
type recorder struct {
	calls [][]string
	reply func(argv []string) ([]byte, error)
}

func (r *recorder) install(t *testing.T) {
	t.Helper()
	oldRun, oldPause := run, pause
	run = func(_ context.Context, name string, args ...string) ([]byte, error) {
		argv := append([]string{name}, args...)
		r.calls = append(r.calls, argv)
		if r.reply != nil {
			return r.reply(argv)
		}
		return nil, nil
	}
	pause = func(time.Duration) {}
	t.Cleanup(func() { run, pause = oldRun, oldPause })
}

func tempTarget(t *testing.T, goos string) target {
	t.Helper()
	return target{goos: goos, home: t.TempDir(), uid: 501}
}

func TestInstallWritesFilesThenLoads(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			tg := tempTarget(t, goos)
			rec := &recorder{reply: func(argv []string) ([]byte, error) {
				if argv[1] == "bootout" || argv[2] == "disable" {
					return []byte("No such process"), errors.New("exit status 3") // nothing was installed before
				}
				for _, a := range argv {
					if strings.HasPrefix(a, tg.home) {
						if _, err := os.Stat(a); err != nil {
							t.Errorf("%v ran before %s was written", argv, a)
						}
					}
				}
				return nil, nil
			}}
			rec.install(t)
			p := both()
			if err := p.install(context.Background(), tg); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(rec.calls, p.commands(tg)) {
				t.Errorf("ran:\n%v\nwant:\n%v", rec.calls, p.commands(tg))
			}
			files, _ := p.files(tg)
			for _, f := range files {
				got, err := os.ReadFile(f.Path)
				if err != nil || string(got) != f.Content {
					t.Errorf("%s: not written as planned (%v)", f.Path, err)
				}
			}
			if info, err := os.Stat(tg.logDir()); err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
				t.Errorf("log folder %s: %v", tg.logDir(), err)
			}
		})
	}
}

func TestInstallRemovesTheJobThePlanLeavesOut(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			tg := tempTarget(t, goos)
			(&recorder{}).install(t)
			if err := both().install(context.Background(), tg); err != nil {
				t.Fatal(err)
			}
			watchOnly := both()
			watchOnly.Brief = false
			if err := watchOnly.install(context.Background(), tg); err != nil {
				t.Fatal(err)
			}
			for _, p := range tg.briefPaths() {
				if exists(p) {
					t.Errorf("%s should be gone after a watch-only install", p)
				}
			}
			if !exists(tg.watchPath()) {
				t.Error("the watcher's file should still be there")
			}
		})
	}
}

func TestInstallRetriesBootstrap(t *testing.T) {
	tg := tempTarget(t, "darwin")
	fails := 2
	rec := &recorder{reply: func(argv []string) ([]byte, error) {
		if argv[1] == "bootstrap" && fails > 0 {
			fails--
			return []byte("Bootstrap failed: 5: Input/output error"), errors.New("exit status 5")
		}
		return nil, nil
	}}
	rec.install(t)
	p := Plan{Sully: "/usr/local/bin/sully", Watch: true}
	if err := p.install(context.Background(), tg); err != nil {
		t.Fatalf("two failed tries should be forgiven: %v", err)
	}
	if n := len(rec.calls); n != 7 { // 4 bootouts + 3 bootstraps
		t.Errorf("ran %d commands, want 7: %v", n, rec.calls)
	}
}

func TestInstallReportsAFailedLoadPlainly(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			tg := tempTarget(t, goos)
			rec := &recorder{reply: func(argv []string) ([]byte, error) {
				if argv[1] == "bootstrap" || argv[2] == "enable" {
					return []byte("Failed to connect to bus\n"), errors.New("exit status 1")
				}
				return nil, nil
			}}
			rec.install(t)
			err := both().install(context.Background(), tg)
			if err == nil {
				t.Fatal("want an error")
			}
			for _, want := range []string{"could not load the job", "Failed to connect to bus", "sully schedule install"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q should mention %q", err, want)
				}
			}
		})
	}
}

func TestInstallSaysWhenTheToolIsMissing(t *testing.T) {
	tg := tempTarget(t, "linux")
	rec := &recorder{reply: func([]string) ([]byte, error) {
		return nil, &exec.Error{Name: "systemctl", Err: exec.ErrNotFound}
	}}
	rec.install(t)
	err := both().install(context.Background(), tg)
	if err == nil || !strings.Contains(err.Error(), "systemctl was not found") {
		t.Fatalf("error = %v", err)
	}
	if exists(tg.watchPath()) {
		t.Error("no unit file should be written when systemd is missing")
	}
}

func TestUninstallIsFineWhenNothingIsInstalled(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			tg := tempTarget(t, goos)
			rec := &recorder{reply: func([]string) ([]byte, error) {
				return nil, &exec.Error{Name: "tool", Err: exec.ErrNotFound}
			}}
			rec.install(t)
			if err := tg.uninstall(context.Background()); err != nil {
				t.Fatalf("uninstall with nothing there: %v", err)
			}
			if !reflect.DeepEqual(rec.calls, argvs(tg.uninstallSteps())) {
				t.Errorf("ran %v", rec.calls)
			}
		})
	}
}

func TestUninstallRemovesEveryFile(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			tg := tempTarget(t, goos)
			(&recorder{}).install(t)
			if err := all3().install(context.Background(), tg); err != nil {
				t.Fatal(err)
			}
			if err := tg.uninstall(context.Background()); err != nil {
				t.Fatal(err)
			}
			left, _ := os.ReadDir(tg.unitDir())
			if len(left) != 0 {
				t.Errorf("%d unit files left behind", len(left))
			}
		})
	}
}

const launchctlRunning = `gui/501/io.github.agentic-incubator.sully.watch = {
	active count = 1
	path = /Users/dana/Library/LaunchAgents/io.github.agentic-incubator.sully.watch.plist
	type = LaunchAgent
	state = running

	program = /opt/homebrew/bin/sully
	arguments = {
		/opt/homebrew/bin/sully
		watch
	}

	default environment = {
		PATH => /usr/bin:/bin:/usr/sbin:/sbin
	}

	runs = 3
	pid = 4242
	last exit code = 78: EX_CONFIG

	event triggers = {
		state = not a job line
	}
}
`

const launchctlWaiting = `gui/501/io.github.agentic-incubator.sully.brief = {
	active count = 0
	state = not running
	runs = 0
	last exit code = (never exited)
}
`

func TestStatusLaunchd(t *testing.T) {
	tg := tempTarget(t, "darwin")
	rec := &recorder{reply: func(argv []string) ([]byte, error) {
		if strings.HasSuffix(argv[2], ".watch") {
			return []byte(launchctlRunning), nil
		}
		return []byte(launchctlWaiting), nil
	}}
	rec.install(t)
	if err := os.MkdirAll(tg.unitDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tg.watchPath(), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := tg.status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []JobStatus{
		{Job: "watch", Unit: WatchLabel, Path: tg.watchPath(), Installed: true, Loaded: true, Running: true, Exited: true, LastExit: 78},
		{Job: "brief", Unit: BriefLabel, Path: tg.briefPaths()[0], Loaded: true},
		{Job: "embed", Unit: EmbedLabel, Path: tg.embedPaths()[0], Loaded: true},
		{Job: "archive", Unit: ArchiveLabel, Path: tg.archivePath(), Loaded: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("status:\n%+v\nwant:\n%+v", got, want)
	}
	if want := []string{"launchctl", "print", "gui/501/" + WatchLabel}; !reflect.DeepEqual(rec.calls[0], want) {
		t.Errorf("asked %v, want %v", rec.calls[0], want)
	}
}

func TestStatusNothingInstalled(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			tg := tempTarget(t, goos)
			rec := &recorder{reply: func(argv []string) ([]byte, error) {
				if argv[0] == "launchctl" {
					return []byte("Could not find service"), errors.New("exit status 113")
				}
				return []byte("LoadState=not-found\nActiveState=inactive\nExecMainStatus=0\nExecMainExitTimestampMonotonic=0\n"), nil
			}}
			rec.install(t)
			got, err := tg.status(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			want := map[string]int{"darwin": 4, "linux": 3}[goos] // the archive pass is macOS only
			if len(got) != want {
				t.Fatalf("got %d jobs, want %d", len(got), want)
			}
			for _, s := range got {
				if s.Installed || s.Loaded || s.Running || s.Exited {
					t.Errorf("%s should be reported as absent: %+v", s.Job, s)
				}
			}
		})
	}
}

func TestStatusSystemd(t *testing.T) {
	tg := tempTarget(t, "linux")
	rec := &recorder{reply: func(argv []string) ([]byte, error) {
		switch argv[3] {
		case WatchService:
			if strings.Contains(argv[4], "UnitFileState") { // switched on, but it exited cleanly a while ago
				return []byte("LoadState=loaded\nUnitFileState=enabled\nActiveState=inactive\n"), nil
			}
			return []byte("ActiveState=inactive\nExecMainStatus=0\nExecMainExitTimestampMonotonic=5512\n"), nil
		case BriefTimer:
			return []byte("LoadState=loaded\nUnitFileState=enabled\nActiveState=active\n"), nil
		case EmbedTimer: // there, but switched off
			return []byte("LoadState=loaded\nUnitFileState=disabled\nActiveState=inactive\n"), nil
		case EmbedService:
			return []byte("ActiveState=inactive\nExecMainStatus=0\nExecMainExitTimestampMonotonic=0\n"), nil
		default: // the brief service: finished its last run with exit code 1
			return []byte("ActiveState=failed\nExecMainStatus=1\nExecMainExitTimestampMonotonic=991234\n"), nil
		}
	}}
	rec.install(t)
	got, err := tg.status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []JobStatus{
		{Job: "watch", Unit: WatchService, Path: tg.watchPath(), Loaded: true, Exited: true},
		{Job: "brief", Unit: BriefTimer, Path: tg.briefPaths()[1], Loaded: true, Exited: true, LastExit: 1},
		{Job: "embed", Unit: EmbedTimer, Path: tg.embedPaths()[1]},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("status:\n%+v\nwant:\n%+v", got, want)
	}
	wantCall := []string{"systemctl", "--user", "show", WatchService, "--property=LoadState,UnitFileState,ActiveState"}
	if !reflect.DeepEqual(rec.calls[0], wantCall) {
		t.Errorf("asked %v, want %v", rec.calls[0], wantCall)
	}
}

// systemd keeps a unit in memory until it re-reads the folder, so the reload must come after the files
// are deleted.
func TestUninstallReloadsAfterTheFilesAreGone(t *testing.T) {
	tg := tempTarget(t, "linux")
	(&recorder{}).install(t)
	if err := both().install(context.Background(), tg); err != nil {
		t.Fatal(err)
	}
	reloaded := false
	rec := &recorder{reply: func(argv []string) ([]byte, error) {
		if argv[2] == "daemon-reload" {
			reloaded = true
			if exists(tg.watchPath()) || exists(tg.briefPaths()[1]) {
				t.Error("daemon-reload ran while the unit files were still there")
			}
		} else if !exists(tg.watchPath()) {
			t.Errorf("%v ran after the unit files were deleted", argv)
		}
		return nil, nil
	}}
	rec.install(t)
	if err := tg.uninstall(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !reloaded {
		t.Error("systemd was never told to re-read its folder")
	}
}

func TestLeadingInt(t *testing.T) {
	cases := []struct {
		in   string
		want int
		ok   bool
	}{
		{"0", 0, true}, {"2", 2, true}, {"78: EX_CONFIG", 78, true}, {"-9", -9, true},
		{"(never exited)", 0, false}, {"", 0, false}, {"-", 0, false},
	}
	for _, c := range cases {
		if got, ok := leadingInt(c.in); got != c.want || ok != c.ok {
			t.Errorf("leadingInt(%q) = %d, %v; want %d, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

const wantEmbedPlist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<!-- Written by sully (schedule install). Change the schedule in sully's settings and run that again; edits here are overwritten. Quiet hours and days off are not in this file: sully checks them each time the brief job starts. -->
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>io.github.agentic-incubator.sully.embed</string>
	<key>ProgramArguments</key>
	<array>
		<string>/opt/homebrew/bin/sully</string>
		<string>embed</string>
		<string>--scheduled</string>
	</array>
	<key>EnvironmentVariables</key>
	<dict>
		<key>PATH</key>
		<string>/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin</string>
	</dict>
	<key>StartCalendarInterval</key>
	<dict>
		<key>Hour</key>
		<integer>2</integer>
		<key>Minute</key>
		<integer>0</integer>
	</dict>
	<key>LowPriorityIO</key>
	<true/>
	<key>Nice</key>
	<integer>10</integer>
	<key>ProcessType</key>
	<string>Background</string>
	<key>StandardOutPath</key>
	<string>/Users/dana/Library/Logs/sully/embed.log</string>
	<key>StandardErrorPath</key>
	<string>/Users/dana/Library/Logs/sully/embed.log</string>
</dict>
</plist>
`

const wantEmbedUnit = `# Written by ` + "`sully schedule install`" + `. Change the schedule in sully's settings and run that again;
# edits here are overwritten. Quiet hours and days off are not in this file: sully checks them each
# time the brief job starts.

[Unit]
Description=sully: prepare mail for search by meaning, at night

[Service]
Type=oneshot
ExecStart=/opt/homebrew/bin/sully embed --scheduled
Environment=PATH=/opt/homebrew/bin:/home/dana/.local/bin:/usr/local/bin:/usr/bin:/bin
Nice=10
IOSchedulingClass=idle
StandardOutput=append:/home/dana/.local/state/sully/embed.log
StandardError=append:/home/dana/.local/state/sully/embed.log
`

const wantEmbedTimer = `# Written by ` + "`sully schedule install`" + `. Change the schedule in sully's settings and run that again;
# edits here are overwritten. Quiet hours and days off are not in this file: sully checks them each
# time the brief job starts.

[Unit]
Description=sully: start preparing mail for search by meaning every day at 02:00

[Timer]
OnCalendar=*-*-* 02:00:00
Persistent=true

[Install]
WantedBy=timers.target
`

// The nightly job's files, exactly: what `sully schedule install` puts on the computer for it.
func TestEmbedUnitsExact(t *testing.T) {
	m := fileMap(t, mac, all3())
	if len(m) != 3 {
		t.Fatalf("macOS writes %d files, want 3", len(m))
	}
	if got := m[EmbedLabel+".plist"]; got != wantEmbedPlist {
		t.Errorf("embed plist:\n--- got\n%s\n--- want\n%s", got, wantEmbedPlist)
	}
	if m[WatchLabel+".plist"] != wantWatchPlist || m[BriefLabel+".plist"] != wantBriefPlist {
		t.Error("the nightly job changed the other two plists")
	}
	l := fileMap(t, linux, all3())
	if len(l) != 5 {
		t.Fatalf("Linux writes %d files, want 5", len(l))
	}
	if got := l[EmbedService]; got != wantEmbedUnit {
		t.Errorf("embed unit:\n--- got\n%s\n--- want\n%s", got, wantEmbedUnit)
	}
	if got := l[EmbedTimer]; got != wantEmbedTimer {
		t.Errorf("embed timer:\n--- got\n%s\n--- want\n%s", got, wantEmbedTimer)
	}
	// Another time; and none given is 02:00.
	p := all3()
	p.EmbedAt = "23:45"
	if got := fileMap(t, linux, p)[EmbedTimer]; !strings.Contains(got, "OnCalendar=*-*-* 23:45:00\n") {
		t.Errorf("a nightly job at 23:45:\n%s", got)
	}
	p.EmbedAt = ""
	if got := fileMap(t, mac, p)[EmbedLabel+".plist"]; got != wantEmbedPlist {
		t.Errorf("no time given should mean 02:00:\n%s", got)
	}
	// The nightly job alone is a plan too.
	only := Plan{Sully: "/opt/homebrew/bin/sully", Embed: true}
	if m := fileMap(t, mac, only); len(m) != 1 || m[EmbedLabel+".plist"] == "" {
		t.Errorf("the nightly job alone wrote %v", keys(m))
	}
	if _, err := (Plan{Sully: "/opt/homebrew/bin/sully", Embed: true, EmbedAt: "2am"}).files(mac); err == nil || !strings.Contains(err.Error(), "embed.at") {
		t.Errorf("a bad embed.at: %v", err)
	}
}

// The nightly job runs `sully embed --scheduled` and nothing else.
func TestTheNightlyJobOnlyEmbeds(t *testing.T) {
	j, err := all3().resolve(linux)
	if err != nil {
		t.Fatal(err)
	}
	if got := j.embedArgs(); !reflect.DeepEqual(got, []string{"/opt/homebrew/bin/sully", "embed", "--scheduled"}) {
		t.Errorf("the nightly job runs %v", got)
	}
}

// Installing again without the nightly job (embed.enabled turned off, or --no-embed) takes it away;
// installing again with it puts it back.
func TestReinstallAddsAndRemovesTheNightlyJob(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			tg := tempTarget(t, goos)
			(&recorder{}).install(t)
			if err := both().install(context.Background(), tg); err != nil {
				t.Fatal(err)
			}
			for _, p := range tg.embedPaths() {
				if exists(p) {
					t.Errorf("%s written by a plan without the nightly job", p)
				}
			}
			rec := &recorder{}
			rec.install(t)
			if err := all3().install(context.Background(), tg); err != nil {
				t.Fatal(err)
			}
			for _, p := range tg.embedPaths() {
				if !exists(p) {
					t.Errorf("%s missing after an install with the nightly job", p)
				}
			}
			if !reflect.DeepEqual(rec.calls, all3().commands(tg)) {
				t.Errorf("ran %v", rec.calls)
			}
			if err := both().install(context.Background(), tg); err != nil {
				t.Fatal(err)
			}
			for _, p := range tg.embedPaths() {
				if exists(p) {
					t.Errorf("%s should be gone after an install without the nightly job", p)
				}
			}
			if !exists(tg.watchPath()) || !exists(tg.briefPaths()[0]) {
				t.Error("the other jobs' files should still be there")
			}
		})
	}
}
