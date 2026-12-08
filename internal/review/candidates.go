package review

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/query"
	"github.com/agentic-incubator/sully/internal/store/schema"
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
	// Weak subjects need a second sign: a billing sender, or a machine as the sender. They are the words
	// the query package looks for in a subject (query.LooksLikeReceiptSubject: receipt, invoice, order,
	// payment, renewal, subscription, refund, purchase), which is what a brief calls receipt-like, and
	// these further ones.
	moreWeakSubjects = []string{
		"booking", "reservation", "ticket", "statement", "charge", "charged", "paid", "billing", "shipped", "confirmation",
	}
	// Receipt senders are the addresses the query package knows bills to come from
	// (query.IsReceiptSender: billing@, receipts@, invoices@, orders@, payments@), and these further
	// words in the part of an address before the "@".
	moreReceiptSenders = []string{
		"order", "payment", "booking", "bookings", "reservation", "reservations", "tickets", "checkout",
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
	// deskSenders are words in an address that a shop's or a service's desk writes from. For telling a
	// receipt from a letter they count like a machine's address (query.IsAutomatedSender), though a brief
	// does not call their mail bulk.
	deskSenders     = []string{"info", "service"}
	orderWithNumber = regexp.MustCompile(` order \d`)
)

// plainWords lowercases s and returns its words separated and surrounded by single spaces, with
// everything that is not a letter or a digit turned into a space: " your order 1042 receipt ". A phrase
// then matches at the start of a word with strings.Contains(w, " "+phrase). It is query.Words: the
// review and the brief read subjects the same way.
func plainWords(s string) string { return query.Words(s) }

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

// fromMachine reports whether an address is one nobody writes from by hand: what the query package
// calls an automated sender (no-reply@, notifications@), or a desk (info@, service@).
func fromMachine(email string) bool {
	if query.IsAutomatedSender(email) {
		return true
	}
	_, ok := wholeWord(query.SenderWords(email), deskSenders)
	return ok
}

// weakSubject reports whether a subject (as plainWords gives it) has one of the words that mention
// money or a booking without saying that any moved, and which word it was.
func weakSubject(subject, w string) (string, bool) {
	if word, ok := query.LooksLikeReceiptSubject(subject); ok {
		return word, true
	}
	return startsWord(w, moreWeakSubjects)
}

// receiptSender reports whether an address is one that receipts, orders or bookings come from, and
// which word in it said so.
func receiptSender(email string) (string, bool) {
	if word, ok := query.IsReceiptSender(email); ok {
		return word, true
	}
	return wholeWord(query.SenderWords(email), moreReceiptSenders)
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
	weak, isWeak := weakSubject(m.Subject, subject)
	sender, isSender := receiptSender(m.FromEmail)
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

// bulkSQL is true for list mail and automated mail, going by the mail's headers: the one test the store,
// the query package and this one share.
var bulkSQL = schema.HeaderBulk("m")

// presentSQL is true for mail that sits in a folder of the mail client. Mail that left its folder and
// was put aside is not shown or counted here, as nowhere else (schema.Present).
var presentSQL = schema.Present("m")

// candidateSQL lists received mail that has not been read for purchases yet. Mail the person wrote,
// mail in the trash, in junk and in drafts, and mail that was put aside because it left its folder (the
// mail client could not hand over its text) is left out.
var candidateSQL = receiptLikeSQL + ` AND m.extracted_at = 0`

// receiptLikeSQL is candidateSQL without the test for mail already read: `sully extract --again`
// reads that mail a second time.
var receiptLikeSQL = `
SELECT m.id, m.received_at, m.subject, coalesce(fa.display_name, ''), coalesce(fa.email, ''), ` + bulkSQL + `,
  coalesce((SELECT group_concat(CASE WHEN at.filename = '' THEN 'attachment.pdf' ELSE at.filename END, char(10))
    FROM attachment at WHERE at.message_id = m.id AND at.is_inline = 0
      AND (lower(at.filename) LIKE '%.pdf' OR lower(at.mime_type) = 'application/pdf')), '')
FROM message m
JOIN account ac ON ac.id = m.account_id
JOIN folder f ON f.id = m.folder_id
LEFT JOIN address fa ON fa.id = m.from_address_id
WHERE ac.enabled = 1 AND coalesce(fa.is_me, 0) = 0
  AND f.role NOT IN ('trash', 'junk', 'drafts', 'sent') AND ` + presentSQL

var errNoIndex = errors.New("no index was given")

// Candidates lists the mail of a year that looks like a receipt, an order, an invoice, a booking, a
// refund or a subscription charge and has not been read for purchases yet, oldest first. The year
// starts at midnight in loc (nil = UTC).
func Candidates(ctx context.Context, ro *sql.DB, year int, loc *time.Location) ([]Candidate, error) {
	if ro == nil {
		return nil, errNoIndex
	}
	start, end := yearSpan(year, loc)
	return CandidatesBetween(ctx, ro, start, end)
}

// CandidatesBetween is Candidates for the mail received from start up to (not including) end.
func CandidatesBetween(ctx context.Context, ro *sql.DB, start, end time.Time) ([]Candidate, error) {
	if ro == nil {
		return nil, errNoIndex
	}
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

// CandidatesReadBefore is CandidatesBetween with the mail read before a moment too: the mail not
// read yet, and the mail read for purchases before readBefore, which is read again. A run that stops
// part way and is started again with the same readBefore goes on where it stopped, because the mail it
// read is now marked as read after readBefore.
func CandidatesReadBefore(ctx context.Context, ro *sql.DB, start, end, readBefore time.Time) ([]Candidate, error) {
	if ro == nil {
		return nil, errNoIndex
	}
	return listCandidates(ctx, ro, receiptLikeSQL+` AND m.extracted_at < ? AND m.received_at >= ? AND m.received_at < ? ORDER BY m.received_at, m.id`,
		readBefore.Unix(), start.Unix(), end.Unix())
}

// yearSpan returns the first moment of a year and of the next one, in loc (nil = UTC).
func yearSpan(year int, loc *time.Location) (start, end time.Time) {
	if loc == nil {
		loc = time.UTC
	}
	return time.Date(year, 1, 1, 0, 0, 0, 0, loc), time.Date(year+1, 1, 1, 0, 0, 0, 0, loc)
}
