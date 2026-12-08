package review

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// The layout of a review. Every heading, table, list and number is written here from Totals. Text that
// came out of mail (a merchant, a description, a sender's name) is cleaned again on its way in, and
// every amount goes through page.money or page.about, which remember it for the amount check.

// barWidth is how many blocks the longest bar of a table has. The HTML layout draws a cell made only
// of blocks as a bar in proportion.
const barWidth = 20

// page is one review being written.
type page struct {
	t         Totals
	r         Recipe
	words     sentences
	allowed   map[string]bool // every amount printed
	written   []string
	empty     []string
	usedWords bool
	// others holds the money tables of every currency but the person's own, by currency ("" for
	// receipts that named none), so they fold into two closing sub-sections instead of repeating each
	// heading once per currency.
	others     map[string]*strings.Builder
	otherCodes []string
}

func newPage(t Totals, r Recipe, words sentences) *page {
	return &page{t: t, r: r, words: words, allowed: map[string]bool{}, others: map[string]*strings.Builder{}}
}

// money prints an amount and remembers it.
func (p *page) money(minor int64, code string) string {
	s := FormatMoney(minor, code)
	p.allowed[s] = true
	return s
}

// about prints an amount rounded to whole units, for "about" figures, and remembers it.
func (p *page) about(minor int64, code string) string {
	s := formatWhole(minor, code)
	p.allowed[s] = true
	return s
}

// sums prints one amount per currency, the person's own currency first: "$1,420.00 and €1,400.00".
func (p *page) sums(list []Amount) string {
	var parts []string
	seen := map[string]bool{}
	for _, c := range p.t.Money {
		for _, a := range list {
			if a.Currency == c.Currency && !seen[a.Currency] {
				seen[a.Currency] = true
				parts = append(parts, p.money(a.Minor, a.Currency))
			}
		}
	}
	for _, a := range list {
		if !seen[a.Currency] {
			parts = append(parts, p.money(a.Minor, a.Currency))
		}
	}
	return listOf(parts)
}

// render writes the whole review.
func (p *page) render() string {
	var b strings.Builder
	b.WriteString(p.header())
	moneyOpen, moneyDone := false, false
	closeMoney := func() {
		if moneyDone {
			return
		}
		moneyDone = true
		rest := p.otherCurrencies()
		if rest == "" {
			return
		}
		if !moneyOpen {
			moneyOpen = true
			b.WriteString("\n## Money\n" + strings.TrimPrefix(rest, "\n"))
			return
		}
		b.WriteString(rest)
	}
	for _, s := range catalog {
		if !p.r.Has(s.ID) {
			continue
		}
		if !moneyGroup[s.ID] {
			closeMoney()
		}
		before := len(p.otherCodes) + p.othersLen()
		body := p.section(s.ID)
		if body == "" && len(p.otherCodes)+p.othersLen() == before {
			p.empty = append(p.empty, s.ID)
			continue
		}
		p.written = append(p.written, s.ID)
		switch {
		case body == "":
		case !moneyGroup[s.ID]:
			b.WriteString("\n## " + p.title(s) + "\n" + body)
		case !moneyOpen:
			moneyOpen = true
			b.WriteString("\n## Money\n" + strings.TrimPrefix(body, "\n"))
		default:
			b.WriteString(body)
		}
	}
	closeMoney()
	b.WriteString("\n" + p.footer() + "\n")
	return b.String()
}

func (p *page) othersLen() int {
	n := 0
	for _, o := range p.others {
		n += o.Len()
	}
	return n
}

// otherCurrencies writes the money tables of the other currencies: one sub-section for every currency
// named, one for receipts that named none, each table under a short bold label.
func (p *page) otherCurrencies() string {
	var named []string
	for _, code := range p.otherCodes {
		if code != "" {
			named = append(named, code)
		}
	}
	var b strings.Builder
	if len(named) > 0 {
		b.WriteString("\n### Other currencies (" + strings.Join(named, ", ") + ")\n")
		for _, code := range named {
			b.WriteString(p.others[code].String())
		}
	}
	if o, ok := p.others[""]; ok {
		b.WriteString("\n### Amounts with no currency\n")
		b.WriteString("Receipts that named no currency, so sully could not tell which money they were in.\n")
		b.WriteString(o.String())
	}
	return b.String()
}

func (p *page) title(s Section) string {
	if s.ID == SectionNextYear {
		return fmt.Sprintf("Looking ahead to %d", p.t.Year+1)
	}
	return s.Title
}

func (p *page) section(id string) string {
	switch id {
	case SectionMoney:
		return p.moneySection()
	case SectionByMonth:
		return p.perCurrency("By month", p.byMonth)
	case SectionByCategory:
		return p.perCurrency("By category", p.byCategory)
	case SectionMerchants:
		return p.perCurrency("Where it went", p.merchants)
	case SectionBiggest:
		return p.perCurrency("Biggest single purchases", p.biggest)
	case SectionRefunds:
		return p.refunds()
	case SectionSubscriptions:
		return p.subscriptions()
	case SectionTravel:
		return p.travel()
	case SectionDeliveries:
		return p.deliveries()
	case SectionPeople:
		return p.people()
	case SectionWork:
		return p.work()
	case SectionInbox:
		return p.inbox()
	case SectionAccountant:
		return p.accountant()
	case SectionNextYear:
		return p.nextYear()
	}
	return ""
}

// header is the review's first lines: how much mail, how many receipts, and what the review can and
// cannot see.
func (p *page) header() string {
	t := p.t
	var b strings.Builder
	fmt.Fprintf(&b, "# %d in mail\n", t.Year)
	if t.Mail.Received+t.Mail.Sent > 0 {
		fmt.Fprintf(&b, "%s received, %s sent, across %s. ", plural(t.Mail.Received, "message", "messages"), num(t.Mail.Sent),
			plural(t.Mail.Accounts, "account", "accounts"))
	}
	fmt.Fprintf(&b, "%s from %s.\n", plural(t.Receipts, "receipt", "receipts"), plural(t.Merchants, "merchant", "merchants"))
	if t.Mail.Filed > 0 {
		fmt.Fprintf(&b, "%s filed into %s.\n", plural(t.Mail.Filed, "message", "messages"), plural(t.Mail.MonthFolders, "month folder", "month folders"))
	}
	if t.Months < 12 {
		fmt.Fprintf(&b, "The year is still running: this covers January to %s.\n", time.Month(t.Months))
	}

	b.WriteString("\n")
	if t.Receipts == 0 {
		fmt.Fprintf(&b, "No receipts were found in the mail of %d.", t.Year)
	} else {
		b.WriteString("Only purchases that sent an email are counted here. Card payments in a shop, cash and bank transfers leave no " +
			"receipt in the mail, so the real totals are higher. Amounts stay in the currency they were paid in; nothing is converted.")
	}
	if t.Repeats > 0 {
		fmt.Fprintf(&b, " %s left out because an earlier mail had already reported the same purchase.",
			pluralVerb(t.Repeats, "mail was", "mails were"))
	}
	if t.Waiting > 0 {
		fmt.Fprintf(&b, " %s like a receipt and %s not been read yet: `sully extract --year %d` reads them.",
			pluralVerb(t.Waiting, "more mail looks", "more mails look"), map[bool]string{true: "has", false: "have"}[t.Waiting == 1], t.Year)
	}
	b.WriteString("\n")
	return b.String()
}

func (p *page) footer() string {
	if p.usedWords {
		return "*Every number here was added up by sully from the receipts it found. A model wrote only the short remarks about the months.*"
	}
	return "*Every number here was added up by sully from the receipts it found.*"
}

// perCurrency writes the person's own currency's table under the plain title, and keeps the other
// currencies' tables for otherCurrencies, each under a bold label such as "By month, CAD".
func (p *page) perCurrency(title string, body func(c CurrencyTotals, first bool) string) string {
	var b strings.Builder
	for i, c := range p.t.Money {
		text := body(c, i == 0)
		if text == "" {
			continue
		}
		if i == 0 {
			b.WriteString("\n### " + title + "\n" + text)
			continue
		}
		o, ok := p.others[c.Currency]
		if !ok {
			o = &strings.Builder{}
			p.others[c.Currency] = o
			p.otherCodes = append(p.otherCodes, c.Currency)
		}
		label := title
		if c.Currency != "" {
			label += ", " + c.Currency
		}
		o.WriteString("\n**" + label + "**\n\n" + text)
	}
	return b.String()
}

func (p *page) moneySection() string {
	var b strings.Builder
	for i, c := range p.t.Money {
		if c.Spent == 0 && c.Refunded == 0 {
			continue
		}
		back := ""
		if c.RefundCount > 0 {
			back = fmt.Sprintf("got **%s** back in %s", p.money(c.Refunded, c.Currency), plural(c.RefundCount, "refund", "refunds"))
		}
		var line string
		switch {
		case i == 0 && c.Spent == 0:
			line = "You " + back + "."
		case i == 0:
			line = fmt.Sprintf("You spent **%s** that came with an email receipt", p.money(c.Spent, c.Currency))
			if back != "" {
				line += fmt.Sprintf(", and %s: **%s** net", back, p.money(c.Net, c.Currency))
			}
			line += fmt.Sprintf(", about %s a month.", p.about(c.MonthlyAverage, c.Currency))
			if s := monthsSentence(c); s != "" {
				line += " " + s
			}
			if p.words.Money != "" {
				line += " " + p.words.Money
				p.usedWords = true
			}
		default:
			where := "In " + c.Currency
			if c.Currency == "" {
				where = "On receipts that named no currency"
			}
			line = fmt.Sprintf("%s you spent **%s**", where, p.money(c.Spent, c.Currency))
			if back != "" {
				line += fmt.Sprintf(", and %s: **%s** net", back, p.money(c.Net, c.Currency))
			}
			line += "."
		}
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

// monthsSentence names the months that stood out.
func monthsSentence(c CurrencyTotals) string {
	if c.Quietest == 0 {
		return ""
	}
	quiet := fmt.Sprintf("%s was the quietest.", c.Quietest)
	switch len(c.BigMonths) {
	case 0:
		return "No month stood far out; " + quiet
	case 1:
		return fmt.Sprintf("%s was the big month; %s", c.BigMonths[0], quiet)
	}
	return fmt.Sprintf("%s and %s were the big months; %s", c.BigMonths[0], c.BigMonths[1], quiet)
}

func (p *page) byMonth(c CurrencyTotals, first bool) string {
	if c.Spent == 0 {
		return ""
	}
	var most int64
	for _, m := range c.Months {
		most = max(most, m.Spent)
	}
	tb := table{head: []string{"Month", "Spent", "", "What drove it"}, right: []bool{false, true, false, false}}
	for i := 0; i < p.t.Months && i < len(c.Months); i++ {
		m := c.Months[i]
		if m.Spent == 0 && !first {
			continue // another currency: only the months it was used in
		}
		drove := "No receipts"
		if m.Spent > 0 {
			drove = droveIt(m.Top)
			if first && p.words.Months[i] != "" {
				drove = p.words.Months[i]
				p.usedWords = true
			}
		}
		tb.add(m.Month.String()[:3], p.money(m.Spent, c.Currency), bar(m.Spent, most), drove)
	}
	return tb.String()
}

// droveIt names a month's two largest purchases, for when no model wrote the cell.
func droveIt(tops []Row) string {
	var names []string
	for _, r := range tops {
		name := what(r.Description)
		if name == "" {
			name = safe(r.Merchant)
		}
		if name == "" || (len(names) == 1 && strings.EqualFold(names[0], name)) {
			continue
		}
		if names = append(names, name); len(names) == 2 {
			break
		}
	}
	return strings.Join(names, ", ")
}

// bar draws value against the largest value of its column: at most barWidth blocks, and at least one
// for anything above zero.
func bar(value, most int64) string {
	if value <= 0 || most <= 0 {
		return ""
	}
	n := int(divRound(value*barWidth, most))
	return strings.Repeat("█", max(n, 1))
}

func (p *page) byCategory(c CurrencyTotals, _ bool) string {
	if len(c.Categories) == 0 {
		return ""
	}
	tb := table{head: []string{"Category", "Spent", "Share", ""}, right: []bool{false, true, true, false}}
	if c.HasPrevious {
		tb.head = append(tb.head, fmt.Sprintf("Change from %d", p.t.Year-1))
		tb.right = append(tb.right, true)
	}
	for _, cat := range c.Categories {
		cells := []string{safe(cat.Category), p.money(cat.Spent, c.Currency), share(cat.Permille), bar(cat.Spent, c.Categories[0].Spent)}
		if c.HasPrevious {
			cells = append(cells, p.change(cat, c.Currency))
		}
		tb.add(cells...)
	}
	return tb.String()
}

// share prints thousandths as a whole percentage.
func share(permille int) string {
	switch pct := (permille + 5) / 10; {
	case permille <= 0:
		return "0%"
	case pct == 0:
		return "<1%"
	default:
		return strconv.Itoa(pct) + "%"
	}
}

// change says how a category moved against the year before, in whole units.
func (p *page) change(cat CategoryTotal, code string) string {
	if cat.Previous == 0 {
		return "new"
	}
	diff := cat.Spent - cat.Previous
	size := max(diff, -diff)
	switch {
	case size*50 < cat.Previous, size < unitOf(code): // under 2%, or under one whole unit
		return "flat"
	case diff > 0:
		return "up " + p.about(size, code)
	}
	return "down " + p.about(size, code)
}

// unitOf is how many smallest units make one whole unit of a currency: 100 cents to the dollar.
func unitOf(code string) int64 {
	unit := int64(1)
	for range decimalsOf(code) {
		unit *= 10
	}
	return unit
}

func (p *page) merchants(c CurrencyTotals, _ bool) string {
	var rows []item
	for _, m := range c.Merchants {
		rows = append(rows, item{colWho: cellText(safe(m.Merchant)), colAmount: p.money(m.Spent, c.Currency), colCount: num(m.Orders)})
	}
	return foldTable(rows)
}

func (p *page) biggest(c CurrencyTotals, _ bool) string {
	var rows []item
	for _, r := range c.Biggest {
		rows = append(rows, p.purchase(r))
	}
	return foldTable(rows)
}

// purchase is one row: when, who, what, how much, and a link to the mail.
func (p *page) purchase(r Row) item {
	return item{colWhen: day(r.Date), colWho: cellText(safe(r.Merchant)), colWhat: cellText(what(r.Description)),
		colAmount: p.money(r.AmountMinor, r.Currency), colLink: strings.TrimSpace(link("receipt", r.ClientLink, r.WebLink))}
}

func (p *page) refunds() string {
	var b strings.Builder
	for _, c := range p.t.Money {
		if c.RefundCount == 0 {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "%s, **%s** back.\n", plural(c.RefundCount, "refund", "refunds"), p.money(c.Refunded, c.Currency))
		var rows []item
		for _, r := range c.Refunds {
			rows = append(rows, p.purchase(r))
		}
		b.WriteString(foldTable(rows))
	}
	if open := p.t.Deliveries.NoRefund; len(open) > 0 {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "%s started and no refund has arrived since:\n", pluralVerb(len(open), "return was", "returns were"))
		var rows []item
		for _, o := range open {
			rows = append(rows, item{colWhen: day(o.Started), colWho: cellText(safe(o.Sender)), colLink: strings.TrimSpace(link("open", o.ClientLink, ""))})
		}
		b.WriteString(foldTable(rows))
	}
	if b.Len() == 0 {
		return ""
	}
	return "\n### Refunds and returns\n" + b.String()
}

// group writes a short table under a label of its own, "**Started (3)**", folded past foldAt. The
// label keeps each table apart, so that one table's fold never takes in the next.
func group(b *strings.Builder, label string, rows []item) {
	if len(rows) == 0 {
		return
	}
	if b.Len() > 0 {
		b.WriteString("\n")
	}
	fmt.Fprintf(b, "**%s (%d)**\n\n", label, len(rows))
	b.WriteString(foldTable(rows))
}

var cadenceWords = map[string]string{Weekly: "a week", Monthly: "a month", Quarterly: "a quarter", Yearly: "a year"}

func (p *page) subscriptions() string {
	s := p.t.Subscriptions
	if len(s.Active)+len(s.Started)+len(s.Cancelled)+len(s.Rises) == 0 {
		return ""
	}
	when := "at year end"
	if p.t.Months < 12 {
		when = "now"
	}
	var b strings.Builder
	if len(s.Active) == 0 {
		fmt.Fprintf(&b, "None active %s.\n", when)
	} else {
		costs := make([]string, len(s.YearlyCost))
		for i, a := range s.YearlyCost {
			costs[i] = "**" + p.money(a.Minor, a.Currency) + "**"
		}
		fmt.Fprintf(&b, "%d active %s, costing %s a year at today's prices.\n", len(s.Active), when, listOf(costs))
		var rows []item
		for _, sub := range s.Active {
			rows = append(rows, item{colWhen: day(sub.Last), colWho: cellText(safe(sub.Merchant)), colWhat: cadenceWords[sub.Cadence],
				colAmount: p.money(sub.LastAmount, sub.Currency)})
		}
		group(&b, "Active", rows)
	}
	named := func(label string, list []Subscription) {
		rows := make([]item, len(list))
		for i, sub := range list {
			rows[i] = item{colWhen: day(sub.First), colWho: cellText(safe(sub.Merchant))}
			if label == "Cancelled" {
				rows[i][colWhen] = day(sub.Last)
			}
		}
		group(&b, label, rows)
	}
	named("Started", s.Started)
	named("Cancelled", s.Cancelled)
	var rises []item
	for _, r := range s.Rises {
		rises = append(rises, item{colWhen: day(r.When), colWho: cellText(safe(r.Merchant)), colWhat: "up from " + p.money(r.From, r.Currency),
			colAmount: p.money(r.To, r.Currency)})
	}
	group(&b, "Price rises", rises)
	return b.String()
}

func (p *page) travel() string {
	tr := p.t.Travel
	if len(tr.Trips) == 0 {
		return ""
	}
	parts := []string{plural(len(tr.Trips), "trip", "trips")}
	if tr.Flights > 0 {
		parts = append(parts, plural(tr.Flights, "flight", "flights"))
	}
	if tr.Nights > 0 {
		parts = append(parts, plural(tr.Nights, "hotel night", "hotel nights"))
	}
	var b strings.Builder
	b.WriteString(strings.Join(parts, ", ") + ".\n")
	var rows []item
	for _, trip := range tr.Trips {
		name := safe(trip.Place)
		if name == "" {
			name = safe(trip.Merchant)
		}
		when := "booked " + day(trip.Booked)
		if !trip.From.IsZero() {
			when = span(trip.From, trip.To)
		}
		rows = append(rows, item{colWhen: when, colWho: cellText(name), colAmount: p.sums(trip.Cost), colCount: num(trip.Bookings)})
	}
	b.WriteString("\n" + foldTable(rows))
	return b.String()
}

func (p *page) deliveries() string {
	d := p.t.Deliveries
	var b strings.Builder
	if d.Notices > 0 {
		fmt.Fprintf(&b, "- %s\n", plural(d.Notices, "shipping or delivery notice", "shipping and delivery notices"))
	}
	if d.Returns > 0 {
		line := plural(d.Returns, "return", "returns") + " started"
		if n := len(d.NoRefund); n > 0 {
			line += fmt.Sprintf("; %d still without a refund", n)
		}
		b.WriteString("- " + line + "\n")
	}
	return b.String()
}

func (p *page) people() string {
	pe := p.t.People
	var b strings.Builder
	if len(pe.Most) > 0 {
		names := make([]string, len(pe.Most))
		for i, m := range pe.Most {
			names[i] = fmt.Sprintf("%s (%s)", safe(m.Name), num(m.Count))
		}
		b.WriteString("- Wrote to you most: " + strings.Join(names, ", ") + "\n")
	}
	if f := pe.Fastest; f != nil {
		fmt.Fprintf(&b, "- You replied fastest to: %s (usually within %s)\n", safe(f.Name), howLong(f.Median))
	}
	if n := pe.NewRepliedTo; n > 0 {
		line := plural(n, "person", "people") + " you wrote back to"
		switch regulars := pe.NewRegulars; {
		case regulars == 0:
		case n == 1:
			line += ", who became a regular"
		case regulars == 1:
			line += ", including 1 who became a regular"
		default:
			line += fmt.Sprintf(", including %s who became regulars", num(regulars))
		}
		fmt.Fprintf(&b, "- New in %d: %s\n", p.t.Year, line)
	}
	if pe.Waiting > 0 {
		when := "at year end"
		if p.t.Months < 12 {
			when = "now"
		}
		fmt.Fprintf(&b, "- Still waiting on your reply %s: %s, the oldest from %s\n", when,
			plural(pe.Waiting, "conversation", "conversations"), day(pe.WaitingOldest))
	}
	return b.String()
}

// kindWords names the kinds of file the query package counts, one and many.
var kindWords = map[string][2]string{
	"pdf": {"PDF", "PDFs"}, "image": {"image", "images"}, "document": {"document", "documents"},
	"spreadsheet": {"spreadsheet", "spreadsheets"}, "presentation": {"presentation", "presentations"},
	"archive": {"archive", "archives"}, "calendar": {"calendar invite", "calendar invites"},
	"audio": {"audio file", "audio files"}, "video": {"video", "videos"},
}

func (p *page) work() string {
	w := p.t.Work
	var b strings.Builder
	if len(w.Domains) > 0 {
		from := safe(w.Domains[0].Domain)
		if others := len(w.Domains) - 1; others > 0 {
			from += " and " + plural(others, "other domain", "other domains")
		}
		line := fmt.Sprintf("- %s from %s you write back to", plural(w.Messages, "message", "messages"), from)
		if w.BusiestMonth != 0 {
			line += "; busiest month " + w.BusiestMonth.String()
		}
		b.WriteString(line + "\n")
	}
	if w.Attachments > 0 {
		line := "- " + plural(w.Attachments, "attachment", "attachments") + " received"
		var kinds []string
		for _, k := range w.ByKind {
			words, known := kindWords[k.Kind]
			if !known {
				words = [2]string{"other file", "other files"}
			}
			if kinds = append(kinds, plural(k.Count, words[0], words[1])); len(kinds) == 3 {
				break
			}
		}
		if len(kinds) > 0 {
			line += ": " + strings.Join(kinds, ", ")
		}
		b.WriteString(line + "\n")
	}
	waiting := ""
	if w.Unsigned > 0 {
		waiting = fmt.Sprintf("%d waiting for a signature since %s", w.Unsigned, day(w.UnsignedSince))
	}
	switch {
	case w.Signed > 0 && waiting != "":
		fmt.Fprintf(&b, "- Signed: %s (signature notices); %s\n", plural(w.Signed, "document", "documents"), waiting)
	case w.Signed > 0:
		fmt.Fprintf(&b, "- Signed: %s (signature notices)\n", plural(w.Signed, "document", "documents"))
	case waiting != "":
		b.WriteString("- Signature notices: " + waiting + "\n")
	}
	return b.String()
}

func (p *page) inbox() string {
	in := p.t.Inbox
	var b strings.Builder
	if in.Busiest != 0 {
		fmt.Fprintf(&b, "- Busiest month: %s, %s. Quietest: %s, %s.\n", in.Busiest, plural(in.Months[in.Busiest-1], "message", "messages"),
			in.Quietest, num(in.Months[in.Quietest-1]))
	}
	if in.Bulk > 0 && in.Received > 0 {
		fmt.Fprintf(&b, "- %s was bulk: newsletters, offers and notifications from %s\n",
			share(int(divRound(int64(in.Bulk)*1000, int64(in.Received)))), plural(in.BulkSenders, "sender", "senders"))
	}
	if in.Days > 0 {
		fmt.Fprintf(&b, "- Filing kept the Inbox under %d messages on %s of %s days\n", in.SmallLimit, num(in.SmallDays), num(in.Days))
	}
	if n := len(in.NeverOpened); n > 0 {
		names := make([]item, n)
		for i, s := range in.NeverOpened {
			names[i] = item{colWho: cellText(safe(s.Name))}
		}
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "%s never opened all year. Unsubscribing would cut about %s.\n",
			pluralVerb(n, "newsletter was", "newsletters were"), plural(in.NeverOpenedOf, "email", "emails"))
		b.WriteString("\n" + foldTable(names))
	}
	return b.String()
}

func (p *page) accountant() string {
	if len(p.t.Accountant) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Not tax advice: a list of receipts that may matter.\n")
	for _, g := range p.t.Accountant {
		line := fmt.Sprintf("- %s: %s, %s", g.Name, plural(g.Receipts, "receipt", "receipts"), p.money(g.Total, g.Currency))
		if g.Name == "Possible business costs" {
			line += " (software and subscriptions, and receipts that arrived in a work account)"
		}
		b.WriteString(line + "\n")
	}
	fmt.Fprintf(&b, "- Export: `sully review --year %d --csv` gives every purchase row with links\n", p.t.Year)
	return b.String()
}

func (p *page) nextYear() string {
	n := p.t.NextYear
	var b strings.Builder
	if n.Continuing > 0 {
		fmt.Fprintf(&b, "- %s more often than once a year and carry on, about %s a month\n",
			pluralVerb(n.Continuing, "subscription charges", "subscriptions charge"), p.sums(n.MonthlyCost))
	}
	if len(n.Renewals) > 0 {
		// The renewals come last, so that their fold takes in nothing else.
		fmt.Fprintf(&b, "- %s expected between January and March, %s in total last time\n",
			plural(len(n.Renewals), "renewal", "renewals"), p.sums(n.Total))
		var rows []item
		for _, r := range n.Renewals {
			rows = append(rows, item{colWhen: "around " + day(r.Due), colWho: cellText(safe(r.Merchant)), colWhat: "last time",
				colAmount: p.money(r.LastAmount, r.Currency)})
		}
		b.WriteString("\n" + foldTable(rows))
	}
	return b.String()
}

// table is a Markdown table whose columns are padded, so that it also reads well as plain text.
type table struct {
	head  []string
	right []bool // which columns are right-aligned
	rows  [][]string
}

func (tb *table) add(cells ...string) { tb.rows = append(tb.rows, cells) }

func (tb *table) String() string {
	if len(tb.rows) == 0 {
		return ""
	}
	width := make([]int, len(tb.head))
	for i, h := range tb.head {
		width[i] = max(3, utf8.RuneCountInString(h))
	}
	for _, row := range tb.rows {
		for i, cell := range row {
			width[i] = max(width[i], utf8.RuneCountInString(cell))
		}
	}
	var b strings.Builder
	line := func(cells []string) {
		b.WriteString("|")
		for i, cell := range cells {
			pad := strings.Repeat(" ", width[i]-utf8.RuneCountInString(cell))
			if tb.right[i] {
				b.WriteString(" " + pad + cell + " |")
			} else {
				b.WriteString(" " + cell + pad + " |")
			}
		}
		b.WriteString("\n")
	}
	line(tb.head)
	b.WriteString("|")
	for i := range tb.head {
		if tb.right[i] {
			b.WriteString(strings.Repeat("-", width[i]+1) + ":|")
		} else {
			b.WriteString(strings.Repeat("-", width[i]+2) + "|")
		}
	}
	b.WriteString("\n")
	for _, row := range tb.rows {
		line(row)
	}
	return b.String()
}

// what is a row's description for a line of the review: cleaned, and without the travel days a
// booking's description ends in ("Flight to Lisbon, 2025-07-08 to 2025-07-15" is "Flight to Lisbon").
func what(description string) string {
	s := safe(description)
	if loc := isoDate.FindStringIndex(s); loc != nil {
		s = s[:loc[0]]
	}
	return strings.TrimRight(s, " ,;:-")
}

// safe cleans a piece of text that came out of mail before it is printed: one line, no markup.
func safe(s string) string {
	return cleanText(s, maxDescriptionChars)
}

// link writes " [label](address)" for the first address that is safe to print, or nothing.
func link(label string, addresses ...string) string {
	for _, a := range addresses {
		lower := strings.ToLower(a)
		if a == "" || strings.ContainsAny(a, " \t\r\n()<>\"`") {
			continue
		}
		if strings.HasPrefix(lower, "javascript:") || strings.HasPrefix(lower, "data:") || strings.HasPrefix(lower, "vbscript:") || strings.HasPrefix(lower, "file:") {
			continue
		}
		return " [" + label + "](" + a + ")"
	}
	return ""
}

// num prints a count with thousands separators: "18,342".
func num(n int) string {
	if n < 0 {
		return "-" + num(-n)
	}
	return digitsOf(int64(n), 0)
}

// plural prints a count with its noun: "1 receipt", "412 receipts".
func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return num(n) + " " + many
}

// pluralVerb is plural for a noun that brings its verb: "1 mail was", "3 mails were".
func pluralVerb(n int, one, many string) string { return plural(n, one, many) }

// listOf joins names the way a sentence does: "a", "a and b", "a, b and c".
func listOf(items []string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

// foldAt is how many items a list shows before the rest fold under "and 12 more", as in the brief.
const foldAt = 5

// day prints a date without its year: "2 Feb".
func day(t time.Time) string { return t.Format("2 Jan") }

// span prints a stretch of days: "10 Jul", "18 to 21 Apr", "28 Jun to 3 Jul".
func span(from, to time.Time) string {
	switch {
	case from.YearDay() == to.YearDay() && from.Year() == to.Year():
		return day(from)
	case from.Month() == to.Month() && from.Year() == to.Year():
		return fmt.Sprintf("%d to %s", from.Day(), day(to))
	}
	return day(from) + " to " + day(to)
}

// howLong prints a length of time in the largest unit that fits: "30 minutes", "2 hours", "3 days".
func howLong(d time.Duration) string {
	switch {
	case d < time.Hour:
		return plural(max(int(d.Round(time.Minute)/time.Minute), 1), "minute", "minutes")
	case d < 48*time.Hour:
		return plural(int(d.Round(time.Hour)/time.Hour), "hour", "hours")
	}
	return plural(int(d.Round(24*time.Hour)/(24*time.Hour)), "day", "days")
}
