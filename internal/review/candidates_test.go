package review

import (
	"context"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/store"
)

func TestLooksLikeReceipt(t *testing.T) {
	tests := []struct {
		name string
		mail Mail
		want bool
	}{
		{"receipt in the subject", Mail{Subject: "Your receipt from Northwind Market", FromEmail: "hello@northwind.example"}, true},
		{"invoice", Mail{Subject: "Invoice 2291 from Acme", FromEmail: "sam@acme.example"}, true},
		{"order confirmation", Mail{Subject: "Order confirmation NW-1042", FromEmail: "shop@northwind.example", Bulk: true}, true},
		{"order with a number", Mail{Subject: "Order #88213 is on its way", FromEmail: "shop@fabrikam.example"}, true},
		{"shipping notice for an order", Mail{Subject: "Your order has shipped", FromEmail: "shop@fabrikam.example", Bulk: true}, true},
		{"booking", Mail{Subject: "Booking confirmation: Lisbon", FromEmail: "stay@tailspin.example"}, true},
		{"e-ticket", Mail{Subject: "Your e-ticket for 8 July", FromEmail: "air@contoso.example"}, true},
		{"refund", Mail{Subject: "Your refund is on its way", FromEmail: "shop@litware.example"}, true},
		{"subscription renewal", Mail{Subject: "Your subscription renewed", FromEmail: "no-reply@streamco.example", Bulk: true}, true},
		{"donation", Mail{Subject: "Thank you for your donation", FromEmail: "give@relief.example"}, true},
		{"weak word from a billing address", Mail{Subject: "Payment processed", FromEmail: "billing@cloudbox.example"}, true},
		{"weak word from a machine", Mail{Subject: "Charge of the month", FromEmail: "no-reply@cloudbox.example"}, true},
		{"billing address alone", Mail{Subject: "Your account this month", FromEmail: "billing@northwind.example"}, true},
		{"a PDF named invoice", Mail{Subject: "Documents attached", FromEmail: "sam@acme.example", PDFs: []string{"Invoice-2291.pdf"}}, true},
		{"a PDF named receipt beats a marketing subject", Mail{Subject: "Save this for your records", FromEmail: "shop@litware.example", Bulk: true, PDFs: []string{"receipt_0042.pdf"}}, true},

		{"newsletter that says order", Mail{Subject: "Order now and save 20%", FromEmail: "news@fabrikam.example", Bulk: true}, false},
		{"newsletter sale", Mail{Subject: "Black Friday deals on every order", FromEmail: "orders@fabrikam.example", Bulk: true}, false},
		{"newsletter with a strong word and an offer", Mail{Subject: "Get 10% off your order today", FromEmail: "news@litware.example", Bulk: true}, false},
		{"plain newsletter", Mail{Subject: "The week in climate", FromEmail: "digest@news.example", Bulk: true}, false},
		{"newsletter from an orders address", Mail{Subject: "Welcome to Northwind", FromEmail: "orders@northwind.example", Bulk: true}, false},
		{"feedback request", Mail{Subject: "How was your order?", FromEmail: "no-reply@fabrikam.example"}, false},
		{"abandoned cart", Mail{Subject: "Items in your cart are waiting", FromEmail: "shop@fabrikam.example"}, false},
		{"a person mentions payment", Mail{Subject: "payment for the tickets", FromEmail: "riley@tailspin.example"}, false},
		{"a reply about an invoice", Mail{Subject: "Re: Invoice 2291 disputed", FromEmail: "sam@acme.example"}, false},
		{"border is not order", Mail{Subject: "Border crossing times", FromEmail: "no-reply@travel.example"}, false},
		{"a PDF that is not a receipt", Mail{Subject: "Kitchen plans", FromEmail: "lee@fabrikam.example", PDFs: []string{"floorplan.pdf"}}, false},
		{"personal mail", Mail{Subject: "Dinner on Friday?", FromEmail: "riley@tailspin.example"}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			why, got := LooksLikeReceipt(tc.mail)
			if got != tc.want {
				t.Errorf("LooksLikeReceipt(%q from %s) = %v (%q), want %v", tc.mail.Subject, tc.mail.FromEmail, got, why, tc.want)
			}
			if got && why == "" {
				t.Error("a candidate must say why it was picked")
			}
		})
	}
}

func TestCandidates(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	shop := addr("Northwind Market", "orders@northwind.example")
	want := w.deliver(letter{From: shop, Subject: "Your receipt NW-1", At: on(2025, time.March, 3)})
	pdf := w.deliver(letter{From: addr("Sam Okafor", "sam@acme.example"), Subject: "Documents", At: on(2025, time.June, 9), Files: []string{"Invoice-2291.pdf", "logo.png"}})
	w.deliver(letter{From: shop, Subject: "Your receipt NW-0", At: on(2024, time.December, 31)})                         // the year before
	w.deliver(letter{From: shop, Subject: "Your receipt NW-9", At: on(2026, time.January, 1)})                           // the year after
	w.deliver(letter{From: shop, Subject: "Order now and save", At: on(2025, time.March, 4), List: true})                // a newsletter
	w.deliver(letter{From: shop, Subject: "Your receipt NW-2", At: on(2025, time.March, 5), Folder: "Trash"})            // thrown away
	w.deliver(letter{From: addr("Dana Reyes", meGmail), Subject: "Invoice for Acme", At: on(2025, time.April, 1)})       // written by the person
	w.deliver(letter{From: addr("Riley Chen", "riley@tailspin.example"), Subject: "Dinner?", At: on(2025, time.May, 1)}) // personal
	done := w.deliver(letter{From: shop, Subject: "Your receipt NW-3", At: on(2025, time.March, 6)})
	if err := w.db.PutPurchases(ctx, done, nil, testNow); err != nil { // already read
		t.Fatal(err)
	}

	got, err := Candidates(ctx, w.db.Reader(), 2025, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].MessageID != want || got[1].MessageID != pdf {
		t.Fatalf("Candidates = %+v, want messages %d and %d, oldest first", got, want, pdf)
	}
	if got[0].FromEmail != "orders@northwind.example" || got[0].Subject != "Your receipt NW-1" || !got[0].Received.Equal(on(2025, time.March, 3)) {
		t.Errorf("first candidate = %+v", got[0])
	}
	if _, err := Candidates(ctx, nil, 2025, nil); err == nil {
		t.Error("Candidates without an index must fail")
	}
}

// Mail that left its folder and was put aside in the index is not shown to the model and not counted as
// received, as a brief does not count it either. A purchase already read from it still counts.
func TestMailThatLeftItsFolderIsNoCandidate(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	shop := addr("Northwind Market", "orders@northwind.example")
	kept := w.deliver(letter{ID: "kept@northwind.example", From: shop, Subject: "Your receipt NW-1", At: on(2025, time.March, 3)})
	w.deliver(letter{ID: "left@northwind.example", From: shop, Subject: "Your receipt NW-2", At: on(2025, time.March, 4)})
	read := w.deliver(letter{ID: "read@northwind.example", From: shop, Subject: "Your receipt NW-3", At: on(2025, time.March, 5)})
	bought := []store.Purchase{{Kind: "purchase", OccurredAt: on(2025, time.March, 5), Merchant: "Northwind Market", AmountMinor: 1250, Currency: "USD", Category: "Groceries"}}
	if err := w.db.PutPurchases(ctx, read, bought, testNow); err != nil {
		t.Fatal(err)
	}
	start, end := yearSpan(2025, time.UTC)
	received := func() int {
		t.Helper()
		var n int
		if err := w.db.Reader().QueryRow(`SELECT count(*)`+receivedSQL, start.Unix(), end.Unix()).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if got, err := Candidates(ctx, w.db.Reader(), 2025, time.UTC); err != nil || len(got) != 2 || received() != 3 {
		t.Fatalf("before anything left: %d candidates, %v, %d received; want 2 and 3", len(got), err, received())
	}

	// The Inbox now lists the first mail only.
	acct := w.accounts["g"]
	inbox, err := w.db.FolderByPath(ctx, acct.ID, "INBOX")
	if err != nil {
		t.Fatal(err)
	}
	if n, err := w.db.MarkLeftFolder(ctx, acct.ID, inbox.ID, []string{"kept@northwind.example"}); err != nil || n != 2 {
		t.Fatalf("MarkLeftFolder = %d, %v; want 2", n, err)
	}
	got, err := Candidates(ctx, w.db.Reader(), 2025, time.UTC)
	if err != nil || len(got) != 1 || got[0].MessageID != kept {
		t.Errorf("Candidates = %+v, %v; want only the mail that stayed", got, err)
	}
	if n := received(); n != 1 {
		t.Errorf("%d mails counted as received, want 1", n)
	}
	rows, err := Rows(ctx, w.db.Reader(), 2025, time.UTC)
	if err != nil || len(rows) != 1 || rows[0].MessageID != read || rows[0].AmountMinor != 1250 {
		t.Errorf("Rows = %+v, %v; want the purchase read before its mail left", rows, err)
	}
}
