package review

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
)

// A made-up year of mail: 2025 as Dana Reyes might have lived it, with a little of 2024 before it.
// About 150 receipts over twelve months in two currencies, with refunds, repeats, subscriptions that
// raise their price, and three trips. None of it is real.

// bodyOnly is a sentence that is in every receipt's body and nowhere else.
const bodyOnly = "The heron lands on the frozen pond at midnight."

// paid is one receipt-like mail and what it says.
type paid struct {
	at       time.Time
	account  string // "g" or "w"
	from     bridge.Address
	subject  string
	kind     string
	merchant string
	shown    string // the amount as the mail prints it: "$42.15", "1.260,00 €"
	code     string // USD or EUR
	category string
	order    string
	desc     string
	repeat   bool // a later mail about a purchase an earlier mail already reported
}

// cents reads the amount the way a person would, without sully's parser: every amount in this fixture
// has two decimals, so the digits are the cents.
func (p paid) cents() int64 {
	var n int64
	for _, r := range p.shown {
		if r >= '0' && r <= '9' {
			n = n*10 + int64(r-'0')
		}
	}
	return n
}

func dollars(cents int) string {
	whole := fmt.Sprint(cents / 100)
	if len(whole) > 3 {
		whole = whole[:len(whole)-3] + "," + whole[len(whole)-3:]
	}
	return fmt.Sprintf("$%s.%02d", whole, cents%100)
}

func euros(cents int) string {
	whole := fmt.Sprint(cents / 100)
	if len(whole) > 3 {
		whole = whole[:len(whole)-3] + "." + whole[len(whole)-3:]
	}
	return fmt.Sprintf("%s,%02d €", whole, cents%100)
}

var (
	market    = addr("Northwind Market", "orders@northwind.example")
	internet  = addr("Northwind Internet", "billing@northwind-internet.example")
	streamco  = addr("StreamCo", "no-reply@streamco.example")
	cloudbox  = addr("CloudBox", "billing@cloudbox.example")
	mealbox   = addr("Contoso Kitchen", "billing@contoso-kitchen.example")
	lingo     = addr("Lingo", "receipts@lingo.example")
	domains   = addr("Litware Domains", "billing@litware-domains.example")
	insurance = addr("Fabrikam Insurance", "billing@fabrikam-insurance.example")
	pizza     = addr("Tailspin Pizza", "orders@tailspin-pizza.example")
	home      = addr("Litware Home", "orders@litware.example")
	outfit    = addr("Woodgrove Outfitters", "orders@woodgrove.example")
	electro   = addr("Fabrikam Electronics", "orders@fabrikam.example")
	dental    = addr("Adatum Dental", "billing@adatum-dental.example")
	relief    = addr("Proseware Relief Fund", "receipts@proseware-relief.example")
	air       = addr("Contoso Air", "tickets@contoso-air.example")
	hotels    = addr("Tailspin Hotels", "bookings@tailspin-hotels.example")
	tours     = addr("Lisboa Tours", "bookings@lisboa-tours.example")
	tasca     = addr("Tasca Alfama", "receipts@tasca-alfama.example")
)

// yearOfReceipts lists every receipt-like mail of the fixture, in no particular order.
func yearOfReceipts() []paid {
	var out []paid
	add := func(p paid) {
		if p.account == "" {
			p.account = "g"
		}
		if p.code == "" {
			p.code = "USD"
		}
		if p.kind == "" {
			p.kind = KindPurchase
		}
		out = append(out, p)
	}
	for month := time.January; month <= time.December; month++ {
		m := int(month)
		// Groceries, four deliveries a month.
		for k := range 4 {
			order := fmt.Sprintf("NW-%02d%d", m, k+1)
			add(paid{at: on(2025, month, 3+7*k), from: market, subject: "Your receipt for order " + order, merchant: "Northwind Market",
				shown: dollars(3800 + (m*7+k*13)%23*100 + (k*15+m*3)%100), category: "Groceries", order: order, desc: "Groceries delivery"})
		}
		// Internet, every month.
		add(paid{at: on(2025, month, 5), from: internet, subject: fmt.Sprintf("Your bill for %s", month), merchant: "Northwind Internet",
			shown: dollars(6400), category: "Utilities and phone", order: fmt.Sprintf("NI-2025-%02d", m), desc: "Home internet"})
		// A pizza a month.
		add(paid{at: on(2025, month, 20), from: pizza, subject: fmt.Sprintf("Order confirmation TP-%d", 500+m), merchant: "Tailspin Pizza",
			shown: dollars(2400 + m*131%1700), category: "Dining and takeout", order: fmt.Sprintf("TP-%d", 500+m), desc: "Pizza night"})
		// StreamCo puts the same reference on every charge and raises its price in June.
		price := 1399
		if month >= time.June {
			price = 1599
		}
		add(paid{at: on(2025, month, 12), from: streamco, subject: "Your subscription receipt for " + month.String(), kind: KindSubscription,
			merchant: "StreamCo", shown: dollars(price), category: "Subscriptions and software", order: "SUB-A123", desc: "StreamCo monthly plan"})
		// CloudBox raises its price in September.
		price = 999
		if month >= time.September {
			price = 1199
		}
		add(paid{at: on(2025, month, 15), from: cloudbox, subject: "CloudBox payment receipt, " + month.String(), kind: KindSubscription,
			merchant: "CloudBox", shown: dollars(price), category: "Subscriptions and software", desc: "Cloud backup, 200 GB"})
		// A meal kit, cancelled after April.
		if month <= time.April {
			add(paid{at: on(2025, month, 8), from: mealbox, subject: "Your Contoso Kitchen invoice for " + month.String(), kind: KindSubscription,
				merchant: "Contoso Kitchen", shown: dollars(5900), category: "Groceries", desc: "Meal kit, four dinners"})
		}
		// A language app, started in May.
		if month >= time.May {
			add(paid{at: on(2025, month, 22), from: lingo, subject: "Lingo receipt for " + month.String(), kind: KindSubscription,
				merchant: "Lingo", shown: dollars(899), category: "Subscriptions and software", desc: "Language lessons"})
		}
	}
	// Two yearly charges early in the year.
	add(paid{at: on(2025, time.February, 2), from: domains, subject: "Renewal receipt: danareyes.example", kind: KindSubscription,
		merchant: "Litware Domains", shown: dollars(1800), category: "Subscriptions and software", order: "LD-2025", desc: "Domain renewal"})
	add(paid{at: on(2025, time.March, 14), from: insurance, subject: "Your renewal invoice", kind: KindSubscription,
		merchant: "Fabrikam Insurance", shown: dollars(84200), category: "Home", order: "FI-2025", desc: "Home insurance"})

	// Things for the house and to wear.
	for i, p := range []struct {
		month time.Month
		day   int
		cents int
		desc  string
	}{{time.January, 9, 21400, "Winter coats"}, {time.March, 11, 38900, "Desk chair"}, {time.May, 17, 12650, "Garden supplies"},
		{time.September, 6, 6400, "Table lamp"}, {time.December, 9, 15800, "Bookshelf"}} {
		order := fmt.Sprintf("LW-%d", i+1)
		add(paid{at: on(2025, p.month, p.day), from: home, subject: "Your order " + order + " is confirmed", merchant: "Litware Home",
			shown: dollars(p.cents), category: "Home", order: order, desc: p.desc})
	}
	for i, p := range []struct {
		month time.Month
		day   int
		cents int
		desc  string
	}{{time.January, 25, 18900, "Rain jacket"}, {time.April, 26, 7450, "Running shoes"}, {time.June, 28, 5200, "Summer shirts"},
		{time.August, 16, 23100, "Back-to-school clothes"}, {time.November, 29, 9900, "Wool sweater"}, {time.December, 13, 14250, "Gift scarves"}} {
		order := fmt.Sprintf("WG-%d", 70+i)
		add(paid{at: on(2025, p.month, p.day), from: outfit, subject: "Order confirmation " + order, merchant: "Woodgrove Outfitters",
			shown: dollars(p.cents), category: "Shopping", order: order, desc: p.desc})
	}
	// A phone, and a laptop that sent three mails.
	add(paid{at: on(2025, time.September, 19), from: electro, subject: "Order confirmation FB-70411", merchant: "Fabrikam Electronics",
		shown: dollars(79900), category: "Electronics", order: "FB-70411", desc: "Phone upgrade"})
	for i, subject := range []string{"Order confirmation FB-88213", "Your order FB-88213 has shipped", "Your receipt for FB-88213"} {
		add(paid{at: on(2025, time.November, 28).AddDate(0, 0, 2*i), from: electro, subject: subject, merchant: "Fabrikam Electronics",
			shown: dollars(189999), category: "Electronics", order: "FB-88213", desc: "Fabrikam laptop", repeat: i > 0})
	}
	// The dentist.
	for i, p := range []struct {
		month time.Month
		cents int
	}{{time.February, 8500}, {time.June, 12000}, {time.October, 8500}} {
		add(paid{at: on(2025, p.month, 18), from: dental, subject: fmt.Sprintf("Invoice AD-%d", 300+i), merchant: "Adatum Dental",
			shown: dollars(p.cents), category: "Health", order: fmt.Sprintf("AD-%d", 300+i), desc: "Dental check-up"})
	}
	// Donations.
	for i, p := range []struct {
		month time.Month
		cents int
	}{{time.April, 10000}, {time.September, 15000}, {time.December, 10000}} {
		add(paid{at: on(2025, p.month, 1), from: relief, subject: fmt.Sprintf("Thank you for your donation, receipt PR-%d", 9000+i), merchant: "Proseware Relief Fund",
			shown: dollars(p.cents), category: "Gifts and donations", order: fmt.Sprintf("PR-%d", 9000+i), desc: "Donation to the relief fund"})
	}
	// Three trips. Denver and Chicago are for work and arrive in the work account.
	add(paid{at: on(2025, time.March, 3), account: "w", from: air, subject: "Your e-ticket CA-1804", kind: KindBooking, merchant: "Contoso Air",
		shown: dollars(42000), category: "Travel", order: "CA-1804", desc: "Flight to Denver, 2025-04-18 to 2025-04-21"})
	add(paid{at: on(2025, time.March, 4), account: "w", from: hotels, subject: "Booking confirmation TH-4418", kind: KindBooking, merchant: "Tailspin Hotels",
		shown: dollars(54000), category: "Travel", order: "TH-4418", desc: "Hotel in Denver, 3 nights, 2025-04-18 to 2025-04-21"})
	add(paid{at: on(2025, time.April, 3), from: air, subject: "Your e-ticket CA-2708", kind: KindBooking, merchant: "Contoso Air",
		shown: dollars(142000), category: "Travel", order: "CA-2708", desc: "Flight to Lisbon, 2025-07-08 to 2025-07-15"})
	add(paid{at: on(2025, time.July, 9), from: hotels, subject: "Booking confirmation TH-7708", kind: KindBooking, merchant: "Tailspin Hotels",
		shown: euros(126000), code: "EUR", category: "Travel", order: "TH-7708", desc: "Hotel in Lisbon, 7 nights, 2025-07-08 to 2025-07-15"})
	add(paid{at: on(2025, time.July, 9), from: tours, subject: "Booking confirmation LT-31", kind: KindBooking, merchant: "Lisboa Tours",
		shown: euros(14000), code: "EUR", category: "Travel", order: "LT-31", desc: "Tour in Lisbon, 2025-07-10"})
	add(paid{at: on(2025, time.September, 15), account: "w", from: air, subject: "Your e-ticket CA-0210", kind: KindBooking, merchant: "Contoso Air",
		shown: dollars(31000), category: "Travel", order: "CA-0210", desc: "Flight to Chicago, 2025-10-02 to 2025-10-04"})
	add(paid{at: on(2025, time.September, 16), account: "w", from: hotels, subject: "Booking confirmation TH-0210", kind: KindBooking, merchant: "Tailspin Hotels",
		shown: dollars(23500), category: "Travel", order: "TH-0210", desc: "Hotel in Chicago, 2 nights, 2025-10-02 to 2025-10-04"})
	// Dinners in Lisbon, paid in euros.
	for i, cents := range []int{3850, 6200, 2475, 8840, 4100} {
		add(paid{at: on(2025, time.July, 9+i), from: tasca, subject: fmt.Sprintf("Your receipt TA-%d", 40+i), merchant: "Tasca Alfama",
			shown: euros(cents), code: "EUR", category: "Dining and takeout", order: fmt.Sprintf("TA-%d", 40+i), desc: "Dinner in Alfama"})
	}
	// Money that came back. The jacket's refund carries the order number of the jacket.
	add(paid{at: on(2025, time.February, 12), from: outfit, subject: "Your refund for order WG-70", kind: KindRefund, merchant: "Woodgrove Outfitters",
		shown: dollars(18900), category: "Shopping", order: "WG-70", desc: "Returned rain jacket"})
	add(paid{at: on(2025, time.July, 11), from: tours, subject: "Your refund for booking LT-31", kind: KindRefund, merchant: "Lisboa Tours",
		shown: euros(14000), code: "EUR", category: "Travel", order: "LT-31", desc: "Cancelled tour"})
	add(paid{at: on(2025, time.August, 4), from: market, subject: "Refund for a missing item", kind: KindRefund, merchant: "Northwind Market",
		shown: dollars(1240), category: "Groceries", desc: "Missing item"})
	add(paid{at: on(2025, time.December, 18), from: pizza, subject: "Your refund TP-512", kind: KindRefund, merchant: "Tailspin Pizza",
		shown: dollars(1899), category: "Dining and takeout", order: "TP-512", desc: "Late delivery"})

	// A little of the year before, so that the review has something to compare with.
	for m := time.March; m <= time.December; m++ {
		order := fmt.Sprintf("NW-24%02d", int(m))
		add(paid{at: on(2024, m, 6), from: market, subject: "Your receipt for order " + order, merchant: "Northwind Market",
			shown: dollars(4100 + int(m)*37), category: "Groceries", order: order, desc: "Groceries delivery"})
	}
	for _, m := range []time.Month{time.November, time.December} {
		add(paid{at: on(2024, m, 12), from: streamco, subject: "Your subscription receipt for " + m.String() + " 2024", kind: KindSubscription,
			merchant: "StreamCo", shown: dollars(1399), category: "Subscriptions and software", order: "SUB-A123", desc: "StreamCo monthly plan"})
		add(paid{at: on(2024, m, 15), from: cloudbox, subject: "CloudBox payment receipt, " + m.String() + " 2024", kind: KindSubscription,
			merchant: "CloudBox", shown: dollars(999), category: "Subscriptions and software", desc: "Cloud backup, 200 GB"})
		add(paid{at: on(2024, m, 8), from: mealbox, subject: "Your Contoso Kitchen invoice for " + m.String() + " 2024", kind: KindSubscription,
			merchant: "Contoso Kitchen", shown: dollars(5900), category: "Groceries", desc: "Meal kit, four dinners"})
	}
	add(paid{at: on(2024, time.February, 2), from: domains, subject: "Renewal receipt 2024: danareyes.example", kind: KindSubscription,
		merchant: "Litware Domains", shown: dollars(1700), category: "Subscriptions and software", order: "LD-2024", desc: "Domain renewal"})
	add(paid{at: on(2024, time.March, 14), from: insurance, subject: "Your renewal invoice 2024", kind: KindSubscription,
		merchant: "Fabrikam Insurance", shown: dollars(79000), category: "Home", order: "FI-2024", desc: "Home insurance"})
	add(paid{at: on(2024, time.August, 20), from: air, subject: "Your e-ticket CA-0924", kind: KindBooking, merchant: "Contoso Air",
		shown: dollars(64000), category: "Travel", order: "CA-0924", desc: "Flight to Seattle, 2024-09-12 to 2024-09-15"})
	add(paid{at: on(2024, time.October, 5), from: outfit, subject: "Order confirmation WG-12", merchant: "Woodgrove Outfitters",
		shown: dollars(31000), category: "Shopping", order: "WG-12", desc: "Boots"})
	return out
}

// body is the text of a receipt as the made-up mail client holds it.
func (p paid) body() string {
	lines := []string{"Hello Dana,", bodyOnly, p.merchant}
	if p.order != "" {
		lines = append(lines, "Reference "+p.order)
	}
	lines = append(lines, p.desc, "Total: "+p.shown)
	if p.code == "USD" {
		lines = append(lines, "All prices are in USD.")
	}
	return strings.Join(append(lines, "Paid with Visa ending 4242."), "\n")
}

// answer is what a careful model would write for the receipt.
func (p paid) answer() string {
	row := map[string]string{"kind": p.kind, "date": p.at.Format("2006-01-02"), "merchant": p.merchant, "amount": p.shown,
		"currency": p.code, "category": p.category, "order_number": p.order, "description": p.desc}
	data, err := json.Marshal(map[string]any{"purchases": []any{row}})
	if err != nil {
		panic(err)
	}
	return string(data)
}

// year is the fixture: the mailbox, the receipts in it, and the model that reads them.
type year struct {
	*world
	receipts []paid
	model    *scriptedModel
	inbox    []stay
}

// stay is how long one mail was in the Inbox: from when it arrived until sully filed it, if it did.
type stay struct {
	arrived, left time.Time
}

// buildYear delivers the made-up year into a new mailbox: the receipts, and the ordinary mail around
// them (people, newsletters, signature notices, returns). Nothing has been read for purchases yet.
func buildYear(t *testing.T) *year {
	t.Helper()
	y := &year{world: newWorld(t), receipts: yearOfReceipts(), model: &scriptedModel{answers: map[string]string{}}}
	w := y.world
	for _, p := range y.receipts {
		w.deliver(letter{Account: p.account, From: p.from, Subject: p.subject, At: p.at, Body: p.body(), Seen: true})
		if _, twice := y.model.answers[p.subject]; twice {
			t.Fatalf("two receipts share the subject %q", p.subject)
		}
		y.model.answers[p.subject] = p.answer()
	}

	work := addr("Dana Reyes", meWork)
	me := addr("Dana Reyes", meGmail)
	sam := addr("Sam Okafor", "sam@acme.example")
	morgan := addr("Morgan Blake", "morgan@acme.example")
	riley := addr("Riley Chen", "riley@wingtip.example")
	priya := addr("Priya Nair", "priya@adatum.example")
	// People who were already writing the year before.
	w.deliver(letter{Account: "w", From: sam, Subject: "Kick-off notes", At: on(2024, time.November, 4), Seen: true})
	w.deliver(letter{Account: "w", From: morgan, Subject: "Budget for next year", At: on(2024, time.November, 18), Seen: true})
	w.deliver(letter{From: riley, Subject: "New year plans", At: on(2024, time.December, 27), Seen: true})
	reply := func(account string, from, to bridge.Address, subject, inReplyTo string, at time.Time) {
		folder := "Sent"
		if account == "g" {
			folder = "[Gmail]/Sent Mail"
		}
		w.deliver(letter{Account: account, Folder: folder, From: from, To: []bridge.Address{to}, Subject: "Re: " + subject, At: at, InReplyTo: inReplyTo, Seen: true})
	}
	for month := time.January; month <= time.December; month++ {
		m := int(month)
		// Sam writes twice a month, three times in March; Dana answers the first within two hours.
		mails := 2
		if month == time.March {
			mails = 3
		}
		for k := range mails {
			id := fmt.Sprintf("sam-%02d-%d@acme.example", m, k)
			subject := fmt.Sprintf("Project update %d.%d", m, k+1)
			l := letter{Account: "w", ID: id, From: sam, Subject: subject, At: on(2025, month, 6+9*k), Seen: true}
			if k == 0 && m%2 == 1 {
				l.Files = []string{fmt.Sprintf("statement-of-work-%d.pdf", m)}
			}
			w.deliver(l)
			if k == 0 {
				reply("w", work, sam, subject, id, on(2025, month, 6).Add(2*time.Hour))
			}
		}
		if m%2 == 0 {
			id := fmt.Sprintf("morgan-%02d@acme.example", m)
			subject := fmt.Sprintf("Invoice questions, %s", month)
			w.deliver(letter{Account: "w", ID: id, From: morgan, Subject: subject, At: on(2025, month, 13), Seen: true, Files: []string{"figures.xlsx"}})
			if m%4 == 0 {
				reply("w", work, morgan, subject, id, on(2025, month, 14))
			}
		}
		if m != 8 {
			id := fmt.Sprintf("riley-%02d@wingtip.example", m)
			subject := fmt.Sprintf("Weekend %d", m)
			w.deliver(letter{ID: id, From: riley, Subject: subject, At: on(2025, month, 24), Seen: true, Files: []string{"photo.jpg"}})
			if m <= 3 {
				reply("g", me, riley, subject, id, on(2025, month, 24).Add(5*time.Hour))
			}
		}
		// Priya is new this year, writes every month from March, and gets the quickest answers.
		if m >= 3 {
			id := fmt.Sprintf("priya-%02d@adatum.example", m)
			subject := fmt.Sprintf("Garden club, %s", month)
			w.deliver(letter{ID: id, From: priya, Subject: subject, At: on(2025, month, 2), Seen: true})
			if m <= 6 {
				reply("g", me, priya, subject, id, on(2025, month, 2).Add(30*time.Minute))
			}
		}
		// Two newsletters: one never opened, one read half the time.
		for k := range 4 {
			w.deliver(letter{From: addr("The Daily Fable", "news@fable.example"), Subject: fmt.Sprintf("The week in fables, %d.%d", m, k+1),
				At: on(2025, month, 1+7*k), List: true})
		}
		for k := range 2 {
			w.deliver(letter{From: addr("Go Weekly", "digest@golang.example"), Subject: fmt.Sprintf("Go Weekly %d.%d", m, k+1),
				At: on(2025, month, 4+14*k), List: true, Seen: k == 0})
		}
	}
	// Still waiting for Dana when the year ends.
	w.deliver(letter{From: riley, Subject: "Are you coming on the 20th?", At: on(2025, time.December, 10), Seen: true})
	// Signature notices.
	sign := addr("DocuSign via Acme", "dse@docusign.example")
	w.deliver(letter{Account: "w", From: sign, Subject: "Please DocuSign: Statement of work for Acme", At: on(2025, time.March, 10), Seen: true})
	w.deliver(letter{Account: "w", From: sign, Subject: "Completed: Statement of work for Acme", At: on(2025, time.March, 12), Seen: true})
	w.deliver(letter{Account: "w", From: sign, Subject: "Completed: Master services agreement", At: on(2025, time.June, 3), Seen: true})
	w.deliver(letter{Account: "w", From: sign, Subject: "Please DocuSign: Lease renewal", At: on(2025, time.December, 2), Seen: true})
	// Parcels and returns: the jacket came back as money, the lamp did not.
	for _, d := range []int{2, 12, 22} {
		w.deliver(letter{From: addr("Fabrikam Shipping", "shipping@fabrikam.example"), Subject: "Your package is out for delivery", At: on(2025, time.October, d), Seen: true})
	}
	w.deliver(letter{From: outfit, Subject: "We received your return", At: on(2025, time.February, 10), Seen: true})
	w.deliver(letter{From: home, Subject: "Your return label for the table lamp", At: on(2025, time.September, 12), Seen: true})

	// sully files mail out of the Inbox the day after it arrives. It was switched off from 1 July to
	// 14 August and caught up on 15 August, and it has filed nothing that arrived from 10 December on.
	rows, err := w.db.Reader().Query(`
		SELECT m.id, ac.client_account_ref, m.received_at FROM message m
		JOIN account ac ON ac.id = m.account_id JOIN folder f ON f.id = m.folder_id
		WHERE f.role = 'inbox' ORDER BY m.id`)
	if err != nil {
		t.Fatal(err)
	}
	type filing struct {
		id      int64
		account string
		stay
	}
	var filings []filing
	for rows.Next() {
		var f filing
		var at int64
		if err := rows.Scan(&f.id, &f.account, &at); err != nil {
			t.Fatal(err)
		}
		f.arrived = time.Unix(at, 0).UTC()
		switch {
		case !f.arrived.Before(on(2025, time.December, 10)):
		case !f.arrived.Before(on(2025, time.July, 1)) && f.arrived.Before(on(2025, time.August, 14)):
			f.left = on(2025, time.August, 15)
		default:
			f.left = f.arrived.AddDate(0, 0, 1)
		}
		filings = append(filings, f)
	}
	_ = rows.Close()
	for _, f := range filings {
		if !f.left.IsZero() {
			w.file(f.id, f.account, f.arrived, f.left)
		}
		y.inbox = append(y.inbox, f.stay)
	}
	return y
}

// extract reads the whole fixture for purchases, both years.
func (y *year) extract(t *testing.T) {
	t.Helper()
	x := y.extractor(y.model)
	for _, yr := range []int{2024, 2025} {
		rep, err := x.Run(context.Background(), ExtractOptions{Year: yr})
		if err != nil {
			t.Fatalf("extract %d: %v", yr, err)
		}
		if len(rep.Rejected) != 0 || rep.Unreadable != 0 || rep.NotDownloaded != 0 || rep.Read != rep.Waiting {
			t.Fatalf("extract %d: %+v", yr, rep)
		}
	}
}
