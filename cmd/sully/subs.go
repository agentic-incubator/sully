package main

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/query"
	"github.com/agentic-incubator/sully/internal/store"
)

var subsCommand = command{
	name: "subs",
	usage: []usageLine{
		{"subs [--renewals] [--limit N] [--json]", "newsletters, shops and services that keep writing to you"},
		{"subs --page [--since DATE] [--min N] [--all] [--json]", "list senders, A to Z, with unsubscribe links"},
		{"subs --gmail-filters FILE", "write Gmail filters for list mail, for you to import"},
	},
	notes: "For each sender that keeps writing and gave a way to unsubscribe, sully shows how often they write,\n" +
		"when they last did, how much of their mail you never opened, and that unsubscribe link. Senders that\n" +
		"gave no link are listed apart at the end, under \"Can't unsubscribe\". sully only shows the link.\n" +
		"It never opens it and never unsubscribes for you: that stays your choice.\n\n" +
		"With more than one account, the senders are grouped by the account they write to most, and a sender\n" +
		"who writes to more than one says so. In --json, \"accounts\" lists them, the busiest first.\n\n" +
		"  --renewals   only the ones that look about to charge again in the next 30 days. The dates are\n" +
		"               guesses from the rhythm of past receipts, not from what any mail says.\n" +
		"  --limit N    how many senders to show (50 unless you say otherwise)\n" +
		"  --page       write the senders of newsletters and other list mail, A to Z, grouped by company,\n" +
		"               with the unsubscribe link each gave, how often they write, how much you opened,\n" +
		"               and a warning for those that send receipts, deliveries, travel or security mail,\n" +
		"               to a Markdown file and a page in brief.output_dir. By default it covers the last\n" +
		"               2 years and senders with at least 2 mails in that time\n" +
		"  --since DATE with --page: only mail since then, like 2026-01-01 or 90d (2 years otherwise)\n" +
		"  --min N      with --page: only senders with at least N mails in that time (2 otherwise)\n" +
		"  --all        with --page: every sender sully has seen, from all its mail\n" +
		"  --gmail-filters FILE\n" +
		"               write a file of Gmail filters, one per Gmail account, that you can load in Gmail\n" +
		"               (Settings > Filters and Blocked Addresses > Import filters). Each filter keeps one\n" +
		"               family of list mail out of the Inbox and labels it, like sully/Newsletters. It\n" +
		"               leaves out senders whose mail ever looked like a sign-in code, a receipt, a\n" +
		"               delivery or a booking, schools and public offices, and the senders on sully's\n" +
		"               keep list (some banks, meeting apps, and messages from people sent through social\n" +
		"               networks). Read the senders it lists before you import: sully writes the file\n" +
		"               only, and you choose what to import.\n\n" +
		"sully works this list out from its index after each `sully sync`. Nothing is changed.\n",
	run: runSubs,
}

// renewalWindow is how far ahead `sully subs` looks for a subscription that is about to charge again.
const renewalWindow = 30 * 24 * time.Hour

// subsLimit is how many senders `sully subs` shows unless asked otherwise.
const subsLimit = 50

// subsView is `sully subs --json`. Every list is always there.
type subsView struct {
	Subscriptions []subView `json:"subscriptions"`
	// NoLink is the senders that keep writing and never gave a way to unsubscribe: an exception to
	// look at, kept apart from the list of ways out.
	NoLink   []subView     `json:"no_link"`
	Renewals []renewalView `json:"renewals"`
}

// subView is one sender that keeps writing.
type subView struct {
	query.Subscription
	NeverOpened float64 `json:"never_opened"` // share of their mails that were never opened, 0 to 1
}

// renewalView is one subscription that looks about to charge again.
type renewalView struct {
	subView
	DueAt     time.Time `json:"due_at"`
	DaysUntil int       `json:"days_until"`
}

func viewOfSub(s query.Subscription) subView {
	return subView{Subscription: s, NeverOpened: math.Round((1-s.ReadRate)*100) / 100}
}

func runSubs(ctx context.Context, a *app, args []string) error {
	fs := a.flags()
	renewals := fs.Bool("renewals", false, "")
	limit := fs.Int("limit", subsLimit, "")
	asJSON := fs.Bool("json", false, "")
	page := fs.Bool("page", false, "")
	since := fs.String("since", "", "")
	minimum := fs.Int("min", 0, "")
	all := fs.Bool("all", false, "")
	gmailFilters := fs.String("gmail-filters", "", "")
	if err := noWords(a.parse(fs, args)); err != nil {
		return err
	}
	if *gmailFilters != "" {
		if *page || *renewals || *asJSON || *since != "" || *minimum != 0 || *all {
			return usagef("--gmail-filters goes on its own: sully subs --gmail-filters FILE")
		}
		l, err := a.lookup()
		if err != nil {
			return err
		}
		return runGmailFilters(ctx, a, l, *gmailFilters)
	}
	if (*since != "" || *minimum != 0 || *all) && !*page {
		return usagef("--since, --min and --all go with --page")
	}
	if *all && (*since != "" || *minimum != 0) {
		return usagef("--all lists every sender; leave out --since and --min")
	}
	if *minimum < 0 {
		return usagef("--min takes a number of mails, like 2")
	}
	if *page && *renewals {
		return usagef("--page lists every sender; --renewals is for the plain list")
	}
	if *limit <= 0 {
		return usagef("--limit takes a number of senders, like 50")
	}
	l, err := a.lookup()
	if err != nil {
		return err
	}
	if *page {
		return runSendersPage(ctx, a, l, pageSpan{since: *since, min: *minimum, all: *all}, *asJSON)
	}
	subs, err := l.q.Subscriptions(ctx, query.SubFilters{Limit: *limit, WithLink: true})
	if err != nil {
		return err
	}
	noLink, err := l.q.Subscriptions(ctx, query.SubFilters{Limit: *limit, WithoutLink: true})
	if err != nil {
		return err
	}
	due, err := l.q.Renewals(ctx, renewalWindow)
	if err != nil {
		return err
	}
	view := subsView{Subscriptions: []subView{}, NoLink: []subView{}, Renewals: []renewalView{}}
	for _, s := range subs {
		view.Subscriptions = append(view.Subscriptions, viewOfSub(s))
	}
	for _, s := range noLink {
		view.NoLink = append(view.NoLink, viewOfSub(s))
	}
	for _, r := range due {
		view.Renewals = append(view.Renewals, renewalView{subView: viewOfSub(r.Subscription), DueAt: r.DueAt, DaysUntil: r.DaysUntil})
	}
	if *asJSON {
		return a.printJSON(view)
	}

	if *renewals {
		if len(view.Renewals) == 0 {
			a.out("Nothing looks about to charge again in the next 30 days.\n")
			return nil
		}
		// Name the account when the senders sully knows of write to more than one.
		several := manyAccounts(view.Subscriptions) || manyAccounts(view.Renewals)
		for _, r := range view.Renewals {
			printSub(a, r.subView)
			if several {
				a.out("    to: %s\n", accountList(r.Accounts))
			}
			a.out("    looks due again around %s (%s)\n", r.DueAt.In(a.zone).Format("2006-01-02"), inDays(r.DaysUntil))
		}
		a.out("\nThese dates are guesses from the rhythm of past receipts.\n")
		return nil
	}
	if len(view.Subscriptions) == 0 && len(view.NoLink) == 0 {
		a.out("sully sees no sender that keeps writing to you yet.\n")
		if at, _ := l.db.Meta(ctx, metaSenderStats); at == "" {
			a.out("It works the list out after a sync: run `sully sync`, then ask again.\n")
		}
		return nil
	}
	printByAccount(a, view.Subscriptions)
	if len(view.Subscriptions) > 0 {
		a.out("\n%s. sully shows the unsubscribe links and never opens them.\n", count(len(view.Subscriptions), "sender"))
	}
	if len(view.NoLink) > 0 {
		a.out("\nCan't unsubscribe (%d): these keep writing and never gave a way out\n\n", len(view.NoLink))
		for _, s := range view.NoLink {
			printSub(a, s)
		}
	}
	if n := len(view.Renewals); n > 0 {
		a.out("%s about to charge again: sully subs --renewals\n", looks(n))
	}
	return nil
}

// printSub shows one sender in three lines: who, how they write, and their unsubscribe link.
func printSub(a *app, s subView) {
	who := plain(s.Email)
	if name := plain(s.Name); name != "" {
		who = name + " <" + who + ">"
	}
	a.out("%s\n", who)
	a.out("    %s, %s, last on %s, %d%% never opened\n", s.Cadence, count(s.Count, "mail"),
		s.LastSeen.In(a.zone).Format("2006-01-02"), int(math.Round(s.NeverOpened*100)))
	if link := plain(s.UnsubscribeLink); link != "" {
		a.out("    unsubscribe: %s\n", link)
	}
}

// printByAccount shows the senders. With one account it is a plain list, most mail first. With more,
// each account gets a heading and its senders below it, most mail first: a sender goes under the account
// they write to most, and the other accounts they write to are named under them. Accounts come in the
// order of their busiest sender.
func printByAccount(a *app, subs []subView) {
	if !manyAccounts(subs) {
		for _, s := range subs {
			printSub(a, s)
		}
		return
	}
	var order []string
	groups := map[string][]subView{}
	for _, s := range subs {
		main := mainAccount(s)
		if _, ok := groups[main]; !ok {
			order = append(order, main)
		}
		groups[main] = append(groups[main], s)
	}
	for i, account := range order {
		if i > 0 {
			a.out("\n")
		}
		if account == "" {
			a.out("To no account that is turned on\n\n")
		} else {
			a.out("To %s\n\n", plain(account))
		}
		for _, s := range groups[account] {
			printSub(a, s)
			if len(s.Accounts) > 1 {
				a.out("    also writes to %s\n", accountList(s.Accounts[1:]))
			}
		}
	}
}

// mainAccount is the account a sender writes to most, or "" when sully knows of none.
func mainAccount(s subView) string {
	if len(s.Accounts) == 0 {
		return ""
	}
	return s.Accounts[0]
}

// manyAccounts reports whether the senders between them write to more than one account.
func manyAccounts[T interface{ accounts() []string }](subs []T) bool {
	seen := map[string]bool{}
	for _, s := range subs {
		for _, account := range s.accounts() {
			seen[account] = true
		}
	}
	return len(seen) > 1
}

func (s subView) accounts() []string { return s.Accounts }

// accountList names accounts in plain words: "a", "a and b", "a, b and c".
func accountList(accounts []string) string {
	names := make([]string, len(accounts))
	for i, account := range accounts {
		names[i] = plain(account)
	}
	switch len(names) {
	case 0:
		return "no account that is turned on"
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

func inDays(n int) string {
	switch n {
	case 0:
		return "today"
	case 1:
		return "tomorrow"
	}
	return sprintf("in %d days", n)
}

func looks(n int) string {
	if n == 1 {
		return "1 looks"
	}
	return sprintf("%d look", n)
}

// metaSenderStats is where sully's index remembers when the list of senders was last worked out.
const metaSenderStats = "sender_stats_at"

// senderStatsEvery is how often the list of senders is worked out again when nothing forces it.
const senderStatsEvery = 24 * time.Hour

// refreshSenderStats works out again who writes how often, which `sully subs` and the model's tools
// read. It does so once a day, or at once when force is set. It reads and writes sully's index only.
func refreshSenderStats(ctx context.Context, db *store.DB, now time.Time, force bool) error {
	if !force {
		last, _ := db.Meta(ctx, metaSenderStats)
		if at, err := time.Parse(time.RFC3339, last); err == nil && now.Sub(at) < senderStatsEvery && !now.Before(at) {
			return nil
		}
	}
	if err := db.RebuildSenderStats(ctx); err != nil {
		return err
	}
	return db.SetMeta(ctx, metaSenderStats, now.UTC().Format(time.RFC3339))
}
