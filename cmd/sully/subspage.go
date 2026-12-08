package main

import (
	"context"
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
	Since   *time.Time         `json:"since"` // null: everything in sully's index
	Files   []string           `json:"files"`
	Senders []query.ListSender `json:"senders"`
	// NoLink is the senders of list mail that never gave a way to unsubscribe, A to Z.
	NoLink []query.ListSender `json:"no_link"`
}

// runSendersPage writes every sender of list or automated mail that gave a way to unsubscribe, A to Z,
// with that link, to a Markdown file and a page in brief.output_dir. It reads sully's index only.
func runSendersPage(ctx context.Context, a *app, l *lookup, since string, asJSON bool) error {
	now := a.now()
	start := time.Unix(0, 0).UTC()
	var from *time.Time
	if strings.TrimSpace(since) != "" {
		at, err := config.ParseSince(since, now, a.zone)
		if err != nil {
			return usagef("--since takes a date like 2026-01-01, or a length of time like 90d; got %q", since)
		}
		start, from = at, &at
	}
	senders, err := l.q.ListSenders(ctx, start, now.Add(time.Minute))
	if err != nil {
		return err
	}
	withLink, noLink := []query.ListSender{}, []query.ListSender{}
	for _, s := range senders {
		if pageLink(s.UnsubscribeLink) != "" {
			withLink = append(withLink, s)
		} else {
			noLink = append(noLink, s)
		}
	}
	senders = withLink
	md := sendersPage(senders, noLink, from, now, a.zone)
	name := "senders-" + now.In(a.zone).Format("2006-01-02")
	page := deliver.Brief{Title: render.Title(md), Markdown: md, Date: now, File: name}
	view := sendersPageView{Since: from, Files: []string{}, Senders: senders, NoLink: noLink}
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

// sendersPage is the Markdown of the senders page: a heading for each first letter, one line a sender.
func sendersPage(senders, noLink []query.ListSender, since *time.Time, now time.Time, zone *time.Location) string {
	var b strings.Builder
	b.WriteString("# Senders A to Z, " + now.In(zone).Format("Monday 2 January 2006") + "\n\n")
	span := "everything in sully's index"
	if since != nil {
		span = "mail since " + since.In(zone).Format("Mon 2 Jan 2006")
	}
	b.WriteString("Newsletters, shops and services that wrote to you, from " + span + ". " +
		"Each row gives the way out the sender's newest mail offered; those that gave none are listed apart at the end. " +
		"sully shows these links and never opens them.\n")
	if len(senders) == 0 && len(noLink) == 0 {
		b.WriteString("\nNo sender of list mail yet.\n")
		return b.String()
	}
	// Name the accounts when the senders between them wrote to more than one.
	several := manyListAccounts(senders, noLink)
	to := func(s query.ListSender) []string {
		if !several || len(s.Accounts) == 0 {
			return nil
		}
		return []string{"to " + pageText(accountList(s.Accounts))}
	}
	who := func(s query.ListSender) string {
		if strings.TrimSpace(s.Name) == "" {
			return "**" + pageText(s.Email) + "**"
		}
		return "**" + pageText(s.Name) + "** (" + pageText(s.Email) + ")"
	}
	letter := ""
	var rows []senderRow
	flush := func() {
		writeSenderTable(&b, rows)
		rows = nil
	}
	for _, s := range senders {
		label := strings.TrimSpace(s.Name)
		if label == "" {
			label = s.Email
		}
		if l := firstLetter(label); l != letter {
			flush()
			letter = l
			b.WriteString("\n## " + letter + "\n\n")
		}
		r := senderRow{when: s.LastSeen.In(zone).Format("Mon 2 Jan 2006"), who: who(s), count: s.Count, what: to(s),
			link: "[unsubscribe](" + pageLink(s.UnsubscribeLink) + ")"}
		if s.UnsubscribeOneClick {
			r.what = append(r.what, "one click")
		}
		rows = append(rows, r)
	}
	flush()
	if len(noLink) > 0 {
		b.WriteString("\n## Can't unsubscribe (" + strconv.Itoa(len(noLink)) + ")\n\n")
		b.WriteString("These sent list, automated or vendor mail and never gave a way to unsubscribe. " +
			"\"Probably a vendor\" and \"probably a business or organization\" are guesses: you never wrote to them, " +
			"and their subjects look like receipts or their domain also sends list mail. A vendor sends receipts from " +
			"its own domain; a school, a government office or a non-profit is never called one. " +
			"Your mail app's block or filter rules are the way to stop them.\n\n")
		for _, s := range noLink {
			r := senderRow{when: s.LastSeen.In(zone).Format("Mon 2 Jan 2006"), who: who(s), count: s.Count, what: to(s)}
			if g := query.GuessLabel(s.Guess); g != "" {
				r.what = append(r.what, g)
			}
			rows = append(rows, r)
		}
		flush()
	}
	return b.String()
}

// senderRow is one sender on the page, in the columns every brief uses: when their newest mail came,
// who, what (the accounts, one click, a guess), how many mails, and the way out.
type senderRow struct {
	when, who, link string
	what            []string
	count           int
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
	head, rule = head+" Count |", rule+" ---: |"
	if link {
		head, rule = head+" Link |", rule+" --- |"
	}
	b.WriteString(head + "\n" + rule + "\n")
	for _, r := range rows {
		line := "| " + r.when + " | " + r.who + " |"
		if what {
			line += " " + strings.Join(r.what, " · ") + " |"
		}
		line += " " + strconv.Itoa(r.count) + " |"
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
