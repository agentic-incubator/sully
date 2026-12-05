package review

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
)

// This file decides which mail is worth showing to the model: receipts, orders, invoices, bookings,
// refunds and subscription charges. It looks at metadata only (sender, subject, attachment names), in
// English only for now. It is a first pass: the model still answers "not a receipt" for what slips in,
// and a newsletter that merely says "order now" is never a candidate.

// Mail is what the candidate test looks at.
type Mail struct {
	Subject   string
	FromName  string
	FromEmail string
	Bulk      bool     // list mail or automated mail, going by its headers
	PDFs      []string // names of PDF attachments
}

// Candidate is a message that looks like a receipt and has not been read for purchases yet.
type Candidate struct {
	MessageID int64
	Received  time.Time
	Subject   string
	FromName  string
	FromEmail string
	Why       string // the signal that picked it, in plain words
}

var (
	// strongSubjects say on their own that money moved or something was booked.
	strongSubjects = []string{
		"receipt", "invoice", "order confirmation", "order confirmed", "your order", "order number", "order no",
		"payment received", "payment confirmation", "payment receipt", "payment successful",
		"thank you for your order", "thank you for your purchase", "thank you for your payment",
		"thanks for your order", "thanks for your purchase", "thanks for your payment",
		"booking confirmation", "booking confirmed", "your booking", "reservation confirmation", "reservation confirmed",
		"your reservation", "e ticket", "eticket", "itinerary", "refund", "your subscription", "subscription renewed",
		"subscription confirmation", "renewal", "your purchase", "purchase confirmation", "you paid", "has been charged",
		"billing statement", "your bill", "your trip", "your stay", "your donation", "thank you for your donation",
	}
	// weakSubjects need a second sign: a billing sender, or a machine as the sender.
	weakSubjects = []string{
		"order", "payment", "booking", "reservation", "purchase", "subscription", "ticket", "statement", "charge",
		"charged", "paid", "billing", "shipped", "confirmation",
	}
	// receiptSenders are words in the part of an address before the "@".
	receiptSenders = []string{
		"billing", "receipt", "receipts", "invoice", "invoices", "order", "orders", "payment", "payments",
		"booking", "bookings", "reservation", "reservations", "tickets", "checkout",
	}
	// receiptFiles are words in the name of a PDF attachment.
	receiptFiles = []string{
		"invoice", "receipt", "order", "booking", "ticket", "eticket", "statement", "bill", "confirmation", "itinerary",
	}
	// marketingWords and marketingPhrases mark offers and requests for feedback, which mention orders
	// without being one.
	marketingWords = []string{
		"sale", "off", "save", "savings", "deal", "deals", "offer", "offers", "coupon", "discount", "newsletter",
		"digest", "win",
	}
	marketingPhrases = []string{
		"last chance", "order now", "shop now", "buy now", "book now", "pre order", "preorder", "free shipping",
		"limited time", "black friday", "cyber monday", "new arrivals", "just for you", "recommended for you",
	}
	// afterSales mention an order that was already counted: requests for a rating, reminders of a basket.
	afterSales = []string{"how was", "rate your", "review your", "feedback", "survey", "your cart", "in your basket"}
	// machineSenders are words in an address nobody writes from by hand. The query package has a list
	// like it, unexported.
	machineSenders = []string{
		"noreply", "donotreply", "notification", "notifications", "notify", "alert", "alerts", "automated", "mailer",
		"info", "service",
	}
	orderWithNumber = regexp.MustCompile(` order \d`)
)

// plainWords lowercases s and returns its words separated and surrounded by single spaces, with
// everything that is not a letter or a digit turned into a space: " your order 1042 receipt ". A phrase
// then matches at the start of a word with strings.Contains(w, " "+phrase).
func plainWords(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte(' ')
	space := true
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			space = false
		} else if !space {
			b.WriteByte(' ')
			space = true
		}
	}
	if !space {
		b.WriteByte(' ')
	}
	return b.String()
}

// startsWord reports whether one of the phrases begins at the start of a word of w (see plainWords).
func startsWord(w string, phrases []string) (string, bool) {
	for _, p := range phrases {
		if strings.Contains(w, " "+p) {
			return p, true
		}
	}
	return "", false
}

// wholeWord reports whether one of the words is a whole word of w.
func wholeWord(w string, words []string) (string, bool) {
	for _, p := range words {
		if strings.Contains(w, " "+p+" ") {
			return p, true
		}
	}
	return "", false
}

func localPart(email string) string {
	if i := strings.LastIndex(email, "@"); i >= 0 {
		return email[:i]
	}
	return email
}

// domainOf returns the part of an address after the "@", lowercase.
func domainOf(email string) string {
	if i := strings.LastIndex(email, "@"); i >= 0 {
		return strings.ToLower(email[i+1:])
	}
	return ""
}

func fromMachine(email string) bool {
	local := strings.ToLower(localPart(email))
	joined := strings.NewReplacer("-", "", "_", "", ".", "", "+", "").Replace(local)
	if strings.Contains(joined, "noreply") || strings.Contains(joined, "donotreply") {
		return true
	}
	_, ok := wholeWord(plainWords(local), machineSenders)
	return ok
}

// LooksLikeReceipt reports whether a message is worth reading for purchases, and why.
func LooksLikeReceipt(m Mail) (why string, ok bool) {
	subject := plainWords(m.Subject)
	for _, name := range m.PDFs {
		if word, hit := startsWord(plainWords(name), receiptFiles); hit {
			return "a PDF named like a " + word, true
		}
	}
	if strings.HasPrefix(subject, " re ") {
		return "", false // a conversation about a bill is not the bill
	}
	if _, hit := startsWord(subject, afterSales); hit {
		return "", false
	}
	_, marketing := wholeWord(subject, marketingWords)
	if !marketing {
		_, marketing = startsWord(subject, marketingPhrases)
	}
	strong, isStrong := startsWord(subject, strongSubjects)
	if !isStrong && orderWithNumber.MatchString(subject) {
		strong, isStrong = "order number", true
	}
	weak, isWeak := startsWord(subject, weakSubjects)
	sender, isSender := wholeWord(plainWords(localPart(m.FromEmail)), receiptSenders)
	switch {
	case marketing && m.Bulk:
		return "", false // a newsletter that says "order" is still a newsletter
	case isStrong:
		return `the subject says "` + strong + `"`, true
	case marketing:
		return "", false
	case isWeak && (isSender || m.Bulk || fromMachine(m.FromEmail)):
		return `the subject says "` + weak + `"`, true
	case isSender && !m.Bulk:
		return "the sender is " + sender + "@", true
	}
	return "", false
}

// bulkSQL is true for list mail and automated mail, going by the mail's headers. It is the test the
// store uses to fill sender_stats.bulk, and the query package has the same one, unexported.
const bulkSQL = `(m.list_id <> '' OR m.list_unsubscribe <> '' OR lower(m.precedence) IN ('bulk', 'list', 'junk')
  OR (m.auto_submitted <> '' AND lower(m.auto_submitted) <> 'no'))`

// candidateSQL lists received mail that has not been read for purchases yet. Mail the person wrote,
// and mail in the trash, in junk and in drafts, is left out.
const candidateSQL = `
SELECT m.id, m.received_at, m.subject, coalesce(fa.display_name, ''), coalesce(fa.email, ''), ` + bulkSQL + `,
  coalesce((SELECT group_concat(CASE WHEN at.filename = '' THEN 'attachment.pdf' ELSE at.filename END, char(10))
    FROM attachment at WHERE at.message_id = m.id AND at.is_inline = 0
      AND (lower(at.filename) LIKE '%.pdf' OR lower(at.mime_type) = 'application/pdf')), '')
FROM message m
JOIN account ac ON ac.id = m.account_id
JOIN folder f ON f.id = m.folder_id
LEFT JOIN address fa ON fa.id = m.from_address_id
WHERE ac.enabled = 1 AND m.extracted_at = 0 AND coalesce(fa.is_me, 0) = 0
  AND f.role NOT IN ('trash', 'junk', 'drafts', 'sent')`

var errNoIndex = errors.New("no index was given")

// Candidates lists the mail of a year that looks like a receipt, an order, an invoice, a booking, a
// refund or a subscription charge and has not been read for purchases yet, oldest first. The year
// starts at midnight in loc (nil = UTC).
func Candidates(ctx context.Context, ro *sql.DB, year int, loc *time.Location) ([]Candidate, error) {
	if ro == nil {
		return nil, errNoIndex
	}
	start, end := yearSpan(year, loc)
	return listCandidates(ctx, ro, candidateSQL+` AND m.received_at >= ? AND m.received_at < ? ORDER BY m.received_at, m.id`,
		start.Unix(), end.Unix())
}

func listCandidates(ctx context.Context, ro *sql.DB, query string, args ...any) ([]Candidate, error) {
	rows, err := ro.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list the mail that looks like receipts: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Candidate
	for rows.Next() {
		var (
			c        Candidate
			received int64
			bulk     bool
			pdfs     string
		)
		if err := rows.Scan(&c.MessageID, &received, &c.Subject, &c.FromName, &c.FromEmail, &bulk, &pdfs); err != nil {
			return nil, err
		}
		m := Mail{Subject: c.Subject, FromName: c.FromName, FromEmail: c.FromEmail, Bulk: bulk}
		if pdfs != "" {
			m.PDFs = strings.Split(pdfs, "\n")
		}
		why, ok := LooksLikeReceipt(m)
		if !ok {
			continue
		}
		c.Why = why
		c.Received = time.Unix(received, 0).UTC()
		out = append(out, c)
	}
	return out, rows.Err()
}

// yearSpan returns the first moment of a year and of the next one, in loc (nil = UTC).
func yearSpan(year int, loc *time.Location) (start, end time.Time) {
	if loc == nil {
		loc = time.UTC
	}
	return time.Date(year, 1, 1, 0, 0, 0, 0, loc), time.Date(year+1, 1, 1, 0, 0, 0, 0, loc)
}
