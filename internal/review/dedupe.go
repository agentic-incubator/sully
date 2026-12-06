package review

import (
	"context"
	"fmt"
	"time"
)

// An order confirmation, a shipping notice and a receipt for one order are three mails and one
// purchase. The earliest mail's row is the purchase; the others are marked as repeats of it.
//
// The rule lives in one place, repeats, and is applied whenever rows are loaded (markDuplicates), so
// totals and the spreadsheet export never depend on what was recorded. recordDuplicates also writes
// the answer into purchase.dup_of, for anyone else who reads the index.

const (
	// sameAmountWindow is "a few days": two mails from one merchant with the same amount this close
	// together are one purchase, unless their order numbers say otherwise.
	sameAmountWindow = 4 * 24 * time.Hour
	// sameOrderWindow bounds how long an order number is taken to mean the same order.
	sameOrderWindow = 400 * 24 * time.Hour
)

// repeats reports whether later says again what first already said. The two rows come from different
// mails, and first's mail arrived first.
//
//   - A refund never repeats a purchase, nor a purchase a refund: they are counted on different sides.
//   - Same merchant and same order number: the same order, whatever the amounts (a shipping notice
//     may show part of it).
//   - Different order numbers: different orders.
//   - Otherwise: the same amount in the same currency within a few days.
//
// A subscription charge is only ever a repeat by the last rule. Services put the same reference on
// every month's charge, and twelve charges must stay twelve.
func repeats(first, later Row) bool {
	if first.MessageID == later.MessageID {
		return false // two lines of one mail are two purchases
	}
	if (first.Kind == KindRefund) != (later.Kind == KindRefund) || merchantKey(first.Merchant) != merchantKey(later.Merchant) {
		return false
	}
	gap := later.Date.Sub(first.Date)
	if gap < 0 {
		gap = -gap
	}
	subscription := first.Kind == KindSubscription || later.Kind == KindSubscription
	bothNumbered := first.OrderNumber != "" && later.OrderNumber != ""
	sameOrder := bothNumbered && alnum(first.OrderNumber) == alnum(later.OrderNumber)
	switch {
	case sameOrder && !subscription:
		return gap <= sameOrderWindow
	case bothNumbered && !sameOrder:
		return false
	}
	sameCurrency := first.Currency == later.Currency || first.Currency == "" || later.Currency == ""
	return sameCurrency && first.AmountMinor == later.AmountMinor && gap <= sameAmountWindow
}

// markDuplicates sets DupOf on every row that repeats an earlier mail's row. The rows must be in the
// order their mails arrived.
func markDuplicates(rows []Row) {
	type side struct {
		merchant string
		refund   bool
	}
	firsts := map[side][]int{} // rows that count, by merchant and side
	for i := range rows {
		rows[i].DupOf = 0
		key := side{merchantKey(rows[i].Merchant), rows[i].Kind == KindRefund}
		for _, j := range firsts[key] {
			if repeats(rows[j], rows[i]) {
				rows[i].DupOf = rows[j].ID
				break
			}
		}
		if rows[i].DupOf == 0 {
			firsts[key] = append(firsts[key], i)
		}
	}
}

// recordDuplicates writes what markDuplicates worked out into purchase.dup_of, for the rows dated in
// the span, and returns how many rows are repeats.
//
// Only rows whose mark changed are written, one at a time, and nothing else about a row is touched. A
// repeat always points at a row of an earlier mail, and the rows come in the order their mails
// arrived: by the time a row is marked, the row it points at is already settled as one that counts,
// which is what the store insists on.
func (x *Extractor) recordDuplicates(ctx context.Context, start, end time.Time) (int, error) {
	rows, err := loadRows(ctx, x.RO, start, end)
	if err != nil {
		return 0, err
	}
	repeated := 0
	for _, r := range rows {
		if r.DupOf != 0 {
			repeated++
		}
		if r.DupOf == r.storedDup {
			continue
		}
		if err := x.Store.SetPurchaseDuplicate(ctx, r.ID, r.DupOf); err != nil {
			return repeated, fmt.Errorf("note the repeated purchases of message %d: %w", r.MessageID, err)
		}
	}
	return repeated, nil
}
