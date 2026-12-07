package applemail

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/applemail/applemailtest"
)

type newMailboxArg struct {
	AccountID    string   `json:"accountId"`
	ParentLevels []string `json:"parentLevels"`
	ParentPaths  []string `json:"parentPaths"`
	Leaf         string   `json:"leaf"`
	MenuItem     string   `json:"menuItem"`
	OpenQuote    string   `json:"openQuote"`
	CloseQuote   string   `json:"closeQuote"`
	Timeout      int      `json:"timeout"`
}

func newMailboxArgs(t *testing.T, f *fixture) []newMailboxArg {
	t.Helper()
	var out []newMailboxArg
	for _, c := range f.runner.state.CallsOf(scripts.NewMailbox) {
		var a newMailboxArg
		if err := json.Unmarshal(c.Arg, &a); err != nil {
			t.Fatal(err)
		}
		out = append(out, a)
	}
	return out
}

// On an Exchange account each missing level is made through Mail's New Mailbox menu, one level per
// run, and never by the scripted way, which would leave the folder on the Mac only.
func TestEnsureFolderOnExchangeUsesTheMenu(t *testing.T) {
	f := newFixture(t, applemailtest.VariantMacOS26, nil)
	outlook := applemailtest.OutlookAccount

	folder, err := f.b.EnsureFolder(ctx, outlook, "2027/01/x")
	if err != nil {
		t.Fatal(err)
	}
	want := bridge.Folder{AccountRef: outlook, Ref: "ews://" + outlook + "/2027/01/x", Path: "2027/01/x", Role: roleOfPath("2027/01/x")}
	if folder != want {
		t.Errorf("got %+v, want %+v", folder, want)
	}
	if n := f.runner.calls(scripts.EnsureMailbox); n != 0 {
		t.Errorf("the scripted folder maker ran %d times on an Exchange account", n)
	}
	args := newMailboxArgs(t, f)
	type level struct {
		levels, paths []string
		leaf          string
	}
	var got []level
	for _, a := range args {
		got = append(got, level{a.ParentLevels, a.ParentPaths, a.Leaf})
		if a.AccountID != outlook || a.MenuItem != "New Mailbox…" || a.OpenQuote != "“" || a.CloseQuote != "”" || a.Timeout <= 0 {
			t.Errorf("argument %+v", a)
		}
	}
	wantLevels := []level{
		{[]string{}, []string{}, "2027"},
		{[]string{"2027"}, []string{"2027"}, "01"},
		{[]string{"2027", "01"}, []string{"2027", "2027/01"}, "x"},
	}
	if !reflect.DeepEqual(got, wantLevels) {
		t.Errorf("levels asked for:\n got %+v\nwant %+v", got, wantLevels)
	}

	// Asking again changes nothing and asks Mail for nothing.
	if _, err := f.b.EnsureFolder(ctx, outlook, "2027/01/x"); err != nil {
		t.Fatal(err)
	}
	if n := f.runner.calls(scripts.NewMailbox); n != 3 {
		t.Errorf("New Mailbox ran %d times in all, want 3", n)
	}

	// A Gmail account still uses the scripted way.
	if _, err := f.b.EnsureFolder(ctx, gmail, "2027/02"); err != nil {
		t.Fatal(err)
	}
	if f.runner.calls(scripts.EnsureMailbox) != 1 || f.runner.calls(scripts.NewMailbox) != 3 {
		t.Errorf("Gmail folder: ensure_mailbox %d, new_mailbox %d", f.runner.calls(scripts.EnsureMailbox), f.runner.calls(scripts.NewMailbox))
	}
}

func TestEnsureFolderOnExchangeStopsWhenTheMenuMisbehaves(t *testing.T) {
	outlook := applemailtest.OutlookAccount
	cases := []struct {
		name    string
		set     func(f *fixture)
		want    error
		created bool
	}{
		{"no Accessibility", func(f *fixture) { f.runner.state.MenuFail = "NEEDS_ACCESSIBILITY" }, ErrNeedsAccessibility, false},
		{"no System Events", func(f *fixture) { f.runner.state.MenuFail = "NEEDS_AUTOMATION" }, ErrNeedsAutomation, false},
		{"the dialog names another place", func(f *fixture) { f.runner.state.MenuFail = "WRONG_PLACE" }, bridge.ErrUnexpected, false},
		{"the dialog stays", func(f *fixture) { f.runner.state.MenuFail = "NOT_CREATED" }, bridge.ErrUnexpected, false},
		{"a dialog is in the way", func(f *fixture) { f.runner.state.MenuFail = "SHEET_IN_THE_WAY" }, bridge.ErrRefused, false},
		{"no viewer", func(f *fixture) { f.runner.state.MenuFail = "NO_VIEWER" }, bridge.ErrRefused, false},
		{"nothing appears", func(f *fixture) { f.runner.state.MenuMakesNothing = true }, bridge.ErrUnexpected, false},
		{"another folder appears too", func(f *fixture) { f.runner.state.MenuAlsoMakes = "2027 other" }, bridge.ErrUnexpected, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t, applemailtest.VariantMacOS26, nil)
			c.set(f)
			_, err := f.b.EnsureFolder(ctx, outlook, "2027/01")
			if !errors.Is(err, c.want) {
				t.Fatalf("got %v, want %v", err, c.want)
			}
			if n := f.runner.calls(scripts.NewMailbox); n != 1 {
				t.Errorf("New Mailbox ran %d times; after the first level fails it must stop", n)
			}
			if n := f.runner.calls(scripts.EnsureMailbox); n != 0 {
				t.Errorf("fell back to the scripted folder maker %d times", n)
			}
			if got := f.runner.state.HasMailbox(outlook, "2027"); got != c.created {
				t.Errorf("2027 made: %v, want %v", got, c.created)
			}
		})
	}
}

func TestEnsureFolderOnExchangeNeedsTheIndex(t *testing.T) {
	f := newFixture(t, applemailtest.VariantMacOS26, nil)
	f.md.Exec("DROP TABLE mailboxes")
	if _, err := f.b.EnsureFolder(ctx, applemailtest.OutlookAccount, "2027/01"); err == nil {
		t.Fatal("made a folder without being able to tell the account's kind")
	}
	if n := f.runner.calls(scripts.EnsureMailbox) + f.runner.calls(scripts.NewMailbox); n != 0 {
		t.Errorf("Mail was asked %d times", n)
	}
}

func TestMenuScriptErrorsAreWorded(t *testing.T) {
	for code, want := range map[string]error{
		"NEEDS_ACCESSIBILITY": bridge.ErrPermission,
		"NEEDS_AUTOMATION":    bridge.ErrPermission,
		"WRONG_PLACE":         bridge.ErrUnexpected,
		"NOT_CREATED":         bridge.ErrUnexpected,
		"NO_MENU_ITEM":        bridge.ErrUnexpected,
		"NO_VIEWER":           bridge.ErrRefused,
		"SHEET_IN_THE_WAY":    bridge.ErrRefused,
	} {
		if err := mapScriptError(code, "x"); !errors.Is(err, want) {
			t.Errorf("%s: %v", code, err)
		}
	}
	if menuScriptError("-1728") != nil {
		t.Error("a shared code was taken as the menu script's own")
	}
}

// After the New Mailbox command failed for an account, sully leaves it alone for an hour, so the
// watcher does not bring Mail to the front every few minutes for a failure that needs the person.
func TestEnsureFolderOnExchangeHoldsAfterAFailure(t *testing.T) {
	f := newFixture(t, applemailtest.VariantMacOS26, nil)
	outlook := applemailtest.OutlookAccount
	clock := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	f.b.now = func() time.Time { return clock }
	f.runner.state.MenuFail = "NEEDS_ACCESSIBILITY"

	if _, err := f.b.EnsureFolder(ctx, outlook, "2027/01"); !errors.Is(err, ErrNeedsAccessibility) {
		t.Fatalf("first try: %v", err)
	}
	clock = clock.Add(30 * time.Minute)
	if _, err := f.b.EnsureFolder(ctx, outlook, "2027/01"); !errors.Is(err, ErrNeedsAccessibility) {
		t.Fatalf("while held: %v", err)
	}
	if n := f.runner.calls(scripts.NewMailbox); n != 1 {
		t.Fatalf("New Mailbox ran %d times while on hold, want 1", n)
	}
	// Moving into a folder that is there needs no menu, hold or not.
	if _, err := f.b.EnsureFolder(ctx, outlook, "Archive"); err != nil {
		t.Errorf("an existing folder was refused while on hold: %v", err)
	}
	if n := f.runner.calls(scripts.NewMailbox); n != 1 {
		t.Fatalf("New Mailbox ran for a folder that is there")
	}

	f.runner.state.MenuFail = ""
	clock = clock.Add(31 * time.Minute)
	if _, err := f.b.EnsureFolder(ctx, outlook, "2027/01"); err != nil {
		t.Fatalf("after the hold: %v", err)
	}
	if !f.runner.state.HasMailbox(outlook, "2027/01") {
		t.Error("the folder was not made after the hold")
	}
}
