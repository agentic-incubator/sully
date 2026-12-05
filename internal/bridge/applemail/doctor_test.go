package applemail

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/applemail/applemailtest"
)

var checkOrder = []string{CheckMacOS, CheckMailData, CheckIndex, CheckAccounts, CheckOsascript, CheckAutomation, CheckRunning}

// checksByName runs Doctor and checks the shape every caller relies on: the same seven checks in the
// same order, a detail on each, and a fix on each one that failed.
func checksByName(t *testing.T, b *Bridge) map[string]bridge.Check {
	t.Helper()
	checks := b.Doctor(ctx)
	if len(checks) != len(checkOrder) {
		t.Fatalf("%d checks, want %d: %+v", len(checks), len(checkOrder), checks)
	}
	out := map[string]bridge.Check{}
	for i, c := range checks {
		if c.Name != checkOrder[i] {
			t.Errorf("check %d is %q, want %q", i, c.Name, checkOrder[i])
		}
		if c.Detail == "" {
			t.Errorf("%q has no detail", c.Name)
		}
		if !c.OK && c.Fix == "" {
			t.Errorf("%q failed but does not say what to do", c.Name)
		}
		if c.OK && c.Fix != "" {
			t.Errorf("%q passed but still asks for a fix: %q", c.Name, c.Fix)
		}
		out[c.Name] = c
	}
	return out
}

func failed(checks map[string]bridge.Check) []string {
	var names []string
	for _, name := range checkOrder {
		if !checks[name].OK {
			names = append(names, name)
		}
	}
	return names
}

func TestDoctorOnAHealthyMac(t *testing.T) {
	f := newFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) {
		md.AddMessage(applemailtest.Message{Labels: []string{"INBOX"}, Subject: "Zebra crossing invoice", From: "billing@northwind.example", Body: "Private words."})
	})
	before, err := os.ReadFile(f.md.IndexPath)
	if err != nil {
		t.Fatal(err)
	}

	checks := checksByName(t, f.b)
	if bad := failed(checks); len(bad) != 0 {
		t.Fatalf("failed on a healthy fixture: %v\n%+v", bad, checks)
	}
	if got := checks[CheckMacOS].Detail; got != "macOS 27.2" {
		t.Errorf("macOS detail %q", got)
	}
	if got := checks[CheckMailData].Detail; !strings.Contains(got, "V10") {
		t.Errorf("data folder detail %q", got)
	}
	if got := checks[CheckIndex].Detail; !strings.Contains(got, "macOS 26 and 27") {
		t.Errorf("index detail %q", got)
	}
	if got := checks[CheckAccounts].Detail; !strings.Contains(got, "5 entries") {
		t.Errorf("accounts detail %q", got)
	}
	if got := checks[CheckAutomation].Detail; got != "Allowed (Mail 16.0)." {
		t.Errorf("automation detail %q", got)
	}

	// It only looks: one ping, no other script, and Mail's index is byte-for-byte the same.
	if len(f.runner.state.Calls) != 1 || f.runner.calls(scripts.Ping) != 1 {
		t.Errorf("scripts run by the check: %+v", f.runner.state.Calls)
	}
	after, err := os.ReadFile(f.md.IndexPath)
	if err != nil || string(after) != string(before) {
		t.Error("the check changed Mail's index")
	}
	// And it never repeats anything from a message.
	all := strings.ToLower(mustJSON(t, checks))
	for _, private := range []string{"zebra", "northwind", "private words", applemailtest.GmailAddress} {
		if strings.Contains(all, private) {
			t.Errorf("the check output contains %q", private)
		}
	}
}

func TestDoctorOnTheOlderLayout(t *testing.T) {
	f := newFixture(t, applemailtest.VariantMacOS15, func(md *applemailtest.MailDir) { md.Exec(`DROP TABLE labels`) })
	f.b.osVersion = func(context.Context) (string, error) { return "15.5", nil }
	checks := checksByName(t, f.b)
	if bad := failed(checks); len(bad) != 0 {
		t.Fatalf("failed: %v", bad)
	}
	detail := checks[CheckIndex].Detail
	if !strings.Contains(detail, "macOS 15 layout") || !strings.Contains(detail, "No Gmail label table") {
		t.Errorf("index detail %q", detail)
	}
}

func TestDoctorMacOSVersions(t *testing.T) {
	cases := []struct {
		version string
		err     error
		ok      bool
		says    string
	}{
		{"15.7.2", nil, true, "macOS 15.7.2"},
		{"26.1", nil, true, "macOS 26.1"},
		{"27.2", nil, true, "macOS 27.2"},
		{"28.0", nil, true, "newer than the versions sully was built for"},
		{"14.6", nil, false, "macOS 14.6"},
		{"13", nil, false, "macOS 13"},
		{"", errors.New("no sw_vers here"), false, "does not look like a Mac"},
	}
	for _, c := range cases {
		f := newFixture(t, applemailtest.VariantMacOS26, nil)
		f.b.osVersion = func(context.Context) (string, error) { return c.version, c.err }
		got := checksByName(t, f.b)[CheckMacOS]
		if got.OK != c.ok || !strings.Contains(got.Detail, c.says) {
			t.Errorf("%q: %+v", c.version, got)
		}
		if !c.ok && !strings.Contains(got.Fix, "Thunderbird") {
			t.Errorf("%q: the fix should offer the other mail client: %q", c.version, got.Fix)
		}
	}
}

func TestDoctorWhenMailDataIsMissing(t *testing.T) {
	runner := &stateRunner{state: applemailtest.NewMailDir(t, applemailtest.VariantMacOS26).FakeMail()}
	empty := t.TempDir()
	cases := map[string]string{
		"no folder at all":       filepath.Join(empty, "nothing-here"),
		"a folder with no index": empty,
	}
	for name, dir := range cases {
		t.Run(name, func(t *testing.T) {
			b, err := New(Options{MailDir: dir, AccountsDB: filepath.Join(empty, "no-accounts.sqlite"), Runner: runner})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = b.Close() }()
			b.osVersion = func(context.Context) (string, error) { return "27.2", nil }
			checks := checksByName(t, b)
			want := []string{CheckMailData, CheckIndex, CheckAccounts}
			if got := failed(checks); strings.Join(got, "|") != strings.Join(want, "|") {
				t.Errorf("failed checks %v, want %v", got, want)
			}
			if fix := checks[CheckMailData].Fix; !strings.Contains(fix, "Open Mail") {
				t.Errorf("data folder fix %q", fix)
			}
			if c := checks[CheckIndex]; !strings.Contains(c.Detail, "Not checked") || !strings.Contains(c.Fix, "check above") {
				t.Errorf("index check %+v", c)
			}
			if c := checks[CheckAccounts]; !strings.Contains(c.Detail, "ask Mail for the account names") {
				t.Errorf("accounts check %+v", c)
			}

			// The other calls say the same thing in the same words.
			if _, err := b.Messages(ctx, bridge.ListQuery{}); !errors.Is(err, bridge.ErrNotFound) {
				t.Errorf("Messages: %v", err)
			}
			if _, err := b.Probe(ctx); !errors.Is(err, bridge.ErrNotFound) {
				t.Errorf("Probe: %v", err)
			}
		})
	}
}

func TestDoctorWithoutFullDiskAccess(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the administrator account can read every file, so a refusal cannot be staged")
	}
	f := newFixture(t, applemailtest.VariantMacOS26, nil)
	// What macOS does without Full Disk Access: the folder is there but cannot be read.
	mailData := filepath.Dir(f.md.IndexPath)
	accounts := filepath.Dir(f.md.AccountsDB)
	for _, dir := range []string{mailData, accounts} {
		if err := os.Chmod(dir, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) }) //nolint:gosec // a folder needs its search bit back before the test can tidy up
	}

	checks := checksByName(t, f.b)
	want := []string{CheckMailData, CheckIndex, CheckAccounts}
	if got := failed(checks); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("failed checks %v, want %v\n%+v", got, want, checks)
	}
	for _, name := range []string{CheckMailData, CheckAccounts} {
		fix := checks[name].Fix
		if !strings.Contains(fix, "Privacy & Security > Full Disk Access") || !strings.Contains(fix, FullDiskAccessLink) {
			t.Errorf("%s: the fix should give the click path and the shortcut: %q", name, fix)
		}
	}
	if _, err := f.b.Messages(ctx, bridge.ListQuery{}); !errors.Is(err, bridge.ErrPermission) || !strings.Contains(err.Error(), "Full Disk Access") {
		t.Errorf("Messages: %v", err)
	}
	if _, err := f.b.Probe(ctx); !errors.Is(err, bridge.ErrPermission) {
		t.Errorf("Probe: %v", err)
	}
}

func TestDoctorOnAnUnknownLayout(t *testing.T) {
	f := newFixture(t, applemailtest.VariantMacOS26, nil)
	f.md.Exec(`ALTER TABLE messages RENAME COLUMN date_received TO received_at`)
	checks := checksByName(t, f.b)
	if got := failed(checks); len(got) != 1 || got[0] != CheckIndex {
		t.Fatalf("failed checks %v, want only the index layout", got)
	}
	c := checks[CheckIndex]
	if !strings.Contains(c.Detail, "messages.date_received") {
		t.Errorf("the detail should name what is missing: %q", c.Detail)
	}
	if !strings.Contains(c.Fix, "isn't supported yet") || !strings.Contains(c.Fix, "never mail") {
		t.Errorf("fix %q", c.Fix)
	}
	if !checks[CheckMailData].OK {
		t.Error("the data folder itself is fine and should say so")
	}
}

func TestDoctorWhenMailIsClosed(t *testing.T) {
	f := newFixture(t, applemailtest.VariantMacOS26, nil)
	f.runner.state.Running = false
	launched := false
	f.b.launch = func(context.Context) error { launched = true; return nil }
	checks := checksByName(t, f.b)
	want := []string{CheckAutomation, CheckRunning}
	if got := failed(checks); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("failed checks %v, want %v", got, want)
	}
	if c := checks[CheckRunning]; c.Detail != "Mail is closed." || !strings.Contains(c.Fix, "Open Mail") {
		t.Errorf("running check %+v", c)
	}
	if c := checks[CheckAutomation]; !strings.Contains(c.Detail, "Not checked") || !strings.Contains(c.Fix, "choose Allow") {
		t.Errorf("automation check %+v", c)
	}
	if launched {
		t.Error("the check opened Mail")
	}
}

func TestDoctorWhenMacOSRefusesAutomation(t *testing.T) {
	for _, code := range []string{"-1743", "-1744"} {
		f := newFixture(t, applemailtest.VariantMacOS26, nil)
		f.runner.before = func(string) error {
			return osascriptFailure(code, "Not authorized to send Apple events to Mail.")
		}
		checks := checksByName(t, f.b)
		if got := failed(checks); len(got) != 1 || got[0] != CheckAutomation {
			t.Fatalf("%s: failed checks %v, want only the permission", code, got)
		}
		fix := checks[CheckAutomation].Fix
		if !strings.Contains(fix, "Privacy & Security > Automation") || !strings.Contains(fix, AutomationLink) {
			t.Errorf("%s: fix %q", code, fix)
		}
		if !checks[CheckRunning].OK {
			t.Errorf("%s: Mail answered with a refusal, so it is open", code)
		}
	}
}

func TestDoctorWhenTheAnswerIsUnclear(t *testing.T) {
	f := newFixture(t, applemailtest.VariantMacOS26, nil)
	// The bare error mail-mcp saw for a refusal: no number to go by.
	f.runner.before = func(string) error {
		return &RunError{Stderr: "execution error: Error: An error occurred.", Err: errors.New("exit status 1")}
	}
	checks := checksByName(t, f.b)
	want := []string{CheckAutomation, CheckRunning}
	if got := failed(checks); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("failed checks %v, want %v", got, want)
	}
	if c := checks[CheckAutomation]; !strings.Contains(c.Detail, "Could not tell") || !strings.Contains(c.Fix, AutomationLink) {
		t.Errorf("automation check %+v", c)
	}
}

func TestDoctorWhenOsascriptIsMissing(t *testing.T) {
	md := applemailtest.NewMailDir(t, applemailtest.VariantMacOS26)
	// No custom runner here: the bridge would run this program, and it does not exist.
	b, err := New(Options{MailDir: md.Dir, AccountsDB: md.AccountsDB, Osascript: filepath.Join(t.TempDir(), "no-osascript-here")})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()
	b.osVersion = func(context.Context) (string, error) { return "27.2", nil }
	if b.launch != nil {
		t.Fatal("a bridge with its own osascript must not be able to open the real Mail")
	}
	checks := checksByName(t, b)
	want := []string{CheckOsascript, CheckAutomation, CheckRunning}
	if got := failed(checks); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("failed checks %v, want %v\n%+v", got, want, checks)
	}
	if c := checks[CheckOsascript]; !strings.Contains(c.Detail, "part of macOS") {
		t.Errorf("osascript check %+v", c)
	}
	if c := checks[CheckRunning]; !strings.Contains(c.Detail, "scripts cannot be run here") {
		t.Errorf("running check %+v", c)
	}
	// Reading still works without it; only the two changes need it.
	if _, err := b.Messages(ctx, bridge.ListQuery{AccountRef: applemailtest.GmailAccount}); err != nil {
		t.Errorf("Messages without osascript: %v", err)
	}
	if _, err := b.EnsureFolder(ctx, applemailtest.GmailAccount, "2026/12"); !errors.Is(err, bridge.ErrUnsupported) {
		t.Errorf("EnsureFolder without osascript: %v", err)
	}
}

func TestDoctorStopsWithTheCaller(t *testing.T) {
	f := newFixture(t, applemailtest.VariantMacOS26, nil)
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	checks := f.b.Doctor(stopped)
	if len(checks) != len(checkOrder) {
		t.Fatalf("%d checks", len(checks))
	}
	if f.runner.calls(scripts.Ping) != 0 {
		t.Error("a script ran after the caller had stopped")
	}
}

// TestReadsNeverOpenMail: opening Mail is for the two changes only.
func TestReadsNeverOpenMail(t *testing.T) {
	f := newFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) {
		md.AddMessage(applemailtest.Message{Labels: []string{"INBOX"}, NoFile: true})
		md.ExecAccounts(`DELETE FROM ZACCOUNT`)
	})
	f.runner.state.Running = false
	launched := false
	f.b.launch = func(context.Context) error { launched = true; return nil }
	if _, err := f.b.Accounts(ctx); err != nil {
		t.Fatal(err)
	}
	_, _ = f.b.Folders(ctx, gmail)
	_, _ = f.b.Messages(ctx, bridge.ListQuery{AccountRef: gmail})
	_, _ = f.b.Body(ctx, bridge.MessageRef{Ref: "1"}, 0)
	_ = f.b.Doctor(ctx)
	if _, err := f.b.Probe(ctx); err != nil {
		t.Fatal(err)
	}
	if launched {
		t.Error("a read opened Mail")
	}
}

// TestLookingChangesNothing: the health check and the layout report leave Mail's files exactly as
// they were.
func TestLookingChangesNothing(t *testing.T) {
	f := newFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) {
		md.AddMessage(applemailtest.Message{Labels: []string{"INBOX"}, Subject: "Newsletter"})
	})
	check := unchanged(t, f.md.IndexPath, f.md.AccountsDB)
	f.b.Doctor(ctx)
	if _, err := f.b.Probe(ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.b.Close(); err != nil {
		t.Fatal(err)
	}
	check()
}
