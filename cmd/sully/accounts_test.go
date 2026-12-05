package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/agentic-incubator/sully/internal/bridge/applemail/applemailtest"
)

func TestAccounts(t *testing.T) {
	w := newWorld(t)

	list := w.ok("accounts")
	for _, want := range []string{
		"ACCOUNT", "PROVIDER", "MAIL APP", "USED BY SULLY",
		applemailtest.GmailAddress, "gmail", applemailtest.OutlookAddress, "outlook", "Apple Mail",
		applemailtest.OtherAddress, "no (sully works with Gmail and Outlook only)",
	} {
		if !strings.Contains(list.stdout, want) {
			t.Errorf("sully accounts does not show %q:\n%s", want, list.stdout)
		}
	}
	// Looking at the accounts is not a sync: it must not draw the line between old mail and new.
	if since := w.filingSince(); since != "" {
		t.Errorf("sully accounts set filing-since to %q", since)
	}

	v := w.object(exitOK, "accounts", "--json")
	if path(t, v, "client") != "applemail" {
		t.Errorf("client = %v", path(t, v, "client"))
	}
	type row struct {
		provider      string
		on, supported bool
	}
	got := map[string]row{}
	for _, a := range path(t, v, "accounts").([]any) {
		got[path(t, a, "email").(string)] = row{path(t, a, "provider").(string), path(t, a, "on").(bool), path(t, a, "supported").(bool)}
		if path(t, a, "client") != "applemail" {
			t.Errorf("account client = %v", path(t, a, "client"))
		}
	}
	want := map[string]row{
		applemailtest.GmailAddress:   {"gmail", true, true},
		applemailtest.OutlookAddress: {"outlook", true, true},
		applemailtest.OtherAddress:   {"other", false, false},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("accounts --json = %v, want %v", got, want)
	}

	// Choosing one account writes it to the settings and turns the other off at once.
	use := w.ok("accounts", "use", strings.ToUpper(applemailtest.OutlookAddress))
	if !strings.Contains(use.stdout, "sully now works with: "+applemailtest.OutlookAddress) {
		t.Errorf("accounts use printed:\n%s", use.stdout)
	}
	if got := w.setting("accounts.use"); got != applemailtest.OutlookAddress {
		t.Errorf("accounts.use = %q", got)
	}
	v = w.object(exitOK, "accounts", "--json")
	for _, a := range path(t, v, "accounts").([]any) {
		if on, email := path(t, a, "on").(bool), path(t, a, "email"); on != (email == applemailtest.OutlookAddress) {
			t.Errorf("after choosing Outlook only, %v is on=%v", email, on)
		}
	}
	if v := w.object(exitOK, "sync", "--json"); path(t, v, "accounts") != float64(1) {
		t.Errorf("sync read %v accounts, want 1", path(t, v, "accounts"))
	}

	// Mistakes change nothing and say what to do.
	nobody := w.sully("accounts", "use", "nobody@example.org")
	if nobody.code != exitFailure || !strings.Contains(nobody.stderr, "has no account nobody@example.org") || !strings.Contains(nobody.stderr, applemailtest.GmailAddress) {
		t.Errorf("unknown account: exit %d, stderr %q", nobody.code, nobody.stderr)
	}
	other := w.sully("accounts", "use", applemailtest.OtherAddress)
	if other.code != exitFailure || !strings.Contains(other.stderr, "not a Gmail or Outlook account") {
		t.Errorf("other provider: exit %d, stderr %q", other.code, other.stderr)
	}
	if res := w.sully("accounts", "use"); res.code != exitUsage {
		t.Errorf("accounts use with nothing: exit %d", res.code)
	}
	if got := w.setting("accounts.use"); got != applemailtest.OutlookAddress {
		t.Errorf("after the mistakes accounts.use = %q", got)
	}

	all := w.ok("accounts", "use", "--all")
	if !strings.Contains(all.stdout, "every Gmail and Outlook account") {
		t.Errorf("accounts use --all printed:\n%s", all.stdout)
	}
	v = w.object(exitOK, "accounts", "--json")
	for _, a := range path(t, v, "accounts").([]any) {
		if on, supported := path(t, a, "on"), path(t, a, "supported"); on != supported {
			t.Errorf("after --all, %v is on=%v", path(t, a, "email"), on)
		}
	}
	w.onlyEnsureAndMove()
}
