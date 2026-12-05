package review

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"time"
)

// Row is one purchase row together with the mail it was read from. It is derived data: who was paid,
// how much, when, for what. It never holds mail text.
type Row struct {
	ID          int64
	MessageID   int64
	Kind        string    // purchase | refund | subscription | booking
	Date        time.Time // the day it was paid or ordered, in the person's time zone
	Merchant    string
	AmountMinor int64  // in the currency's smallest unit; never negative
	Currency    string // ISO 4217; "" when the mail did not say
	Category    string
	OrderNumber string
	Description string
	// DupOf is the row this one repeats: a shipping notice or a second receipt for an order an earlier
	// mail already reported. It is worked out when the rows are loaded. 0 means the row counts.
	DupOf      int64
	ClientLink string // opens the mail in the mail program
	WebLink    string // opens it in the browser
	FromName   string
	FromEmail  string
	Account    string    // the account's own address
	MailAt     time.Time // when the mail arrived

	storedDup       int64  // purchase.dup_of as the index has it
	model           string // purchase.model
	mailExtractedAt int64  // message.extracted_at
}

// Counts reports whether the row is a purchase in its own right, not a repeat of another mail's row.
func (r Row) Counts() bool { return r.DupOf == 0 }

// Spent reports whether the row is money paid out: a purchase, a subscription charge or a booking.
func (r Row) Spent() bool { return r.Kind != KindRefund }

// dupMargin is how far outside a span rows are loaded, so that an order placed on 30 December and its
// shipping notice of 2 January are seen together.
const dupMargin = 10 * 24 * time.Hour

// loadRows reads the purchase rows dated from start up to (not including) end, in the order their
// mails arrived, and marks the repeats among them. Rows that share an order number with one of them
// are loaded too, whenever they are dated, so that a booking and its reminder months later are seen
// together, and a mail's rows always come all together. Callers that want one span only filter by
// Date afterwards.
func loadRows(ctx context.Context, ro *sql.DB, start, end time.Time) ([]Row, error) {
	if ro == nil {
		return nil, errNoIndex
	}
	loc := start.Location()
	from, to := start.Add(-dupMargin).Unix(), end.Add(dupMargin).Unix()
	rows, err := ro.QueryContext(ctx, `
		SELECT p.id, p.message_id, p.kind, p.occurred_at, p.merchant, p.amount_minor, p.currency, p.category,
		  p.order_number, p.description, coalesce(p.dup_of, 0), p.model,
		  m.received_at, m.extracted_at, m.client_link, m.web_link,
		  coalesce(fa.display_name, ''), coalesce(fa.email, ''), ac.email
		FROM purchase p
		JOIN message m ON m.id = p.message_id
		JOIN account ac ON ac.id = m.account_id
		LEFT JOIN address fa ON fa.id = m.from_address_id
		WHERE ac.enabled = 1 AND p.message_id IN (
		  SELECT s.message_id FROM purchase s WHERE (s.occurred_at >= ? AND s.occurred_at < ?)
		    OR (s.order_number <> '' AND s.order_number IN (
		      SELECT q.order_number FROM purchase q WHERE q.occurred_at >= ? AND q.occurred_at < ? AND q.order_number <> '')))
		ORDER BY m.received_at, m.id, p.id`, from, to, from, to)
	if err != nil {
		return nil, fmt.Errorf("read the purchases from sully's index: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Row
	for rows.Next() {
		var r Row
		var occurred, received int64
		if err := rows.Scan(&r.ID, &r.MessageID, &r.Kind, &occurred, &r.Merchant, &r.AmountMinor, &r.Currency, &r.Category,
			&r.OrderNumber, &r.Description, &r.storedDup, &r.model,
			&received, &r.mailExtractedAt, &r.ClientLink, &r.WebLink, &r.FromName, &r.FromEmail, &r.Account); err != nil {
			return nil, err
		}
		r.Date = time.Unix(occurred, 0).In(loc)
		r.MailAt = time.Unix(received, 0).In(loc)
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	markDuplicates(out)
	return out, nil
}

// Rows returns every purchase row of a year, repeats included and marked (see Row.DupOf), oldest
// first. The year starts at midnight in loc (nil = UTC). It is what `--csv` exports.
func Rows(ctx context.Context, ro *sql.DB, year int, loc *time.Location) ([]Row, error) {
	start, end := yearSpan(year, loc)
	all, err := loadRows(ctx, ro, start, end)
	if err != nil {
		return nil, err
	}
	return within(all, start, end), nil
}

// within returns the rows dated from start up to (not including) end, oldest first.
func within(rows []Row, start, end time.Time) []Row {
	var out []Row
	for _, r := range rows {
		if !r.Date.Before(start) && r.Date.Before(end) {
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].Date.Equal(out[j].Date) {
			return out[i].Date.Before(out[j].Date)
		}
		return out[i].ID < out[j].ID
	})
	return out
}
