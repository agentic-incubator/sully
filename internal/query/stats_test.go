package query

import (
	"sort"
	"testing"
	"time"
)

const hour = time.Hour

func statsByKey(rows []StatRow) map[string]StatRow {
	out := map[string]StatRow{}
	for _, r := range rows {
		out[r.Key] = r
	}
	return out
}

func TestStats(t *testing.T) {
	mb := newMailbox(t)
	e := mb.engine(Options{})

	get := func(groupBy string, window Range) []StatRow {
		t.Helper()
		rows, err := e.Stats(ctx, groupBy, window)
		if err != nil {
			t.Fatalf("stats by %s: %v", groupBy, err)
		}
		assertMetadataOnly(t, "stats by "+groupBy, rows)
		return rows
	}

	senders := get("sender", Range{})
	if senders[0] != (StatRow{Key: "deals@shop.example", Count: 30, Unread: 30, Size: 30 * 2048}) {
		t.Errorf("top sender = %+v", senders[0])
	}
	by := statsByKey(senders)
	if _, ok := by[meGmail]; ok {
		t.Error("Dana is listed as a sender of her own mail")
	}
	if _, ok := by[landlord.Email]; ok {
		t.Error("a sender from the account that is turned off is listed")
	}
	if got := by["digest@godigest.example"]; got.Count != 12 || got.Unread != 9 {
		t.Errorf("Go Digest = %+v, want 12 with 9 unread", got)
	}
	if !sort.SliceIsSorted(senders, func(i, j int) bool { return senders[i].Count > senders[j].Count }) {
		t.Error("senders are not listed largest first")
	}

	domains := statsByKey(get("domain", Range{}))
	if got := domains["contoso.example"]; got.Count != 122 || got.Unread != 1 {
		t.Errorf("contoso.example = %+v, want 122 (120 status mails and 2 security notices) with 1 unread", got)
	}
	if got := domains["acme.example"]; got.Count != 7 {
		t.Errorf("acme.example = %+v, want 7", got)
	}
	if _, ok := domains["example.com"]; ok {
		t.Error("Dana's own domain is counted as a sender")
	}

	labels := get("label", Range{})
	if len(labels) != 3 || labels[0].Key != "Receipts" || labels[0].Count != 9 || labels[1].Key != "Clients" || labels[1].Count != 3 ||
		labels[2].Key != "Blue" || labels[2].Count != 1 {
		t.Errorf("labels = %+v", labels)
	}

	folders := statsByKey(get("folder", Range{}))
	if folders["Inbox"].Count != 129 || folders["Sent Items"].Count != 2 || folders["2026/12"].Count != 4 || folders["2026/11"].Count != 2 ||
		folders["[Gmail]/Trash"].Count != 1 || folders["[Gmail]/Drafts"].Count != 1 || folders["[Gmail]/Sent Mail"].Count != 5 || folders["INBOX"].Count != 75 {
		t.Errorf("folders = %+v", folders)
	}
	total := 0
	for _, r := range folders {
		total += r.Count
	}
	if total != mb.total {
		t.Errorf("folders add up to %d messages, the mailbox has %d", total, mb.total)
	}

	// Months come in order and add up to the whole mailbox.
	months := get("month", Range{})
	total = 0
	for i, r := range months {
		total += r.Count
		if i > 0 && months[i-1].Key >= r.Key {
			t.Errorf("months out of order: %s before %s", months[i-1].Key, r.Key)
		}
	}
	if total != mb.total || months[len(months)-1].Key != "2026-12" || months[0].Key != "2024-12" {
		t.Errorf("months = %+v (total %d, want %d)", months, total, mb.total)
	}

	// A window. The last 24 hours hold the same mail whichever way it is counted.
	lastDay := Range{Since: ago(day)}
	var want int
	if err := mb.db.Reader().QueryRow(`SELECT count(*) FROM message m JOIN account a ON a.id = m.account_id WHERE a.enabled = 1 AND m.received_at >= ?`,
		ago(day).Unix()).Scan(&want); err != nil {
		t.Fatal(err)
	}
	if got := get("month", lastDay); len(got) != 1 || got[0].Key != "2026-12" || got[0].Count != want || want < 15 {
		t.Errorf("the last day by month = %+v, want one row of %d", got, want)
	}
	if got := statsByKey(get("sender", lastDay)); got["deals@shop.example"].Count != 1 || got[sam.Email].Count != 3 || got[morgan.Email].Count != 2 {
		t.Errorf("the last day by sender = %+v", got)
	}
	if got := get("label", Range{Since: ago(40 * day), Until: ago(9 * day)}); len(got) != 2 || got[0] != (StatRow{Key: "Clients", Count: 1, Size: 2048}) ||
		got[1].Key != "Receipts" || got[1].Count != 1 {
		t.Errorf("labels between 40 and 9 days ago = %+v", got)
	}
	if got := get("sender", Range{Since: fixedNow}); len(got) != 0 {
		t.Errorf("mail from the future: %+v", got)
	}

	if _, err := e.Stats(ctx, "colour", Range{}); err == nil {
		t.Error("an unknown grouping should be an error")
	}
}

// A month starts at midnight where the person is. One made-up mail arrived at 06:00 UTC on 1 December,
// which is still 30 November in Seattle.
func TestStatsMonthsFollowTheClock(t *testing.T) {
	mb := newMailbox(t)
	december := func(loc *time.Location) int {
		t.Helper()
		e := mb.engine(Options{Now: func() time.Time { return fixedNow.In(loc) }})
		rows, err := e.Stats(ctx, "month", Range{})
		if err != nil {
			t.Fatal(err)
		}
		return statsByKey(rows)["2026-12"].Count
	}
	utc := december(time.UTC)
	seattle := december(time.FixedZone("PST", -8*3600))
	if utc-seattle != 1 {
		t.Errorf("December has %d messages in UTC and %d in Seattle; want exactly one fewer in Seattle", utc, seattle)
	}
}
