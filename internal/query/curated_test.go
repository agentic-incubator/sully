package query

import (
	"slices"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/view"
)

// D6: the two kinds of bulk mail with no rule before 0.2.0. Every line is made up.
func TestNewslettersAndPromotions(t *testing.T) {
	for _, tc := range []struct {
		subject, from string
		bulk, list    bool
		count         int
		newsletter    bool
		promotion     bool
	}{
		// Promotions sell.
		{"20% off everything this weekend", "news@shop.example", true, true, 5, false, true},
		{"Flash sale: 48 hours only", "hello@shop.example", true, true, 5, false, true},
		{"Your coupon is inside", "hello@shop.example", true, true, 1, false, true},
		{"New arrivals for winter", "style@shop.example", true, true, 9, false, true},
		{"Fresh picks for you", "deals@shop.example", true, true, 9, false, true}, // the address says so
		{"Today's deals", "deals@shop.example", true, true, 30, false, true},
		{"Up to 50 percent off coats", "hello@shop.example", true, false, 1, false, true},
		// Not bulk: a person who writes "sale" is not a promotion.
		{"Garage sale on Saturday", "riley@tailspin.example", false, false, 1, false, false},
		// A security notice is never an offer.
		{"Last chance to verify your account", "security@shop.example", true, false, 3, false, false},
		// "sale" is a whole word: a company called Salesforce is not selling.
		{"Salesforce weekly digest", "digest@salesforce.example", true, true, 4, true, false},

		// Newsletters say what they are, or come steadily from a list through a person's address.
		{"Go Digest #300: release notes", "digest@godigest.example", true, true, 12, true, false},
		{"Climate Monthly: issue 40", "news@climate.example", true, true, 6, true, false},
		{"The Friday newsletter", "team@app.example", true, true, 1, true, false},
		{"On compost", "maya@gardenpost.example", true, true, 2, true, false},
		// Once is not steady, and a list with no newsletter words is not enough.
		{"Welcome to the community", "welcome@community.example", true, true, 1, false, false},
		// A notice from a machine is not a newsletter, however often it writes.
		{"[example-org/widgets] Run failed: CI - main", "notifications@github.example", true, true, 40, false, false},
		// Receipts, bookings, deliveries and security mail are what they are.
		{"Your StreamCo subscription payment", "billing@streamco.example", true, true, 5, false, false},
		{"Your order has shipped", "news@shop.example", true, true, 5, false, false},
		{"Your hotel reservation is confirmed", "letters@tailspin-hotels.example", true, true, 3, false, false},
		// Not bulk is never a newsletter.
		{"Our newsletter draft", "lee@fabrikam.example", false, false, 4, false, false},
	} {
		if got := IsPromotion(tc.bulk, tc.subject, tc.from); got != tc.promotion {
			t.Errorf("IsPromotion(%q from %s) = %v, want %v", tc.subject, tc.from, got, tc.promotion)
		}
		if got := IsNewsletter(tc.bulk, tc.list, tc.count, tc.subject, tc.from); got != tc.newsletter {
			t.Errorf("IsNewsletter(%q from %s) = %v, want %v", tc.subject, tc.from, got, tc.newsletter)
		}
	}
}

// curatedMailbox is the made-up mailbox with the mail the curated views need on top: a code host's
// notices and its marketing, a shop's offers, a small newsletter, a calendar invitation.
func curatedMailbox(t *testing.T) *mailbox {
	mb := newMailbox(t)
	g := "INBOX"
	octo := func(local string) bridge.Address {
		return bridge.Address{Name: "Code Host", Email: local + "@github.com"}
	}
	mb.put(msg{account: "g", folder: g, id: "gh1@github.com", from: octo("notifications"),
		to: []bridge.Address{{Email: "ci_activity@noreply.github.com"}}, cc: []bridge.Address{dana},
		subject: "[example-org/widgets] Run failed: CI - main", at: ago(day), listID: "<widgets.example-org.github.com>"})
	mb.put(msg{account: "g", folder: g, id: "gh2@github.com", from: octo("notifications"), to: []bridge.Address{dana},
		subject: "[example-org/widgets] Fix the parser (PR #12)", at: ago(2 * day), listID: "<widgets.example-org.github.com>"})
	mb.put(msg{account: "g", folder: g, id: "gh3@github.com", from: octo("events"), to: []bridge.Address{dana},
		subject: "Last chance: save 50% on conference tickets", at: ago(3 * day), unsub: "<https://github.com/unsub>"})
	mb.put(msg{account: "g", folder: g, id: "gh4@github.com", from: bridge.Address{Name: "Mona", Email: "mona@github.com"},
		to: []bridge.Address{dana}, subject: "Coffee next week?", at: ago(3 * day)})
	mb.put(msg{account: "g", folder: g, id: "promo1@fabrikam-shop.example", from: bridge.Address{Name: "Fabrikam Shop", Email: "news@fabrikam-shop.example"},
		to: []bridge.Address{dana}, subject: "20% off everything this weekend", at: ago(2 * day), unsub: "<https://fabrikam-shop.example/unsub>"})
	for i, subject := range []string{"On compost", "On seeds"} {
		mb.put(msg{account: "g", folder: g, id: "garden" + string(rune('a'+i)) + "@gardenpost.example",
			from: bridge.Address{Name: "Maya at Garden Post", Email: "maya@gardenpost.example"}, to: []bridge.Address{dana},
			subject: subject, at: ago(time.Duration(1+i*6) * day), listID: "<posts.gardenpost.example>"})
	}
	mb.put(msg{account: "g", folder: g, id: "welcome@community.example", from: bridge.Address{Name: "Community", Email: "welcome@community.example"},
		to: []bridge.Address{dana}, subject: "Welcome to the community", at: ago(4 * day), unsub: "<https://community.example/unsub>"})
	// A group, a job board and an app's news, from domains on the lists sully ships.
	mb.put(msg{account: "g", folder: g, id: "grp1@meetup.com", from: bridge.Address{Name: "Meetup", Email: "info@meetup.com"},
		to: []bridge.Address{dana}, subject: "New event in Garden Lovers", at: ago(2 * day), unsub: "<https://meetup.com/unsub>"})
	mb.put(msg{account: "g", folder: g, id: "job1@indeed.com", from: bridge.Address{Name: "Indeed", Email: "alert@indeed.com"},
		to: []bridge.Address{dana}, subject: "3 new jobs for gardener", at: ago(5 * day), unsub: "<https://indeed.com/unsub>"})
	mb.put(msg{account: "g", folder: g, id: "app1@figma.com", from: bridge.Address{Name: "Figma", Email: "updates@figma.com"},
		to: []bridge.Address{dana}, subject: "What we shipped in December", at: ago(6 * day), unsub: "<https://figma.com/unsub>"})
	mb.put(msg{account: "g", folder: g, id: "app2@figma.com", from: bridge.Address{Name: "Figma", Email: "offers@figma.com"},
		to: []bridge.Address{dana}, subject: "Save 30% on a yearly plan, ends tonight", at: ago(6 * day), unsub: "<https://figma.com/unsub>"})
	mb.put(msg{account: "g", folder: g, id: "inv1@northwind.example", from: priya, to: []bridge.Address{dana}, subject: "Site visit",
		at: ago(4 * day), atts: []bridge.Attachment{{Part: "2", Filename: "invite.ics", MIMEType: "text/calendar", Size: 2_000}}})
	if err := mb.db.RebuildSenderStats(ctx); err != nil {
		t.Fatal(err)
	}
	return mb
}

// R-CUR-1 to R-CUR-3: every curated view works on the made-up mailbox, with no setup.
func TestEveryCuratedView(t *testing.T) {
	mb := curatedMailbox(t)
	e := mb.engine(Options{})
	curated, lists := view.Curated()
	s := view.Load(view.Source{Curated: curated, ShippedLists: lists, Lists: map[string][]string{"vip": {"*@acme.example"}}})
	if len(s.Problems) > 0 {
		t.Fatal(s.Problems)
	}
	ids := func(name string) []string {
		res := run(t, e, s, name, ViewOptions{Limit: 1000})
		var out []string
		for _, g := range res.Groups {
			for _, m := range g.Messages {
				out = append(out, mb.messageID(m.ID))
			}
		}
		return out
	}
	for _, tc := range []struct {
		name     string
		has, not []string
		only     func(MessageSummary) bool
	}{
		{name: "by year", has: []string{"k1@northwind.example", "status119@contoso.example", "domain1@fabrikam-domains.example"},
			not: []string{"k2@example.com", "t1@acme.example", "d1@example.com", "x1@litware.example"}},
		{name: "by month", has: []string{"k5@northwind.example", "status100@contoso.example"}, not: []string{"domain1@fabrikam-domains.example"}},
		{name: "by week", has: []string{"k5@northwind.example", "r1@tailspin.example"}, not: []string{"status010@contoso.example"}},
		{name: "by sender", has: []string{"k5@northwind.example"}, not: []string{"status040@contoso.example"}},
		{name: "by company", has: []string{"s1@acme.example"}},
		{name: "vips", has: []string{"s1@acme.example", "m1@acme.example", "o1@acme.example"}, not: []string{"c1@acme.example", "k5@northwind.example"}},
		{name: "from people", has: []string{"k5@northwind.example", "r1@tailspin.example", "gh4@github.com", "inv1@northwind.example"},
			not: []string{"gh1@github.com", "deals00@shop.example", "k4@example.com", "n1@example.com"}},
		{name: "newsletters", has: []string{"digest00@godigest.example", "gardena@gardenpost.example", "gardenb@gardenpost.example"},
			not: []string{"deals00@shop.example", "gh1@github.com", "welcome@community.example", "stream00@streamco.example", "promo1@fabrikam-shop.example"}},
		{name: "promotions", has: []string{"deals00@shop.example", "promo1@fabrikam-shop.example", "gh3@github.com"},
			not: []string{"digest00@godigest.example", "gh1@github.com"}},
		{name: "receipts", has: []string{"rc1@fablebooks.example", "rf1@contoso-air.example"}, not: []string{"k5@northwind.example"}},
		{name: "subscriptions", has: []string{"digest00@godigest.example", "deals00@shop.example", "bill00@northwind-internet.example"},
			not: []string{"k5@northwind.example", "welcome@community.example"}},
		{name: "travel", has: []string{"f1@contoso-air.example", "h1@tailspin-hotels.example"}, not: []string{"sh1@fabrikam.example"}},
		{name: "deliveries", has: []string{"sh1@fabrikam.example", "sh2@northwind-parcel.example"}, not: []string{"f1@contoso-air.example"}},
		{name: "invitations", has: []string{"inv1@northwind.example"}, not: []string{"k3@northwind.example"}},
		{name: "attachments", has: []string{"k3@northwind.example", "inv1@northwind.example", "rc1@fablebooks.example"}, not: []string{"k5@northwind.example"}},
		{name: "security", has: []string{"sec1@contoso.example", "sec2@contoso.example", "sec3@accounts.example.com"}, not: []string{"f1@contoso-air.example"}},
		{name: "developer notifications", has: []string{"gh1@github.com", "gh2@github.com"},
			not: []string{"gh3@github.com", "gh4@github.com", "digest00@godigest.example"}},
		{name: "community and groups", has: []string{"grp1@meetup.com"}, not: []string{"job1@indeed.com", "welcome@community.example"}},
		{name: "jobs and career", has: []string{"job1@indeed.com"}, not: []string{"grp1@meetup.com"}},
		{name: "product news", has: []string{"app1@figma.com"}, not: []string{"app2@figma.com", "job1@indeed.com"}},
		{name: "waiting on a reply", has: []string{"v4@example.com", "l1@example.com"}, not: []string{"k5@northwind.example", "v3@fabrikam.example"}},
		{name: "needs you", has: []string{"k5@northwind.example", "s1@acme.example"}, not: []string{"deals00@shop.example"}},
		{name: "unread", has: []string{"k5@northwind.example", "deals00@shop.example"}, not: []string{"k1@northwind.example"}},
	} {
		got := ids(tc.name)
		if len(got) == 0 {
			t.Errorf("the curated view %q shows nothing", tc.name)
			continue
		}
		for _, id := range tc.has {
			if !slices.Contains(got, id) {
				t.Errorf("%q leaves out %s", tc.name, id)
			}
		}
		for _, id := range tc.not {
			if slices.Contains(got, id) {
				t.Errorf("%q shows %s", tc.name, id)
			}
		}
	}
	// Every curated view has a row in the table above.
	if names := s.Names(); len(names) != 23 {
		t.Errorf("there are %d curated views, the test covers 23: %v", len(names), names)
	}
}

// messageID is the Message-ID of a message in the index, for tests that name fixture mail.
func (mb *mailbox) messageID(id int64) string {
	mb.t.Helper()
	for mid, n := range mb.ids {
		if n == id {
			return mid
		}
	}
	mb.t.Fatalf("message %d is not one the fixture put", id)
	return ""
}
