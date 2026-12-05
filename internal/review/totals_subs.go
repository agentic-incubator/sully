package review

import (
	"sort"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/query"
)

// Subscriptions come from the purchase rows of kind "subscription": one merchant charging again and
// again. How often it charges is read from the gaps between its charges; for a merchant with a single
// charge, from how often its sender writes (the query package's cadence).

// Cadences of a subscription.
const (
	Weekly    = "weekly"
	Monthly   = "monthly"
	Quarterly = "quarterly"
	Yearly    = "yearly"
)

// Subscription is one recurring charge.
type Subscription struct {
	Merchant   string
	Currency   string
	Cadence    string    // weekly | monthly | quarterly | yearly
	LastAmount int64     // what it charged last
	PerYear    int64     // what a year costs at that price
	Charges    int       // charges in the year under review
	First      time.Time // the first charge sully knows of
	Last       time.Time // the last one, up to the end of the year
	Active     bool      // still charging at the end of the year
}

// PriceRise is a subscription that started charging more.
type PriceRise struct {
	Merchant string
	Currency string
	From, To int64
	When     time.Time
}

// Subscriptions is the subscriptions section.
type Subscriptions struct {
	Active     []Subscription // the dearest first
	Started    []Subscription // first charged this year
	Cancelled  []Subscription // charged this year, then stopped
	Rises      []PriceRise    // in the order they happened
	YearlyCost []Amount       // what the active ones cost a year at today's prices, per currency
}

// cadenceDays is the usual gap of each cadence, and perYear how many charges a year it means.
var (
	cadenceDays = map[string]int{Weekly: 7, Monthly: 31, Quarterly: 92, Yearly: 366}
	perYear     = map[string]int64{Weekly: 52, Monthly: 12, Quarterly: 4, Yearly: 1}
)

// cadenceOfGap names the cadence a gap in days is closest to, or "" for none.
func cadenceOfGap(days float64) string {
	switch {
	case days >= 5 && days <= 9:
		return Weekly
	case days >= 26 && days <= 35:
		return Monthly
	case days >= 80 && days <= 100:
		return Quarterly
	case days >= 330 && days <= 400:
		return Yearly
	}
	return ""
}

// subscriptionsOf reads the subscriptions out of two years of rows that count: the year under review
// and the one before. hasBefore says whether the year before has any purchases at all; without it
// nobody can tell a subscription that started from one sully simply had not seen yet. cadences maps a
// sender's address to how often it writes.
func subscriptionsOf(history []Row, start, end time.Time, hasBefore bool, cadences map[string]string) Subscriptions {
	type group struct {
		charges []Row
		order   int
	}
	groups := map[string]*group{}
	for _, r := range history {
		if r.Kind != KindSubscription {
			continue
		}
		key := merchantKey(r.Merchant) + "\x00" + r.Currency
		g := groups[key]
		if g == nil {
			g = &group{order: len(groups)}
			groups[key] = g
		}
		g.charges = append(g.charges, r)
	}
	ordered := make([]*group, 0, len(groups))
	for _, g := range groups {
		ordered = append(ordered, g)
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].order < ordered[j].order })

	var out Subscriptions
	yearly := map[string]int64{}
	for _, g := range ordered {
		charges := g.charges // already oldest first
		last := charges[len(charges)-1]
		s := Subscription{Merchant: last.Merchant, Currency: last.Currency, LastAmount: last.AmountMinor, First: charges[0].Date, Last: last.Date}
		var gaps []float64
		for i, c := range charges {
			if !c.Date.Before(start) {
				s.Charges++
			}
			if i == 0 {
				continue
			}
			prev := charges[i-1]
			gaps = append(gaps, c.Date.Sub(prev.Date).Hours()/24)
			if c.AmountMinor > prev.AmountMinor && !c.Date.Before(start) {
				out.Rises = append(out.Rises, PriceRise{Merchant: c.Merchant, Currency: c.Currency, From: prev.AmountMinor, To: c.AmountMinor, When: c.Date})
			}
		}
		if s.Charges == 0 {
			continue // charged last year only
		}
		s.Cadence = cadenceOfGap(median(gaps))
		if s.Cadence == "" {
			s.Cadence = senderCadence(cadences[strings.ToLower(last.FromEmail)])
		}
		if s.Cadence == "" {
			s.Cadence = Yearly // one charge and nothing else to go by: counted once a year
		}
		s.PerYear = s.LastAmount * perYear[s.Cadence]
		// Still charging if the next charge was not yet overdue when the year ended.
		grace := time.Duration(cadenceDays[s.Cadence]) * 36 * time.Hour // one and a half gaps
		s.Active = !s.Last.Add(grace).Before(end)
		switch {
		case s.Active:
			out.Active = append(out.Active, s)
			yearly[s.Currency] += s.PerYear
		default:
			out.Cancelled = append(out.Cancelled, s)
		}
		// Started this year: the first charge is in the year, and either last year's receipts are
		// there to show it was not charging then, or the year began without it.
		if !s.First.Before(start) && (hasBefore || s.First.After(start.Add(grace))) {
			out.Started = append(out.Started, s)
		}
	}
	sort.SliceStable(out.Active, func(i, j int) bool { return out.Active[i].PerYear > out.Active[j].PerYear })
	sort.SliceStable(out.Rises, func(i, j int) bool { return out.Rises[i].When.Before(out.Rises[j].When) })
	out.YearlyCost = amounts(yearly)
	return out
}

// senderCadence turns the query package's cadence of a sender into a subscription's.
func senderCadence(c string) string {
	switch c {
	case query.CadenceWeekly:
		return Weekly
	case query.CadenceMonthly:
		return Monthly
	case query.CadenceYearly:
		return Yearly
	}
	return ""
}

func median(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	if n := len(sorted); n%2 == 0 {
		return (sorted[n/2-1] + sorted[n/2]) / 2
	}
	return sorted[len(sorted)/2]
}

// Renewal is a yearly charge that is due again early next year.
type Renewal struct {
	Merchant   string
	Currency   string
	Due        time.Time // a year after the last charge
	LastAmount int64
}

// NextYear is what last year's rhythm says about the first months of the next.
type NextYear struct {
	Renewals    []Renewal // yearly charges due January to March, soonest first
	Total       []Amount  // what they came to last time, per currency
	Continuing  int       // subscriptions that charge every month, week or quarter and go on
	MonthlyCost []Amount  // what those cost a month, per currency
}

// nextYearOf lists the yearly subscriptions whose last charge fell in the first three months of the
// year under review: they are due again a year later. The dates are guesses from the rhythm of past
// charges, not from what any mail says.
func nextYearOf(subs Subscriptions, start time.Time) NextYear {
	var out NextYear
	total, monthly := map[string]int64{}, map[string]int64{}
	for _, s := range subs.Active {
		if s.Cadence != Yearly {
			out.Continuing++
			monthly[s.Currency] += divRound(s.PerYear, 12)
			continue
		}
		if s.Last.Before(start) || s.Last.Month() > time.March {
			continue
		}
		out.Renewals = append(out.Renewals, Renewal{Merchant: s.Merchant, Currency: s.Currency, Due: s.Last.AddDate(1, 0, 0), LastAmount: s.LastAmount})
		total[s.Currency] += s.LastAmount
	}
	sort.SliceStable(out.Renewals, func(i, j int) bool { return out.Renewals[i].Due.Before(out.Renewals[j].Due) })
	out.Total, out.MonthlyCost = amounts(total), amounts(monthly)
	return out
}

// amounts turns sums per currency into a list, by currency code.
func amounts(sums map[string]int64) []Amount {
	out := make([]Amount, 0, len(sums))
	for code, sum := range sums {
		out = append(out, Amount{Minor: sum, Currency: code})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Currency < out[j].Currency })
	return out
}
