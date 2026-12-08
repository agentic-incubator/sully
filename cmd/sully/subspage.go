package main

import (
	"context"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/deliver"
	"github.com/agentic-incubator/sully/internal/query"
	"github.com/agentic-incubator/sully/internal/render"
)

// sendersPageView is `sully subs --page --json`.
type sendersPageView struct {
	Since *time.Time `json:"since"` // null: everything in sully's index
	// Min is the fewest mails a sender sent in that time to be listed.
	Min     int                `json:"min"`
	Files   []string           `json:"files"`
	Senders []query.ListSender `json:"senders"`
	// NoLink is the senders of list mail that never gave a way to unsubscribe, A to Z.
	NoLink []query.ListSender `json:"no_link"`
}

// pageSpan is what `sully subs --page` was asked to cover.
type pageSpan struct {
	since string // a date or a length of time; "" for the default
	min   int    // the fewest mails; 0 for the default
	all   bool   // every sender, from all of sully's mail
}

// The senders page's defaults: the last two years, and senders that wrote at least twice in them.
const (
	pageYears = 2
	pageMin   = 2
	// quietAfter is how long without mail makes a sender "gone quiet".
	quietAfter = 90 * 24 * time.Hour
	// loudestShown is how many senders "Loudest you never open" lists.
	loudestShown = 10
)

// runSendersPage writes the senders of list or automated mail, grouped by company and A to Z, with the
// way out each gave, to a Markdown file and a page in brief.output_dir. It reads sully's index only.
func runSendersPage(ctx context.Context, a *app, l *lookup, span pageSpan, asJSON bool) error {
	now := a.now()
	start, minimum := now.AddDate(-pageYears, 0, 0), pageMin
	switch {
	case span.all:
		start, minimum = time.Unix(0, 0).UTC(), 1
	case strings.TrimSpace(span.since) != "":
		at, err := config.ParseSince(span.since, now, a.zone)
		if err != nil {
			return usagef("--since takes a date like 2026-01-01, or a length of time like 90d; got %q", span.since)
		}
		start = at
	}
	if span.min > 0 {
		minimum = span.min
	}
	var from *time.Time
	if !span.all {
		from = &start
	}
	senders, err := l.q.ListSenders(ctx, start, now.Add(time.Minute))
	if err != nil {
		return err
	}
	withLink, noLink := []query.ListSender{}, []query.ListSender{}
	for _, s := range senders {
		switch {
		case s.Count < minimum:
		case pageLink(s.UnsubscribeLink) != "":
			withLink = append(withLink, s)
		default:
			noLink = append(noLink, s)
		}
	}
	senders = withLink
	md := sendersPage(senders, noLink, from, minimum, now, a.zone)
	name := "senders-" + now.In(a.zone).Format("2006-01-02")
	page := deliver.Brief{Title: render.Title(md), Markdown: md, Date: now, File: name}
	view := sendersPageView{Since: from, Min: minimum, Files: []string{}, Senders: senders, NoLink: noLink}
	for _, format := range []string{config.FormatMarkdown, config.FormatHTML} {
		where, err := deliver.One(ctx, l.cfg, format, page)
		if err != nil {
			return err
		}
		view.Files = append(view.Files, where)
	}
	if asJSON {
		return a.printJSON(view)
	}
	a.out("%s, A to Z, with the way out each one gave", count(len(senders), "sender"))
	if len(noLink) > 0 {
		a.out(", and %s that gave none, listed apart at the end", count(len(noLink), "sender"))
	}
	a.out(":\n")
	for _, f := range view.Files {
		a.out("  %s\n", f)
	}
	a.out("sully shows the unsubscribe links and never opens them.\n")
	return nil
}

// company is one company's senders on the page: every address it wrote from, as one row.
type company struct {
	name     string
	senders  []query.ListSender
	count    int
	opened   int
	first    time.Time
	last     time.Time
	needed   string
	accounts []string
}

// companies groups senders by the company their domain names, keeping the order of their first
// sender. An address at a free mail domain is a company of its own.
func companies(senders []query.ListSender) []*company {
	var out []*company
	byKey := map[string]*company{}
	for _, s := range senders {
		key := query.CompanyDomain(domainOf(s.Email))
		if key == "" {
			key = strings.ToLower(s.Email)
		}
		c := byKey[key]
		if c == nil {
			c = &company{}
			byKey[key] = c
			out = append(out, c)
		}
		c.senders = append(c.senders, s)
		c.count += s.Count
		c.opened += s.Opened
		if c.first.IsZero() || (!s.FirstSeen.IsZero() && s.FirstSeen.Before(c.first)) {
			c.first = s.FirstSeen
		}
		if s.LastSeen.After(c.last) {
			c.last = s.LastSeen
		}
		if s.Needed != "" && (c.needed == "" || neededBefore(s.Needed, c.needed)) {
			c.needed = s.Needed
		}
		for _, a := range s.Accounts {
			if !slices.Contains(c.accounts, a) {
				c.accounts = append(c.accounts, a)
			}
		}
	}
	for _, c := range out {
		// The company is named by its busiest sender.
		busiest := c.senders[0]
		for _, s := range c.senders[1:] {
			if s.Count > busiest.Count {
				busiest = s
			}
		}
		c.name = strings.TrimSpace(busiest.Name)
		if c.name == "" {
			c.name = busiest.Email
		}
	}
	// A to Z by the name the row shows, which may not be the name its first sender gave.
	// Names that start with no letter come first, under one "#".
	key := func(c *company) string {
		if firstLetter(c.name) == "#" {
			return "0" + strings.ToLower(c.name)
		}
		return "1" + strings.ToLower(c.name)
	}
	sort.SliceStable(out, func(i, j int) bool { return key(out[i]) < key(out[j]) })
	return out
}

// neededBefore reports whether kind a matters more than kind b.
func neededBefore(a, b string) bool {
	order := []string{query.NeededSecurity, query.NeededReceipts, query.NeededDeliveries, query.NeededTravel}
	return slices.Index(order, a) < slices.Index(order, b)
}

// domainOf is the domain of an address.
func domainOf(email string) string {
	if at := strings.LastIndex(email, "@"); at >= 0 {
		return email[at+1:]
	}
	return ""
}

// perMonth is how many mails a month a company sent from its first mail in the span to now, or from
// the span's start, whichever is later. A span shorter than a month counts as a month.
func (c *company) perMonth(now time.Time) float64 {
	months := now.Sub(c.first).Hours() / 24 / 30.44
	if months < 1 {
		months = 1
	}
	return float64(c.count) / months
}

// sendersPage is the Markdown of the senders page: the loudest senders never opened, then a heading for
// each first letter with one row a company, then the companies gone quiet, then the senders that gave
// no way out.
func sendersPage(senders, noLink []query.ListSender, since *time.Time, minimum int, now time.Time, zone *time.Location) string {
	var b strings.Builder
	b.WriteString("# Senders A to Z, " + now.In(zone).Format("Monday 2 January 2006") + "\n\n")
	span := "everything in sully's index"
	if since != nil {
		span = "mail since " + since.In(zone).Format("Mon 2 Jan 2006")
	}
	at := "with any mail"
	if minimum > 1 {
		at = "with at least " + count(minimum, "mail")
	}
	b.WriteString("Newsletters, shops and services that wrote to you, from " + span + ", " + at + ". " +
		"Addresses of one company share a row. A month is how many mails a month they sent; Opened is how much of it you opened. " +
		"\"Careful\" marks a sender of receipts, delivery notices, travel plans or security alerts: unsubscribing may cost you mail you need. " +
		"Those that gave no way out are listed apart at the end. sully shows these links and never opens them.\n")
	if len(senders) == 0 && len(noLink) == 0 {
		b.WriteString("\nNo sender of list mail yet.\n")
		return b.String()
	}
	several := manyListAccounts(senders, noLink)
	all := companies(senders)
	var active, quiet []*company
	never := 0
	for _, c := range all {
		if c.opened == 0 {
			never++
		}
		if now.Sub(c.last) > quietAfter {
			quiet = append(quiet, c)
		} else {
			active = append(active, c)
		}
	}
	companiesText := strconv.Itoa(len(all)) + " companies"
	if len(all) == 1 {
		companiesText = "1 company"
	}
	b.WriteString("\n" + companiesText + " gave a way out. You never opened mail from " + strconv.Itoa(never) +
		" of them, and " + strconv.Itoa(len(quiet)) + " sent nothing in the last 90 days.\n")

	row := func(c *company, withLink bool) senderRow {
		r := senderRow{when: c.last.In(zone).Format("2 Jan 2006"), who: companyWho(c), count: c.count,
			month: monthText(c.perMonth(now)), opened: openedText(c.opened, c.count)}
		if several && len(c.accounts) > 0 {
			r.what = append(r.what, "to "+pageText(accountList(c.accounts)))
		}
		if withLink {
			oneClick := true
			for _, s := range c.senders {
				oneClick = oneClick && s.UnsubscribeOneClick
			}
			if oneClick {
				r.what = append(r.what, "one click")
			}
			r.link = companyLinks(c)
		}
		for _, s := range c.senders {
			if g := query.GuessLabel(s.Guess); g != "" && !slices.Contains(r.what, g) {
				r.what = append(r.what, g)
			}
		}
		if c.needed != "" {
			r.what = append(r.what, "**careful**: "+query.NeededLabel(c.needed))
		}
		return r
	}

	// The loudest companies whose mail was never opened: the easiest to let go.
	var loud []*company
	for _, c := range active {
		if c.opened == 0 {
			loud = append(loud, c)
		}
	}
	sort.SliceStable(loud, func(i, j int) bool { return loud[i].perMonth(now) > loud[j].perMonth(now) })
	if len(loud) > loudestShown {
		loud = loud[:loudestShown]
	}
	var rows []senderRow
	if len(loud) > 0 {
		b.WriteString("\n## Loudest you never open\n\n")
		for _, c := range loud {
			rows = append(rows, row(c, true))
		}
		writeSenderTable(&b, rows)
		rows = nil
	}

	letter := ""
	for _, c := range active {
		if l := firstLetter(c.name); l != letter {
			writeSenderTable(&b, rows)
			rows = nil
			letter = l
			b.WriteString("\n## " + letter + "\n\n")
		}
		rows = append(rows, row(c, true))
	}
	writeSenderTable(&b, rows)
	rows = nil
	if len(quiet) > 0 {
		b.WriteString("\n## Gone quiet (" + strconv.Itoa(len(quiet)) + ")\n\n")
		b.WriteString("These sent nothing in the last 90 days. They may have stopped already, so unsubscribing does little.\n\n")
		for _, c := range quiet {
			rows = append(rows, row(c, true))
		}
		writeSenderTable(&b, rows)
		rows = nil
	}
	if len(noLink) > 0 {
		none := companies(noLink)
		b.WriteString("\n## Can't unsubscribe (" + strconv.Itoa(len(none)) + ")\n\n")
		b.WriteString("These sent list, automated or vendor mail and never gave a way to unsubscribe. " +
			"\"Probably a vendor\" and \"probably a business or organization\" are guesses: you never wrote to them, " +
			"and their subjects look like receipts or their domain also sends list mail. A vendor sends receipts from " +
			"its own domain; a school, a government office or a non-profit is never called one. " +
			"Your mail app's block or filter rules are the way to stop them.\n\n")
		for _, c := range none {
			rows = append(rows, row(c, false))
		}
		writeSenderTable(&b, rows)
	}
	return b.String()
}

// companyWho is the Who cell of a company: its name in bold, and its addresses. When more than one of
// them gave a way out, each is numbered, and the Link cell's links carry the same numbers.
func companyWho(c *company) string {
	numbered := len(c.senders) > 1 && companyLinks(c) != "" && strings.Count(companyLinks(c), "](") > 1
	var emails []string
	n := 0
	for _, s := range c.senders {
		e := pageText(s.Email)
		if numbered && pageLink(s.UnsubscribeLink) != "" {
			n++
			e = strconv.Itoa(n) + " " + e
		}
		emails = append(emails, e)
	}
	if len(c.senders) == 1 && strings.TrimSpace(c.senders[0].Name) == "" {
		return "**" + emails[0] + "**"
	}
	return "**" + pageText(c.name) + "** (" + strings.Join(emails, ", ") + ")"
}

// companyLinks is the Link cell of a company: one unsubscribe link, or one for each of its addresses
// that gave one, numbered as the Who cell numbers them.
func companyLinks(c *company) string {
	var links []string
	for _, s := range c.senders {
		if link := pageLink(s.UnsubscribeLink); link != "" {
			links = append(links, link)
		}
	}
	if len(links) == 1 {
		return "[unsubscribe](" + links[0] + ")"
	}
	for i, link := range links {
		links[i] = "[unsubscribe " + strconv.Itoa(i+1) + "](" + link + ")"
	}
	return strings.Join(links, " ")
}

// monthText writes mails a month: one decimal below 10, none above.
func monthText(n float64) string {
	if n >= 10 {
		return strconv.FormatFloat(n, 'f', 0, 64)
	}
	return strconv.FormatFloat(n, 'f', 1, 64)
}

// openedText writes how much of a sender's mail was opened: "never", "all" or a percentage.
func openedText(opened, total int) string {
	switch {
	case total <= 0 || opened <= 0:
		return "never"
	case opened >= total:
		return "all"
	}
	p := opened * 100 / total
	if p < 1 {
		p = 1
	}
	return strconv.Itoa(p) + "%"
}

// senderRow is one company on the page, in the columns every brief uses: when their newest mail came,
// who, what (the accounts, one click, a guess, a warning), mails a month, how much was opened, how many
// mails, and the way out.
type senderRow struct {
	when, who, link, month, opened string
	what                           []string
	count                          int
}

// writeSenderTable writes senders as a table. What and Link show only when a row has one.
func writeSenderTable(b *strings.Builder, rows []senderRow) {
	if len(rows) == 0 {
		return
	}
	what, link := false, false
	for _, r := range rows {
		what = what || len(r.what) > 0
		link = link || r.link != ""
	}
	head, rule := "| When | Who |", "| --- | --- |"
	if what {
		head, rule = head+" What |", rule+" --- |"
	}
	head, rule = head+" A month | Opened | Count |", rule+" ---: | ---: | ---: |"
	if link {
		head, rule = head+" Link |", rule+" --- |"
	}
	b.WriteString(head + "\n" + rule + "\n")
	for _, r := range rows {
		line := "| " + r.when + " | " + r.who + " |"
		if what {
			line += " " + strings.Join(r.what, " · ") + " |"
		}
		line += " " + r.month + " | " + r.opened + " | " + strconv.Itoa(r.count) + " |"
		if link {
			line += " " + r.link + " |"
		}
		b.WriteString(line + "\n")
	}
}

// manyListAccounts reports whether the senders between them wrote to more than one account.
func manyListAccounts(lists ...[]query.ListSender) bool {
	seen := map[string]bool{}
	for _, list := range lists {
		for _, s := range list {
			for _, a := range s.Accounts {
				seen[a] = true
			}
		}
	}
	return len(seen) > 1
}

// firstLetter is the heading a sender goes under: their first letter, or "#" for anything else.
func firstLetter(label string) string {
	r, _ := utf8.DecodeRuneInString(label)
	if unicode.IsLetter(r) {
		return strings.ToUpper(string(r))
	}
	return "#"
}

// pageText makes a sender's name or address safe inside a Markdown table cell: no marks that would make
// a link, bold or code, no bar that would end the cell, and no line breaks.
func pageText(s string) string {
	return strings.NewReplacer("[", "(", "]", ")", "*", "", "`", "'", "<", "‹", ">", "›", "|", "/").Replace(plain(s))
}

// pageLink is an unsubscribe link as the page may hold it, or "" when it is not a web or mail link.
// Brackets are written the way an address may write them, so they cannot end the link early.
func pageLink(link string) string {
	link = strings.NewReplacer("(", "%28", ")", "%29", "|", "%7C").Replace(strings.TrimSpace(link))
	if !render.SafeLink(link) {
		return ""
	}
	return link
}
