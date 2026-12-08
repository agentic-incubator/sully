package query

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/store/schema"
)

// SenderFilters narrow Senders. Zero values mean "any".
type SenderFilters struct {
	// Kind is "personal" (people) or "bulk" (lists and machines); "" is both.
	Kind string `json:"kind,omitempty"`
	// RepliedTo keeps only senders the person has answered (true) or never answered (false).
	RepliedTo *bool `json:"replied_to,omitempty"`
	// NewSince keeps only senders whose first mail arrived at or after this time.
	NewSince time.Time `json:"new_since,omitzero"`
	// Domain keeps one domain ("acme.example").
	Domain string `json:"domain,omitempty"`
	// Since and Until make Count the number of mails in that window, and leave out senders with none.
	Since time.Time `json:"since,omitzero"`
	Until time.Time `json:"until,omitzero"`
	// MinCount leaves out senders with fewer mails.
	MinCount int `json:"min_count,omitempty"`
	// Sort is "count" (most mail first, the default), "recent" (last wrote) or "new" (first wrote).
	Sort  string `json:"sort,omitempty"`
	Limit int    `json:"limit,omitempty"`
}

// Sender is one address that writes to the person, with what sully has worked out about it.
type Sender struct {
	Name          string    `json:"name"`
	Email         string    `json:"email"`
	Domain        string    `json:"domain"`
	Count         int       `json:"count"` // mails from them: in the window asked for, else ever
	FirstSeen     time.Time `json:"first_seen"`
	LastSeen      time.Time `json:"last_seen"`
	ReadRate      float64   `json:"read_rate"`       // share of their mails that were opened, 0 to 1
	Bulk          bool      `json:"bulk"`            // sends list or automated mail, or writes from a no-reply address
	YouReplied    bool      `json:"you_replied"`     // the person has answered them at least once
	MedianGapDays float64   `json:"median_gap_days"` // the usual number of days between their mails
}

// hasVisibleMail is true for a sender (alias s) with at least one mail that is shown: in an account that
// is turned on, and not put aside for having left its folder.
var hasVisibleMail = schema.Lines(`EXISTS (SELECT 1 FROM message vm JOIN account vac ON vac.id = vm.account_id`,
	`  WHERE vm.from_address_id = s.address_id AND vac.enabled = 1 AND`, schema.Present("vm"), `)`)

// Senders lists who writes to the person: who writes most, who they answer, who is new, people or
// machines. It reads sender_stats, which the watcher rebuilds every night, so today's mail may not be
// counted yet unless Since or Until is set (those count from the messages themselves).
func (e *Engine) Senders(ctx context.Context, f SenderFilters) ([]Sender, error) {
	w := &where{}
	w.add(`a.is_me = 0`)
	w.add(hasVisibleMail)
	var wantBulk *bool
	switch strings.ToLower(strings.TrimSpace(f.Kind)) {
	case "":
	case "personal", "people", "person":
		wantBulk = new(bool)
	case "bulk", "list", "lists", "newsletter", "newsletters":
		wantBulk = new(bool)
		*wantBulk = true
	default:
		return nil, fmt.Errorf("kind must be personal or bulk, not %q", f.Kind)
	}
	if f.RepliedTo != nil {
		w.add(`s.you_replied = ?`, schema.BoolInt(*f.RepliedTo))
	}
	if !f.NewSince.IsZero() {
		w.add(`s.first_seen >= ?`, f.NewSince.Unix())
	}
	if d := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(f.Domain), "@")); d != "" {
		w.add(`a.domain = ?`, d)
	}
	countColumn := `s.count`
	join := ``
	var joinArgs []any
	if !f.Since.IsZero() || !f.Until.IsZero() {
		window := &where{}
		window.add(`wa.enabled = 1`)
		window.add(schema.Present("wm"))
		if !f.Since.IsZero() {
			window.add(`wm.received_at >= ?`, f.Since.Unix())
		}
		if !f.Until.IsZero() {
			window.add(`wm.received_at < ?`, f.Until.Unix())
		}
		join = schema.Lines(`JOIN (SELECT wm.from_address_id AS address_id, count(*) AS n`,
			`FROM message wm JOIN account wa ON wa.id = wm.account_id`,
			`WHERE`, window.sql(), `GROUP BY wm.from_address_id) win ON win.address_id = s.address_id`)
		joinArgs = window.args
		countColumn = `win.n`
	}
	if f.MinCount > 0 {
		w.add(countColumn+` >= ?`, f.MinCount)
	}
	var order string
	switch strings.ToLower(strings.TrimSpace(f.Sort)) {
	case "", "count":
		order = countColumn + ` DESC, s.last_seen DESC, a.email`
	case "recent":
		order = `s.last_seen DESC, a.email`
	case "new":
		order = `s.first_seen DESC, a.email`
	default:
		return nil, fmt.Errorf("sort must be count, recent or new, not %q", f.Sort)
	}
	limit := e.limit(f.Limit)
	out := []Sender{}
	rows, err := e.ro.QueryContext(ctx, schema.Lines(
		`SELECT a.display_name, a.email, a.domain,`, countColumn, `, s.count, s.first_seen, s.last_seen, s.seen_count,`,
		`  s.bulk, s.you_replied, s.median_gap_days`,
		`FROM sender_stats s JOIN address a ON a.id = s.address_id`, join,
		`WHERE`, w.sql(), `ORDER BY`, order), append(joinArgs, w.args...)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() && len(out) < limit {
		var s Sender
		var total, seen int
		var first, last int64
		if err := rows.Scan(&s.Name, &s.Email, &s.Domain, &s.Count, &total, &first, &last, &seen, &s.Bulk, &s.YouReplied, &s.MedianGapDays); err != nil {
			return nil, err
		}
		// A machine's address is bulk even when its mail carries no list header.
		s.Bulk = IsBulk(s.Bulk, s.Email)
		if wantBulk != nil && s.Bulk != *wantBulk {
			continue
		}
		s.FirstSeen, s.LastSeen = fromUnix(first), fromUnix(last)
		if total > 0 {
			s.ReadRate = float64(seen) / float64(total)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// SubFilters narrow Subscriptions. Zero values mean "any".
type SubFilters struct {
	// Cadence is daily, weekly, monthly, yearly or irregular.
	Cadence string `json:"cadence,omitempty"`
	// MinCount leaves out senders with fewer mails (never fewer than 2: one mail is not a subscription).
	MinCount int `json:"min_count,omitempty"`
	// NeverOpened keeps only senders none of whose mail was ever opened.
	NeverOpened bool `json:"never_opened,omitempty"`
	// ReceiptsOnly keeps only senders whose mail looks like receipts, invoices or renewals.
	ReceiptsOnly bool `json:"receipts_only,omitempty"`
	// From is a sender: an address, a pattern ("*@shop.example") or part of a name.
	From  string `json:"from,omitempty"`
	Limit int    `json:"limit,omitempty"`
	// WithLink keeps only senders whose mail offered a way to unsubscribe, and WithoutLink only those
	// whose mail never did. Limit counts what is kept.
	WithLink    bool `json:"with_link,omitempty"`
	WithoutLink bool `json:"without_link,omitempty"`
}

// Subscription is a sender that keeps writing: a newsletter, a shop, a service that bills.
type Subscription struct {
	Name          string    `json:"name"`
	Email         string    `json:"email"`
	Domain        string    `json:"domain"`
	Cadence       string    `json:"cadence"` // daily | weekly | monthly | yearly | irregular
	MedianGapDays float64   `json:"median_gap_days"`
	Count         int       `json:"count"`
	FirstSeen     time.Time `json:"first_seen"`
	LastSeen      time.Time `json:"last_seen"`
	ReadRate      float64   `json:"read_rate"` // share of their mails that were opened, 0 to 1
	// UnsubscribeLink comes from the sender's own List-Unsubscribe header: a web link when it gave one,
	// else a mailto. sully shows it and never opens it. Empty when the sender offers none.
	UnsubscribeLink string `json:"unsubscribe_link"`
	// UnsubscribeOneClick is true when the sender says a single request to the web link is enough (RFC 8058).
	UnsubscribeOneClick bool `json:"unsubscribe_one_click"`
	// LooksLikeReceipt is true when at least half of their subjects mention a receipt, invoice, order,
	// payment, renewal, subscription, refund or purchase.
	LooksLikeReceipt bool   `json:"looks_like_receipt"`
	LatestMessageID  int64  `json:"latest_message_id"`
	LatestSubject    string `json:"latest_subject"`
	// Accounts are the email addresses of the person's accounts this sender writes to, the one with
	// most of their mail first. Only accounts that are turned on are listed. Never null.
	Accounts []string `json:"accounts"`
}

// latestFromSQL finds a sender's latest mail that is shown, latestWayOutSQL the latest one that
// offered a way to unsubscribe, and senderAccountsSQL the accounts their shown mail is in.
var (
	latestFromSQL = schema.Lines(`
		SELECT m.id, m.subject FROM message m JOIN account ac ON ac.id = m.account_id
		WHERE m.from_address_id = ? AND`, visible, `
		ORDER BY m.received_at DESC, m.id DESC LIMIT 1`)
	latestWayOutSQL = schema.Lines(`
		SELECT m.list_unsubscribe, m.list_unsubscribe_post FROM message m JOIN account ac ON ac.id = m.account_id
		WHERE m.from_address_id = ? AND`, visible, `AND m.list_unsubscribe <> ''
		ORDER BY m.received_at DESC, m.id DESC LIMIT 1`)
	senderAccountsSQL = schema.Lines(`
		SELECT ac.email FROM message m JOIN account ac ON ac.id = m.account_id
		WHERE m.from_address_id = ? AND`, visible, `
		GROUP BY ac.email ORDER BY count(*) DESC, ac.email`)
)

// Subscriptions lists recurring senders, the ones with most mail first: senders of list or automated
// mail, and senders whose subjects look like receipts, with at least two mails. Like Senders it reads
// sender_stats, which is rebuilt every night. Counts and dates there cover every account that is turned
// on which the address wrote to.
func (e *Engine) Subscriptions(ctx context.Context, f SubFilters) ([]Subscription, error) {
	cadence := strings.ToLower(strings.TrimSpace(f.Cadence))
	switch cadence {
	case "", CadenceDaily, CadenceWeekly, CadenceMonthly, CadenceYearly, CadenceIrregular:
	default:
		return nil, fmt.Errorf("cadence must be daily, weekly, monthly, yearly or irregular, not %q", f.Cadence)
	}
	// How many of each sender's subjects look like a receipt, among the mail sender_stats counts.
	receipts := map[int64]int{}
	err := e.each(ctx, schema.Lines(`
		SELECT m.from_address_id, count(*) FROM message_fts
		JOIN message m ON m.id = message_fts.rowid
		JOIN account ac ON ac.id = m.account_id
		WHERE message_fts MATCH ? AND m.from_address_id IS NOT NULL AND`, visible, `
		GROUP BY m.from_address_id`), []any{receiptSignal.fts()},
		func(scan func(...any) error) error {
			var id int64
			var n int
			if err := scan(&id, &n); err != nil {
				return err
			}
			receipts[id] = n
			return nil
		})
	if err != nil {
		return nil, err
	}

	w := &where{}
	w.add(`a.is_me = 0`)
	w.add(hasVisibleMail)
	w.add(`s.count >= ?`, max(2, f.MinCount))
	if f.NeverOpened {
		w.add(`s.seen_count = 0`)
	}
	if strings.TrimSpace(f.From) != "" {
		cond, args := addressMatch("a", f.From)
		w.add(cond, args...)
	}
	type row struct {
		id int64
		Subscription
	}
	var rows []row
	err = e.each(ctx, schema.Lines(`
		SELECT a.id, a.display_name, a.email, a.domain, s.first_seen, s.last_seen, s.count, s.seen_count, s.median_gap_days, s.bulk
		FROM sender_stats s JOIN address a ON a.id = s.address_id
		WHERE`, w.sql(), `ORDER BY s.count DESC, s.last_seen DESC, a.email`), w.args,
		func(scan func(...any) error) error {
			var r row
			var first, last int64
			var seen int
			var bulk bool
			if err := scan(&r.id, &r.Name, &r.Email, &r.Domain, &first, &last, &r.Count, &seen, &r.MedianGapDays, &bulk); err != nil {
				return err
			}
			r.LooksLikeReceipt = receipts[r.id]*2 >= r.Count
			if !IsBulk(bulk, r.Email) && !r.LooksLikeReceipt {
				return nil // a person who writes often is not a subscription
			}
			if f.ReceiptsOnly && !r.LooksLikeReceipt {
				return nil
			}
			r.Cadence = cadenceOf(r.MedianGapDays, r.Count)
			if cadence != "" && r.Cadence != cadence {
				return nil
			}
			r.FirstSeen, r.LastSeen = fromUnix(first), fromUnix(last)
			r.ReadRate = float64(seen) / float64(r.Count)
			rows = append(rows, r)
			return nil
		})
	if err != nil {
		return nil, err
	}
	limit := e.limit(f.Limit)
	if !f.WithLink && !f.WithoutLink && len(rows) > limit {
		rows = rows[:limit]
	}
	out := make([]Subscription, 0, min(len(rows), limit))
	for _, r := range rows {
		if len(out) >= limit {
			break
		}
		s := r.Subscription
		// Their latest mail, to link back to, and the latest one that offered a way out.
		err := e.ro.QueryRowContext(ctx, latestFromSQL, r.id).Scan(&s.LatestMessageID, &s.LatestSubject)
		if err != nil {
			return nil, err
		}
		var header string
		var post bool
		err = e.each(ctx, latestWayOutSQL, []any{r.id},
			func(scan func(...any) error) error { return scan(&header, &post) })
		if err != nil {
			return nil, err
		}
		s.UnsubscribeLink = unsubscribeLink(header)
		s.UnsubscribeOneClick = post && strings.HasPrefix(strings.ToLower(s.UnsubscribeLink), "http")
		if (f.WithLink && s.UnsubscribeLink == "") || (f.WithoutLink && s.UnsubscribeLink != "") {
			continue
		}
		// Which of the person's inboxes they write to.
		s.Accounts = []string{}
		err = e.each(ctx, senderAccountsSQL, []any{r.id}, func(scan func(...any) error) error {
			var account string
			if err := scan(&account); err != nil {
				return err
			}
			s.Accounts = append(s.Accounts, account)
			return nil
		})
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

// Renewal is a subscription that looks about to charge again.
type Renewal struct {
	Subscription
	DueAt     time.Time `json:"due_at"`     // when the next mail is expected, from the sender's own rhythm
	DaysUntil int       `json:"days_until"` // whole days from now until then
}

const (
	year = 365 * 24 * time.Hour
	// yearlyLookAhead is how early a yearly renewal is listed whatever the window: last seen 330 to 365
	// days ago, as the design says.
	yearlyLookAhead = 35 * 24 * time.Hour
)

// Renewals lists receipt-like subscriptions that are due again soon, soonest first.
//
// A yearly one is listed when its last mail came between 330 and 365 days ago (earlier when within is
// longer than 35 days). A monthly one is listed when its next mail, by its usual gap, falls between now
// and now + within. The dates are guesses from the rhythm of past mail, not from what any mail says.
func (e *Engine) Renewals(ctx context.Context, within time.Duration) ([]Renewal, error) {
	if within < 0 {
		within = 0
	}
	subs, err := e.Subscriptions(ctx, SubFilters{ReceiptsOnly: true, Limit: maxLimit})
	if err != nil {
		return nil, err
	}
	now := e.now()
	out := []Renewal{}
	for _, s := range subs {
		var due time.Time
		switch s.Cadence {
		case CadenceYearly:
			age := now.Sub(s.LastSeen)
			if age < year-max(within, yearlyLookAhead) || age > year {
				continue
			}
			due = s.LastSeen.Add(year)
		case CadenceMonthly:
			due = s.LastSeen.Add(time.Duration(s.MedianGapDays * float64(24*time.Hour)))
			if due.Before(now) || due.After(now.Add(within)) {
				continue
			}
		default:
			continue
		}
		days := int(due.Sub(now).Hours() / 24)
		out = append(out, Renewal{Subscription: s, DueAt: due, DaysUntil: days})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].DueAt.Before(out[j].DueAt) })
	return out, nil
}
