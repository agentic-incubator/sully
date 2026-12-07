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
