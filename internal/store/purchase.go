package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/store/schema"
)

// Card numbers never go into the index, not even the last four digits. A model reads the receipt and
// fills in the purchase row, so whatever it wrote is cleaned here as well, whatever the prompt said.
var (
	// Any unbroken run of 12 or more digits.
	cardDigitRun = regexp.MustCompile(`\d{12,}`)
	// Digits grouped the way cards print them: three or more groups of four (4-4-4-4, with whatever
	// four-digit groups touch it, so no stray group of four is left behind) or 4-6-5. Dashed order
	// numbers such as 123-1234567-1234567 do not have this shape and are kept.
	cardGrouped = regexp.MustCompile(`\b\d{4}(?:[ -]\d{4}){2,}(?:[ -]\d{1,4})?\b|\b\d{4}[ -]\d{6}[ -]\d{4,5}\b`)
	// Masked numbers: "****1234", "xxxx xxxx 1234", "•••• 1234", "...1234".
	cardMasked = regexp.MustCompile(`(?:\*+|\b[xX]{2,}|[•●∙·]{2,}|\.{3,}|…)(?:[ -]?(?:\*+|[xX]{2,}|[•●∙·]{2,}))*[ -]?\d{2,4}\b`)
	// "ending in 1234", "ends with 1234", "ending 1234", "last 4 digits: 1234", "last four 1234".
	cardEnding = regexp.MustCompile(`(?i)\b(?:ending|ends)(?:\s+(?:in|with))?\s*:?\s*#?\d{2,4}\b|\blast\s+(?:4|four)(?:\s+digits)?(?:\s+(?:are|is|of\s+\w+))?\s*:?\s*\d{4}\b`)
	// A card brand or the word "card" followed by four digits: "Visa 1234", "card no. 1234".
	cardBrand  = regexp.MustCompile(`(?i)\b(visa|mastercard|master card|amex|american express|discover|maestro|diners|jcb|card)\b(?:\s+(?:no\.?|number|#))?\s*[-:#]?\s*\d{4}\b`)
	emptyPairs = regexp.MustCompile(`\(\s*\)|\[\s*\]`)
)

// ScrubCardNumbers removes anything that looks like a payment card number, whole or in part, from s.
func ScrubCardNumbers(s string) string {
	s = cardGrouped.ReplaceAllString(s, "")
	s = cardDigitRun.ReplaceAllString(s, "")
	s = cardMasked.ReplaceAllString(s, "")
	s = cardEnding.ReplaceAllString(s, "")
	s = cardBrand.ReplaceAllString(s, "$1")
	s = emptyPairs.ReplaceAllString(s, "")
	return strings.TrimSpace(strings.Join(strings.Fields(s), " "))
}

// PutPurchases replaces the purchase rows found in one message and notes that extraction ran, also when
// rows is empty, so the mail is not read again. Merchant, order number and description are scrubbed of
// card numbers. A row's ID and MessageID are ignored: the index assigns them.
func (d *DB) PutPurchases(ctx context.Context, messageID int64, rows []Purchase, at time.Time) error {
	return d.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE message SET extracted_at = ? WHERE id = ?`, unix(at), messageID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM purchase WHERE message_id = ?`, messageID); err != nil {
			return err
		}
		for _, p := range rows {
			kind, category := p.Kind, p.Category
			if kind == "" {
				kind = "purchase"
			}
			if category == "" {
				category = "Other"
			}
			dup := sql.NullInt64{Int64: p.DupOf, Valid: p.DupOf != 0}
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO purchase (message_id, kind, occurred_at, merchant, amount_minor, currency, category,
				  order_number, description, dup_of, model, extracted_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				messageID, kind, unix(p.OccurredAt), ScrubCardNumbers(p.Merchant), p.AmountMinor, strings.ToUpper(strings.TrimSpace(p.Currency)), category,
				ScrubCardNumbers(p.OrderNumber), ScrubCardNumbers(p.Description), dup, p.Model, unix(at)); err != nil {
				return err
			}
		}
		return nil
	})
}

// ErrDuplicateChain is returned by SetPurchaseDuplicate when the mark would make a purchase a repeat of
// itself, or a repeat of a row that is itself a repeat.
var ErrDuplicateChain = errors.New("a purchase can only repeat a purchase that counts in its own right")

// SetPurchaseDuplicate marks the purchase row purchaseID as a repeat of the row dupOf: the same order
// seen again in another mail (a shipping notice, a second receipt). dupOf 0 clears the mark, so the row
// counts again. Nothing else about the row changes, and the mail it came from is not marked as read
// again.
//
// A repeat always points at the row that counts. A row pointing at itself, or at a row that is itself
// marked as a repeat, is refused with ErrDuplicateChain. A caller that re-marks several rows settles
// each row before the rows that point at it. ErrNotFound means one of the two rows is not in the index.
func (d *DB) SetPurchaseDuplicate(ctx context.Context, purchaseID, dupOf int64) error {
	if dupOf != 0 && dupOf == purchaseID {
		return fmt.Errorf("purchase %d as a repeat of itself: %w", purchaseID, ErrDuplicateChain)
	}
	return d.inTx(ctx, func(tx *sql.Tx) error {
		target := sql.NullInt64{Int64: dupOf, Valid: dupOf != 0}
		if target.Valid {
			var targetDup sql.NullInt64
			err := tx.QueryRowContext(ctx, `SELECT dup_of FROM purchase WHERE id = ?`, dupOf).Scan(&targetDup)
			if errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("purchase %d: %w", dupOf, ErrNotFound)
			} else if err != nil {
				return err
			}
			if targetDup.Valid {
				return fmt.Errorf("purchase %d as a repeat of %d, which repeats %d: %w", purchaseID, dupOf, targetDup.Int64, ErrDuplicateChain)
			}
		}
		res, err := tx.ExecContext(ctx, `UPDATE purchase SET dup_of = ? WHERE id = ?`, target, purchaseID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("purchase %d: %w", purchaseID, ErrNotFound)
		}
		return nil
	})
}

// RecordBrief notes that a brief was written. CreatedAt defaults to now. Scheduled says whether it ran on
// the schedule; LastBrief and LastScheduledBrief read the rows back.
func (d *DB) RecordBrief(ctx context.Context, b BriefRecord) (int64, error) {
	rw, err := d.writer()
	if err != nil {
		return 0, err
	}
	created := b.CreatedAt
	if created.IsZero() {
		created = d.clock()
	}
	res, err := rw.ExecContext(ctx, `
		INSERT INTO brief (recipe, window_start, window_end, engine, model, path, created_at, scheduled, rhythm) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		b.Recipe, unix(b.WindowStart), unix(b.WindowEnd), b.Engine, b.Model, b.Path, unix(created), schema.BoolInt(b.Scheduled), b.Rhythm)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}
