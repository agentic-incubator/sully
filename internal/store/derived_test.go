package store

import (
	"database/sql"
	"errors"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
)

func TestEmbedQueueAndPutEmbedding(t *testing.T) {
	f := newFixture(t)
	older := f.put(t, mail("e1@example.org", "a@example.org", "Older", 0))
	newer := f.put(t, mail("e2@example.org", "a@example.org", "Newer", time.Hour))
	noID := mail("", "a@example.org", "No id", -time.Hour)
	noID.Ref = "77"
	third := f.put(t, noID)
	work := mail("e3@acme.example", "billing@acme.example", "Turned off", 2*time.Hour)
	work.AccountRef, work.FolderRef = "o", inboxO
	f.putIn(t, f.outlook.ID, work)
	if err := f.SetAccountEnabled(ctx, f.outlook.ID, false); err != nil {
		t.Fatal(err)
	}

	queue := func(model string, limit int) []int64 {
		t.Helper()
		jobs, err := f.EmbedQueue(ctx, model, limit)
		if err != nil {
			t.Fatal(err)
		}
		var ids []int64
		for _, j := range jobs {
			ids = append(ids, j.MessageID)
		}
		return ids
	}
	if got := queue("nomic-embed-text", 0); !slices.Equal(got, []int64{newer, older, third}) {
		t.Fatalf("queue = %v, want newest first and only accounts that are on", got)
	}
	if got := queue("nomic-embed-text", 1); !slices.Equal(got, []int64{newer}) {
		t.Errorf("limit 1: %v", got)
	}
	if n, err := f.EmbedWaiting(ctx, "nomic-embed-text"); err != nil || n != 3 {
		t.Errorf("EmbedWaiting = %d, %v; want 3, the same mail the queue lists", n, err)
	}
	jobs, _ := f.EmbedQueue(ctx, "nomic-embed-text", 0)
	if jobs[0].Subject != "Newer" || jobs[0].Ref != (bridge.MessageRef{AccountRef: "g", FolderRef: inboxG, Ref: "ref-e2@example.org", MessageID: "e2@example.org"}) {
		t.Errorf("job = %+v", jobs[0])
	}
	if jobs[2].Ref.MessageID != "" || jobs[2].Ref.Ref != "77" {
		t.Errorf("a message without a Message-ID must be handed over by its client ref: %+v", jobs[2].Ref)
	}

	vec := []int8{-128, -1, 0, 1, 127}
	at := t0.Add(5 * time.Minute)
	if err := f.PutEmbedding(ctx, newer, "nomic-embed-text", vec, 180.5, at); err != nil {
		t.Fatal(err)
	}
	if got := queue("nomic-embed-text", 0); !slices.Equal(got, []int64{older, third}) {
		t.Errorf("after embedding: %v", got)
	}
	if got := queue("bge-m3", 0); !slices.Equal(got, []int64{newer, older, third}) {
		t.Errorf("another model must see everything as waiting: %v", got)
	}
	var blob []byte
	var dims int
	var norm float64
	var model string
	if err := f.Reader().QueryRow(`SELECT vector, dims, norm, model FROM embedding WHERE message_id = ?`, newer).Scan(&blob, &dims, &norm, &model); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(BlobVector(blob), vec) || dims != 5 || norm != 180.5 || model != "nomic-embed-text" {
		t.Errorf("stored embedding: %v dims %d norm %v model %q", blob, dims, norm, model)
	}
	if got := one[string](t, f.DB, `SELECT embedded_at || '|' || embed_model FROM message WHERE id = ?`, newer); got != num(at.Unix())+"|nomic-embed-text" {
		t.Errorf("message after embedding: %q", got)
	}

	// A second embedding replaces the first.
	if err := f.PutEmbedding(ctx, newer, "bge-m3", []int8{1, 2}, 2.2, at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := one[string](t, f.DB, `SELECT count(*) || '|' || max(model) || '|' || max(dims) FROM embedding`); got != "1|bge-m3|2" {
		t.Errorf("after re-embedding: %q", got)
	}
	if err := f.PutEmbedding(ctx, 999, "bge-m3", []int8{1}, 1, at); !errors.Is(err, ErrNotFound) {
		t.Errorf("embedding for an unknown message = %v, want ErrNotFound", err)
	}
	if err := f.PutEmbedding(ctx, newer, "", nil, 0, at); err == nil {
		t.Error("an empty embedding must be refused")
	}
}

func TestRebuildSenderStats(t *testing.T) {
	f := newFixture(t)
	day := 24 * time.Hour

	// A weekly newsletter: four issues, gaps of 7, 7 and 8 days; one was opened.
	for i, after := range []time.Duration{0, 7 * day, 14 * day, 22 * day} {
		m := mail("news"+num(int64(i))+"@tailspin.example", "news@tailspin.example", "The week in climate "+num(int64(i)), after)
		m.ListUnsubscribe = "<https://tailspin.example/unsub>"
		m.Seen = i == 0
		f.put(t, m)
	}
	// A person you answered, by In-Reply-To.
	f.put(t, mail("sam1@northwind.example", "sam@northwind.example", "Venue deposit", day))
	f.put(t, mail("sam2@northwind.example", "sam@northwind.example", "Venue deposit again", 5*day))
	reply := mail("re1@example.com", me, "Re: Venue deposit", 2*day)
	reply.FolderRef, reply.InReplyTo = sentG, "sam1@northwind.example"
	reply.To = []bridge.Address{{Email: "sam@northwind.example"}}
	f.put(t, reply)
	// A person you wrote back to in the same conversation, without reply headers.
	lee := mail("lee1@fabrikam.example", "lee@fabrikam.example", "Quote for the laptop", day)
	lee.ProviderThreadID = "T-lee"
	f.put(t, lee)
	back := mail("re2@example.com", me, "Quote for the laptop", 2*day)
	back.FolderRef, back.ProviderThreadID = sentG, "T-lee"
	back.To = []bridge.Address{{Email: "lee@fabrikam.example"}}
	f.put(t, back)
	// A person you wrote to first: that is not a reply.
	first := mail("re3@example.com", me, "Hello Pat", day)
	first.FolderRef, first.ProviderThreadID = sentG, "T-pat"
	first.To = []bridge.Address{{Email: "pat@contoso.example"}}
	f.put(t, first)
	pat := mail("pat1@contoso.example", "pat@contoso.example", "Re: Hello Pat", 2*day)
	pat.ProviderThreadID = "T-pat"
	f.put(t, pat)
	// Automated mail, one message only.
	auto := mail("auto1@acme.example", "noreply@acme.example", "Password reset", 0)
	auto.AutoSubmitted = "auto-generated"
	f.put(t, auto)
	human := mail("human1@acme.example", "ana@acme.example", "Not automated", 0)
	human.AutoSubmitted, human.Precedence = "no", "first-class"
	f.put(t, human)
	junk := mail("junk1@acme.example", "offers@acme.example", "Offer", 0)
	junk.Precedence = "Bulk"
	f.put(t, junk)

	if err := f.RebuildSenderStats(ctx); err != nil {
		t.Fatal(err)
	}
	type stats struct {
		count, seen   int
		gap           float64
		bulk, replied bool
		first, last   int64
	}
	get := func(email string) stats {
		t.Helper()
		var s stats
		err := f.Reader().QueryRow(`
			SELECT s.count, s.seen_count, s.median_gap_days, s.bulk, s.you_replied, s.first_seen, s.last_seen
			FROM sender_stats s JOIN address a ON a.id = s.address_id WHERE a.email = ?`, email).
			Scan(&s.count, &s.seen, &s.gap, &s.bulk, &s.replied, &s.first, &s.last)
		if err != nil {
			t.Fatalf("stats for %s: %v", email, err)
		}
		return s
	}
	for email, want := range map[string]stats{
		"news@tailspin.example": {count: 4, seen: 1, gap: 7, bulk: true, first: t0.Unix(), last: t0.Add(22 * day).Unix()},
		"sam@northwind.example": {count: 2, gap: 4, replied: true, first: t0.Add(day).Unix(), last: t0.Add(5 * day).Unix()},
		"lee@fabrikam.example":  {count: 1, replied: true, first: t0.Add(day).Unix(), last: t0.Add(day).Unix()},
		"pat@contoso.example":   {count: 1, first: t0.Add(2 * day).Unix(), last: t0.Add(2 * day).Unix()},
		"noreply@acme.example":  {count: 1, bulk: true, first: t0.Unix(), last: t0.Unix()},
		"ana@acme.example":      {count: 1, first: t0.Unix(), last: t0.Unix()},
		"offers@acme.example":   {count: 1, bulk: true, first: t0.Unix(), last: t0.Unix()},
	} {
		got := get(email)
		if math.Abs(got.gap-want.gap) > 1e-9 {
			t.Errorf("%s: median gap = %v days, want %v", email, got.gap, want.gap)
		}
		got.gap, want.gap = 0, 0
		if got != want {
			t.Errorf("%s:\n got %+v\nwant %+v", email, got, want)
		}
	}

	// Rebuilding is a full replace: a sender whose mail is gone drops out.
	exec(t, f.DB, `DELETE FROM message WHERE message_id_hdr = 'junk1@acme.example'`)
	if err := f.RebuildSenderStats(ctx); err != nil {
		t.Fatal(err)
	}
	if n := one[int](t, f.DB, `SELECT count(*) FROM sender_stats s JOIN address a ON a.id = s.address_id WHERE a.email = 'offers@acme.example'`); n != 0 {
		t.Error("a sender with no mail left must have no stats row")
	}
}

// Mail of an account the person turned off counts for nothing: not in how often a sender writes, not
// in whether the person answered them.
func TestSenderStatsCountOnlyEnabledAccounts(t *testing.T) {
	f := newFixture(t)
	day := 24 * time.Hour
	work := func(id, from, subject string, after time.Duration) bridge.Message {
		m := mail(id, from, subject, after)
		m.AccountRef, m.FolderRef = "o", inboxO
		m.To = []bridge.Address{{Email: meWork}}
		return m
	}
	// Sam writes to both accounts; the person answers Sam only from the work account.
	f.put(t, mail("sam1@northwind.example", "sam@northwind.example", "Venue deposit", 0))
	f.putIn(t, f.outlook.ID, work("sam2@northwind.example", "sam@northwind.example", "Venue contract", 3*day))
	f.putIn(t, f.outlook.ID, work("sam3@northwind.example", "sam@northwind.example", "Venue contract, signed", 9*day))
	reply := work("re1@contoso.example", meWork, "Re: Venue contract", 4*day)
	reply.FolderRef, reply.InReplyTo = "o:Sent", "sam2@northwind.example"
	reply.To = []bridge.Address{{Email: "sam@northwind.example"}}
	f.putIn(t, f.outlook.ID, reply)
	// Lee writes to the work account only, and gets an answer in the same conversation.
	lee := work("lee1@fabrikam.example", "lee@fabrikam.example", "Quote for the laptop", day)
	lee.ProviderThreadID = "T-lee"
	f.putIn(t, f.outlook.ID, lee)
	back := work("re2@contoso.example", meWork, "Quote for the laptop", 2*day)
	back.FolderRef, back.ProviderThreadID = "o:Sent", "T-lee"
	back.To = []bridge.Address{{Email: "lee@fabrikam.example"}}
	f.putIn(t, f.outlook.ID, back)
	if err := f.MarkMe(ctx, []string{me, meWork}); err != nil {
		t.Fatal(err)
	}

	type stats struct {
		count   int
		gap     float64
		replied bool
	}
	get := func(email string) (stats, bool) {
		t.Helper()
		var s stats
		err := f.Reader().QueryRow(`
			SELECT s.count, s.median_gap_days, s.you_replied
			FROM sender_stats s JOIN address a ON a.id = s.address_id WHERE a.email = ?`, email).Scan(&s.count, &s.gap, &s.replied)
		if errors.Is(err, sql.ErrNoRows) {
			return stats{}, false
		}
		if err != nil {
			t.Fatalf("stats for %s: %v", email, err)
		}
		return s, true
	}
	rebuild := func() {
		t.Helper()
		if err := f.RebuildSenderStats(ctx); err != nil {
			t.Fatal(err)
		}
	}

	// Both accounts on: everything counts.
	rebuild()
	if got, _ := get("sam@northwind.example"); got != (stats{count: 3, gap: 4.5, replied: true}) {
		t.Errorf("both accounts on, Sam: %+v", got)
	}
	if got, ok := get("lee@fabrikam.example"); !ok || got != (stats{count: 1, replied: true}) {
		t.Errorf("both accounts on, Lee: %+v (found %v)", got, ok)
	}

	// The work account is turned off: only the Gmail mail is left to count.
	if err := f.SetAccountEnabled(ctx, f.outlook.ID, false); err != nil {
		t.Fatal(err)
	}
	rebuild()
	if got, _ := get("sam@northwind.example"); got != (stats{count: 1}) {
		t.Errorf("work account off, Sam: %+v, want one mail, no usual gap and no reply", got)
	}
	if got, ok := get("lee@fabrikam.example"); ok {
		t.Errorf("work account off: Lee only wrote to that account and must have no row, got %+v", got)
	}
	if got, ok := get(meWork); ok {
		t.Errorf("work account off: the person's own mail from that account must not be counted, got %+v", got)
	}

	// Turned on again, the next rebuild counts it again.
	if err := f.SetAccountEnabled(ctx, f.outlook.ID, true); err != nil {
		t.Fatal(err)
	}
	rebuild()
	if got, _ := get("sam@northwind.example"); got != (stats{count: 3, gap: 4.5, replied: true}) {
		t.Errorf("work account on again, Sam: %+v", got)
	}
}

func TestMedian(t *testing.T) {
	for _, tc := range []struct {
		in   []int64
		want float64
	}{
		{[]int64{5}, 5},
		{[]int64{9, 1}, 5},
		{[]int64{3, 1, 2}, 2},
		{[]int64{4, 1, 3, 2}, 2.5},
	} {
		if got := median(slices.Clone(tc.in)); got != tc.want {
			t.Errorf("median(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestScrubCardNumbers(t *testing.T) {
	for in, want := range map[string]string{
		// Kept: ordinary text, prices, dates and order numbers.
		"2 flights to Lisbon":                "2 flights to Lisbon",
		"Order 123-1234567-1234567":          "Order 123-1234567-1234567",
		"NW-2291-88":                         "NW-2291-88",
		"Laptop 14 inch, 2026 model, $1,899": "Laptop 14 inch, 2026 model, $1,899",
		"Invoice #20261205":                  "Invoice #20261205",
		"T.J. Maxx 2 coats":                  "T.J. Maxx 2 coats",
		"Gift card for Sam":                  "Gift card for Sam",
		// Removed: anything card-shaped.
		"Paid with 4111111111111111":       "Paid with",
		"Card 4111 1111 1111 1111 charged": "Card charged",
		"Card 4111-1111-1111-1111 charged": "Card charged",
		"Amex 3782 822463 10005":           "Amex",
		"Visa ending in 4242":              "Visa",
		"Visa ending 4242":                 "Visa",
		"card ends with 4242, thanks":      "card , thanks",
		"Mastercard ****4242":              "Mastercard",
		"MasterCard xxxx xxxx xxxx 4242":   "MasterCard",
		"Paid by card •••• 4242":           "Paid by card",
		"Paid (Visa 4242)":                 "Paid (Visa)",
		"card no. 4242":                    "card",
		"last 4 digits: 4242":              "",
		"Last four 4242 of your card":      "of your card",
		"account ...4242":                  "account",
		"NW-2291 4111 1111 1111 1111":      "NW-",
		"ref 1234 5678 9012":               "ref",
		"0000111122223333":                 "",
	} {
		if got := ScrubCardNumbers(in); got != want {
			t.Errorf("ScrubCardNumbers(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPutPurchases(t *testing.T) {
	f := newFixture(t)
	id := f.put(t, mail("rcpt1@northwind.example", "orders@northwind.example", "Your receipt", 0))
	at := t0.Add(time.Minute)
	rows := []Purchase{
		{Kind: "purchase", OccurredAt: t0, Merchant: "Northwind Market", AmountMinor: 6400, Currency: "usd", Category: "Groceries",
			OrderNumber: "NW-2291, card 4111 1111 1111 1111", Description: "Weekly groceries, paid with Visa ending in 4242 (card 4111111111111111)", Model: "qwen3:14b"},
		{OccurredAt: t0, Merchant: "Northwind Market", AmountMinor: 500, Currency: "USD"},
	}
	if err := f.PutPurchases(ctx, id, rows, at); err != nil {
		t.Fatal(err)
	}
	if got := one[string](t, f.DB, `SELECT kind || '|' || occurred_at || '|' || merchant || '|' || amount_minor || '|' || currency || '|' || category || '|' || order_number || '|' || description || '|' || model || '|' || extracted_at || '|' || coalesce(dup_of, 0) FROM purchase ORDER BY id LIMIT 1`); got !=
		"purchase|"+num(t0.Unix())+"|Northwind Market|6400|USD|Groceries|NW-2291, card|Weekly groceries, paid with Visa (card )|qwen3:14b|"+num(at.Unix())+"|0" {
		t.Errorf("first row = %q", got)
	}
	if got := one[string](t, f.DB, `SELECT kind || '|' || category FROM purchase ORDER BY id DESC LIMIT 1`); got != "purchase|Other" {
		t.Errorf("defaults = %q", got)
	}
	// Nothing in the table may look like a card number, whatever was passed in.
	if n := one[int](t, f.DB, `SELECT count(*) FROM purchase WHERE description GLOB '*[0-9][0-9][0-9][0-9]*' OR order_number GLOB '*4111*' OR description LIKE '%4242%'`); n != 0 {
		t.Errorf("%d purchase rows still hold card digits", n)
	}
	if got := one[int64](t, f.DB, `SELECT extracted_at FROM message WHERE id = ?`, id); got != at.Unix() {
		t.Errorf("extracted_at = %d", got)
	}

	// A duplicate points at the first row; replacing the rows of the first message clears the pointer.
	other := f.put(t, mail("ship1@northwind.example", "orders@northwind.example", "Your order has shipped", time.Hour))
	firstRow := one[int64](t, f.DB, `SELECT min(id) FROM purchase`)
	if err := f.PutPurchases(ctx, other, []Purchase{{OccurredAt: t0, Merchant: "Northwind Market", AmountMinor: 6400, Currency: "USD", DupOf: firstRow}}, at); err != nil {
		t.Fatal(err)
	}
	if got := one[int64](t, f.DB, `SELECT dup_of FROM purchase WHERE message_id = ?`, other); got != firstRow {
		t.Errorf("dup_of = %d, want %d", got, firstRow)
	}

	// Replacing with nothing still records that the mail was read, so it is not read again.
	later := at.Add(time.Hour)
	if err := f.PutPurchases(ctx, id, nil, later); err != nil {
		t.Fatal(err)
	}
	if got := one[string](t, f.DB, `SELECT (SELECT count(*) FROM purchase WHERE message_id = ?) || '|' || extracted_at FROM message WHERE id = ?`, id, id); got != "0|"+num(later.Unix()) {
		t.Errorf("after replacing with nothing: %q", got)
	}
	if got := one[int64](t, f.DB, `SELECT coalesce(dup_of, 0) FROM purchase WHERE message_id = ?`, other); got != 0 {
		t.Errorf("dup_of must be cleared when the row it points at is gone, got %d", got)
	}
	if err := f.PutPurchases(ctx, 999, nil, at); !errors.Is(err, ErrNotFound) {
		t.Errorf("purchases for an unknown message = %v, want ErrNotFound", err)
	}
}

func TestSetPurchaseDuplicate(t *testing.T) {
	f := newFixture(t)
	at := t0.Add(time.Minute)
	row := func(id, subject string, after time.Duration) (messageID, purchaseID int64) {
		t.Helper()
		messageID = f.put(t, mail(id, "orders@northwind.example", subject, after))
		if err := f.PutPurchases(ctx, messageID, []Purchase{{OccurredAt: t0, Merchant: "Northwind Market", AmountMinor: 6400, Currency: "USD", OrderNumber: "NW-2291"}}, at); err != nil {
			t.Fatal(err)
		}
		return messageID, one[int64](t, f.DB, `SELECT id FROM purchase WHERE message_id = ?`, messageID)
	}
	dupOf := func(purchaseID int64) int64 {
		t.Helper()
		return one[int64](t, f.DB, `SELECT coalesce(dup_of, 0) FROM purchase WHERE id = ?`, purchaseID)
	}
	orderMail, order := row("order1@northwind.example", "Order confirmation NW-2291", 0)
	_, shipped := row("ship1@northwind.example", "Your order NW-2291 has shipped", time.Hour)
	_, receipt := row("rcpt1@northwind.example", "Your receipt for NW-2291", 2*time.Hour)

	// Mark, and nothing else about the row or its mail changes.
	before := one[string](t, f.DB, `SELECT merchant || '|' || amount_minor || '|' || order_number || '|' || extracted_at FROM purchase WHERE id = ?`, shipped)
	if err := f.SetPurchaseDuplicate(ctx, shipped, order); err != nil {
		t.Fatal(err)
	}
	if got := dupOf(shipped); got != order {
		t.Errorf("dup_of = %d, want %d", got, order)
	}
	if got := one[string](t, f.DB, `SELECT merchant || '|' || amount_minor || '|' || order_number || '|' || extracted_at FROM purchase WHERE id = ?`, shipped); got != before {
		t.Errorf("the row changed: %q, was %q", got, before)
	}
	if n := one[int](t, f.DB, `SELECT count(DISTINCT extracted_at) FROM message WHERE extracted_at > 0`); n != 1 {
		t.Errorf("marking a repeat must not make a mail look newly read (%d different times)", n)
	}

	// Refused: itself, a row that is itself a repeat, rows that are not there.
	for name, tc := range map[string]struct {
		id, of int64
		want   error
	}{
		"a repeat of itself":      {order, order, ErrDuplicateChain},
		"a repeat of a repeat":    {receipt, shipped, ErrDuplicateChain},
		"an unknown row":          {999, order, ErrNotFound},
		"a repeat of nothing":     {receipt, 999, ErrNotFound},
		"clearing an unknown row": {999, 0, ErrNotFound},
	} {
		if err := f.SetPurchaseDuplicate(ctx, tc.id, tc.of); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	if dupOf(order) != 0 || dupOf(receipt) != 0 || dupOf(shipped) != order {
		t.Errorf("a refused mark changed something: order %d, shipped %d, receipt %d", dupOf(order), dupOf(shipped), dupOf(receipt))
	}

	// Cleared with 0; clearing a row that counts already is fine.
	for range 2 {
		if err := f.SetPurchaseDuplicate(ctx, shipped, 0); err != nil {
			t.Fatal(err)
		}
	}
	if got := dupOf(shipped); got != 0 {
		t.Errorf("after clearing, dup_of = %d", got)
	}

	// A mark made this way and one made by PutPurchases read the same, and both go when the row they
	// point at is replaced.
	if err := f.SetPurchaseDuplicate(ctx, receipt, order); err != nil {
		t.Fatal(err)
	}
	if err := f.PutPurchases(ctx, orderMail, []Purchase{{OccurredAt: t0, Merchant: "Northwind Market", AmountMinor: 6400, Currency: "USD"}}, at); err != nil {
		t.Fatal(err)
	}
	if got := dupOf(receipt); got != 0 {
		t.Errorf("dup_of must be cleared when the row it points at is gone, got %d", got)
	}

	// A read-only index refuses.
	ro, err := OpenReadOnly(f.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ro.Close() }()
	if err := ro.SetPurchaseDuplicate(ctx, receipt, shipped); !errors.Is(err, ErrReadOnly) {
		t.Errorf("read-only index: %v, want ErrReadOnly", err)
	}
}

func TestRecordBrief(t *testing.T) {
	f := newFixture(t)
	now := t0.Add(72 * time.Hour)
	f.SetClock(func() time.Time { return now })
	id, err := f.RecordBrief(ctx, BriefRecord{Recipe: `{"length":"standard"}`, WindowStart: t0, WindowEnd: t0.Add(24 * time.Hour), Engine: "ollama", Model: "qwen3:14b", Path: "/tmp/brief.md"})
	if err != nil || id == 0 {
		t.Fatal(id, err)
	}
	if got := one[string](t, f.DB, `SELECT recipe || '|' || window_start || '|' || window_end || '|' || engine || '|' || model || '|' || path || '|' || created_at FROM brief WHERE id = ?`, id); got !=
		`{"length":"standard"}|`+num(t0.Unix())+"|"+num(t0.Add(24*time.Hour).Unix())+"|ollama|qwen3:14b|/tmp/brief.md|"+num(now.Unix()) {
		t.Errorf("brief = %q", got)
	}
	id2, err := f.RecordBrief(ctx, BriefRecord{WindowStart: t0, WindowEnd: t0, CreatedAt: t0})
	if err != nil || id2 == id {
		t.Fatal(id2, err)
	}
	if got := one[int64](t, f.DB, `SELECT created_at FROM brief WHERE id = ?`, id2); got != t0.Unix() {
		t.Errorf("created_at = %d, want the time given", got)
	}
}

// ResetEmbeddings drops the vectors and changes the note about how they are made together.
func TestResetEmbeddings(t *testing.T) {
	f := newFixture(t)
	a := f.put(t, mail("a@example.org", "sam@acme.example", "First", 0))
	b := f.put(t, mail("b@example.org", "sam@acme.example", "Second", time.Minute))
	c := f.put(t, mail("c@example.org", "sam@acme.example", "Never embedded", 2*time.Minute))
	for _, id := range []int64{a, b} {
		if err := f.PutEmbedding(ctx, id, "old-model", []int8{1, 2, 3}, 3.7, t0); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.SetMeta(ctx, MetaFilingSince, "2026-12-05T09:00:00Z"); err != nil {
		t.Fatal(err)
	}
	if err := f.SetMeta(ctx, MetaEmbedScheme, "old"); err != nil {
		t.Fatal(err)
	}
	if jobs, _ := f.EmbedQueue(ctx, "old-model", 0); len(jobs) != 1 || jobs[0].MessageID != c {
		t.Fatalf("before: %d messages wait, want the one never embedded", len(jobs))
	}

	dropped, err := f.ResetEmbeddings(ctx, "new")
	if err != nil || dropped != 2 {
		t.Fatalf("ResetEmbeddings = %d, %v; want 2 dropped", dropped, err)
	}
	if n := one[int](t, f.DB, `SELECT count(*) FROM embedding`); n != 0 {
		t.Errorf("%d vectors left", n)
	}
	if n := one[int](t, f.DB, `SELECT count(*) FROM message WHERE embedded_at <> 0 OR embed_model <> ''`); n != 0 {
		t.Errorf("%d messages still say they were embedded", n)
	}
	if n := one[int](t, f.DB, `SELECT count(*) FROM message`); n != 3 {
		t.Errorf("%d messages left, want all 3", n)
	}
	if got, _ := f.Meta(ctx, MetaEmbedScheme); got != "new" {
		t.Errorf("the scheme is %q, want it replaced", got)
	}
	if got, _ := f.Meta(ctx, MetaFilingSince); got != "2026-12-05T09:00:00Z" {
		t.Errorf("another setting changed to %q", got)
	}
	// Every message waits again, for the old model's name too.
	for _, model := range []string{"old-model", "new-model"} {
		if jobs, err := f.EmbedQueue(ctx, model, 0); err != nil || len(jobs) != 3 {
			t.Errorf("EmbedQueue(%s) = %d jobs, %v; want all 3", model, len(jobs), err)
		}
	}

	// An empty scheme removes the note; with nothing to drop it reports none.
	if dropped, err := f.ResetEmbeddings(ctx, ""); err != nil || dropped != 0 {
		t.Errorf("a second ResetEmbeddings = %d, %v", dropped, err)
	}
	if n := one[int](t, f.DB, `SELECT count(*) FROM meta WHERE key = ?`, MetaEmbedScheme); n != 0 {
		t.Error("an empty scheme must remove the setting")
	}
	if got, _ := f.Meta(ctx, MetaFilingSince); got == "" {
		t.Error("removing the scheme removed another setting")
	}
}
