package review

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/store"
)

// yearTotals builds the made-up year, reads it for purchases and computes 2025.
func yearTotals(t *testing.T) (*year, Totals) {
	t.Helper()
	y := buildYear(t)
	y.extract(t)
	totals, err := Compute(context.Background(), y.db.Reader(), 2025, ComputeOptions{Mail: y.engine(), Now: fixedNow, Currency: "USD"})
	if err != nil {
		t.Fatal(err)
	}
	return y, totals
}

func TestYear(t *testing.T) {
	y, totals := yearTotals(t)
	t.Run("money matches an independent sum", func(t *testing.T) { checkMoney(t, y, totals) })
	t.Run("subscriptions", func(t *testing.T) { checkSubscriptions(t, totals) })
	t.Run("travel", func(t *testing.T) { checkTravel(t, totals) })
	t.Run("mail", func(t *testing.T) { checkMail(t, y, totals) })
}

// checkMoney adds the fixture up again, straight from the list of receipts, without any of sully's
// own code: no parser, no duplicate rule, no SQL.
func checkMoney(t *testing.T, y *year, got Totals) {
	type sums struct {
		spent, refunded int64
		purchases       int
		refunds         int
		months          [12]int64
		categories      map[string]int64
		merchants       map[string]int64
		orders          map[string]int
		previous        map[string]int64
	}
	want := map[string]*sums{}
	receipts, repeats := 0, 0
	merchants := map[string]bool{}
	for _, p := range y.receipts {
		s := want[p.code]
		if s == nil {
			s = &sums{categories: map[string]int64{}, merchants: map[string]int64{}, orders: map[string]int{}, previous: map[string]int64{}}
			want[p.code] = s
		}
		switch {
		case p.at.Year() == 2024:
			if p.kind != KindRefund {
				s.previous[p.category] += p.cents()
			}
		case p.repeat:
			repeats++
		case p.kind == KindRefund:
			receipts++
			merchants[p.merchant] = true
			s.refunded += p.cents()
			s.refunds++
		default:
			receipts++
			merchants[p.merchant] = true
			s.spent += p.cents()
			s.purchases++
			s.months[p.at.Month()-1] += p.cents()
			s.categories[p.category] += p.cents()
			s.merchants[p.merchant] += p.cents()
			s.orders[p.merchant]++
		}
	}
	if receipts < 140 {
		t.Fatalf("the fixture has only %d receipts", receipts)
	}
	if got.Receipts != receipts || got.Repeats != repeats || got.Merchants != len(merchants) || got.Waiting != 0 {
		t.Errorf("receipts %d, repeats %d, merchants %d, waiting %d; want %d, %d, %d, 0",
			got.Receipts, got.Repeats, got.Merchants, got.Waiting, receipts, repeats, len(merchants))
	}
	if len(got.Money) != 2 || got.Money[0].Currency != "USD" || got.Money[1].Currency != "EUR" {
		t.Fatalf("currencies = %v, want USD then EUR, each with totals of its own", currencyCodes(got))
	}
	for _, c := range got.Money {
		w := want[c.Currency]
		if c.Spent != w.spent || c.Refunded != w.refunded || c.Net != w.spent-w.refunded || c.Purchases != w.purchases || c.RefundCount != w.refunds {
			t.Errorf("%s: spent %d, refunded %d, net %d, %d purchases, %d refunds; want %d, %d, %d, %d, %d", c.Currency,
				c.Spent, c.Refunded, c.Net, c.Purchases, c.RefundCount, w.spent, w.refunded, w.spent-w.refunded, w.purchases, w.refunds)
		}
		var months, categories int64
		for i, m := range c.Months {
			if m.Spent != w.months[i] || m.Month != time.Month(i+1) {
				t.Errorf("%s %s: spent %d, want %d", c.Currency, m.Month, m.Spent, w.months[i])
			}
			months += m.Spent
			for j, r := range m.Top {
				if r.Date.Month() != m.Month || r.Currency != c.Currency || (j > 0 && r.AmountMinor > m.Top[j-1].AmountMinor) {
					t.Errorf("%s %s: top purchases are wrong: %+v", c.Currency, m.Month, m.Top)
				}
			}
		}
		if len(c.Categories) != len(w.categories) {
			t.Errorf("%s: %d categories, want %d", c.Currency, len(c.Categories), len(w.categories))
		}
		permille := 0
		for i, cat := range c.Categories {
			if cat.Spent != w.categories[cat.Category] || cat.Previous != w.previous[cat.Category] {
				t.Errorf("%s %s: spent %d (was %d), want %d (was %d)", c.Currency, cat.Category, cat.Spent, cat.Previous,
					w.categories[cat.Category], w.previous[cat.Category])
			}
			if i > 0 && cat.Spent > c.Categories[i-1].Spent {
				t.Errorf("%s: categories are not largest first", c.Currency)
			}
			categories += cat.Spent
			permille += cat.Permille
		}
		// The months and the categories are two ways to cut the same money.
		if months != c.Spent || categories != c.Spent || permille < 995 || permille > 1005 {
			t.Errorf("%s: months add up to %d, categories to %d (%d thousandths), spent is %d", c.Currency, months, categories, permille, c.Spent)
		}
		for i, m := range c.Merchants {
			if m.Spent != w.merchants[m.Merchant] || m.Orders != w.orders[m.Merchant] {
				t.Errorf("%s %s: %d in %d orders, want %d in %d", c.Currency, m.Merchant, m.Spent, m.Orders, w.merchants[m.Merchant], w.orders[m.Merchant])
			}
			if i > 0 && m.Spent > c.Merchants[i-1].Spent {
				t.Errorf("%s: merchants are not largest first", c.Currency)
			}
		}
	}
	usd, eur := got.Money[0], got.Money[1]
	if !usd.HasPrevious || eur.HasPrevious {
		t.Errorf("only the dollars have a year before to compare with")
	}
	// The laptop sent three mails and is one purchase, the largest of the year.
	if len(usd.Biggest) != topBiggest || usd.Biggest[0].Description != "Fabrikam laptop" || usd.Biggest[0].AmountMinor != 189999 || usd.Biggest[1].AmountMinor != 142000 {
		t.Errorf("biggest purchases = %+v", usd.Biggest)
	}
	if usd.Biggest[0].ClientLink == "" || usd.Biggest[0].WebLink == "" {
		t.Errorf("a purchase must link back to its mail: %+v", usd.Biggest[0])
	}
	// The jacket's refund has the jacket's order number and is still a refund, not a repeat.
	if len(usd.Refunds) != 3 || usd.Refunds[0].Description != "Returned rain jacket" || usd.Refunds[0].AmountMinor != 18900 {
		t.Errorf("refunds = %+v", usd.Refunds)
	}
	if len(eur.Refunds) != 1 || eur.Refunds[0].AmountMinor != 14000 {
		t.Errorf("euro refunds = %+v", eur.Refunds)
	}
	// Nothing was converted: the euro hotel is in the euro totals only.
	if eur.Months[time.July-1].Top[0].AmountMinor != 126000 || usd.Months[time.July-1].Spent >= 126000 {
		t.Errorf("July: USD %d, EUR top %+v", usd.Months[time.July-1].Spent, eur.Months[time.July-1].Top)
	}
	// March had the insurance, a desk chair and the Denver bookings; November the laptop. July's
	// spending was in euros.
	if got := fmt.Sprint(usd.BigMonths, usd.Quietest); got != "[March November] July" {
		t.Errorf("months that stand out = %s", got)
	}
	if usd.MonthlyAverage != divRound(usd.Net, 12) {
		t.Errorf("monthly average = %d", usd.MonthlyAverage)
	}

	// For the accountant.
	groups := map[string]AccountantGroup{}
	for _, g := range got.Accountant {
		groups[g.Name+" "+g.Currency] = g
	}
	if g := groups["Donations USD"]; g.Receipts != 3 || g.Total != 35000 {
		t.Errorf("donations = %+v", g)
	}
	if g := groups["Health USD"]; g.Receipts != 3 || g.Total != 29000 {
		t.Errorf("health = %+v", g)
	}
	// Software subscriptions, plus the two work trips, which arrived in the work account.
	software := want["USD"].categories["Subscriptions and software"]
	if g := groups["Possible business costs USD"]; g.Receipts != 12+12+8+1+4 || g.Total != software+42000+54000+31000+23500 {
		t.Errorf("possible business costs = %+v, want %d", g, software+150500)
	}
	if len(got.Accountant) != 3 {
		t.Errorf("accountant groups = %+v", got.Accountant)
	}
}

func currencyCodes(t Totals) []string {
	var out []string
	for _, c := range t.Money {
		out = append(out, c.Currency)
	}
	return out
}

func checkSubscriptions(t *testing.T, got Totals) {
	s := got.Subscriptions
	names := func(list []Subscription) string {
		var out []string
		for _, s := range list {
			out = append(out, fmt.Sprintf("%s %s %d", s.Merchant, s.Cadence, s.LastAmount))
		}
		return strings.Join(out, "; ")
	}
	if got := names(s.Active); got != "Fabrikam Insurance yearly 84200; StreamCo monthly 1599; CloudBox monthly 1199; Lingo monthly 899; Litware Domains yearly 1800" {
		t.Errorf("active = %s", got)
	}
	if got := names(s.Started); got != "Lingo monthly 899" {
		t.Errorf("started = %s", got)
	}
	if got := names(s.Cancelled); got != "Contoso Kitchen monthly 5900" {
		t.Errorf("cancelled = %s", got)
	}
	var rises []string
	for _, r := range s.Rises {
		rises = append(rises, fmt.Sprintf("%s %d>%d %s", r.Merchant, r.From, r.To, r.When.Format("Jan")))
	}
	if got := strings.Join(rises, "; "); got != "Litware Domains 1700>1800 Feb; Fabrikam Insurance 79000>84200 Mar; StreamCo 1399>1599 Jun; CloudBox 999>1199 Sep" {
		t.Errorf("price rises = %s", got)
	}
	// Twelve charges with one reference are twelve charges.
	for _, sub := range s.Active {
		if sub.Merchant == "StreamCo" && (sub.Charges != 12 || sub.PerYear != 12*1599) {
			t.Errorf("StreamCo = %+v", sub)
		}
	}
	want := int64(84200 + 12*1599 + 12*1199 + 12*899 + 1800)
	if len(s.YearlyCost) != 1 || s.YearlyCost[0] != (Amount{Minor: want, Currency: "USD"}) {
		t.Errorf("yearly cost = %v, want %d", s.YearlyCost, want)
	}

	n := got.NextYear
	if len(n.Renewals) != 2 || n.Renewals[0].Merchant != "Litware Domains" || n.Renewals[0].Due.Format("2006-01-02") != "2026-02-02" ||
		n.Renewals[1].Merchant != "Fabrikam Insurance" || n.Renewals[1].Due.Format("2006-01-02") != "2026-03-14" || n.Renewals[1].LastAmount != 84200 {
		t.Errorf("renewals = %+v", n.Renewals)
	}
	if len(n.Total) != 1 || n.Total[0].Minor != 86000 || n.Continuing != 3 || len(n.MonthlyCost) != 1 || n.MonthlyCost[0].Minor != 1599+1199+899 {
		t.Errorf("next year = %+v", n)
	}
}

func checkTravel(t *testing.T, got Totals) {
	tr := got.Travel
	if len(tr.Trips) != 3 || tr.Bookings != 7 || tr.Flights != 3 || tr.Nights != 12 {
		t.Fatalf("travel = %+v", tr)
	}
	var trips []string
	for _, trip := range tr.Trips {
		trips = append(trips, fmt.Sprintf("%s %s to %s, %d bookings, %v", trip.Place, trip.From.Format("2 Jan"), trip.To.Format("2 Jan"), trip.Bookings, trip.Cost))
	}
	want := []string{
		"Denver 18 Apr to 21 Apr, 2 bookings, [960.00 USD]",
		"Lisbon 8 Jul to 15 Jul, 3 bookings, [1,400.00 EUR 1,420.00 USD]",
		"Chicago 2 Oct to 4 Oct, 2 bookings, [545.00 USD]",
	}
	if strings.Join(trips, "\n") != strings.Join(want, "\n") {
		t.Errorf("trips:\n%s\nwant:\n%s", strings.Join(trips, "\n"), strings.Join(want, "\n"))
	}
}

func checkMail(t *testing.T, y *year, got Totals) {
	if got.Mail.Accounts != 2 || got.Mail.Received == 0 || got.Mail.Sent != 12+3+3+4 || got.Mail.Filed == 0 || got.Mail.MonthFolders != 12 {
		t.Errorf("mail = %+v", got.Mail)
	}
	p := got.People
	var most []string
	for _, m := range p.Most {
		most = append(most, fmt.Sprintf("%s %d", m.Name, m.Count))
	}
	if got := strings.Join(most, "; "); got != "Sam Okafor 25; Riley Chen 12; Priya Nair 10" {
		t.Errorf("wrote most = %s", got)
	}
	if p.Fastest == nil || p.Fastest.Name != "Priya Nair" || p.Fastest.Median != 30*time.Minute || p.Fastest.Replies != 4 {
		t.Errorf("fastest = %+v", p.Fastest)
	}
	if p.NewRepliedTo != 1 || p.NewRegulars != 1 {
		t.Errorf("new people: %d, of whom %d regulars; want 1 and 1 (Priya)", p.NewRepliedTo, p.NewRegulars)
	}
	// Riley on 24 November, Priya on 2 December, Riley on 10 December, Sam on 15 December, Riley on 24 December.
	if p.Waiting != 5 || p.WaitingOldest.Format("2 Jan") != "24 Nov" {
		t.Errorf("waiting = %d, oldest %s", p.Waiting, p.WaitingOldest.Format("2 Jan"))
	}

	w := got.Work
	if len(w.Domains) != 3 || w.Domains[0] != (DomainCount{"acme.example", 31}) || w.Messages != 31+12+10 || w.BusiestMonth != time.December {
		t.Errorf("work = %+v", w)
	}
	kinds := map[string]int{}
	for _, k := range w.ByKind {
		kinds[k.Kind] = k.Count
	}
	if w.Attachments != 6+6+11 || kinds["pdf"] != 6 || kinds["spreadsheet"] != 6 || kinds["image"] != 11 {
		t.Errorf("attachments = %d %v", w.Attachments, kinds)
	}
	if w.Signed != 2 || w.Unsigned != 1 || w.UnsignedSince.Format("2 Jan") != "2 Dec" {
		t.Errorf("signatures: %d signed, %d waiting since %s", w.Signed, w.Unsigned, w.UnsignedSince.Format("2 Jan"))
	}

	in := got.Inbox
	if in.Busiest != time.March || in.Quietest != time.February && in.Quietest != time.January {
		t.Errorf("busiest %s, quietest %s", in.Busiest, in.Quietest)
	}
	// Two newsletters (48 and 24 mails) and StreamCo's twelve charges, which carry no list header but
	// come from no-reply@: a brief calls those bulk, so the review does too.
	if in.BulkSenders != 3 || in.Bulk != 48+24+12 || len(in.NeverOpened) != 1 || in.NeverOpened[0].Name != "The Daily Fable" || in.NeverOpenedOf != 48 {
		t.Errorf("inbox = %+v", in)
	}
	// "Bulk" is one number: what a brief's window over the same year counts.
	win, err := y.engine().Window(context.Background(), got.Start, got.End)
	if err != nil {
		t.Fatal(err)
	}
	bulk := 0
	for _, a := range win.Accounts {
		bulk += a.Bulk
	}
	if in.Bulk != bulk || in.Bulk != win.Bulk.Count {
		t.Errorf("the review counts %d bulk mails, the year's window %d (%d in its list)", in.Bulk, bulk, win.Bulk.Count)
	}
	// Counted again from the fixture's own list of what was in the Inbox when.
	small := 0
	for night := on(2025, time.January, 2).Truncate(24 * time.Hour); !night.After(got.End); night = night.AddDate(0, 0, 1) {
		held := 0
		for _, s := range y.inbox {
			if s.arrived.Before(night) && (s.left.IsZero() || !s.left.Before(night)) {
				held++
			}
		}
		if held < 20 {
			small++
		}
	}
	if in.SmallLimit != 20 || in.Days != 365 || in.SmallDays != small || small < 300 || small > 350 {
		t.Errorf("inbox days: under %d on %d of %d days, want %d of 365", in.SmallLimit, in.SmallDays, in.Days, small)
	}

	d := got.Deliveries
	if d.Returns != 2 || len(d.NoRefund) != 1 || d.NoRefund[0].Sender != "Litware Home" || d.NoRefund[0].Started.Month() != time.September || d.NoRefund[0].ClientLink == "" {
		t.Errorf("deliveries = %+v", d)
	}
	if d.Notices < 3 {
		t.Errorf("delivery notices = %d", d.Notices)
	}
}

// Two currencies give two sets of totals, and no amount ever moves from one to the other.
func TestComputeNeverConverts(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	put := func(at time.Time, kind, code string, amount int64) {
		t.Helper()
		id := w.deliver(letter{From: northwind, Subject: fmt.Sprintf("Your receipt %s %d", code, amount), At: at})
		err := w.db.PutPurchases(ctx, id, []store.Purchase{{Kind: kind, OccurredAt: at, Merchant: "Northwind Market", AmountMinor: amount, Currency: code, Category: "Groceries"}}, testNow)
		if err != nil {
			t.Fatal(err)
		}
	}
	put(on(2025, time.March, 1), KindPurchase, "USD", 10000)
	put(on(2025, time.March, 2), KindPurchase, "EUR", 20000)
	put(on(2025, time.March, 3), KindPurchase, "JPY", 12800)
	put(on(2025, time.March, 4), KindRefund, "EUR", 5000)
	put(on(2025, time.March, 5), KindPurchase, "", 700)
	got, err := Compute(ctx, w.db.Reader(), 2025, ComputeOptions{Now: fixedNow, Currency: "EUR"})
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, c := range got.Money {
		lines = append(lines, fmt.Sprintf("%s spent %s back %s net %s", c.Currency, FormatMoney(c.Spent, c.Currency), FormatMoney(c.Refunded, c.Currency), FormatMoney(c.Net, c.Currency)))
	}
	want := []string{
		"EUR spent 200.00 EUR back 50.00 EUR net 150.00 EUR", // the person's own currency first
		"JPY spent 12,800 JPY back 0 JPY net 12,800 JPY",
		"USD spent 100.00 USD back 0.00 USD net 100.00 USD",
		" spent 7.00 back 0.00 net 7.00", // a receipt that never said its currency, last
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Errorf("totals:\n%s\nwant:\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
	// Without the read API there are no mail counts, and the money is still there.
	if got.Mail != (MailCounts{}) || got.People.Fastest != nil || got.Receipts != 5 {
		t.Errorf("money-only totals = %+v", got)
	}
}

func TestComputeAppliesPinsToOldRows(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	id := w.deliver(letter{From: northwind, Subject: "Your receipt", At: on(2025, time.March, 1)})
	err := w.db.PutPurchases(ctx, id, []store.Purchase{{Kind: KindPurchase, OccurredAt: on(2025, time.March, 1), Merchant: "Northwind Market", AmountMinor: 4200, Currency: "USD", Category: "Shopping"}}, testNow)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Compute(ctx, w.db.Reader(), 2025, ComputeOptions{Now: fixedNow, Merchants: map[string]string{"northwind market": "Groceries"}})
	if err != nil {
		t.Fatal(err)
	}
	if c := got.Money[0].Categories; len(c) != 1 || c[0].Category != "Groceries" || c[0].Permille != 1000 {
		t.Errorf("categories = %+v, want the pinned Groceries", c)
	}
}

// A year that is still running is averaged over the months that have begun.
func TestComputeCurrentYear(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	id := w.deliver(letter{From: northwind, Subject: "Your receipt", At: on(2026, time.January, 3)})
	if err := w.db.PutPurchases(ctx, id, []store.Purchase{{Kind: KindPurchase, OccurredAt: on(2026, time.January, 3), Merchant: "Northwind Market", AmountMinor: 4200, Currency: "USD"}}, testNow); err != nil {
		t.Fatal(err)
	}
	got, err := Compute(ctx, w.db.Reader(), 2026, ComputeOptions{Now: fixedNow})
	if err != nil {
		t.Fatal(err)
	}
	if got.Months != 1 || got.Money[0].MonthlyAverage != 4200 || got.Money[0].BigMonths != nil {
		t.Errorf("months = %d, average = %d, big months = %v", got.Months, got.Money[0].MonthlyAverage, got.Money[0].BigMonths)
	}
}

func TestSignatureNotice(t *testing.T) {
	tests := []struct {
		subject, from string
		state         int
		document      string
	}{
		{"Please DocuSign: Lease renewal", "dse@docusign.example", signatureAsked, "lease renewal"},
		{"Completed: Lease renewal", "dse@docusign.example", signatureDone, "lease renewal"},
		{"Reminder: Please DocuSign: Lease renewal", "dse@docusign.example", signatureAsked, "lease renewal"},
		{"Signature requested: Statement of work", "noreply@hellosign.example", signatureAsked, "statement of work"},
		{"Statement of work has been signed", "noreply@hellosign.example", signatureDone, "statement of work"},
		{"Your order is completed", "orders@fabrikam.example", signatureNone, ""},
		{"New sign-in to your account", "security@contoso.example", signatureNone, ""},
		{"Design review", "sam@acme.example", signatureNone, ""},
	}
	for _, tc := range tests {
		state, document := signatureNotice(tc.subject, tc.from)
		if state != tc.state || document != tc.document {
			t.Errorf("signatureNotice(%q) = %d, %q; want %d, %q", tc.subject, state, document, tc.state, tc.document)
		}
	}
}

func TestWhoIsAPerson(t *testing.T) {
	for email, want := range map[string]bool{
		"sam@acme.example": true, "dana.reyes@contoso.example": true,
		"orders@northwind.example": false, "billing@cloudbox.example": false, "no-reply@streamco.example": false,
		"news@fable.example": false, "dse@docusign.example": false, "shipping@fabrikam.example": false,
	} {
		if got := fromPerson(email); got != want {
			t.Errorf("fromPerson(%q) = %v", email, got)
		}
	}
	for email, want := range map[string]bool{
		"sam@acme.example": true, "dana@gmail.example": false, "riley@yahoo.co.example": false, "": false,
	} {
		if got := workAddress(email); got != want {
			t.Errorf("workAddress(%q) = %v", email, got)
		}
	}
}

func TestReadBooking(t *testing.T) {
	at := on(2025, time.April, 3)
	tests := []struct {
		desc, place, from, to string
		nights                int
		flight                bool
	}{
		{"Flight to Lisbon, 2025-07-08 to 2025-07-15", "Lisbon", "2025-07-08", "2025-07-15", 0, true},
		{"Hotel in Kuwait City, 3 nights", "Kuwait City", "", "", 3, false},
		{"Hotel in Lisbon, 2025-07-08 to 2025-07-15", "Lisbon", "2025-07-08", "2025-07-15", 7, false},
		{"Tour in Lisbon, 2025-07-10", "Lisbon", "2025-07-10", "2025-07-10", 0, false},
		{"Car rental at Denver Airport, 2025-04-18 to 2025-04-21", "Denver Airport", "2025-04-18", "2025-04-21", 3, false},
		{"Two return flights", "", "", "", 0, true},
		{"Train ticket, 2025-02-31", "", "", "", 0, false},
	}
	day := func(d time.Time) string {
		if d.IsZero() {
			return ""
		}
		return d.Format("2006-01-02")
	}
	for _, tc := range tests {
		b := readBooking(Row{Kind: KindBooking, Description: tc.desc, Date: at})
		if b.place != tc.place || day(b.from) != tc.from || day(b.to) != tc.to || b.nights != tc.nights || b.flight != tc.flight {
			t.Errorf("readBooking(%q) = %q %s %s %d %v", tc.desc, b.place, day(b.from), day(b.to), b.nights, b.flight)
		}
	}
	// Bookings that name no place and give no days stay apart.
	got := travelOf([]Row{
		{ID: 1, Kind: KindBooking, Merchant: "Contoso Air", Description: "Two return flights", Date: at, AmountMinor: 100, Currency: "USD"},
		{ID: 2, Kind: KindBooking, Merchant: "Tailspin Hotels", Description: "Seven nights", Date: at.AddDate(0, 0, 1), AmountMinor: 200, Currency: "USD"},
		{ID: 3, Kind: KindPurchase, Merchant: "Northwind Market", Description: "Flight snacks", Date: at, AmountMinor: 300, Currency: "USD"},
	})
	if len(got.Trips) != 2 || got.Bookings != 2 || got.Trips[0].Merchant != "Contoso Air" {
		t.Errorf("trips = %+v", got.Trips)
	}
}

func TestCadenceOfGap(t *testing.T) {
	for days, want := range map[float64]string{7: Weekly, 30: Monthly, 31: Monthly, 91: Quarterly, 365: Yearly, 366: Yearly, 14: "", 0: "", 200: ""} {
		if got := cadenceOfGap(days); got != want {
			t.Errorf("cadenceOfGap(%v) = %q, want %q", days, got, want)
		}
	}
}
