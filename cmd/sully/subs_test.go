package main

import (
	"fmt"
	"os"
	"path/filepath"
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
			fromName: "Contoso Billing", received: day, headers: map[string]string{"List-Unsubscribe": "<mailto:stop@contoso.example>"}})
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

// TestSubsPage checks `sully subs --page`: every sender of list mail, A to Z under a heading for each
// letter, with the unsubscribe link each gave, written as Markdown and a page to brief.output_dir.
func TestSubsPage(t *testing.T) {
	w := newWorld(t)
	out := filepath.Join(t.TempDir(), "briefs")
	w.settings(briefSettings(out, ""))
	w.deliver(mail{subject: "deals", from: "deals@zephyr.example", unread: true, fromName: "Zephyr Deals", received: lastNovember,
		headers: map[string]string{"List-Unsubscribe": "<https://zephyr.example/out?u=(made-up)>", "List-Unsubscribe-Post": "List-Unsubscribe=One-Click"}})
	w.deliver(mail{subject: "news", from: "news@acorn.example", unread: true, fromName: "Acorn [News]", received: lastNovember.Add(-48 * time.Hour),
		headers: map[string]string{"List-Unsubscribe": "<mailto:leave@acorn.example>", "List-Id": "<news.acorn.example>"}})
	w.deliver(mail{account: applemailtest.OutlookAccount, subject: "deals at work", from: "deals@zephyr.example", unread: true, fromName: "Zephyr Deals",
		received: lastNovember.Add(-time.Hour), headers: map[string]string{"List-Unsubscribe": "<https://zephyr.example/out?u=(made-up)>"}})
	w.deliver(mail{subject: "hello", from: "riley@fabrikam.example", fromName: "Riley Chen", received: lastNovember})
	w.deliver(mail{subject: "notice", from: "notices@quarry.example", fromName: "Quarry Notices", received: lastNovember,
		headers: map[string]string{"List-Id": "<notices.quarry.example>"}}) // list mail with no way out: left out
	w.deliver(mail{subject: "Invoice 12 for the class", from: "jane@pottery.example", fromName: "Jane Potter", received: lastNovember})
	w.ok("sync")

	w.deliver(mail{subject: "offers", from: "offers@mail.zephyr.example", unread: true, fromName: "Zephyr Offers", received: lastNovember.Add(-72 * time.Hour),
		headers: map[string]string{"List-Unsubscribe": "<https://zephyr.example/offers-out>"}})
	w.deliver(mail{subject: "last issue", from: "news@bygone.example", fromName: "Bygone Weekly", received: lastNovember.AddDate(-1, 0, 0),
		headers: map[string]string{"List-Unsubscribe": "<https://bygone.example/out>"}})
	w.ok("sync")

	// By default: the last two years, and senders with two mails or more in them.
	res := w.showing(exitOK, "subs", "--page")
	if !strings.HasPrefix(res.stdout, "1 sender, A to Z") {
		t.Errorf("sully subs --page printed:\n%s", res.stdout)
	}

	res = w.showing(exitOK, "subs", "--page", "--all")
	if !strings.HasPrefix(res.stdout, "4 senders, A to Z") {
		t.Errorf("sully subs --page printed:\n%s", res.stdout)
	}
	found, _ := filepath.Glob(filepath.Join(out, "senders-*.md"))
	if len(found) != 1 {
		t.Fatalf("brief.output_dir holds %v, want one senders page", found)
	}
	name := strings.TrimSuffix(filepath.Base(found[0]), ".md")
	md, err := os.ReadFile(found[0])
	if err != nil {
		t.Fatal(err)
	}
	text := string(md)
	head := "| When | Who | What | A month | Opened | Count | Link |\n| --- | --- | --- | ---: | ---: | ---: | --- |\n"
	acorn := strings.Index(text, "## A\n\n"+head+"| 13 Nov 2026 | **Acorn (News)** (news@acorn.example) | to "+applemailtest.GmailAddress+" | 1.0 | never | 1 | [unsubscribe](mailto:leave@acorn.example) |\n")
	// One company's two addresses share a row, each with its own way out.
	zephyr := strings.Index(text, "## Z\n\n"+head+"| 15 Nov 2026 | **Zephyr Deals** (1 deals@zephyr.example, 2 offers@mail.zephyr.example) | to "+
		applemailtest.GmailAddress+" and "+applemailtest.OutlookAddress+" | 3.0 | never | 3 | [unsubscribe 1](https://zephyr.example/out?u=%28made-up%29) [unsubscribe 2](https://zephyr.example/offers-out) |\n")
	if acorn < 0 || zephyr < acorn || strings.Contains(text, "Riley") ||
		!strings.Contains(text, "## Can't unsubscribe (2)\n") ||
		!strings.Contains(text, "| 15 Nov 2026 | **Jane Potter** (jane@pottery.example) | to "+applemailtest.GmailAddress+" · probably a vendor · **careful**: sends receipts | 1.0 | all | 1 |\n") ||
		!strings.Contains(text, "## Loudest you never open\n") || !strings.Contains(text, "3 companies gave a way out. You never opened mail from 2 of them, and 1 sent nothing in the last 90 days.") ||
		!strings.Contains(text, "## Gone quiet (1)\n") || strings.Index(text, "Bygone") < zephyr ||
		!strings.Contains(text, "| **Quarry Notices** (notices@quarry.example) |") ||
		strings.Index(text, "Quarry") < zephyr {
		t.Errorf("the page is not A to Z, or lists a person:\n%s", text)
	}
	page, err := os.ReadFile(filepath.Join(out, name+".html"))
	if err != nil || !strings.Contains(string(page), `href="mailto:leave@acorn.example"`) {
		t.Errorf("the page = %v, %s", err, page)
	}

	w.showing(exitUsage, "subs", "--since", "30d")
	w.showing(exitUsage, "subs", "--page", "--all", "--min", "3")
}
