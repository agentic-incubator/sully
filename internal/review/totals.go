package review

import (
	"context"
	"database/sql"
	"sort"
	"time"

	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/query"
)

// Every number in a review is computed here, in Go, from the purchase rows and from counts of mail.
// The model never adds anything up. Money stays in whole smallest units and in its own currency: a
// year with two currencies has two sets of totals, and nothing is converted.

// MailReader is the part of the read API the review uses for counts of mail. *query.Engine satisfies it.
type MailReader interface {
	Window(ctx context.Context, start, end time.Time) (query.WindowData, error)
	Stats(ctx context.Context, groupBy string, window query.Range) ([]query.StatRow, error)
	Senders(ctx context.Context, f query.SenderFilters) ([]query.Sender, error)
	Subscriptions(ctx context.Context, f query.SubFilters) ([]query.Subscription, error)
}

var _ MailReader = (*query.Engine)(nil)

// ComputeOptions tunes Compute. The zero value works: money sections only, in UTC.
type ComputeOptions struct {
	// Mail gives the counts behind the people, work, inbox and deliveries sections. Without it those
	// sections are empty and the review holds the money sections only.
	Mail MailReader
	// Now is the clock; its time zone decides where a day, a month and the year start. nil = time.Now.
	Now func() time.Time
	// Currency is the person's own currency (`review.currency`). Its totals come first.
	Currency string
	// Merchants pins a merchant to a category (`[review.merchants]`), also for rows read before the pin
	// was set.
	Merchants map[string]string
}

// Amount is a sum of money in one currency.
type Amount struct {
	Minor    int64
	Currency string
}

func (a Amount) String() string { return FormatMoney(a.Minor, a.Currency) }

// Totals is everything a review shows. It holds numbers, names and links, never mail text.
type Totals struct {
	Year       int
	Start, End time.Time // the year, in the person's time zone; End is not included
	Months     int       // months of the year that have begun: 12, or fewer for the current year

	Mail      MailCounts
	Receipts  int // purchase rows that count: purchases, refunds, subscription charges and bookings
	Repeats   int // rows left out because an earlier mail already reported the same purchase
	Merchants int
	Waiting   int // receipt-like mails nobody has read for purchases yet

	Money         []CurrencyTotals // one per currency, the person's own first
	Subscriptions Subscriptions
	Travel        Travel
	Deliveries    Deliveries
	People        People
	Work          Work
	Inbox         Inbox
	Accountant    []AccountantGroup
	NextYear      NextYear
}

// MailCounts is the review's first line.
type MailCounts struct {
	Received, Sent int
	Accounts       int
	Filed          int // messages sully moved into month folders
	MonthFolders   int
}

// CurrencyTotals is the money of one currency.
type CurrencyTotals struct {
	Currency       string
	Spent          int64 // purchases, subscription charges and bookings
	Refunded       int64
	Net            int64 // Spent - Refunded
	MonthlyAverage int64 // Net over the months of the year that have begun
	Purchases      int
	RefundCount    int
	Months         [12]MonthTotal
	Categories     []CategoryTotal // the largest first
	Merchants      []MerchantTotal // the largest first
	Biggest        []Row           // the largest single purchases
	Refunds        []Row           // the largest first
	BigMonths      []time.Month    // the one or two months that stand out, the larger first
	Quietest       time.Month      // the month with the least spent; 0 when there is nothing to compare
	HasPrevious    bool            // the year before has purchases in this currency
}

// MonthTotal is one month of one currency.
type MonthTotal struct {
	Month time.Month
	Spent int64
	Count int
	Top   []Row // its largest purchases, at most three
}

// CategoryTotal is one category of one currency.
type CategoryTotal struct {
	Category string
	Spent    int64
	Count    int
	Permille int   // share of the currency's spending, in thousandths
	Previous int64 // spent in this category the year before
}

// MerchantTotal is one merchant of one currency.
type MerchantTotal struct {
	Merchant string
	Spent    int64
	Orders   int
}

// AccountantGroup is a group of receipts that may matter at tax time, in one currency.
type AccountantGroup struct {
	Name     string // Donations | Health | Possible business costs
	Currency string
	Receipts int
	Total    int64
}

// Limits on the lists a review shows.
const (
	topMerchants = 20 // the page shows 5 and folds the rest
	topBiggest   = 20
	topPerMonth  = 3
)

// Compute works out a year's review from the index. ro is the index's read-only handle.
func Compute(ctx context.Context, ro *sql.DB, year int, opts ComputeOptions) (Totals, error) {
	now := time.Now
	if opts.Now != nil {
		now = opts.Now
	}
	loc := now().Location()
	start, end := yearSpan(year, loc)
	t := Totals{Year: year, Start: start, End: end, Months: 12}
	if today := now(); today.Year() == year {
		t.Months = int(today.Month())
	}

	all, err := loadRows(ctx, ro, start.AddDate(-1, 0, 0), end)
	if err != nil {
		return t, err
	}
	pinned := newPins(opts.Merchants)
	for i := range all {
		all[i].Category = pinned.category(all[i].Merchant, all[i].Category)
	}
	var rows, before, history []Row // this year's rows that count, last year's, and both
	for _, r := range within(all, start.AddDate(-1, 0, 0), end) {
		switch {
		case !r.Counts():
			if !r.Date.Before(start) {
				t.Repeats++
			}
		case r.Date.Before(start):
			before = append(before, r)
			history = append(history, r)
		default:
			rows = append(rows, r)
			history = append(history, r)
		}
	}
	t.Receipts = len(rows)
	merchants := map[string]bool{}
	for _, r := range rows {
		merchants[merchantKey(r.Merchant)] = true
	}
	t.Merchants = len(merchants)
	for _, code := range currencyOrder(rows, opts.Currency) {
		t.Money = append(t.Money, moneyOf(code, rows, before, t.Months))
	}
	t.Accountant = accountantGroups(rows, currencyOrder(rows, opts.Currency))
	t.Travel = travelOf(rows)

	waiting, err := Candidates(ctx, ro, year, loc)
	if err != nil {
		return t, err
	}
	t.Waiting = len(waiting)

	cadences := map[string]string{} // a sender's address -> how often it writes
	if opts.Mail != nil {
		if err := t.mail(ctx, ro, opts.Mail, rows, cadences); err != nil {
			return t, err
		}
	}
	t.Subscriptions = subscriptionsOf(history, start, end, len(before) > 0, cadences)
	t.NextYear = nextYearOf(t.Subscriptions, start)
	return t, nil
}

// currencyOrder lists the currencies of the rows: the person's own first, then the one with the most
// rows, an unknown currency last.
func currencyOrder(rows []Row, own string) []string {
	counts := map[string]int{}
	for _, r := range rows {
		counts[r.Currency]++
	}
	codes := make([]string, 0, len(counts))
	for code := range counts {
		codes = append(codes, code)
	}
	rank := func(code string) int {
		switch {
		case code == own && own != "":
			return 0
		case code == "":
			return 2
		}
		return 1
	}
	sort.Slice(codes, func(i, j int) bool {
		a, b := codes[i], codes[j]
		if rank(a) != rank(b) {
			return rank(a) < rank(b)
		}
		if counts[a] != counts[b] {
			return counts[a] > counts[b]
		}
		return a < b
	})
	return codes
}

// larger orders rows by amount, the largest first, then by date and id so that the order never changes.
func larger(rows []Row) func(i, j int) bool {
	return func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.AmountMinor != b.AmountMinor {
			return a.AmountMinor > b.AmountMinor
		}
		if !a.Date.Equal(b.Date) {
			return a.Date.Before(b.Date)
		}
		return a.ID < b.ID
	}
}

func top(rows []Row, n int) []Row {
	sorted := append([]Row(nil), rows...)
	sort.Slice(sorted, larger(sorted))
	if len(sorted) > n {
		sorted = sorted[:n]
	}
	return sorted
}

// moneyOf adds up one currency. rows are this year's rows that count and before last year's.
func moneyOf(code string, rows, before []Row, months int) CurrencyTotals {
	c := CurrencyTotals{Currency: code}
	for i := range c.Months {
		c.Months[i].Month = time.Month(i + 1)
	}
	var spent []Row
	byMonth := map[time.Month][]Row{}
	byCategory := map[string]*CategoryTotal{}
	type merchant struct {
		MerchantTotal
		first int
	}
	byMerchant := map[string]*merchant{}
	for _, r := range rows {
		if r.Currency != code {
			continue
		}
		if !r.Spent() {
			c.Refunded += r.AmountMinor
			c.RefundCount++
			c.Refunds = append(c.Refunds, r)
			continue
		}
		spent = append(spent, r)
		c.Spent += r.AmountMinor
		c.Purchases++
		m := &c.Months[r.Date.Month()-1]
		m.Spent += r.AmountMinor
		m.Count++
		byMonth[r.Date.Month()] = append(byMonth[r.Date.Month()], r)
		cat := byCategory[r.Category]
		if cat == nil {
			cat = &CategoryTotal{Category: r.Category}
			byCategory[r.Category] = cat
		}
		cat.Spent += r.AmountMinor
		cat.Count++
		key := merchantKey(r.Merchant)
		mt := byMerchant[key]
		if mt == nil {
			mt = &merchant{MerchantTotal: MerchantTotal{Merchant: r.Merchant}, first: len(byMerchant)}
			byMerchant[key] = mt
		}
		mt.Spent += r.AmountMinor
		mt.Orders++
	}
	c.Net = c.Spent - c.Refunded
	if months > 0 {
		c.MonthlyAverage = divRound(c.Net, int64(months))
	}
	for i := range c.Months {
		c.Months[i].Top = top(byMonth[c.Months[i].Month], topPerMonth)
	}
	c.Biggest = top(spent, topBiggest)
	sort.Slice(c.Refunds, larger(c.Refunds))

	for _, r := range before {
		if r.Currency != code || !r.Spent() {
			continue
		}
		c.HasPrevious = true
		if cat := byCategory[r.Category]; cat != nil {
			cat.Previous += r.AmountMinor
		}
	}
	position := map[string]int{}
	for i, name := range config.ReviewCategories {
		position[name] = i
	}
	for _, cat := range byCategory {
		if c.Spent > 0 {
			cat.Permille = int(divRound(cat.Spent*1000, c.Spent))
		}
		c.Categories = append(c.Categories, *cat)
	}
	sort.Slice(c.Categories, func(i, j int) bool {
		a, b := c.Categories[i], c.Categories[j]
		if a.Spent != b.Spent {
			return a.Spent > b.Spent
		}
		return position[a.Category] < position[b.Category]
	})
	all := make([]*merchant, 0, len(byMerchant))
	for _, m := range byMerchant {
		all = append(all, m)
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Spent != all[j].Spent {
			return all[i].Spent > all[j].Spent
		}
		return all[i].first < all[j].first
	})
	for i, m := range all {
		if i == topMerchants {
			break
		}
		c.Merchants = append(c.Merchants, m.MerchantTotal)
	}
	c.BigMonths, c.Quietest = standOut(c.Months, months)
	return c
}

// standOut picks the months worth a word: the one or two with the most spent, when they are well
// above the usual month, and the one with the least.
func standOut(months [12]MonthTotal, begun int) (big []time.Month, quietest time.Month) {
	if begun < 3 {
		return nil, 0
	}
	sorted := append([]MonthTotal(nil), months[:begun]...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Spent > sorted[j].Spent })
	if sorted[0].Spent == 0 || sorted[0].Spent == sorted[begun-1].Spent {
		return nil, 0
	}
	median := sorted[begun/2].Spent
	for _, m := range sorted[:2] {
		if m.Spent*4 >= median*5 { // a quarter above the usual month
			big = append(big, m.Month)
		}
	}
	return big, sorted[begun-1].Month
}

// divRound divides and rounds to the nearest whole number, halves away from zero.
func divRound(a, b int64) int64 {
	if b == 0 {
		return 0
	}
	if (a < 0) != (b < 0) {
		return (a - b/2) / b
	}
	return (a + b/2) / b
}

// donationWords mark a gift to a cause, as opposed to a present.
var donationWords = []string{"donation", "donate", "charity", "charitable", "foundation", "relief", "fund", "appeal", "nonprofit"}

// accountantGroups collects the receipts that may matter at tax time. It is a list to hand to an
// accountant, not advice: the groups are rough, and "possible business costs" is a guess from the
// category and from which account the receipt arrived in.
func accountantGroups(rows []Row, codes []string) []AccountantGroup {
	groups := []struct {
		name string
		in   func(Row) bool
	}{
		{"Donations", func(r Row) bool {
			_, ok := startsWord(plainWords(r.Merchant+" "+r.Description), donationWords)
			return ok && r.Category == "Gifts and donations"
		}},
		{"Health", func(r Row) bool { return r.Category == "Health" }},
		{"Possible business costs", func(r Row) bool {
			return r.Category == "Subscriptions and software" || workAddress(r.Account)
		}},
	}
	var out []AccountantGroup
	for _, g := range groups {
		for _, code := range codes {
			sum := AccountantGroup{Name: g.name, Currency: code}
			for _, r := range rows {
				if r.Currency == code && r.Spent() && g.in(r) {
					sum.Receipts++
					sum.Total += r.AmountMinor
				}
			}
			if sum.Receipts > 0 {
				out = append(out, sum)
			}
		}
	}
	return out
}
