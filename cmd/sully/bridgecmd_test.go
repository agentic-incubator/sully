package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge/applemail/applemailtest"
	"github.com/agentic-incubator/sully/internal/bridge/thunderbird"
)

func TestBridgeStatusAndProbe(t *testing.T) {
	w := newWorld(t)
	w.deliver(mail{subject: "anything", received: start.Add(-time.Hour)})

	v := w.sully("bridge", "status", "--json")
	status := w.parse("bridge status --json", v.stdout)
	problems := 0
	names := map[string]bool{}
	for _, c := range path(t, status, "checks").([]any) {
		names[path(t, c, "name").(string)] = true
		if path(t, c, "ok") != true {
			problems++
			if path(t, c, "fix") == "" {
				t.Errorf("a failed check says nothing to do: %v", c)
			}
		}
	}
	// On Linux the "is this a Mac" check fails; everything else is the made-up Mail and passes.
	if (v.code == exitFailure) != (problems > 0) || path(t, status, "problems") != float64(problems) || path(t, status, "ok") != (problems == 0) {
		t.Errorf("bridge status: exit %d with %d problems: %v", v.code, problems, status)
	}
	for _, want := range []string{"Mail's index layout", "Permission to control Mail", "Mail is open"} {
		if !names[want] {
			t.Errorf("bridge status has no check %q: %v", want, names)
		}
	}

	out := filepath.Join(t.TempDir(), "probe.txt")
	probe := w.ok("bridge", "probe", "--out", out)
	if !strings.Contains(probe.stdout, out) || !strings.Contains(probe.stdout, "It contains table and column names only") {
		t.Errorf("bridge probe printed %q", probe.stdout)
	}
	report, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	w.noMailText("bridge probe (the report)", string(report))
	for _, want := range []string{"sully layout report", "messages", "date_received", "supported by sully:   yes"} {
		if !strings.Contains(string(report), want) {
			t.Errorf("the layout report does not hold %q:\n%s", want, report)
		}
	}
	for _, leak := range []string{applemailtest.GmailAddress, applemailtest.OutlookAddress, w.md.Dir} {
		if strings.Contains(string(report), leak) {
			t.Errorf("the layout report holds %q", leak)
		}
	}
	if info, err := os.Stat(out); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the layout report's permissions: %v, %v", info.Mode().Perm(), err)
	}

	// Without --out it goes to the home folder, which in these tests is a temporary one.
	w.ok("bridge", "probe")
	home, _ := os.UserHomeDir()
	if _, err := os.Stat(filepath.Join(home, "sully-probe.txt")); err != nil {
		t.Errorf("the default report: %v", err)
	}
	if res := w.sully("bridge"); res.code != exitUsage {
		t.Errorf("bridge with nothing: exit %d", res.code)
	}
	w.onlyEnsureAndMove()
}

// Thunderbird is chosen but was never set up for sully: every command that needs it fails in plain
// words that say what to do, and none of them falls back to Apple Mail.
func TestThunderbirdChosenButNotSetUp(t *testing.T) {
	w := newWorld(t)
	w.settings("[accounts]\nclient = \"thunderbird\"\n")
	for _, args := range [][]string{{"sync"}, {"accounts"}} {
		res := w.sully(args...)
		if res.code != exitFailure || !strings.Contains(res.stderr, "sully bridge install") || !strings.Contains(res.stderr, "sully doctor") {
			t.Errorf("sully %v with Thunderbird chosen: exit %d, stderr %q", args, res.code, res.stderr)
		}
	}
	status := w.sully("bridge", "status")
	if status.code != exitFailure || !strings.Contains(status.stdout, thunderbird.CheckHelper) || !strings.Contains(status.stdout, "sully bridge install") {
		t.Errorf("bridge status with Thunderbird chosen: exit %d\n%s", status.code, status.stdout)
	}
	// --client asks one mail app whatever the settings say.
	apple := w.sully("bridge", "status", "--client", "applemail")
	if strings.Contains(apple.stdout, thunderbird.CheckHelper) || !strings.Contains(apple.stdout, "Mail's index layout") {
		t.Errorf("bridge status --client applemail:\n%s", apple.stdout)
	}
	if res := w.sully("accounts", "--client", "applemail"); res.code != exitOK || !strings.Contains(res.stdout, "Apple Mail") {
		t.Errorf("accounts --client applemail: exit %d\n%s\n%s", res.code, res.stdout, res.stderr)
	}
	if res := w.sully("accounts", "--client", "pigeon"); res.code != exitUsage {
		t.Errorf("accounts --client pigeon: exit %d", res.code)
	}
}
