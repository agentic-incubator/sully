package store

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
)

// `sully watch` and a command such as `sully sync` each open the index for writing. Two writers on one
// file must wait for each other, not fail with "database is locked". They do not strictly take turns:
// the one that waits usually gets in only when the other has finished (see dsn).
func TestTwoWritersWaitForEachOther(t *testing.T) {
	f := newFixture(t)
	second, err := Open(f.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = second.Close() }()

	const each = 300
	var wg sync.WaitGroup
	errs := make(chan error, 4*each)
	write := func(d *DB, who string) {
		defer wg.Done()
		for i := range each {
			m := mail(fmt.Sprintf("%s-%d@example.org", who, i), who+"@northwind.example", fmt.Sprintf("From %s, number %d", who, i), time.Duration(i)*time.Minute)
			id, _, err := d.UpsertMessage(ctx, f.gmail.ID, m, "", t0)
			if err != nil {
				errs <- fmt.Errorf("%s: UpsertMessage %d: %w", who, i, err)
				return
			}
			if i%25 == 0 {
				if _, err := d.UpsertFolder(ctx, f.gmail.ID, bridge.Folder{Ref: fmt.Sprintf("g:%s-%d", who, i), Path: fmt.Sprintf("%s/%d", who, i)}); err != nil {
					errs <- fmt.Errorf("%s: UpsertFolder %d: %w", who, i, err)
					return
				}
				if err := d.PutPurchases(ctx, id, []Purchase{{OccurredAt: t0, Merchant: "Northwind", AmountMinor: 100, Currency: "USD"}}, t0); err != nil {
					errs <- fmt.Errorf("%s: PutPurchases %d: %w", who, i, err)
					return
				}
			}
			if i == each/2 {
				// With the other writer busy the log file may not be emptied in time; that is reported, not fatal.
				if _, err := d.Forget(ctx, ForgetFilter{Sender: "nobody@example.org"}); err != nil && !errors.Is(err, ErrLogNotCleared) {
					errs <- fmt.Errorf("%s: Forget: %w", who, err)
					return
				}
				if err := d.RebuildSenderStats(ctx); err != nil {
					errs <- fmt.Errorf("%s: RebuildSenderStats: %w", who, err)
					return
				}
			}
		}
	}
	wg.Add(2)
	go write(f.DB, "watch")
	go write(second, "sync")
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if n := one[int](t, f.DB, `SELECT count(*) FROM message`); n != 2*each {
		t.Errorf("index holds %d messages, want %d", n, 2*each)
	}
	if n := one[int](t, f.DB, `SELECT count(*) FROM message_fts`); n != 2*each {
		t.Errorf("search index holds %d rows, want %d", n, 2*each)
	}
}
