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
}

// ListSenders lists every sender of list or automated mail received from start (included) to end (not
// included), and every sender whose mail in that span offered a way to unsubscribe, A to Z by name.
// Counts cover the whole span: no list limit cuts them.
func (e *Engine) ListSenders(ctx context.Context, start, end time.Time) ([]ListSender, error) {
	if start.IsZero() || end.IsZero() || !end.After(start) {
		return nil, errors.New("a span of time needs a start and a later end")
	}
	byEmail := map[string]*ListSender{}
	perAccount := map[string]map[string]int{}
	var order []string
	err := e.each(ctx, schema.Lines(`
		SELECT m.id, m.received_at, ac.email, m.subject, coalesce(fa.email, ''), coalesce(fa.display_name, ''),`, bulkExpr, `,
		  m.list_unsubscribe, m.list_unsubscribe_post`,
		messageFrom, `
		WHERE`, visible, `AND coalesce(fa.is_me, 0) = 0 AND f.role NOT IN ('trash', 'junk', 'drafts', 'sent')
		  AND m.received_at >= ? AND m.received_at < ?
		ORDER BY m.received_at DESC, m.id DESC`), []any{start.Unix(), end.Unix()},
		func(scan func(...any) error) error {
			var (
				id, at               int64
				account              string
				subject, email, name string
				bulk, post           bool
				header               string
			)
			if err := scan(&id, &at, &account, &subject, &email, &name, &bulk, &header, &post); err != nil {
				return err
			}
			link := unsubscribeLink(header)
			if !IsBulk(bulk, email) && link == "" {
				return nil
			}
			key := strings.ToLower(strings.TrimSpace(email))
			if key == "" {
				return nil
			}
			s := byEmail[key]
			if s == nil {
				// Rows come newest first: the first one is their newest mail.
				s = &ListSender{Email: email, Name: name, LatestID: id, LatestSubject: subject, LastSeen: time.Unix(at, 0).UTC()}
				byEmail[key] = s
				order = append(order, key)
			}
			s.Count++
			if perAccount[key] == nil {
				perAccount[key] = map[string]int{}
			}
			perAccount[key][account]++
			if s.Name == "" {
				s.Name = name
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
	out := make([]ListSender, 0, len(order))
	for _, key := range order {
		s := *byEmail[key]
		s.Accounts = make([]string, 0, len(perAccount[key]))
		for account := range perAccount[key] {
			s.Accounts = append(s.Accounts, account)
		}
		counts := perAccount[key]
		sort.Slice(s.Accounts, func(i, j int) bool {
			a, b := s.Accounts[i], s.Accounts[j]
			if counts[a] != counts[b] {
				return counts[a] > counts[b]
			}
			return a < b
		})
		out = append(out, s)
	}
	SortAToZ(out)
	return out, nil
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
