package syncer

import (
	"fmt"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge/applemail"
	"github.com/agentic-incubator/sully/internal/bridge/applemail/applemailtest"
	"github.com/agentic-incubator/sully/internal/store/storetest"
)

// BenchmarkRepeatSyncAppleMail is BenchmarkRepeatSync through the Apple Mail bridge, on a made-up
// Mail folder in a temporary folder (an Envelope Index and one .emlx file per message). It shows how
// a repeat sync's time splits between the bridge and the index. No script ever runs: the bridge is
// given a made-up Mail folder and no osascript, so it refuses every script.
//
// Building the folder adds one message at a time, so the default size is small:
//
//	SULLY_BENCH_MESSAGES=20000 go test ./internal/syncer -run '^$' -bench RepeatSyncAppleMail -benchtime 3x
func BenchmarkRepeatSyncAppleMail(b *testing.B) {
	n := benchSize(b, 5000)
	md := applemailtest.NewMailDir(b, applemailtest.VariantMacOS26)
	start := t0.Add(-3 * 365 * 24 * time.Hour)
	for i := range n {
		label := "INBOX"
		switch i % 10 {
		case 7:
			label = "[Gmail]/Sent Mail"
		case 8, 9:
			label = "Receipts"
		}
		at := start.Add(time.Duration(i) * 25 * time.Minute)
		md.AddMessage(applemailtest.Message{
			Mailbox: "[Gmail]/All Mail", Labels: []string{label},
			MessageID: fmt.Sprintf("bench%d@example.org", i), Subject: fmt.Sprintf("Made-up subject %d", i/3),
			From: fmt.Sprintf("sender%d@example.org", i%3000), FromName: fmt.Sprintf("Sender %d", i%3000),
			To: []string{applemailtest.GmailAddress}, Cc: []string{fmt.Sprintf("cc%d@example.net", i%500)},
			Date: at, Read: i%4 != 0, Size: int64(2000 + i%5000), Thread: int64(i / 3),
		})
	}
	src, err := applemail.New(applemail.Options{MailDir: md.Dir, AccountsDB: md.AccountsDB})
	if err != nil {
		b.Fatal(err)
	}
	db := storetest.OpenTemp(b)
	if _, err := Discover(ctx, src, db); err != nil {
		b.Fatal(err)
	}
	setup := time.Now()
	first, err := Run(ctx, src, db, Options{Accounts: []string{applemailtest.GmailAddress}})
	if err != nil {
		b.Fatal(err)
	}
	if first.New != n {
		b.Fatalf("first sync recorded %d messages, want %d", first.New, n)
	}
	b.Logf("first sync of %d messages: %s", n, time.Since(setup).Round(time.Millisecond))

	var t spent
	b.ResetTimer()
	for range b.N {
		res, err := Run(ctx, timedSource{src, &t}, timedWriter{db, &t}, Options{
			Accounts: []string{applemailtest.GmailAddress}, Refresh: []string{"inbox", "sent"}, Now: func() time.Time { return t0 },
		})
		if err != nil {
			b.Fatal(err)
		}
		if res.New != 0 || res.Left != 0 {
			b.Fatalf("repeat sync: %+v, want nothing new and nothing gone", res)
		}
	}
	b.ReportMetric(float64(n), "messages")
	t.report(b)
}
