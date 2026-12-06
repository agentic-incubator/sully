package review

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/store"
)

func TestMarkDuplicates(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2025, time.March, d, 12, 0, 0, 0, time.UTC) }
	row := func(id, mail int64, kind, merchant string, amount int64, order string, at time.Time) Row {
		return Row{ID: id, MessageID: mail, Kind: kind, Merchant: merchant, AmountMinor: amount, Currency: "USD", OrderNumber: order, Date: at}
	}
	tests := []struct {
		name string
		rows []Row   // in the order their mails arrived
		want []int64 // DupOf for each row
	}{
		{"confirmation, shipping notice and receipt", []Row{
			row(1, 1, KindPurchase, "Fabrikam Electronics", 189999, "FB-88213", day(1)),
			row(2, 2, KindPurchase, "Fabrikam Electronics", 189999, "FB-88213", day(3)),
			row(3, 3, KindPurchase, "FABRIKAM ELECTRONICS INC.", 189999, "fb 88213", day(9)),
		}, []int64{0, 1, 1}},
		{"a shipping notice for part of an order", []Row{
			row(1, 1, KindPurchase, "Litware Home", 12000, "LW-7", day(1)),
			row(2, 2, KindPurchase, "Litware Home", 4500, "LW-7", day(12)),
		}, []int64{0, 1}},
		{"same amount within a few days, no order numbers", []Row{
			row(1, 1, KindPurchase, "Northwind Market", 4200, "", day(1)),
			row(2, 2, KindPurchase, "Northwind Market", 4200, "", day(3)),
		}, []int64{0, 1}},
		{"same amount, one mail has the order number", []Row{
			row(1, 1, KindPurchase, "Northwind Market", 4200, "NW-1", day(1)),
			row(2, 2, KindPurchase, "Northwind Market", 4200, "", day(2)),
		}, []int64{0, 1}},
		{"same amount ten days apart", []Row{
			row(1, 1, KindPurchase, "Northwind Market", 4200, "", day(1)),
			row(2, 2, KindPurchase, "Northwind Market", 4200, "", day(11)),
		}, []int64{0, 0}},
		{"same amount, different order numbers", []Row{
			row(1, 1, KindPurchase, "Northwind Market", 4200, "NW-1", day(1)),
			row(2, 2, KindPurchase, "Northwind Market", 4200, "NW-2", day(1)),
		}, []int64{0, 0}},
		{"same amount, different merchants", []Row{
			row(1, 1, KindPurchase, "Northwind Market", 4200, "", day(1)),
			row(2, 2, KindPurchase, "Litware Home", 4200, "", day(1)),
		}, []int64{0, 0}},
		{"two lines of one mail", []Row{
			row(1, 1, KindPurchase, "Northwind Market", 4200, "", day(1)),
			row(2, 1, KindPurchase, "Northwind Market", 4200, "", day(1)),
		}, []int64{0, 0}},
		{"a refund is never merged into the purchase", []Row{
			row(1, 1, KindPurchase, "Litware Home", 18900, "LW-9", day(1)),
			row(2, 2, KindRefund, "Litware Home", 18900, "LW-9", day(2)),
		}, []int64{0, 0}},
		{"two mails about one refund", []Row{
			row(1, 1, KindRefund, "Litware Home", 18900, "LW-9", day(2)),
			row(2, 2, KindRefund, "Litware Home", 18900, "LW-9", day(8)),
		}, []int64{0, 1}},
		{"a subscription keeps its reference every month", []Row{
			row(1, 1, KindSubscription, "StreamCo", 1399, "SUB-A123", time.Date(2025, time.January, 12, 12, 0, 0, 0, time.UTC)),
			row(2, 2, KindSubscription, "StreamCo", 1399, "SUB-A123", time.Date(2025, time.February, 12, 12, 0, 0, 0, time.UTC)),
			row(3, 3, KindSubscription, "StreamCo", 1399, "SUB-A123", time.Date(2025, time.March, 12, 12, 0, 0, 0, time.UTC)),
		}, []int64{0, 0, 0}},
		{"a subscription charge and its payment notice", []Row{
			row(1, 1, KindSubscription, "StreamCo", 1399, "SUB-A123", day(12)),
			row(2, 2, KindPurchase, "StreamCo", 1399, "", day(12)),
		}, []int64{0, 1}},
		{"a weekly subscription", []Row{
			row(1, 1, KindSubscription, "Fable Books", 500, "", day(1)),
			row(2, 2, KindSubscription, "Fable Books", 500, "", day(8)),
		}, []int64{0, 0}},
		{"a repeat points at the first mail, not at another repeat", []Row{
			row(1, 1, KindPurchase, "Northwind Market", 4200, "", day(1)),
			row(2, 2, KindPurchase, "Northwind Market", 4200, "", day(4)),
			row(3, 3, KindPurchase, "Northwind Market", 4200, "", day(7)), // six days after the first: a new purchase
		}, []int64{0, 1, 0}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			markDuplicates(tc.rows)
			for i, r := range tc.rows {
				if r.DupOf != tc.want[i] {
					t.Errorf("row %d: DupOf = %d, want %d", r.ID, r.DupOf, tc.want[i])
				}
				if r.Counts() != (tc.want[i] == 0) {
					t.Errorf("row %d: Counts() = %v", r.ID, r.Counts())
				}
			}
		})
	}
	// An unknown currency does not stop a match on the order number or on the amount.
	rows := []Row{row(1, 1, KindPurchase, "Northwind Market", 4200, "", day(1)), row(2, 2, KindPurchase, "Northwind Market", 4200, "", day(2))}
	rows[1].Currency = ""
	if markDuplicates(rows); rows[1].DupOf != 1 {
		t.Error("\"$42.00\" and \"USD 42.00\" from one merchant on the same day are one purchase")
	}
	rows[1].Currency = "EUR"
	if markDuplicates(rows); rows[1].DupOf != 0 {
		t.Error("42.00 in two different currencies are two purchases")
	}
}

// storedDups returns purchase.dup_of as the index holds it, by the subject of the row's mail.
func (w *world) storedDups() map[string]string {
	w.t.Helper()
	rows, err := w.db.Reader().Query(`
		SELECT m.subject, coalesce((SELECT fm.subject FROM purchase f JOIN message fm ON fm.id = f.message_id WHERE f.id = p.dup_of), '')
		FROM purchase p JOIN message m ON m.id = p.message_id ORDER BY p.id`)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var subject, first string
		if err := rows.Scan(&subject, &first); err != nil {
			w.t.Fatal(err)
		}
		out[subject] = first
	}
	return out
}

// orderMails delivers the three mails of one order and scripts the model's answers for them.
func orderMails(w *world, model *scriptedModel) {
	fabrikam := addr("Fabrikam Electronics", "orders@fabrikam.example")
	for _, m := range []struct {
		subject string
		at      time.Time
	}{
		{"Order confirmation FB-88213", on(2025, time.November, 28)},
		{"Your order FB-88213 has shipped", on(2025, time.November, 30)},
		{"Your receipt for FB-88213", on(2025, time.December, 2)},
	} {
		w.deliver(letter{From: fabrikam, Subject: m.subject, At: m.at, Body: "Fabrikam Electronics\nOrder FB-88213\nLaptop\nTotal: USD 1,899.99"})
		model.answers[m.subject] = fmt.Sprintf(`{"purchases": [{"kind": "purchase", "date": "%s", "merchant": "Fabrikam Electronics", "amount": "1,899.99",
			"currency": "USD", "category": "Electronics", "order_number": "FB-88213", "description": "Laptop"}]}`, m.at.Format("2006-01-02"))
	}
}

func TestExtractRecordsDuplicates(t *testing.T) {
	w := newWorld(t)
	model := &scriptedModel{answers: map[string]string{}}
	orderMails(w, model)
	ctx := context.Background()
	rep, err := w.extractor(model).Run(ctx, ExtractOptions{Year: 2025})
	if err != nil || rep.Purchases != 3 || rep.Duplicates != 2 {
		t.Fatalf("run = %+v, %v", rep, err)
	}
	want := map[string]string{
		"Order confirmation FB-88213":     "",
		"Your order FB-88213 has shipped": "Order confirmation FB-88213",
		"Your receipt for FB-88213":       "Order confirmation FB-88213",
	}
	if got := w.storedDups(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("recorded repeats = %v, want %v", got, want)
	}
	// Reading the rows gives the same answer, and running again changes nothing.
	rows, err := Rows(ctx, w.db.Reader(), 2025, time.UTC)
	if err != nil || len(rows) != 3 {
		t.Fatalf("Rows = %v, %v", rows, err)
	}
	if !rows[0].Counts() || rows[1].DupOf != rows[0].ID || rows[2].DupOf != rows[0].ID || rows[0].ClientLink == "" || rows[0].FromEmail != "orders@fabrikam.example" {
		t.Errorf("rows = %+v", rows)
	}
	before := w.purchases()
	rep, err = w.extractor(model).Run(ctx, ExtractOptions{Year: 2025})
	if err != nil || rep.Duplicates != 2 || fmt.Sprint(w.purchases()) != fmt.Sprint(before) || fmt.Sprint(w.storedDups()) != fmt.Sprint(want) {
		t.Errorf("second run = %+v, %v; repeats %v", rep, err, w.storedDups())
	}
	// Marking repeats must not make the mail look newly read.
	var stamps int
	if err := w.db.Reader().QueryRow(`SELECT count(DISTINCT extracted_at) FROM message`).Scan(&stamps); err != nil || stamps != 1 {
		t.Errorf("%d different extracted_at values (%v), want 1", stamps, err)
	}
}

// The watcher reads mail as it comes, and a backfill may read a newer mail first. Whichever order the
// mails are read in, the earliest mail is the purchase. When the earliest mail is read last, rows that
// were marked as repeats of a later mail are pointed at it instead, and the row they pointed at becomes
// a repeat itself.
func TestDuplicatesWhateverOrderMailIsRead(t *testing.T) {
	const confirmation, shipped, receipt = "Order confirmation FB-88213", "Your order FB-88213 has shipped", "Your receipt for FB-88213"
	for name, order := range map[string][]string{
		"as they arrived":                {confirmation, shipped, receipt},
		"newest first":                   {receipt, shipped, confirmation},
		"the confirmation last":          {shipped, receipt, confirmation},
		"the confirmation in the middle": {receipt, confirmation, shipped},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			model := &scriptedModel{answers: map[string]string{}}
			orderMails(w, model)
			ctx := context.Background()
			x := w.extractor(model)
			ids := map[string]int64{}
			rows, err := w.db.Reader().Query(`SELECT id, subject FROM message`)
			if err != nil {
				t.Fatal(err)
			}
			for rows.Next() {
				var id int64
				var subject string
				if err := rows.Scan(&id, &subject); err != nil {
					t.Fatal(err)
				}
				ids[subject] = id
			}
			_ = rows.Close()
			rowOf := map[string]int64{} // each mail's purchase row, as first stored
			for _, subject := range order {
				if res, err := x.ExtractMessage(ctx, ids[subject]); err != nil || res.Purchases != 1 {
					t.Fatalf("%s: %+v, %v", subject, res, err)
				}
				var id int64
				if err := w.db.Reader().QueryRow(`SELECT id FROM purchase WHERE message_id = ?`, ids[subject]).Scan(&id); err != nil {
					t.Fatal(err)
				}
				rowOf[subject] = id
			}
			want := map[string]string{confirmation: "", shipped: confirmation, receipt: confirmation}
			if got := w.storedDups(); fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("recorded repeats = %v, want %v", got, want)
			}
			// Marking a repeat changes the mark and nothing else: every row is still the row it was.
			for subject, id := range rowOf {
				var now int64
				if err := w.db.Reader().QueryRow(`SELECT id FROM purchase WHERE message_id = ?`, ids[subject]).Scan(&now); err != nil || now != id {
					t.Errorf("%s: its purchase row is %d now, was %d (%v)", subject, now, id, err)
				}
			}
		})
	}
}

// What recordDuplicates writes goes through the store one mark at a time, and only for rows whose mark
// changed.
func TestRecordDuplicatesWritesOnlyChanges(t *testing.T) {
	w := newWorld(t)
	model := &scriptedModel{answers: map[string]string{}}
	orderMails(w, model)
	ctx := context.Background()
	x := w.extractor(model)
	counting := &countingStore{PurchaseStore: x.Store}
	x.Store = counting
	if _, err := x.Run(ctx, ExtractOptions{Year: 2025}); err != nil {
		t.Fatal(err)
	}
	if counting.marks != 2 {
		t.Errorf("first run made %d marks, want 2 (the shipping notice and the receipt)", counting.marks)
	}
	puts := counting.puts
	if _, err := x.Run(ctx, ExtractOptions{Year: 2025}); err != nil {
		t.Fatal(err)
	}
	if counting.marks != 2 || counting.puts != puts {
		t.Errorf("a second run wrote again: %d marks, %d rewrites (was 2 and %d)", counting.marks, counting.puts, puts)
	}
}

// countingStore counts the writes that pass through it.
type countingStore struct {
	PurchaseStore
	puts, marks int
}

func (c *countingStore) PutPurchases(ctx context.Context, messageID int64, rows []store.Purchase, at time.Time) error {
	c.puts++
	return c.PurchaseStore.PutPurchases(ctx, messageID, rows, at)
}

func (c *countingStore) SetPurchaseDuplicate(ctx context.Context, purchaseID, dupOf int64) error {
	c.marks++
	return c.PurchaseStore.SetPurchaseDuplicate(ctx, purchaseID, dupOf)
}

// An order placed on 30 December and its receipt of 2 January are one purchase, counted in December.
func TestDuplicatesAcrossNewYear(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	first := w.deliver(letter{From: northwind, Subject: "Order confirmation NW-1", At: on(2024, time.December, 30)})
	second := w.deliver(letter{From: northwind, Subject: "Your receipt NW-1", At: on(2025, time.January, 2)})
	lone := w.deliver(letter{From: northwind, Subject: "Your receipt NW-2", At: on(2025, time.January, 3)})
	put := func(id int64, order string, at time.Time, amount int64) {
		t.Helper()
		err := w.db.PutPurchases(ctx, id, []store.Purchase{{Kind: KindPurchase, OccurredAt: at, Merchant: "Northwind Market", AmountMinor: amount,
			Currency: "USD", Category: "Groceries", OrderNumber: order}}, testNow)
		if err != nil {
			t.Fatal(err)
		}
	}
	put(first, "NW-1", on(2024, time.December, 30), 4200)
	put(second, "NW-1", on(2025, time.January, 2), 4200)
	put(lone, "NW-2", on(2025, time.January, 3), 1800)
	rows, err := Rows(ctx, w.db.Reader(), 2025, time.UTC)
	if err != nil || len(rows) != 2 {
		t.Fatalf("Rows(2025) = %+v, %v", rows, err)
	}
	if rows[0].Counts() || !rows[1].Counts() {
		t.Errorf("2025: the January receipt of a December order must not count again: %+v", rows)
	}
	rows, err = Rows(ctx, w.db.Reader(), 2024, time.UTC)
	if err != nil || len(rows) != 1 || !rows[0].Counts() {
		t.Fatalf("Rows(2024) = %+v, %v", rows, err)
	}
}
