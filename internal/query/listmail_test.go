package query

import (
	"slices"
	"testing"

	"github.com/agentic-incubator/sully/internal/bridge"
)

func TestListSenders(t *testing.T) {
	mb := newMailbox(t)
	e := mb.engine(Options{})

	got, err := e.ListSenders(ctx, ago(5*day), fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]ListSender{}
	for _, s := range got {
		by[s.Email] = s
	}
	// Five daily deals in five days: the count is exact, the link is the web one.
	deals := by["deals@shop.example"]
	if deals.Count != 5 || deals.UnsubscribeLink != "https://shop.example/unsub" || deals.UnsubscribeOneClick ||
		deals.LatestID != mb.id("deals00@shop.example") {
		t.Errorf("deals = %+v", deals)
	}
	// Five days of deals: the first came four days before the last, and no more were opened than came.
	if gap := deals.LastSeen.Sub(deals.FirstSeen); gap < 3*day || gap > 5*day || deals.Opened < 0 || deals.Opened > deals.Count || deals.Needed != "" {
		t.Errorf("deals first, last, opened, needed = %v, %v, %d, %q", deals.FirstSeen, deals.LastSeen, deals.Opened, deals.Needed)
	}
	// A web link beats the mailto in the same header, and one-click comes with it.
	digest := by["digest@godigest.example"]
	if !slices.Equal(digest.Accounts, []string{meGmail}) {
		t.Errorf("digest accounts = %v", digest.Accounts)
	}
	if digest.Count != 1 || digest.UnsubscribeLink != "https://godigest.example/unsubscribe?u=123" || !digest.UnsubscribeOneClick {
		t.Errorf("digest = %+v", digest)
	}
	// Outside the span, people, and Dana herself are left out.
	for _, email := range []string{"news@climate.example", "billing@streamco.example", "alex@contoso.example", meGmail, meWork} {
		if _, ok := by[email]; ok {
			t.Errorf("%s should not be listed for the last five days", email)
		}
	}
	sorted := slices.Clone(got)
	SortAToZ(sorted)
	if !slices.EqualFunc(got, sorted, func(a, b ListSender) bool { return a.Email == b.Email }) {
		t.Errorf("not A to Z: %+v", got)
	}

	// A mailto is kept when it is the only way out, and never marked one-click.
	got, err = e.ListSenders(ctx, ago(13*day), ago(11*day))
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(got, func(s ListSender) bool { return s.Email == "news@climate.example" })
	if i < 0 || got[i].Count != 1 || got[i].UnsubscribeLink != "mailto:leave@climate.example?subject=unsubscribe" || got[i].UnsubscribeOneClick {
		t.Errorf("climate span = %+v", got)
	}

	// A sender of receipts is marked: unsubscribing may cost the person mail they need.
	got, err = e.ListSenders(ctx, ago(400*day), fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	i = slices.IndexFunc(got, func(s ListSender) bool { return s.Email == "billing@streamco.example" })
	if i < 0 || got[i].Needed != NeededReceipts {
		t.Errorf("streamco = %+v", got)
	}

	if _, err := e.ListSenders(ctx, fixedNow, ago(day)); err == nil {
		t.Error("a span that ends before it starts must fail")
	}
}

func TestSortAToZ(t *testing.T) {
	list := []ListSender{{Name: "zeta", Email: "z@x.example"}, {Email: "beta@x.example"}, {Name: "Alpha", Email: "a@x.example"}}
	SortAToZ(list)
	var order []string
	for _, s := range list {
		order = append(order, s.Email)
	}
	if want := []string{"a@x.example", "beta@x.example", "z@x.example"}; !slices.Equal(order, want) {
		t.Errorf("order = %v, want %v", order, want)
	}
}

func TestMessagesFrom(t *testing.T) {
	mb := newMailbox(t)
	mb.put(msg{account: "g", folder: "INBOX", id: "gh1@github.example", from: bridge.Address{Name: "Hub", Email: "notifications@github.example"},
		to: []bridge.Address{dana}, subject: "[o/r] Run failed", at: ago(2 * day)})
	mb.put(msg{account: "g", folder: "INBOX", id: "gh2@mail.github.example", from: bridge.Address{Name: "Hub", Email: "noreply@mail.github.example"},
		to: []bridge.Address{dana}, subject: "[o/r] PR merged", at: ago(day)})
	mb.put(msg{account: "g", folder: "INBOX", id: "fake@notgithub.example", from: bridge.Address{Name: "Lookalike", Email: "hi@notgithub.example"},
		to: []bridge.Address{dana}, subject: "[o/r] Totally real", at: ago(day)})
	e := mb.engine(Options{})

	got, err := e.MessagesFrom(ctx, ago(5*day), fixedNow, []string{"GitHub.example"})
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, m := range got {
		ids = append(ids, m.ID)
	}
	if want := []int64{mb.id("gh2@mail.github.example"), mb.id("gh1@github.example")}; !slices.Equal(ids, want) {
		t.Errorf("ids = %v, want %v (newest first, subdomain in, lookalike out)", ids, want)
	}
	if got, err := e.MessagesFrom(ctx, ago(5*day), fixedNow, nil); err != nil || len(got) != 0 {
		t.Errorf("no domains = %v, %v", got, err)
	}
}

func TestSubscriptionsWithLink(t *testing.T) {
	mb := newMailbox(t)
	e := mb.engine(Options{})
	all, err := e.Subscriptions(ctx, SubFilters{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	linked, err := e.Subscriptions(ctx, SubFilters{Limit: 50, WithLink: true})
	if err != nil {
		t.Fatal(err)
	}
	has := func(list []Subscription, email string) bool {
		return slices.ContainsFunc(list, func(s Subscription) bool { return s.Email == email })
	}
	if !has(all, "billing@northwind-internet.example") || has(linked, "billing@northwind-internet.example") {
		t.Errorf("the bill with no link: in all %v, in linked %v", has(all, "billing@northwind-internet.example"), has(linked, "billing@northwind-internet.example"))
	}
	for _, s := range linked {
		if s.UnsubscribeLink == "" {
			t.Errorf("%s has no link but is listed", s.Email)
		}
	}
	unlinked, err := e.Subscriptions(ctx, SubFilters{Limit: 50, WithoutLink: true})
	if err != nil || !has(unlinked, "billing@northwind-internet.example") || len(unlinked)+len(linked) != len(all) {
		t.Errorf("without a link = %v, %v (all %d, linked %d)", unlinked, err, len(all), len(linked))
	}
	if one, err := e.Subscriptions(ctx, SubFilters{Limit: 1, WithLink: true}); err != nil || len(one) != 1 || one[0].UnsubscribeLink == "" {
		t.Errorf("limit 1 with a link = %v, %v", one, err)
	}
}

// TestListSendersVendors checks the vendor guess: mail with no list header from an address a person
// could write from is listed when the person never wrote to it and its subjects look like receipts or
// its domain also sends list mail. Someone the person wrote to, answered, or works with is not.
func TestListSendersVendors(t *testing.T) {
	mb := newMailbox(t)
	in := func(id string, from bridge.Address, subject string, answered bool) {
		mb.put(msg{account: "g", folder: "INBOX", id: id, from: from, to: []bridge.Address{dana}, subject: subject, at: ago(day), answered: answered})
	}
	jane := bridge.Address{Name: "Jane Potter", Email: "jane@potterystudio.example"}
	sam := bridge.Address{Name: "Sam at Shop", Email: "sam@shop.example"} // shop.example sends list mail
	lee := bridge.Address{Name: "Lee Park", Email: "lee@shop.example"}
	kim := bridge.Address{Name: "Kim Ode", Email: "kim@studio.example"}
	in("v1@potterystudio.example", jane, "Invoice 88 for the class", false)
	in("v2@shop.example", sam, "Your new store credit", false)
	school := bridge.Address{Name: "Lincoln Elementary", Email: "office@lincoln.k12.example"}
	in("v3@lincoln.k12.example", school, "Receipt for the lunch account", false)
	in("p1@shop.example", lee, "Coffee on Friday?", false)
	in("p2@studio.example", kim, "Invoice for the photos", true) // answered
	mb.put(msg{account: "g", folder: "[Gmail]/Sent Mail", id: "s1@gmail.example", from: dana, to: []bridge.Address{lee},
		subject: "Re: hello", at: ago(3 * day), seen: true})
	mb.put(msg{account: "o", folder: "Inbox", id: "w1@contoso.example", from: bridge.Address{Name: "Ari Moss", Email: "ari@contoso.example"},
		to: []bridge.Address{danaWork}, subject: "Your invoice approval", at: ago(day)}) // a colleague
	e := mb.engine(Options{})

	got, err := e.ListSenders(ctx, ago(2*day), fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]ListSender{}
	for _, s := range got {
		by[s.Email] = s
	}
	// Receipts from a business's own domain make a vendor; a domain that only sends list mail, or a
	// school's, makes a business or organization.
	for email, want := range map[string]string{jane.Email: GuessVendor, sam.Email: GuessOrganization, school.Email: GuessOrganization} {
		if s, ok := by[email]; !ok || s.Guess != want || s.UnsubscribeLink != "" {
			t.Errorf("%s should be listed with the guess %q: %+v (listed %v)", email, want, s, ok)
		}
	}
	for _, email := range []string{lee.Email, kim.Email, "ari@contoso.example", "priya@northwind.example"} {
		if s, ok := by[email]; ok {
			t.Errorf("%s is a person and is listed: %+v", email, s)
		}
	}
	if deals := by["deals@shop.example"]; deals.Guess != "" || deals.Count == 0 {
		t.Errorf("list mail is not a guess: %+v", deals)
	}
}

func TestGuessLabelAndOrganizationDomain(t *testing.T) {
	if GuessLabel(GuessVendor) != "probably a vendor" || GuessLabel(GuessOrganization) != "probably a business or organization" || GuessLabel("") != "" {
		t.Error("the guess labels changed")
	}
	for domain, want := range map[string]bool{
		"lincoln.k12.example": true, "city.gov": true, "uni.ac.uk": true, "health.gov.au": true, "redcross.org": true,
		"shop.example": false, "org.example": false, "edu-shop.com": false,
	} {
		if got := organizationDomain(domain); got != want {
			t.Errorf("organizationDomain(%q) = %v, want %v", domain, got, want)
		}
	}
}

// One company's addresses share a domain, whatever the subdomain; a free mail domain names no company.
func TestCompanyDomain(t *testing.T) {
	for in, want := range map[string]string{
		"news.shop.example.com": "example.com",
		"example.com":           "example.com",
		"mail.shop.co.uk":       "shop.co.uk",
		"Shop.CO.UK.":           "shop.co.uk",
		"gmail.com":             "",
		"localhost":             "localhost",
	} {
		if got := CompanyDomain(in); got != want {
			t.Errorf("CompanyDomain(%q) = %q, want %q", in, got, want)
		}
	}
}
