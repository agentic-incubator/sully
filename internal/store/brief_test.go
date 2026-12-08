package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/store/schema"
)

func TestLastBriefAndLastScheduledBrief(t *testing.T) {
	f := newFixture(t)
	day := 24 * time.Hour
	if _, err := f.LastBrief(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatalf("LastBrief with no brief: %v, want ErrNotFound", err)
	}
	if _, err := f.LastScheduledBrief(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatalf("LastScheduledBrief with no brief: %v, want ErrNotFound", err)
	}
	record := func(b BriefRecord) int64 {
		t.Helper()
		id, err := f.RecordBrief(ctx, b)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}

	// A brief written by hand, and nothing scheduled yet.
	byHand := record(BriefRecord{Recipe: `{"length":"short"}`, WindowStart: t0.Add(-day), WindowEnd: t0, Engine: "ollama", Model: "qwen3:14b",
		Path: "/briefs/first.md", CreatedAt: t0.Add(time.Minute)})
	got, err := f.LastBrief(ctx)
	want := BriefRecord{ID: byHand, Recipe: `{"length":"short"}`, WindowStart: t0.Add(-day), WindowEnd: t0, Engine: "ollama", Model: "qwen3:14b",
		Path: "/briefs/first.md", CreatedAt: t0.Add(time.Minute)}
	if err != nil || got != want {
		t.Fatalf("LastBrief = %+v, %v; want %+v", got, err, want)
	}
	if _, err := f.LastScheduledBrief(ctx); !errors.Is(err, ErrNotFound) {
		t.Errorf("only a brief written by hand exists: LastScheduledBrief err = %v, want ErrNotFound", err)
	}

	// The weekly brief runs on its schedule; two days later a person asks for one by hand.
	weekly := record(BriefRecord{WindowStart: t0, WindowEnd: t0.Add(7 * day), Scheduled: true, CreatedAt: t0.Add(7 * day)})
	extra := record(BriefRecord{WindowStart: t0.Add(7 * day), WindowEnd: t0.Add(9 * day), CreatedAt: t0.Add(9 * day)})
	if got, err := f.LastBrief(ctx); err != nil || got.ID != extra || !got.WindowEnd.Equal(t0.Add(9*day)) || got.Scheduled {
		t.Errorf("LastBrief = %+v, %v; want the one written by hand, whose window ends last", got, err)
	}
	// The scheduled one is still the weekly: the brief by hand does not move the next one's day.
	if got, err := f.LastScheduledBrief(ctx); err != nil || got.ID != weekly || !got.WindowEnd.Equal(t0.Add(7*day)) || !got.Scheduled {
		t.Errorf("LastScheduledBrief = %+v, %v; want the weekly one", got, err)
	}

	// "Newest" goes by where the window ends, not by when the row was written: a brief of an older
	// span made afterwards does not become the last one.
	record(BriefRecord{WindowStart: t0.Add(-30 * day), WindowEnd: t0.Add(-23 * day), Scheduled: true, CreatedAt: t0.Add(10 * day)})
	if got, _ := f.LastBrief(ctx); got.ID != extra {
		t.Errorf("after a brief of an older span, LastBrief = %+v", got)
	}
	if got, _ := f.LastScheduledBrief(ctx); got.ID != weekly {
		t.Errorf("after a scheduled brief of an older span, LastScheduledBrief = %+v", got)
	}
	// Two briefs whose windows end at the same moment: the one recorded later.
	again := record(BriefRecord{WindowStart: t0.Add(8 * day), WindowEnd: t0.Add(9 * day), Scheduled: true, CreatedAt: t0.Add(9 * day)})
	for name, last := range map[string]func() (BriefRecord, error){"LastBrief": func() (BriefRecord, error) { return f.LastBrief(ctx) },
		"LastScheduledBrief": func() (BriefRecord, error) { return f.LastScheduledBrief(ctx) }} {
		if got, err := last(); err != nil || got.ID != again {
			t.Errorf("%s with two windows ending together = %+v, %v; want the later row", name, got, err)
		}
	}

	// Both are reads: an index opened read-only answers them.
	path := filepath.Join(t.TempDir(), "copy.db")
	exec(t, f.DB, `VACUUM INTO ?`, path)
	ro, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ro.Close() }()
	if got, err := ro.LastScheduledBrief(ctx); err != nil || got.ID != again {
		t.Errorf("read-only index: LastScheduledBrief = %+v, %v", got, err)
	}
	if got, err := ro.LastBrief(ctx); err != nil || got.ID != again {
		t.Errorf("read-only index: LastBrief = %+v, %v", got, err)
	}
}

func TestPurchasesBetween(t *testing.T) {
	f := newFixture(t)
	day := 24 * time.Hour
	inbox, _ := f.FolderByPath(ctx, f.gmail.ID, "INBOX")
	buy := func(messageID string, account int64, rows ...Purchase) int64 {
		t.Helper()
		m := mail(messageID, "orders@northwind.example", "Your receipt", 0)
		if account == f.outlook.ID {
			m.AccountRef, m.FolderRef = "o", inboxO
		}
		id := f.putIn(t, account, m)
		if err := f.PutPurchases(ctx, id, rows, t0); err != nil {
			t.Fatal(err)
		}
		return id
	}
	start, end := t0, t0.Add(7*day)
	row := func(merchant string, at time.Time, minor int64) Purchase {
		return Purchase{Kind: "purchase", OccurredAt: at, Merchant: merchant, AmountMinor: minor, Currency: "USD", Category: "Groceries", Model: "qwen3:14b"}
	}

	if got, err := f.PurchasesBetween(ctx, start, end); err != nil || got != nil {
		t.Fatalf("an index with no purchases: %v, %v", got, err)
	}
	first := buy("first@northwind.example", f.gmail.ID, row("Northwind Market", start, 1250)) // at the very start: in
	buy("second@northwind.example", f.gmail.ID,
		Purchase{Kind: "refund", OccurredAt: start.Add(3 * day), Merchant: "Fabrikam Store", AmountMinor: 900, Currency: "eur", OrderNumber: "FB-77", Description: "Returned kettle"},
		row("Contoso Air", start.Add(2*day), 48000))
	buy("before@northwind.example", f.gmail.ID, row("Too early", start.Add(-time.Second), 100))
	buy("after@northwind.example", f.gmail.ID, row("Too late", end, 100)) // at the very end: out
	work := buy("work@northwind.example", f.outlook.ID, row("Tailspin Hotels", start.Add(4*day), 21000))
	// The same order seen again in a shipping notice: marked as a repeat, so it does not count twice.
	shipped := buy("shipped@northwind.example", f.gmail.ID, row("Northwind Market", start.Add(day), 1250))
	firstRow := one[int64](t, f.DB, `SELECT id FROM purchase WHERE message_id = ?`, first)
	shippedRow := one[int64](t, f.DB, `SELECT id FROM purchase WHERE message_id = ?`, shipped)
	if err := f.SetPurchaseDuplicate(ctx, shippedRow, firstRow); err != nil {
		t.Fatal(err)
	}
	// A receipt whose mail left its folder and was put aside.
	left := buy("left@northwind.example", f.gmail.ID, row("Litware Homes", start.Add(5*day), 99000))

	list := func() []string {
		t.Helper()
		got, err := f.PurchasesBetween(ctx, start, end)
		if err != nil {
			t.Fatal(err)
		}
		out := make([]string, len(got))
		for i, p := range got {
			if p.ID == 0 || p.MessageID == 0 || p.DupOf != 0 {
				t.Errorf("row %+v: want its ids filled in and no repeat mark", p)
			}
			out[i] = p.Merchant + " " + p.Kind + " " + num(p.AmountMinor) + " " + p.Currency + " " + p.OccurredAt.Format("2 Jan")
		}
		return out
	}
	all := []string{
		"Northwind Market purchase 1250 USD 5 Dec", "Contoso Air purchase 48000 USD 7 Dec", "Fabrikam Store refund 900 EUR 8 Dec",
		"Tailspin Hotels purchase 21000 USD 9 Dec", "Litware Homes purchase 99000 USD 10 Dec",
	}
	if got := list(); !slicesEqual(got, all) {
		t.Fatalf("PurchasesBetween =\n%q\nwant, oldest first\n%q", got, all)
	}
	// Everything about a row comes back.
	got, _ := f.PurchasesBetween(ctx, start.Add(3*day), start.Add(3*day+time.Second))
	want := Purchase{ID: got[0].ID, MessageID: got[0].MessageID, Kind: "refund", OccurredAt: start.Add(3 * day), Merchant: "Fabrikam Store",
		AmountMinor: 900, Currency: "EUR", Category: "Other", OrderNumber: "FB-77", Description: "Returned kettle"}
	if len(got) != 1 || got[0] != want {
		t.Errorf("one row = %+v, want %+v", got, want)
	}

	// The mail of one receipt leaves its folder and is put aside: the money was still spent, so its
	// purchase stays listed.
	if n, err := f.MarkLeftFolder(ctx, f.gmail.ID, inbox.ID, []string{"first@northwind.example", "second@northwind.example",
		"before@northwind.example", "after@northwind.example", "shipped@northwind.example"}); err != nil || n != 1 {
		t.Fatalf("MarkLeftFolder = %d, %v; want 1", n, err)
	}
	if aside := one[int64](t, f.DB, `SELECT count(*) FROM message m WHERE m.id = ? AND `+schema.PutAside("m"), left); aside != 1 {
		t.Fatalf("the receipt's mail was not put aside (%d), so this test proves nothing", aside)
	}
	if got := list(); !slicesEqual(got, all) {
		t.Errorf("after a receipt's mail left its folder: %q, want every purchase still listed: %q", got, all)
	}
	// An account that is turned off: its purchases are not listed.
	if err := f.SetAccountEnabled(ctx, f.outlook.ID, false); err != nil {
		t.Fatal(err)
	}
	withoutWork := []string{all[0], all[1], all[2], all[4]}
	if got := list(); !slicesEqual(got, withoutWork) {
		t.Errorf("with the work account turned off: %q, want %q", got, withoutWork)
	}
	_ = work
	// Clearing the repeat mark makes the row count again.
	if err := f.SetPurchaseDuplicate(ctx, shippedRow, 0); err != nil {
		t.Fatal(err)
	}
	if got := list(); len(got) != 5 || got[1] != "Northwind Market purchase 1250 USD 6 Dec" {
		t.Errorf("after the repeat mark was cleared: %q", got)
	}
	// An empty or backwards span lists nothing.
	if got, err := f.PurchasesBetween(ctx, end, start); err != nil || len(got) != 0 {
		t.Errorf("a backwards span: %v, %v", got, err)
	}
}

func slicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Each rhythm keeps its own last brief: a weekly or monthly brief never moves where the main brief
// starts, a brief by hand never counts as a rhythm's scheduled one, and a month already written is known.
func TestBriefRhythmsKeepTheirOwnLastBrief(t *testing.T) {
	f := newFixture(t)
	day := 24 * time.Hour
	record := func(b BriefRecord) int64 {
		t.Helper()
		id, err := f.RecordBrief(ctx, b)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	main := record(BriefRecord{WindowStart: t0.Add(-day), WindowEnd: t0, Scheduled: true})
	weekly := record(BriefRecord{WindowStart: t0.Add(-7 * day), WindowEnd: t0.Add(time.Hour), Scheduled: true, Rhythm: "weekly"})
	record(BriefRecord{WindowStart: t0, WindowEnd: t0.Add(2 * time.Hour), Rhythm: "weekly"}) // by hand
	monthStart := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	record(BriefRecord{WindowStart: monthStart, WindowEnd: monthStart.AddDate(0, 1, 0), Scheduled: true, Rhythm: "monthly"})

	if got, err := f.LastBrief(ctx); err != nil || got.ID != main {
		t.Errorf("LastBrief = %+v, %v; want the main brief, not a weekly one that ends later", got, err)
	}
	if got, err := f.LastScheduledBrief(ctx); err != nil || got.ID != main || got.Rhythm != "" {
		t.Errorf("LastScheduledBrief = %+v, %v; want the main brief", got, err)
	}
	if got, err := f.LastRhythmBrief(ctx, "weekly"); err != nil || got.ID != weekly || got.Rhythm != "weekly" {
		t.Errorf("LastRhythmBrief(weekly) = %+v, %v; want the scheduled weekly brief, not the one by hand", got, err)
	}
	if _, err := f.LastRhythmBrief(ctx, "yearly"); !errors.Is(err, ErrNotFound) {
		t.Errorf("LastRhythmBrief(yearly) with none: %v, want ErrNotFound", err)
	}
	if ok, err := f.HasRhythmBrief(ctx, "monthly", monthStart); err != nil || !ok {
		t.Errorf("HasRhythmBrief(monthly, November) = %v, %v; want true", ok, err)
	}
	if ok, err := f.HasRhythmBrief(ctx, "monthly", monthStart.AddDate(0, -1, 0)); err != nil || ok {
		t.Errorf("HasRhythmBrief(monthly, October) = %v, %v; want false", ok, err)
	}
}

// An index made before the rhythm column existed gets it when it is opened, and every brief in it
// counts as a main brief.
func TestOpenAddsRhythmToAnOlderIndex(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sully.db")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.rw.Exec(`ALTER TABLE brief DROP COLUMN rhythm`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.rw.Exec(`INSERT INTO brief (window_start, window_end, created_at, scheduled) VALUES (1, 2, 3, 1)`); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	d, err = Open(path)
	if err != nil {
		t.Fatalf("open an index without the rhythm column: %v", err)
	}
	t.Cleanup(func() { _ = d.Close() })
	got, err := d.LastScheduledBrief(ctx)
	if err != nil || got.Rhythm != "" || got.WindowEnd.Unix() != 2 {
		t.Errorf("the older brief after the column was added: %+v, %v; want a main brief", got, err)
	}
}

// A command that only reads (doctor, schedule show, brief --next) opens the index read-only, so the
// rhythm column is not added for it. An index written by an older sully must still read.
func TestReadOnlyOlderIndexWithoutRhythm(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sully.db")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.rw.Exec(`ALTER TABLE brief DROP COLUMN rhythm`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.rw.Exec(`INSERT INTO brief (window_start, window_end, created_at, scheduled) VALUES (1, 2, 3, 1)`); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	if got, err := r.LastScheduledBrief(ctx); err != nil || got.WindowEnd.Unix() != 2 {
		t.Errorf("LastScheduledBrief: %+v, %v", got, err)
	}
	if got, err := r.LastBrief(ctx); err != nil || got.WindowEnd.Unix() != 2 {
		t.Errorf("LastBrief: %+v, %v", got, err)
	}
	if _, err := r.LastRhythmBrief(ctx, "weekly"); !errors.Is(err, ErrNotFound) {
		t.Errorf("LastRhythmBrief(weekly) = %v, want not found", err)
	}
	if ok, err := r.HasRhythmBrief(ctx, "monthly", time.Unix(1, 0)); err != nil || ok {
		t.Errorf("HasRhythmBrief = %v, %v; want false", ok, err)
	}
}
