package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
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

// `sully bridge install` in a made-up home folder: Apple Mail needs nothing, Thunderbird gets its
// helper file and the add-on to add by hand, and `bridge uninstall` takes both away again.
func TestBridgeInstallAndUninstall(t *testing.T) {
	w := newWorld(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	downloads := filepath.Join(home, "Downloads")
	if err := os.Mkdir(downloads, 0o700); err != nil {
		t.Fatal(err)
	}
	manifest, err := thunderbird.NativeManifestPath(runtime.GOOS, home)
	if err != nil {
		t.Fatal(err)
	}
	xpi := filepath.Join(downloads, thunderbird.XPIName())
	// The program Thunderbird is to start must be a file that is there: here, a stand-in.
	oldPath := executablePath
	executablePath = func() (string, error) { return fakeOsascript, nil }
	t.Cleanup(func() { executablePath = oldPath })
	written := func() (helper, addon bool) {
		_, errHelper := os.Stat(manifest)
		_, errAddon := os.Stat(xpi)
		return errHelper == nil, errAddon == nil
	}

	// With nothing chosen and Apple Mail here, there is nothing to install, and sully says what Apple
	// Mail needs instead and how Thunderbird would be set up.
	plain := w.ok("bridge", "install")
	for _, want := range []string{"Apple Mail: there is nothing to install", "Full Disk Access", "permission to control Mail", "sully bridge install --client thunderbird"} {
		if !strings.Contains(plain.stdout, want) {
			t.Errorf("bridge install for Apple Mail does not say %q:\n%s", want, plain.stdout)
		}
	}
	dry := w.ok("bridge", "install", "--client", "thunderbird", "--dry-run")
	if !strings.Contains(dry.stdout, manifest) || !strings.Contains(dry.stdout, xpi) || !strings.Contains(dry.stdout, "Nothing was written") {
		t.Errorf("bridge install --dry-run:\n%s", dry.stdout)
	}
	if helper, addon := written(); helper || addon {
		t.Fatalf("before the real install something was written: helper file %v, add-on %v", helper, addon)
	}

	// The real thing, twice: the second run replaces what the first wrote.
	for range 2 {
		res := w.ok("bridge", "install", "--client", "thunderbird")
		for _, want := range []string{manifest, xpi, "Install Add-on From File", "sully doctor", "cannot send, delete or change mail"} {
			if !strings.Contains(res.stdout, want) {
				t.Errorf("bridge install for Thunderbird does not say %q:\n%s", want, res.stdout)
			}
		}
	}
	raw, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	var helper struct {
		Path    string   `json:"path"`
		Type    string   `json:"type"`
		Allowed []string `json:"allowed_extensions"`
	}
	if err := json.Unmarshal(raw, &helper); err != nil {
		t.Fatalf("the helper file is not JSON: %v\n%s", err, raw)
	}
	if info, err := os.Stat(helper.Path); err != nil || info.IsDir() || !filepath.IsAbs(helper.Path) || helper.Type != "stdio" || fmt.Sprint(helper.Allowed) != "["+thunderbird.AddonID()+"]" {
		t.Errorf("the helper file names %q (%v), type %q, for %v", helper.Path, err, helper.Type, helper.Allowed)
	}
	var want bytes.Buffer
	if err := thunderbird.WriteXPI(&want); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(xpi)
	if err != nil || !bytes.Equal(saved, want.Bytes()) || !bytes.HasPrefix(saved, []byte("PK")) {
		t.Errorf("the saved add-on is not the one this sully ships: %v (%d bytes, want %d)", err, len(saved), want.Len())
	}
	if info, err := os.Stat(xpi); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the saved add-on's permissions: %v", err)
	}
	// From now on sully counts Thunderbird as set up here, beside Apple Mail.
	status := w.parse("bridge status --json", w.sully("bridge", "status", "--json").stdout)
	helperOK := false
	for _, c := range path(t, status, "checks").([]any) {
		if path(t, c, "name") == thunderbird.CheckHelper && path(t, c, "ok") == true {
			helperOK = true
		}
	}
	if !helperOK {
		t.Errorf("after the install, bridge status does not show Thunderbird's helper file as ok: %v", status)
	}
	if again := w.ok("bridge", "install"); !strings.Contains(again.stdout, "Apple Mail: there is nothing to install") || !strings.Contains(again.stdout, manifest) {
		t.Errorf("bridge install with both mail apps in use:\n%s", again.stdout)
	}

	// Taking it away again.
	if res := w.ok("bridge", "uninstall", "--dry-run"); !strings.Contains(res.stdout, "Nothing was removed") || !strings.Contains(res.stdout, xpi) {
		t.Errorf("bridge uninstall --dry-run:\n%s", res.stdout)
	}
	if helper, addon := written(); !helper || !addon {
		t.Fatalf("a dry run removed something: helper file %v, add-on %v", helper, addon)
	}
	gone := w.ok("bridge", "uninstall")
	if helper, addon := written(); helper || addon || !strings.Contains(gone.stdout, "Add-ons and Themes") {
		t.Errorf("after bridge uninstall: helper file %v, add-on %v\n%s", helper, addon, gone.stdout)
	}
	w.ok("bridge", "uninstall") // nothing left to remove is not an error
	if res := w.ok("bridge", "uninstall", "--client", "applemail"); !strings.Contains(res.stdout, "nothing to remove") {
		t.Errorf("bridge uninstall --client applemail:\n%s", res.stdout)
	}

	// With Thunderbird named in the settings, a plain install is Thunderbird's.
	w.settings("[accounts]\nclient = \"thunderbird\"\n")
	if res := w.ok("bridge", "install", "--dry-run"); strings.Contains(res.stdout, "Apple Mail") || !strings.Contains(res.stdout, xpi) {
		t.Errorf("bridge install --dry-run with Thunderbird chosen:\n%s", res.stdout)
	}
	// Installing and removing ask no mail app for anything: the one question here was `bridge status`.
	if calls := w.requests(); len(calls) != 1 || calls[scripts.Ping] != 1 {
		t.Errorf("installing asked Apple Mail for %v", calls)
	}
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
