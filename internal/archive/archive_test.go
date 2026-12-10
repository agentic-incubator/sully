package archive_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/archive"
	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/fake"
	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/filer"
	"github.com/agentic-incubator/sully/internal/store"
	"github.com/agentic-incubator/sully/internal/store/storetest"
	"github.com/agentic-incubator/sully/internal/syncer"
)

// Everything here is made up: one invented person with a Gmail and an Outlook account.
const (
	gmailRef   = "g"
	outlookRef = "o"
	me         = "dana@example.com"
	meWork     = "dana@contoso.example"
)

type world struct {
	t      *testing.T
	ctx    context.Context
	client *fake.Client
	db     *store.DB
	now    time.Time
	locks  int
}

// newWorld delivers n Gmail messages and two Outlook ones after sully started, files them the way
// a real Mac does (Gmail only labelled), and returns the world ready for the archive pass.
func newWorld(t *testing.T, n int) *world {
	t.Helper()
	w := &world{t: t, ctx: context.Background(), now: time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)}
	w.client = fake.New(bridge.ClientAppleMail)
	w.client.AddAccount(gmailRef, bridge.ProviderGmail, me)
	w.client.AddAccount(outlookRef, bridge.ProviderOutlook, meWork)
	w.client.Habits = map[string]string{gmailRef: fake.HabitKeepsSource}
	w.db = storetest.OpenTemp(t)
	w.db.SetClock(func() time.Time { return w.now })
	w.sync()
	if err := w.db.SetMeta(w.ctx, store.MetaFilingSince, w.now.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= n; i++ {
		w.deliver(gmailRef, fmt.Sprintf("g%d@mail.example.com", i))
	}
	w.deliver(outlookRef, "o1@contoso.example")
	w.deliver(outlookRef, "o2@contoso.example")
	w.now = w.now.Add(time.Hour)
	w.sync()
	w.now = w.now.Add(time.Hour) // past the filing delay
	f := &filer.Filer{Client: w.client, Store: w.db, Config: config.Default().File, Zone: time.UTC, Now: func() time.Time { return w.now }, Since: w.now.Add(-3 * time.Hour)}
	rep, err := f.Run(w.ctx, filer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Moved != 2 || rep.Failed != n {
		t.Fatalf("filing: %+v (want the 2 Outlook moved, the %d Gmail only labelled)", rep, n)
	}
	w.now = w.now.Add(time.Hour)
	return w
}

func (w *world) deliver(account, id string) {
	w.client.Deliver(account, "INBOX", bridge.Message{
		MessageID: id, Date: w.now.Add(time.Minute), Received: w.now.Add(time.Minute), Subject: "About " + id, Seen: true,
		From: bridge.Address{Email: "sam@northwind.example"}, To: []bridge.Address{{Email: me}},
	}, "Body text that never reaches the index.")
}

func (w *world) sync() {
	w.t.Helper()
	if _, err := syncer.Discover(w.ctx, w.client, w.db); err != nil {
		w.t.Fatal(err)
	}
	if _, err := syncer.Run(w.ctx, w.client, w.db, syncer.Options{Refresh: []string{bridge.RoleInbox, bridge.RoleSent}, Now: func() time.Time { return w.now }}); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) pass() *archive.Pass {
	return &archive.Pass{
		Store: w.db,
		For:   func(context.Context, store.Account) (bridge.Archiver, error) { return w.client, nil },
		Lock: func(context.Context) (func(), error) {
			w.locks++
			return func() {}, nil
		},
		Now: func() time.Time { return w.now },
	}
}

func (w *world) run(o archive.Options) (archive.Report, error) {
	return w.pass().Run(w.ctx, o)
}

func (w *world) archiveCalls() []string {
	var out []string
	for _, c := range w.client.Calls {
		if strings.HasPrefix(c, "archive ") {
			out = append(out, c)
		}
	}
	return out
}

func TestDryRunListsAndChangesNothing(t *testing.T) {
	w := newWorld(t, 3)
	rep, err := w.run(archive.Options{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Waiting != 3 || len(rep.Items) != 3 || rep.Archived != 0 || len(rep.Accounts) != 1 || rep.Accounts[0].Email != me {
		t.Fatalf("dry run: %+v", rep)
	}
	for _, it := range rep.Items {
		if it.Outcome != archive.WouldArchive || it.Folder != "2026/12" {
			t.Errorf("item %+v", it)
		}
	}
	if w.client.ArchiveCalls != 0 || w.locks != 0 {
		t.Errorf("a dry run asked the mail app %d times", w.client.ArchiveCalls)
	}
	if got := w.client.Where("g1@mail.example.com"); got != "INBOX" {
		t.Errorf("g1 is in %q", got)
	}
	// A dry run with a limit shows the cap and how many are left.
	rep, _ = w.run(archive.Options{DryRun: true, Limit: 2})
	if len(rep.Items) != 2 || rep.Remaining != 1 {
		t.Errorf("dry run, limit 2: %+v", rep)
	}
}

func TestArchivesGmailOnlyOneAtATime(t *testing.T) {
	w := newWorld(t, 3)
	rep, err := w.run(archive.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Archived != 3 || rep.Skipped != 0 || rep.Stopped || rep.Remaining != 0 {
		t.Fatalf("report: %+v", rep)
	}
	if calls := w.archiveCalls(); len(calls) != 3 || w.locks != 3 {
		t.Errorf("archive calls %v, locks %d: want one per message, each under the lock", calls, w.locks)
	}
	for _, c := range w.client.Calls {
		if strings.Contains(c, outlookRef+" ") && strings.HasPrefix(c, "archive") {
			t.Errorf("an Outlook message was archived: %s", c)
		}
	}
	for i := 1; i <= 3; i++ {
		if got := w.client.Where(fmt.Sprintf("g%d@mail.example.com", i)); got != "2026/12" {
			t.Errorf("g%d is in %q", i, got)
		}
	}
	// Recorded as sully's own move: filed, in the month folder in the index too.
	log, _ := w.db.FilingLog(w.ctx, store.FilingFilter{OnlyActive: true})
	if len(log) != 5 {
		t.Errorf("%d filings in force, want 5 (3 Gmail now archived, 2 Outlook)", len(log))
	}
	// A sync afterwards does not take them for mail the person moved, and they are not filed again.
	w.now = w.now.Add(time.Hour)
	w.sync()
	f := &filer.Filer{Client: w.client, Store: w.db, Config: config.Default().File, Zone: time.UTC, Now: func() time.Time { return w.now }, Since: w.now.Add(-3 * time.Hour)}
	frep, err := f.Run(w.ctx, filer.Options{})
	if err != nil || frep.Plan.Due != 0 || frep.Plan.MovedBack != 0 {
		t.Errorf("filing after the archive pass: %+v %v", frep.Plan, err)
	}
	// Nothing is left, so a second pass asks for nothing.
	rep, err = w.run(archive.Options{})
	if err != nil || rep.Waiting != 0 || w.client.ArchiveCalls != 3 {
		t.Errorf("second pass: %+v %v, %d calls", rep, err, w.client.ArchiveCalls)
	}
}

func TestLimitAndAccount(t *testing.T) {
	w := newWorld(t, 3)
	rep, err := w.run(archive.Options{Limit: 2})
	if err != nil || rep.Archived != 2 || rep.Remaining != 1 {
		t.Fatalf("limit 2: %+v %v", rep, err)
	}
	accounts, _ := w.db.Accounts(w.ctx)
	var outlookID int64
	for _, a := range accounts {
		if a.ClientRef == outlookRef {
			outlookID = a.ID
		}
	}
	rep, err = w.run(archive.Options{AccountIDs: []int64{outlookID}})
	if err != nil || rep.Waiting != 0 || len(rep.Accounts) != 0 {
		t.Errorf("an Outlook account has nothing to archive: %+v %v", rep, err)
	}
}

func TestMailMovedByHandIsSkippedQuietly(t *testing.T) {
	w := newWorld(t, 2)
	w.client.MoveByHand("g1@mail.example.com", "2026/12") // the person archived it themselves
	rep, err := w.run(archive.Options{})
	if err != nil || rep.Waiting != 1 || rep.Archived != 1 || w.client.ArchiveCalls != 1 {
		t.Errorf("%+v %v, %d calls", rep, err, w.client.ArchiveCalls)
	}
}

func TestVerifyFailureStopsTheRun(t *testing.T) {
	w := newWorld(t, 3)
	w.client.ArchiveFail = map[string]error{
		"g2@mail.example.com": fmt.Errorf("%w: another message left an Inbox at the same moment", bridge.ErrUnexpected),
	}
	rep, err := w.run(archive.Options{})
	if !errors.Is(err, bridge.ErrUnexpected) {
		t.Fatalf("err = %v", err)
	}
	if rep.Archived != 1 || !rep.Stopped || rep.Remaining != 2 || rep.NeedsPermission {
		t.Errorf("report: %+v", rep)
	}
	if calls := w.archiveCalls(); len(calls) != 2 {
		t.Errorf("after the surprise sully went on: %v", calls)
	}
	last := rep.Items[len(rep.Items)-1]
	if last.Outcome != archive.Failed || !strings.Contains(last.Reason, "another message") {
		t.Errorf("last item: %+v", last)
	}
	if got := w.client.Where("g3@mail.example.com"); got != "INBOX" {
		t.Errorf("g3 was touched: %q", got)
	}
}

func TestPermissionErrorStopsTheRun(t *testing.T) {
	w := newWorld(t, 2)
	perm := fmt.Errorf("%w: macOS has not allowed sully to use the menus of other apps", bridge.ErrPermission)
	w.client.ArchiveFail = map[string]error{"g1@mail.example.com": perm}
	rep, err := w.run(archive.Options{})
	if !errors.Is(err, bridge.ErrPermission) || !rep.NeedsPermission || !rep.Stopped || rep.Archived != 0 || rep.Remaining != 2 {
		t.Fatalf("%+v %v", rep, err)
	}
	if w.client.ArchiveCalls != 1 {
		t.Errorf("asked %d times after a permission error", w.client.ArchiveCalls)
	}
}

func TestRefusedMessageIsLeftAloneAndTheRunGoesOn(t *testing.T) {
	w := newWorld(t, 2)
	w.client.ArchiveFail = map[string]error{"g1@mail.example.com": fmt.Errorf("%w: two copies", bridge.ErrRefused)}
	rep, err := w.run(archive.Options{})
	if err != nil || rep.Skipped != 1 || rep.Archived != 1 {
		t.Errorf("%+v %v", rep, err)
	}
}

func TestMailClosedStops(t *testing.T) {
	w := newWorld(t, 1)
	rep, err := w.pass().Run(w.ctx, archive.Options{DryRun: true})
	if err != nil || rep.Waiting != 1 {
		t.Fatal(rep, err)
	}
	w.client.Down = true
	_, err = w.run(archive.Options{})
	if !errors.Is(err, bridge.ErrClientNotRunning) {
		t.Errorf("Mail closed: %v", err)
	}
}

func TestThunderbirdNeedsNoPass(t *testing.T) {
	w := newWorld(t, 2)
	p := w.pass()
	p.For = func(context.Context, store.Account) (bridge.Archiver, error) {
		return nil, fmt.Errorf("%w: Thunderbird moves Gmail mail out of the Inbox itself", bridge.ErrUnsupported)
	}
	rep, err := p.Run(w.ctx, archive.Options{})
	if err != nil || rep.Waiting != 0 || len(rep.NotNeeded) != 1 || rep.NotNeeded[0] != me {
		t.Errorf("%+v %v", rep, err)
	}
}

func TestStoppedBetweenMessages(t *testing.T) {
	w := newWorld(t, 2)
	ctx, cancel := context.WithCancel(w.ctx)
	p := w.pass()
	p.Progress = func(archive.Item) { cancel() }
	rep, err := p.Run(ctx, archive.Options{})
	if !errors.Is(err, context.Canceled) || rep.Archived != 1 || !rep.Paused || rep.Remaining != 1 {
		t.Errorf("%+v %v", rep, err)
	}
}

func TestALookThatFailsIsNotNothingToDo(t *testing.T) {
	w := newWorld(t, 2)
	w.client.Down = true
	rep, err := w.run(archive.Options{DryRun: true})
	if !errors.Is(err, bridge.ErrClientNotRunning) || !rep.Stopped || !rep.ClientDown || rep.Reason == "" {
		t.Errorf("%+v %v", rep, err)
	}
	if w.client.ArchiveCalls != 0 {
		t.Errorf("asked %d times", w.client.ArchiveCalls)
	}
}

type batchFakeArchiver struct {
	bridge.Archiver
	batchCalls  int
	singleCalls int
	lag         time.Duration
	fallbackAt  map[string]bool
}

func (b *batchFakeArchiver) Archive(ctx context.Context, ref bridge.MessageRef, label string) error {
	b.singleCalls++
	return b.Archiver.Archive(ctx, ref, label)
}

func (b *batchFakeArchiver) ArchiveBatch(ctx context.Context, items []bridge.InboxCheck) (bridge.BatchArchiveResult, error) {
	b.batchCalls++
	res := bridge.BatchArchiveResult{ItemErrs: make([]error, len(items)), Lag: b.lag}
	for i, it := range items {
		if b.fallbackAt[it.Ref.MessageID] {
			res.ItemErrs[i] = bridge.ErrBatchFallback
			continue
		}
		if err := b.Archiver.Archive(ctx, it.Ref, it.Label); err != nil {
			res.ItemErrs[i] = err
		}
	}
	return res, nil
}

func TestPassUsesBatchArchiverWithFallbackAndPacing(t *testing.T) {
	w := newWorld(t, 30)
	ba := &batchFakeArchiver{
		Archiver:   w.client,
		lag:        5 * time.Second,
		fallbackAt: map[string]bool{"g2@mail.example.com": true},
	}
	var slept []time.Duration
	p := w.pass()
	p.For = func(context.Context, store.Account) (bridge.Archiver, error) { return ba, nil }
	p.Sleep = func(_ context.Context, d time.Duration) error { slept = append(slept, d); return nil }
	rep, err := p.Run(w.ctx, archive.Options{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if rep.Archived != 30 || rep.Skipped != 0 || rep.Remaining != 0 {
		t.Fatalf("report = %+v, want 30 archived", rep)
	}
	// Initial batch size is 25, leaving 5 for batch 2; 1 item fell back to single-message mode.
	if ba.batchCalls != 2 || ba.singleCalls != 1 {
		t.Errorf("batchCalls=%d singleCalls=%d, want 2 batches and 1 fallback single", ba.batchCalls, ba.singleCalls)
	}
	// Slow lag (5s > 4s) between batch 1 and batch 2 triggers one 5s cooldown pause.
	if len(slept) != 1 || slept[0] != 5*time.Second {
		t.Errorf("slept = %v, want [5s]", slept)
	}
}
