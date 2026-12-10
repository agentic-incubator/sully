package syncer

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"runtime/pprof"
	"strconv"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/fake"
	"github.com/agentic-incubator/sully/internal/store"
	"github.com/agentic-incubator/sully/internal/store/storetest"
)

// benchSize is how many made-up messages the sync benchmarks use: $SULLY_BENCH_MESSAGES, else def.
//
//	SULLY_BENCH_MESSAGES=100000 go test ./internal/syncer -run '^$' -bench RepeatSync -benchtime 3x -cpuprofile cpu.out
func benchSize(tb testing.TB, def int) int {
	tb.Helper()
	if s := os.Getenv("SULLY_BENCH_MESSAGES"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n <= 0 {
			tb.Fatalf("SULLY_BENCH_MESSAGES=%q is not a positive number", s)
		}
		return n
	}
	return def
}

// largeMailbox is a made-up Gmail account with n messages: seven in ten in the Inbox, one in ten in
// Sent, the rest in Archive. Every third message answers the one before it, most carry a Gmail label
// and some an attachment, so recording them takes the same paths as real mail.
func largeMailbox(n int) *fake.Client {
	c := fake.New(bridge.ClientAppleMail)
	c.AddAccount("g", bridge.ProviderGmail, gmailAddr)
	const senders = 3000
	start := t0.Add(-5 * 365 * 24 * time.Hour)
	for i := range n {
		folder := "INBOX"
		switch i % 10 {
		case 7:
			folder = "[Gmail]/Sent Mail"
		case 8, 9:
			folder = "Archive"
		}
		at := start.Add(time.Duration(i) * 25 * time.Minute)
		from := bridge.Address{Name: fmt.Sprintf("Sender %d", i%senders), Email: fmt.Sprintf("sender%d@example.org", i%senders)}
		to := []bridge.Address{{Email: gmailAddr}}
		if folder != "INBOX" && folder != "Archive" {
			from, to = bridge.Address{Email: gmailAddr}, []bridge.Address{{Email: fmt.Sprintf("sender%d@example.org", (i+1)%senders)}}
		}
		m := bridge.Message{
			MessageID: fmt.Sprintf("bench%d@example.org", i), Date: at, Received: at,
			Subject: fmt.Sprintf("Made-up subject %d", i/3), From: from, To: to,
			Cc: []bridge.Address{{Email: fmt.Sprintf("cc%d@example.net", i%500)}}, Size: int64(2000 + i%5000),
			Seen: i%4 != 0, Labels: []string{"Made-up label " + strconv.Itoa(i%7)},
		}
		if i%5 != 0 { // Gmail names the conversation; the rest are threaded by their headers
			m.ProviderThreadID = fmt.Sprintf("T%d", i/3)
		}
		if i%3 != 0 {
			parent := fmt.Sprintf("bench%d@example.org", i-1)
			m.Subject = "Re: " + m.Subject
			m.InReplyTo, m.References = parent, []string{parent}
		}
		if i%11 == 0 {
			m.Attachments = []bridge.Attachment{{Part: "2", Filename: fmt.Sprintf("file%d.pdf", i), MIMEType: "application/pdf", Size: 40000}}
		}
		if i%13 == 0 {
			m.ListID = "news.example.org"
			m.ListUnsubscribe = "<https://example.org/unsub>"
		}
		c.Deliver("g", folder, m, "")
	}
	return c
}

// spent adds up where a sync's time went: listing mail in the mail client, or writing the index.
type spent struct{ bridge, index time.Duration }

func (s spent) report(b *testing.B) {
	b.ReportMetric(s.bridge.Seconds()/float64(b.N), "bridge-s/op")
	b.ReportMetric(s.index.Seconds()/float64(b.N), "index-s/op")
}

// timedSource times the mail client's listings.
type timedSource struct {
	bridge.Source
	t *spent
}

func (s timedSource) Messages(ctx context.Context, q bridge.ListQuery) (bridge.Page, error) {
	start := time.Now()
	defer func() { s.t.bridge += time.Since(start) }()
	return s.Source.Messages(ctx, q)
}

// timedWriter times writing pages of mail into the index.
type timedWriter struct {
	store.Writer
	t *spent
}

func (w timedWriter) UpsertMessages(ctx context.Context, accountID int64, msgs []bridge.Message, links []string, now time.Time) ([]store.Upserted, error) {
	start := time.Now()
	defer func() { w.t.index += time.Since(start) }()
	return w.Writer.UpsertMessages(ctx, accountID, msgs, links, now)
}

func (w timedWriter) RefreshMessages(ctx context.Context, accountID int64, msgs []bridge.Message, links []string, now time.Time) ([]store.Upserted, error) {
	start := time.Now()
	defer func() { w.t.index += time.Since(start) }()
	if r, ok := w.Writer.(folderRefresher); ok {
		return r.RefreshMessages(ctx, accountID, msgs, links, now)
	}
	return w.Writer.UpsertMessages(ctx, accountID, msgs, links, now)
}

// benchSync runs one sync the way the CLI does: with a context that can be cancelled (sully stops on
// Ctrl-C). The work is labelled with phase in a CPU profile ("sync" for what is timed), so
// `go tool pprof -tagfocus phase=sync` leaves out the rest. Time spent in the mail client and the
// index is added to t.
func benchSync(b *testing.B, phase string, c *fake.Client, db *store.DB, t *spent) Result {
	b.Helper()
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var res Result
	var err error
	pprof.Do(cctx, pprof.Labels("phase", phase), func(cctx context.Context) {
		res, err = Run(cctx, timedSource{c, t}, timedWriter{db, t}, Options{
			Refresh: []string{bridge.RoleInbox, bridge.RoleSent}, Now: func() time.Time { return t0 },
		})
	})
	if err != nil {
		b.Fatalf("Run: %v", err)
	}
	return res
}

// BenchmarkFirstSync records a whole made-up mailbox into an empty index.
func BenchmarkFirstSync(b *testing.B) {
	n := benchSize(b, 20000)
	c := largeMailbox(n)
	var t spent
	b.ResetTimer()
	for range b.N {
		b.StopTimer()
		db := storetest.OpenTemp(b)
		if _, err := Discover(ctx, c, db); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		if res := benchSync(b, "sync", c, db, &t); res.New != n {
			b.Fatalf("recorded %d new messages, want %d", res.New, n)
		}
	}
	b.ReportMetric(float64(n), "messages")
	t.report(b)
}

// BenchmarkRepeatSync syncs a large mailbox again when nothing is new: the Inbox and Sent are still
// listed from the start, to catch what was read or moved by hand.
func BenchmarkRepeatSync(b *testing.B) {
	n := benchSize(b, 100000)
	c := largeMailbox(n)
	db := storetest.OpenTemp(b)
	if _, err := Discover(ctx, c, db); err != nil {
		b.Fatal(err)
	}
	setup := time.Now()
	benchSync(b, "setup", c, db, &spent{})
	b.Logf("first sync of %d messages: %s", n, time.Since(setup).Round(time.Millisecond))
	var t spent
	b.ResetTimer()
	for range b.N {
		if res := benchSync(b, "sync", c, db, &t); res.New != 0 || res.Left != 0 {
			b.Fatalf("repeat sync: %+v, want nothing new and nothing gone", res)
		}
	}
	b.ReportMetric(float64(n), "messages")
	t.report(b)
}

// BenchmarkRepeatSyncAfterUpgrade is the first repeat sync after moving from a sully that kept no
// listing fingerprints (0.1.0): every message in the Inbox and Sent is recorded in full once more.
func BenchmarkRepeatSyncAfterUpgrade(b *testing.B) {
	n := benchSize(b, 100000)
	c := largeMailbox(n)
	db := storetest.OpenTemp(b)
	if _, err := Discover(ctx, c, db); err != nil {
		b.Fatal(err)
	}
	benchSync(b, "setup", c, db, &spent{})
	raw, err := sql.Open("sqlite", db.Path()) // a second handle, to forget the fingerprints
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = raw.Close() })
	var t spent
	b.ResetTimer()
	for range b.N {
		b.StopTimer()
		if _, err := raw.Exec(`UPDATE message SET listing_hash = ''`); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		if res := benchSync(b, "sync", c, db, &t); res.New != 0 || res.Left != 0 {
			b.Fatalf("repeat sync: %+v, want nothing new and nothing gone", res)
		}
	}
	b.ReportMetric(float64(n), "messages")
	t.report(b)
}
