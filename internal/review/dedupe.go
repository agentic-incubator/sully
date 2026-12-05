package review

import (
	"context"
	"fmt"
	"time"

	"github.com/agentic-incubator/sully/internal/store"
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
// The store replaces a mail's rows as a whole, which gives them new ids. A repeat always points at a
// row of an earlier mail, so the mails are rewritten in the order they arrived: by the time a mail is
// rewritten, every row it points at has its final id.
func (x *Extractor) recordDuplicates(ctx context.Context, start, end time.Time) (int, error) {
	rows, err := loadRows(ctx, x.RO, start, end)
	if err != nil {
		return 0, err
	}
	repeated := 0
	idNow := map[int64]int64{} // a row's id when loaded -> its id after its mail was rewritten
	for from := 0; from < len(rows); {
		to := from
		for to < len(rows) && rows[to].MessageID == rows[from].MessageID {
			to++
		}
		mail := rows[from:to]
		from = to
		changed := false
		put := make([]store.Purchase, len(mail))
		for i, r := range mail {
			want := r.DupOf
			if now, ok := idNow[want]; ok {
				want = now
				changed = true // the row it pointed at has a new id
			}
			if want != 0 {
				repeated++
			}
			if want != r.storedDup {
				changed = true
			}
			put[i] = store.Purchase{
				Kind: r.Kind, OccurredAt: r.Date, Merchant: r.Merchant, AmountMinor: r.AmountMinor, Currency: r.Currency,
				Category: r.Category, OrderNumber: r.OrderNumber, Description: r.Description, DupOf: want, Model: r.model,
			}
		}
		if !changed {
			continue
		}
		messageID := mail[0].MessageID
		if err := x.Store.PutPurchases(ctx, messageID, put, time.Unix(mail[0].mailExtractedAt, 0)); err != nil {
			return repeated, fmt.Errorf("note the repeated purchases of message %d: %w", messageID, err)
		}
		ids, err := x.rowIDs(ctx, messageID)
		if err != nil {
			return repeated, fmt.Errorf("read back the purchases of message %d: %w", messageID, err)
		}
		if len(ids) != len(mail) {
			return repeated, fmt.Errorf("message %d has %d purchases in the index where %d were just written; run it again", messageID, len(ids), len(mail))
		}
		for i, r := range mail {
			idNow[r.ID] = ids[i]
		}
	}
	return repeated, nil
}

// rowIDs returns the ids of a mail's purchase rows, in the order they were stored.
func (x *Extractor) rowIDs(ctx context.Context, messageID int64) ([]int64, error) {
	rows, err := x.RO.QueryContext(ctx, `SELECT id FROM purchase WHERE message_id = ? ORDER BY id`, messageID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
