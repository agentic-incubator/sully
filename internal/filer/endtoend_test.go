package filer_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/fake"
	"github.com/agentic-incubator/sully/internal/bridge/thunderbird"
	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/filer"
	"github.com/agentic-incubator/sully/internal/store"
	"github.com/agentic-incubator/sully/internal/store/storetest"
	"github.com/agentic-incubator/sully/internal/syncer"
)

// The pieces together, as `sully watch` runs them: a made-up mail client, sync into a real index, and
// the filer working from that index. Every name and address is made up.
func TestSyncThenFileEndToEnd(t *testing.T) {
	ctx := context.Background()
	const me = "dana@example.com"
	start := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	now := start
	client := fake.New(bridge.ClientAppleMail)
	client.AddAccount("g", bridge.ProviderGmail, me)
	db := storetest.OpenTemp(t)
	db.SetClock(func() time.Time { return now })

	deliver := func(id, from, to string, received time.Time, seen bool) {
		t.Helper()
		client.Deliver("g", "INBOX", bridge.Message{
			MessageID: id, Date: received, Received: received, Subject: "About " + id, Seen: seen,
			From: bridge.Address{Email: from}, To: []bridge.Address{{Email: to}},
		}, "Body text that never reaches the index.")
	}
	sync := func() syncer.Result {
		t.Helper()
		if _, err := syncer.Discover(ctx, client, db); err != nil {
			t.Fatal(err)
		}
		res, err := syncer.Run(ctx, client, db, syncer.Options{Refresh: []string{bridge.RoleInbox, bridge.RoleSent}, Now: func() time.Time { return now }})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}

	// Before sully: two old messages sit in the Inbox. The first sync records them and the moment.
	deliver("old1@example.net", "sam@northwind.example", me, start.Add(-90*24*time.Hour), true)
	deliver("old2@example.net", "billing@acme.example", me, start.Add(-2*time.Hour), true)
	sync()
	if err := db.SetMeta(ctx, store.MetaFilingSince, start.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	recorded, err := db.Meta(ctx, store.MetaFilingSince)
	if err != nil {
		t.Fatal(err)
	}
	since, err := time.Parse(time.RFC3339, recorded)
	if err != nil {
		t.Fatalf("the start time on record is %q: %v", recorded, err)
	}

	cfg := config.Default().File
	cfg.KeepUnread = true
	cfg.Rules = []config.Rule{{To: config.Patterns{"list@example.org"}, Action: config.ActionKeep}}
	f := &filer.Filer{Client: client, Store: db, Config: cfg, Zone: time.UTC, Now: func() time.Time { return now }, Since: since}
	run := func(o filer.Options) filer.Report {
		t.Helper()
		rep, err := f.Run(ctx, o)
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		return rep
	}
	expect := func(when string, want map[string]string) {
		t.Helper()
		for id, folder := range want {
			if got := client.Where(id); got != folder {
				t.Errorf("%s: %s is in %q, want %q", when, id, got, folder)
			}
		}
	}

	// New mail arrives: one read, one unread, one to a mailing list, one the person will drag away.
	now = start.Add(10 * time.Minute)
	deliver("read@example.net", "sam@northwind.example", me, now, true)
	deliver("unread@example.net", "sam@northwind.example", me, now, false)
	deliver("list@example.net", "member@example.net", "list@example.org", now, true)
	deliver("dragged@example.net", "billing@acme.example", me, now, true)
	sync()
	client.MoveByHand("dragged@example.net", "Receipts")

	now = start.Add(15 * time.Minute)
	sync()
	rep := run(filer.Options{})
	if rep.Moved != 1 || rep.Failed != 0 || rep.Plan.Backlog != 2 || rep.Plan.KeptCount != 1 || rep.Plan.Unread != 1 {
		t.Errorf("first filing run = %+v", rep)
	}
	expect("first run", map[string]string{
		"read@example.net":    "2026/12",
		"unread@example.net":  "INBOX",    // keep_unread: not read yet
		"list@example.net":    "INBOX",    // the rule on recipients keeps it
		"old1@example.net":    "INBOX",    // backlog: only a backfill files it
		"old2@example.net":    "INBOX",    // backlog
		"dragged@example.net": "Receipts", // the person filed it themselves; sully leaves it there
	})

	// The person reads the unread message. The next sync notices, and it is filed.
	client.MarkRead("unread@example.net")
	now = start.Add(20 * time.Minute)
	sync()
	if rep := run(filer.Options{}); rep.Moved != 1 || rep.Plan.Unread != 0 {
		t.Errorf("after reading: %+v", rep)
	}
	expect("after reading", map[string]string{"unread@example.net": "2026/12"})

	// The person moves everything back. It stays put, look after look, and the Inbox is still the Inbox.
	now = start.Add(30 * time.Minute)
	if back, err := f.Unfile(ctx, filer.UnfileOptions{All: true}); err != nil || back.Moved != 2 {
		t.Fatalf("unfile: %+v, %v", back, err)
	}
	for range 3 {
		now = now.Add(time.Minute)
		sync()
		if rep := run(filer.Options{}); rep.Moved != 0 || rep.Plan.MovedBack != 2 || rep.Plan.Due != 0 {
			t.Errorf("after moving mail back: %+v", rep)
		}
	}
	expect("after moving mail back", map[string]string{"read@example.net": "INBOX", "unread@example.net": "INBOX"})
	accounts, err := db.Accounts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if inbox, err := db.FolderByPath(ctx, accounts[0].ID, "INBOX"); err != nil || inbox.Role != bridge.RoleInbox {
		t.Errorf("the index has INBOX as %+v, %v", inbox, err)
	}

	// Asked to, sully files that mail again. Then the backfill files what was there before sully.
	if rep := run(filer.Options{Refile: true}); rep.Moved != 2 {
		t.Errorf("refile: %+v", rep)
	}
	sync()
	if rep := run(filer.Options{Backfill: true}); rep.Moved != 2 || rep.Plan.Backlog != 0 || rep.Plan.KeptCount != 1 {
		t.Errorf("backfill: %+v", rep)
	}
	expect("at the end", map[string]string{
		"read@example.net": "2026/12", "unread@example.net": "2026/12",
		"old1@example.net": "2026/09", "old2@example.net": "2026/12",
		"list@example.net": "INBOX", "dragged@example.net": "Receipts",
	})
	// From first to last the mail client was only ever asked to make a folder or move a message.
	for _, call := range client.Calls {
		if !strings.HasPrefix(call, "ensure ") && !strings.HasPrefix(call, "move ") {
			t.Errorf("the mail client was asked for something else: %q", call)
		}
	}
	if sync(); client.Where("dragged@example.net") != "Receipts" {
		t.Error("a later sync and nothing else moved the dragged message")
	}
}

// A move the mail app answers with "copied, not moved", against a real index. The message is asked for
// once. The index keeps it in the Inbox, the filing log has the reason, and neither later looks at the
// mailbox nor a restarted sully (a new Filer over the same index) ask for it again.
func TestCopiedNotMovedEndToEnd(t *testing.T) {
	ctx := context.Background()
	const me = "dana@example.com"
	const copied, fine = "copied@example.net", "fine@example.net"
	now := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	client := fake.New(bridge.ClientThunderbird)
	client.AddAccount("g", bridge.ProviderGmail, me)
	db := storetest.OpenTemp(t)
	db.SetClock(func() time.Time { return now })
	for _, id := range []string{copied, fine} {
		client.Deliver("g", "INBOX", bridge.Message{
			MessageID: id, Date: now, Received: now, Subject: "About " + id, Seen: true,
			From: bridge.Address{Email: "sam@northwind.example"}, To: []bridge.Address{{Email: me}},
		}, "Body text that never reaches the index.")
	}
	// The Thunderbird bridge's own error, worded as that bridge words it. The filer knows nothing of
	// that package: it goes by the bridge.ErrCopiedNotMoved this error also is.
	client.FailMove[copied] = fmt.Errorf("%w: the server kept the original", thunderbird.ErrCopiedNotMoved)
	sync := func() {
		t.Helper()
		if _, err := syncer.Discover(ctx, client, db); err != nil {
			t.Fatal(err)
		}
		if _, err := syncer.Run(ctx, client, db, syncer.Options{Refresh: []string{bridge.RoleInbox, bridge.RoleSent}, Now: func() time.Time { return now }}); err != nil {
			t.Fatal(err)
		}
	}
	restarted := func() *filer.Filer {
		return &filer.Filer{Client: client, Store: db, Config: config.Default().File, Zone: time.UTC, Now: func() time.Time { return now }}
	}
	asked := func() int {
		n := 0
		for _, call := range client.Calls {
			if call == "move g "+copied+" -> 2026/12" {
				n++
			}
		}
		return n
	}

	sync()
	now = now.Add(10 * time.Minute)
	rep, err := restarted().Run(ctx, filer.Options{})
	if err != nil || rep.Moved != 1 || rep.Failed != 1 || len(rep.Failures) != 1 {
		t.Fatalf("first run: %+v, %v", rep, err)
	}
	reason := rep.Failures[0].Reason
	if !strings.Contains(reason, "will not ask again") || !strings.Contains(reason, "it is now in both folders") {
		t.Errorf("reason = %q", reason)
	}
	if client.Where(fine) != "2026/12" || asked() != 1 {
		t.Errorf("the other message is in %q; the copied one was asked for %d times", client.Where(fine), asked())
	}

	for range 3 {
		now = now.Add(time.Hour)
		sync()
		f := restarted()
		plan, err := f.Plan(ctx, filer.Options{})
		if err != nil || plan.CantMove != 1 || plan.Due != 0 || plan.Retrying != 0 {
			t.Errorf("plan after a restart: %+v, %v", plan, err)
		}
		if rep, err := f.Run(ctx, filer.Options{Backfill: true, Refile: true}); err != nil || rep.Moved != 0 || rep.Failed != 0 {
			t.Errorf("run after a restart: %+v, %v", rep, err)
		}
	}
	if asked() != 1 {
		t.Errorf("the mail app was asked %d times to move the message, want once", asked())
	}

	// The index never said the message left the Inbox, and the log holds the one try and its reason.
	accounts, err := db.Accounts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cands, err := db.Candidates(ctx, accounts[0].ID, []string{bridge.RoleInbox}, 0)
	if err != nil || len(cands) != 1 || cands[0].MessageHdr != copied || cands[0].FolderPath != "INBOX" {
		t.Errorf("mail the index still has in the Inbox: %+v, %v", cands, err)
	}
	log, err := db.FilingLog(ctx, store.FilingFilter{})
	if err != nil {
		t.Fatal(err)
	}
	tries := 0
	for _, e := range log {
		if e.MessageHdr == copied {
			tries++
			if !e.ConfirmedAt.IsZero() || e.Error != reason {
				t.Errorf("log entry = %+v, want an unconfirmed row with the reason", e)
			}
		}
	}
	if tries != 1 {
		t.Errorf("the filing log has %d entries for the message, want 1", tries)
	}
}
