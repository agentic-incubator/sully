package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge/applemail/applemailtest"
)

// TestSubsByAccount checks that `sully subs` says which inbox each sender writes to once there is more
// than one: grouped by account in words, and an "accounts" list in --json.
func TestSubsByAccount(t *testing.T) {
	w := newWorld(t)
	list := map[string]string{"List-Unsubscribe": "<https://northwind.example/unsubscribe?u=made-up>", "List-Id": "<news.northwind.example>"}
	// A weekly newsletter to the Gmail account, and once to the work account as well.
	for i := range 4 {
		w.deliver(mail{subject: fmt.Sprint("news ", i), from: "news@northwind.example", fromName: "Northwind News",
			received: lastNovember.Add(time.Duration(i-3) * 7 * 24 * time.Hour), headers: list})
	}
	w.deliver(mail{account: applemailtest.OutlookAccount, subject: "news at work", from: "news@northwind.example", fromName: "Northwind News",
		received: lastNovember.Add(-24 * time.Hour), headers: list})
	// A monthly bill to the work account only.
	for i, day := range []time.Time{
		time.Date(2026, 9, 10, 9, 0, 0, 0, time.UTC), time.Date(2026, 10, 10, 9, 0, 0, 0, time.UTC), time.Date(2026, 11, 10, 9, 0, 0, 0, time.UTC),
	} {
		w.deliver(mail{account: applemailtest.OutlookAccount, subject: fmt.Sprint("your receipt ", i), from: "billing@contoso.example",
			fromName: "Contoso Billing", received: day})
	}
	w.ok("sync")

	v := w.showingObject(exitOK, "subs", "--json")
	checkKeys(t, "subs --json", v)
	subs := path(t, v, "subscriptions").([]any)
	if len(subs) != 2 {
		t.Fatalf("subs --json lists %d senders, want the newsletter and the bill: %v", len(subs), v)
	}
	accountsOf := func(s any) string {
		var names []string
		for _, a := range path(t, s, "accounts").([]any) {
			names = append(names, a.(string))
		}
		return strings.Join(names, " ")
	}
	news, bill := subs[0], subs[1]
	if path(t, news, "email") != "news@northwind.example" || accountsOf(news) != applemailtest.GmailAddress+" "+applemailtest.OutlookAddress {
		t.Errorf("the newsletter = %v, want both accounts, Gmail first", news)
	}
	if path(t, bill, "email") != "billing@contoso.example" || accountsOf(bill) != applemailtest.OutlookAddress {
		t.Errorf("the bill = %v, want the work account only", bill)
	}
	renewals := path(t, v, "renewals").([]any)
	if len(renewals) != 1 || accountsOf(renewals[0]) != applemailtest.OutlookAddress {
		t.Errorf("the renewals = %v", renewals)
	}

	res := w.showing(exitOK, "subs")
	want := "To " + applemailtest.GmailAddress + "\n\n" +
		"Northwind News <news@northwind.example>\n" +
		"    weekly, 5 mails, last on 2026-11-15, 0% never opened\n" +
		"    unsubscribe: https://northwind.example/unsubscribe?u=made-up\n" +
		"    also writes to " + applemailtest.OutlookAddress + "\n" +
		"\n" +
		"To " + applemailtest.OutlookAddress + "\n\n" +
		"Contoso Billing <billing@contoso.example>\n"
	if !strings.HasPrefix(res.stdout, want) {
		t.Errorf("sully subs printed:\n%s\nwant it to start with:\n%s", res.stdout, want)
	}

	due := w.showing(exitOK, "subs", "--renewals")
	if !strings.Contains(due.stdout, "Contoso Billing <billing@contoso.example>\n") ||
		!strings.Contains(due.stdout, "    to: "+applemailtest.OutlookAddress+"\n    looks due again around 2026-12-10") {
		t.Errorf("sully subs --renewals printed:\n%s", due.stdout)
	}
}

func TestAccountList(t *testing.T) {
	for in, want := range map[string]string{
		"":                            "no account that is turned on",
		"a@example.com":               "a@example.com",
		"a@example.com b@example.com": "a@example.com and b@example.com",
		"a@example.com b@example.com c@example.com": "a@example.com, b@example.com and c@example.com",
	} {
		if got := accountList(strings.Fields(in)); got != want {
			t.Errorf("accountList(%q) = %q, want %q", in, got, want)
		}
	}
}
