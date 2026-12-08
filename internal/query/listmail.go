package query

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/store/schema"
)

// ListSender is one sender of list or automated mail in a span of time: how much they sent, their
// newest mail, and the way out their newest mail with a List-Unsubscribe header offered.
type ListSender struct {
	Name  string `json:"name"`
	Email string `json:"email"`
	// Count is how many of their mails arrived in the span. Exact, whatever the window's list limit.
	Count         int       `json:"count"`
	LatestID      int64     `json:"latest_id"`
	LatestSubject string    `json:"latest_subject"`
	LastSeen      time.Time `json:"last_seen"` // when their newest mail in the span arrived
	// UnsubscribeLink comes from the List-Unsubscribe header of their newest mail in the span that had
	// one: a web link when it gave one, else a mailto. Empty when none of their mail in the span offered
	// a way out. sully shows it and never opens it.
	UnsubscribeLink string `json:"unsubscribe_link"`
	// UnsubscribeOneClick is true when that mail said a single request to the web link is enough (RFC 8058).
	UnsubscribeOneClick bool `json:"unsubscribe_one_click"`
	// Accounts are the person's accounts their mail in the span arrived in, the one with most first.
	Accounts []string `json:"accounts"`
	// Guess is set for a sender whose mail carries no list header and comes from an address a person
	// could write from, but who is probably not a person: the person never wrote to them, and their
	// subjects look like receipts or their domain also sends list mail. Someone the person answered, or
	// at the domain of one of their own accounts, never gets one. GuessVendor when the subjects look
	// like receipts from a business's own domain; GuessOrganization otherwise, and always for a school,
	// a government office or a non-profit by its domain (.edu, .gov, .org, k12 and the like). A guess,
	// and shown as one. Empty for list mail, which needs no guess.
	Guess string `json:"guess,omitempty"`
}

// The guesses about a sender of mail with no list header.
const (
	GuessVendor       = "vendor"
	GuessOrganization = "organization"
)

// GuessLabel is how a guess reads in a list: "probably a vendor".
func GuessLabel(guess string) string {
	switch guess {
	case GuessVendor:
		return "probably a vendor"
	case GuessOrganization:
		return "probably a business or organization"
	}
	return ""
}

// ListSenders lists the senders of list, automated and vendor mail received from start (included) to
// end (not included), A to Z by name. A sender is listed when their mail's headers or address say a list
// or a machine sent it, when their mail offered a way to unsubscribe, or when they look like a vendor
// (see Vendor). Counts cover the whole span: no list limit cuts them.
func (e *Engine) ListSenders(ctx context.Context, start, end time.Time) ([]ListSender, error) {
	if start.IsZero() || end.IsZero() || !end.After(start) {
		return nil, errors.New("a span of time needs a start and a later end")
	}
	type seen struct {
		ListSender
		addressID  int64
		domain     string
		list       bool // a header, the address or a way out says list or machine
		receipt    bool // a subject looks like a receipt, an invoice or a renewal
		person     bool // the person answered their mail, or they share a domain with the person's account
		perAccount map[string]int
	}
	byEmail := map[string]*seen{}
	var order []string
	err := e.each(ctx, schema.Lines(`
		SELECT m.id, m.received_at, ac.email, m.subject, coalesce(fa.id, 0), coalesce(fa.email, ''), coalesce(fa.display_name, ''),
		  lower(coalesce(fa.domain, '')),`, bulkExpr, `, m.list_unsubscribe, m.list_unsubscribe_post, m.answered,
		  lower(substr(ac.email, instr(ac.email, '@') + 1))`,
		messageFrom, `
		WHERE`, visible, `AND coalesce(fa.is_me, 0) = 0 AND f.role NOT IN ('trash', 'junk', 'drafts', 'sent')
		  AND m.received_at >= ? AND m.received_at < ?
		ORDER BY m.received_at DESC, m.id DESC`), []any{start.Unix(), end.Unix()},
		func(scan func(...any) error) error {
			var (
				id, at, addressID           int64
				account, subject            string
				email, name, domain, header string
				bulk, post, answered        bool
				ownDomain                   string
			)
			if err := scan(&id, &at, &account, &subject, &addressID, &email, &name, &domain, &bulk, &header, &post, &answered, &ownDomain); err != nil {
				return err
			}
			key := strings.ToLower(strings.TrimSpace(email))
			if key == "" {
				return nil
			}
			s := byEmail[key]
			if s == nil {
				// Rows come newest first: the first one is their newest mail.
				s = &seen{ListSender: ListSender{Email: email, Name: name, LatestID: id, LatestSubject: subject,
					LastSeen: time.Unix(at, 0).UTC()}, addressID: addressID, domain: domain, perAccount: map[string]int{}}
				byEmail[key] = s
				order = append(order, key)
			}
			s.Count++
			s.perAccount[account]++
			if s.Name == "" {
				s.Name = name
			}
			link := unsubscribeLink(header)
			if IsBulk(bulk, email) || link != "" {
				s.list = true
			}
			if receiptSignal.match(subject, email) {
				s.receipt = true
			}
			if answered || (domain != "" && domain == ownDomain && !freeMailDomain(domain)) {
				s.person = true
			}
			if s.UnsubscribeLink == "" && link != "" {
				s.UnsubscribeLink = link
				s.UnsubscribeOneClick = post && strings.HasPrefix(strings.ToLower(link), "http")
			}
			return nil
		})
	if err != nil {
		return nil, err
	}

	// The vendor test needs to know who the person has written to, and which domains send list mail.
	var doubtful bool
	listDomains := map[string]bool{}
	for _, key := range order {
		if s := byEmail[key]; s.list {
			listDomains[s.domain] = true
		} else {
			doubtful = true
		}
	}
	written := map[int64]bool{}
	if doubtful {
		if err := e.each(ctx, `SELECT domain FROM address a JOIN sender_stats s ON s.address_id = a.id
			WHERE s.bulk = 1 AND a.is_me = 0 GROUP BY domain`, nil, func(scan func(...any) error) error {
			var d string
			if err := scan(&d); err != nil {
				return err
			}
			listDomains[strings.ToLower(d)] = true
			return nil
		}); err != nil {
			return nil, err
		}
		if err := e.each(ctx, schema.Lines(`
			SELECT DISTINCT r.address_id FROM message_recipient r
			JOIN message m ON m.id = r.message_id
			JOIN address me ON me.id = m.from_address_id
			WHERE me.is_me = 1 AND r.role IN ('to', 'cc', 'bcc')`), nil, func(scan func(...any) error) error {
			var id int64
			if err := scan(&id); err != nil {
				return err
			}
			written[id] = true
			return nil
		}); err != nil {
			return nil, err
		}
	}

	out := make([]ListSender, 0, len(order))
	for _, key := range order {
		s := byEmail[key]
		if !s.list {
			// Mail with no list headers from an address a person could write from: a vendor only when
			// the person never wrote to it or answered it, it is not at the domain of one of the
			// person's own accounts (a colleague), and its subjects look like receipts or its domain
			// also sends list mail. A free mail domain says nothing about who owns an address.
			vendorDomain := listDomains[s.domain] && !freeMailDomain(s.domain)
			if s.person || written[s.addressID] || (!s.receipt && !vendorDomain) {
				continue
			}
			s.Guess = GuessOrganization
			if s.receipt && !freeMailDomain(s.domain) && !organizationDomain(s.domain) {
				s.Guess = GuessVendor
			}
		}
		ls := s.ListSender
		ls.Accounts = make([]string, 0, len(s.perAccount))
		for account := range s.perAccount {
			ls.Accounts = append(ls.Accounts, account)
		}
		counts := s.perAccount
		sort.Slice(ls.Accounts, func(i, j int) bool {
			a, b := ls.Accounts[i], ls.Accounts[j]
			if counts[a] != counts[b] {
				return counts[a] > counts[b]
			}
			return a < b
		})
		out = append(out, ls)
	}
	SortAToZ(out)
	return out, nil
}

// organizationDomain reports whether a domain's ending says it belongs to a school, a government or a
// non-profit: .edu, .gov, .mil, .org, .int, a k12 domain, and their country forms such as .ac.uk or
// .gov.au.
func organizationDomain(domain string) bool {
	labels := strings.Split(strings.ToLower(strings.TrimSuffix(domain, ".")), ".")
	for i, l := range labels {
		if i == 0 {
			continue // the name itself says nothing
		}
		switch l {
		case "edu", "gov", "mil", "org", "int", "k12", "ac", "govt", "school", "sch":
			return true
		}
	}
	return false
}

// freeMailDomain reports whether anyone can have an address at a domain, so that it says nothing about
// who owns one: a shop's newsletter from a Gmail address makes no Gmail user a vendor.
func freeMailDomain(domain string) bool {
	switch strings.ToLower(domain) {
	case "gmail.com", "googlemail.com", "outlook.com", "hotmail.com", "live.com", "msn.com", "yahoo.com", "ymail.com",
		"icloud.com", "me.com", "mac.com", "aol.com", "proton.me", "protonmail.com", "pm.me", "gmx.com", "gmx.net",
		"zoho.com", "fastmail.com", "hey.com", "mail.com", "yandex.com", "qq.com", "163.com", "":
		return true
	}
	return false
}

// SortAToZ puts senders in A to Z order by the name a person reads (their name, or their address
// when they gave none), case left aside.
func SortAToZ(list []ListSender) {
	label := func(s ListSender) string {
		if n := strings.TrimSpace(s.Name); n != "" {
			return strings.ToLower(n)
		}
		return strings.ToLower(s.Email)
	}
	sort.SliceStable(list, func(i, j int) bool {
		a, b := label(list[i]), label(list[j])
		if a != b {
			return a < b
		}
		return strings.ToLower(list[i].Email) < strings.ToLower(list[j].Email)
	})
}

// MessagesFrom lists the mail received from start (included) to end (not included) whose sender's
// address is at one of domains or at a subdomain of one, newest first. No list limit cuts it.
func (e *Engine) MessagesFrom(ctx context.Context, start, end time.Time, domains []string) ([]MessageSummary, error) {
	if start.IsZero() || end.IsZero() || !end.After(start) {
		return nil, errors.New("a span of time needs a start and a later end")
	}
	if len(domains) == 0 {
		return []MessageSummary{}, nil
	}
	var conds []string
	args := []any{start.Unix(), end.Unix()}
	for _, d := range domains {
		d = strings.ToLower(strings.TrimSpace(d))
		conds = append(conds, `lower(coalesce(fa.domain, '')) = ? OR lower(coalesce(fa.domain, '')) LIKE ? ESCAPE '\'`)
		args = append(args, d, "%."+likeEscaper.Replace(d))
	}
	var ids []int64
	err := e.each(ctx, schema.Lines(`SELECT m.id`, messageFrom, `
		WHERE`, visible, `AND coalesce(fa.is_me, 0) = 0 AND f.role NOT IN ('trash', 'junk', 'drafts', 'sent')
		  AND m.received_at >= ? AND m.received_at < ? AND (`, strings.Join(conds, " OR "), `)
		ORDER BY m.received_at DESC, m.id DESC`), args,
		func(scan func(...any) error) error {
			var id int64
			if err := scan(&id); err != nil {
				return err
			}
			ids = append(ids, id)
			return nil
		})
	if err != nil {
		return nil, err
	}
	return e.summaries(ctx, ids)
}
