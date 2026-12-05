package applemail

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/applemail/applemailtest"
)

// TestTheUsualMailFolderKeepsScriptsOn: a settings file that spells out ~/Library/Mail is the same as
// leaving it out. New touches no file, so the made-up home folder here does not need to exist.
func TestTheUsualMailFolderKeepsScriptsOn(t *testing.T) {
	old := goos
	goos = "darwin"
	t.Cleanup(func() { goos = old })
	for _, key := range []string{EnvMailDir, EnvAccountsDB, EnvOsascript} {
		t.Setenv(key, "")
	}
	home, err := userHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	usual := filepath.Join(home, "Library", "Mail")

	for name, o := range map[string]Options{
		"spelled out":            {MailDir: usual},
		"with a trailing slash":  {MailDir: usual + string(filepath.Separator)},
		"with the accounts file": {MailDir: usual, AccountsDB: filepath.Join(home, "Library", "Accounts", "Accounts4.sqlite")},
	} {
		b, err := New(o)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := b.runner.(osascriptRunner); !ok || b.scriptsOff || b.launch == nil {
			t.Errorf("%s: runner %T, scripts off %v, can open Mail %v", name, b.runner, b.scriptsOff, b.launch != nil)
		}
	}
	t.Setenv(EnvMailDir, usual)
	if b, _ := New(Options{}); b.scriptsOff || b.launch == nil {
		t.Error("the usual folder given in the environment switched scripts off")
	}

	// Any other folder, however close, is not the real Mail's.
	for _, dir := range []string{filepath.Join(usual, "V10"), filepath.Dir(usual), usual + "-copy"} {
		t.Setenv(EnvMailDir, "")
		b, err := New(Options{MailDir: dir})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := b.runner.(refusingRunner); !ok || b.launch != nil {
			t.Errorf("%s: runner %T, can open Mail %v", dir, b.runner, b.launch != nil)
		}
	}
}

func TestAMadeUpMailFolderNeverReachesTheRealMail(t *testing.T) {
	old := goos
	goos = "darwin" // the dangerous case: a Mac, where osascript and Mail are really there
	t.Cleanup(func() { goos = old })
	t.Setenv(EnvOsascript, "")

	md := applemailtest.NewMailDir(t, applemailtest.VariantMacOS26)
	id := md.AddMessage(applemailtest.Message{Labels: []string{"INBOX"}, NoFile: true})
	ref := bridge.MessageRef{AccountRef: applemailtest.GmailAccount, FolderRef: md.MailboxURL(applemailtest.GmailAccount, "INBOX"), Ref: itoa(id)}

	check := func(t *testing.T, b *Bridge) {
		t.Helper()
		defer func() { _ = b.Close() }()
		b.osVersion = func(context.Context) (string, error) { return "27.2", nil }
		b.lookPath = func(string) (string, error) { return "/usr/bin/osascript", nil }
		if b.launch != nil {
			t.Fatal("the bridge could open the real Mail")
		}
		if _, ok := b.runner.(refusingRunner); !ok {
			t.Fatalf("the bridge would run %T against the real Mail", b.runner)
		}
		// Reading the made-up folder works.
		if page, err := b.Messages(ctx, bridge.ListQuery{AccountRef: applemailtest.GmailAccount}); err != nil || len(page.Messages) != 1 {
			t.Errorf("Messages: %v", err)
		}
		// Every request to Mail is refused, in words that say why and what to do.
		_, err := b.EnsureFolder(ctx, applemailtest.GmailAccount, "2026/12")
		if !errors.Is(err, bridge.ErrUnsupported) || !strings.Contains(err.Error(), EnvOsascript) {
			t.Errorf("EnsureFolder: %v", err)
		}
		results, err := b.Move(ctx, []bridge.MessageRef{ref}, bridge.Folder{AccountRef: applemailtest.GmailAccount, Path: "2026/11"})
		if !errors.Is(err, bridge.ErrUnsupported) || results != nil {
			t.Errorf("Move: %v %v", results, err)
		}
		if _, err := b.Body(ctx, ref, 0); !errors.Is(err, bridge.ErrBodyNotLocal) {
			t.Errorf("Body: %v", err)
		}
		checks := checksByName(t, b)
		want := []string{CheckOsascript, CheckAutomation, CheckRunning}
		if got := failed(checks); strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("failed checks %v, want %v", got, want)
		}
		if c := checks[CheckOsascript]; !strings.Contains(c.Detail, "Switched off") || !strings.Contains(c.Fix, EnvMailDir) {
			t.Errorf("osascript check %+v", c)
		}
	}

	t.Run("folder given in the options", func(t *testing.T) {
		b, err := New(Options{MailDir: md.Dir, AccountsDB: md.AccountsDB})
		if err != nil {
			t.Fatal(err)
		}
		check(t, b)
	})
	t.Run("folder given in the environment", func(t *testing.T) {
		t.Setenv(EnvMailDir, md.Dir)
		t.Setenv(EnvAccountsDB, md.AccountsDB)
		b, err := New(Options{})
		if err != nil {
			t.Fatal(err)
		}
		check(t, b)
	})
}
