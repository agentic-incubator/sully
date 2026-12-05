package filer

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/config"
)

func day(year int, month time.Month, d int) time.Time {
	return time.Date(year, month, d, 10, 0, 0, 0, time.UTC)
}

func mustRun(t *testing.T, f *Filer, o Options) Report {
	t.Helper()
	rep, err := f.Run(bg(), o)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return rep
}

func TestRunFilesIntoTheLocalMonth(t *testing.T) {
	// 23:30 UTC on 31 December is already January in Tokyo: the mail goes where the person saw it arrive.
	arrived := time.Date(2026, 12, 31, 23, 30, 0, 0, time.UTC)
	for zone, want := range map[*time.Location]string{
		time.UTC:                                "2026/12",
		time.FixedZone("UTC+9", 9*3600):         "2027/01",
		time.FixedZone("UTC-8", -8*3600):        "2026/12",
		time.FixedZone("UTC+5:30", 5*3600+1800): "2027/01",
	} {
		w := newWorld(t)
		w.now = arrived.Add(time.Hour)
		id := w.add(gmailRef, "INBOX", mailSpec{received: arrived})
		f := w.filer(nil)
		f.Zone = zone
		mustRun(t, f, Options{})
		if got := w.where(id); got != want {
			t.Errorf("in %s the mail went to %q, want %q", zone, got, want)
		}
	}
}

func TestRunFilesGmailAndOutlook(t *testing.T) {
	w := newWorld(t)
	g1 := w.add(gmailRef, "INBOX", mailSpec{from: "dana.reyes@example.net", subject: "Venue deposit", received: day(2026, 12, 4)})
	g2 := w.add(gmailRef, "INBOX", mailSpec{from: "billing@acme.example", subject: "Invoice 2291", received: day(2026, 11, 28)})
	g3 := w.add(gmailRef, "INBOX", mailSpec{from: "news@northwind.example", subject: "Offers", received: day(2025, 3, 9)})
	o1 := w.add(outlookRef, "INBOX", mailSpec{from: "team@contoso.example", subject: "Itinerary", received: day(2026, 12, 1)})
	o2 := w.add(outlookRef, "INBOX", mailSpec{from: "hr@fabrikam.example", subject: "Welcome", received: w.now.Add(-20 * time.Second), firstSeen: w.now.Add(-10 * time.Second)})

	f := w.filer(nil)
	var events []Event
	f.Progress = func(e Event) { events = append(events, e) }

	plan := mustPlan(t, f, Options{})
	if len(w.client.Calls) != 0 || len(w.store.writes) != 0 {
		t.Fatalf("a plan must not ask the client for anything or write to the index: %v %v", w.client.Calls, w.store.writes)
	}
	rep := mustRun(t, f, Options{})
	if !reflect.DeepEqual(rep.Plan, plan) {
		t.Errorf("the run's plan differs from the dry run:\n%+v\n%+v", rep.Plan, plan)
	}
	if rep.Moved != 4 || rep.Failed != 0 || rep.Remaining != 0 || rep.Paused || rep.ClientDown {
		t.Errorf("report = %+v", rep)
	}
	if plan.Due != 4 || plan.NotDue != 1 {
		t.Errorf("plan: due %d, not due %d", plan.Due, plan.NotDue)
	}
	wantGmail := []FolderCount{{Folder: "2025/03", Inbox: 1}, {Folder: "2026/11", Inbox: 1}, {Folder: "2026/12", Inbox: 1}}
	if !reflect.DeepEqual(plan.Accounts[0].Folders, wantGmail) || plan.Accounts[0].Email != "dana@example.com" {
		t.Errorf("gmail plan = %+v", plan.Accounts[0])
	}
	if got := plan.Accounts[1]; got.Due != 1 || got.NotDue != 1 || got.Provider != bridge.ProviderOutlook {
		t.Errorf("outlook plan = %+v", got)
	}

	for id, want := range map[int64]string{g1: "2026/12", g2: "2026/11", g3: "2025/03", o1: "2026/12", o2: "INBOX"} {
		if got := w.where(id); got != want {
			t.Errorf("message %d is in %q, want %q", id, got, want)
		}
	}
	// Nested folders: each level exists in the client, in both accounts.
	for _, ref := range []string{gmailRef, outlookRef} {
		paths := strings.Join(w.client.FolderPaths(ref), " ")
		for _, want := range []string{"2026", "2026/12"} {
			if !strings.Contains(" "+paths+" ", " "+want+" ") {
				t.Errorf("%s should have the folder %s, has %s", ref, want, paths)
			}
		}
	}
	// The index knows the month folders as such, and where each message is now.
	gmail := w.store.account(gmailRef)
	folder, err := w.store.FolderByPath(bg(), gmail.ID, "2026/12")
	if err != nil || folder.Role != bridge.RoleYearMonth || folder.ClientRef == "" {
		t.Errorf("index folder 2026/12 = %+v, %v", folder, err)
	}
	if m := w.store.msg(g1); m.FolderPath != "2026/12" || m.FolderRole != bridge.RoleYearMonth || m.ClientRef == "" {
		t.Errorf("index message = %+v", m)
	}
	// Every move is in the log, requested and confirmed, from the Inbox to its month.
	for _, id := range []int64{g1, g2, g3, o1} {
		entries := w.store.entriesFor(id)
		if len(entries) != 1 {
			t.Fatalf("message %d has %d log entries, want 1", id, len(entries))
		}
		e := entries[0]
		if e.FromFolder != "INBOX" || e.ToFolder != w.where(id) || e.ConfirmedAt.IsZero() || e.Error != "" || !e.UndoneAt.IsZero() {
			t.Errorf("log entry = %+v", e)
		}
	}
	if len(w.store.entriesFor(o2)) != 0 {
		t.Error("mail that is not due must not be logged")
	}
	// One folder is ensured once, however many messages go into it.
	ensures := 0
	for _, call := range w.client.Calls {
		if strings.HasPrefix(call, "ensure ") {
			ensures++
		}
	}
	if ensures != 4 {
		t.Errorf("%d ensure requests, want 4 (three Gmail months, one Outlook month): %v", ensures, w.client.Calls)
	}
	if len(events) != 4 || events[3].Moved != 4 || events[3].Total != 4 || events[0].Folder != "2025/03" {
		t.Errorf("progress = %+v", events)
	}
	wantMoves := []MoveCount{
		{AccountID: 1, Email: "dana@example.com", From: "INBOX", To: "2025/03", Count: 1},
		{AccountID: 1, Email: "dana@example.com", From: "INBOX", To: "2026/11", Count: 1},
		{AccountID: 1, Email: "dana@example.com", From: "INBOX", To: "2026/12", Count: 1},
		{AccountID: 2, Email: "dana@example.org", From: "INBOX", To: "2026/12", Count: 1},
	}
	if !reflect.DeepEqual(rep.Moves, wantMoves) {
		t.Errorf("moves = %+v", rep.Moves)
	}

	// Running again does nothing: done work is not redone.
	before := len(w.client.Calls)
	again := mustRun(t, f, Options{})
	if again.Moved != 0 || len(w.client.Calls) != before {
		t.Errorf("a second run moved %d and made %d more requests", again.Moved, len(w.client.Calls)-before)
	}
	// A minute later the last message is due.
	w.now = w.now.Add(time.Minute)
	later := mustRun(t, f, Options{})
	if later.Moved != 1 || w.where(o2) != "2026/12" {
		t.Errorf("after the delay: moved %d, message in %q", later.Moved, w.where(o2))
	}
}

func TestTemplateVariantsEndToEnd(t *testing.T) {
	cases := []struct{ pattern, want string }{
		{"{yyyy}/{mm}", "2026/12"},
		{"{yyyy}/{mm} {Mon}", "2026/12 Dec"},
		{"{yyyy}/{Month}", "2026/December"},
		{"Filed/{yyyy}/{mm}", "Filed/2026/12"},
	}
	for _, tc := range cases {
		w := newWorld(t)
		id := w.add(outlookRef, "INBOX", mailSpec{received: day(2026, 12, 2)})
		mustRun(t, w.filer(func(c *config.File) { c.Folders = tc.pattern }), Options{})
		if got := w.where(id); got != tc.want {
			t.Errorf("with %q the mail went to %q, want %q", tc.pattern, got, tc.want)
		}
	}
}

func TestSentFollowsItsThread(t *testing.T) {
	t.Run("beside mail already filed", func(t *testing.T) {
		w := newWorld(t)
		question := w.add(gmailRef, "INBOX", mailSpec{id: "q1@example.net", received: day(2026, 11, 29), thread: 7})
		mustRun(t, w.filer(nil), Options{})
		if w.where(question) != "2026/11" {
			t.Fatalf("question is in %q", w.where(question))
		}
		reply := w.add(gmailRef, gmailSent, mailSpec{from: "dana@example.com", received: day(2026, 12, 2), inReplyTo: "q1@example.net", thread: 7})
		rep := mustRun(t, w.filer(nil), Options{})
		if got := w.where(reply); got != "2026/11" {
			t.Errorf("the reply went to %q, want 2026/11 beside the mail it answers", got)
		}
		if got := rep.Plan.Accounts[0].Folders; !reflect.DeepEqual(got, []FolderCount{{Folder: "2026/11", Sent: 1}}) {
			t.Errorf("plan folders = %+v", got)
		}
		if e := w.store.entriesFor(reply); len(e) != 1 || e[0].FromFolder != gmailSent || e[0].ToFolder != "2026/11" {
			t.Errorf("log = %+v", e)
		}
	})
	t.Run("beside mail filed in the same run", func(t *testing.T) {
		// A backfill: nothing of the thread is filed yet, so the index has no folder for it.
		w := newWorld(t)
		w.add(outlookRef, "INBOX", mailSpec{id: "q2@example.net", received: day(2026, 10, 30), thread: 9})
		byHeader := w.add(outlookRef, "Sent", mailSpec{from: "dana@example.org", received: day(2026, 11, 2), inReplyTo: "q2@example.net"})
		byThread := w.add(outlookRef, "Sent", mailSpec{from: "dana@example.org", received: day(2026, 11, 3), thread: 9})
		mustRun(t, w.filer(nil), Options{Backfill: true})
		if got := w.where(byHeader); got != "2026/10" {
			t.Errorf("reply matched by In-Reply-To went to %q, want 2026/10", got)
		}
		if got := w.where(byThread); got != "2026/10" {
			t.Errorf("reply matched by thread went to %q, want 2026/10", got)
		}
	})
	t.Run("a long thread: the reply goes with the mail just before it", func(t *testing.T) {
		w := newWorld(t)
		w.add(gmailRef, "INBOX", mailSpec{received: day(2026, 1, 10), thread: 4})
		w.add(gmailRef, "INBOX", mailSpec{received: day(2026, 3, 20), thread: 4})
		w.add(gmailRef, "INBOX", mailSpec{received: day(2026, 6, 1), thread: 4})
		reply := w.add(gmailRef, gmailSent, mailSpec{from: "dana@example.com", received: day(2026, 4, 2), thread: 4})
		mustRun(t, w.filer(nil), Options{Backfill: true})
		if got := w.where(reply); got != "2026/03" {
			t.Errorf("the reply went to %q, want 2026/03", got)
		}
	})
	t.Run("mail that answers nothing goes to its own month", func(t *testing.T) {
		w := newWorld(t)
		fresh := w.add(outlookRef, "Sent", mailSpec{from: "dana@example.org", received: day(2026, 11, 3), thread: 11})
		answer := w.add(outlookRef, "INBOX", mailSpec{received: day(2026, 12, 4), thread: 11}) // an answer that came later
		mustRun(t, w.filer(nil), Options{})
		if got := w.where(fresh); got != "2026/11" {
			t.Errorf("went to %q, want 2026/11", got)
		}
		if got := w.where(answer); got != "2026/12" {
			t.Errorf("the answer went to %q, want 2026/12", got)
		}
	})
	t.Run("the mail it answers is kept in the Inbox", func(t *testing.T) {
		w := newWorld(t)
		kept := w.add(gmailRef, "INBOX", mailSpec{id: "q3@example.net", from: "boss@example.com", received: day(2026, 11, 30), thread: 5})
		reply := w.add(gmailRef, gmailSent, mailSpec{from: "dana@example.com", received: day(2026, 12, 1), inReplyTo: "q3@example.net", thread: 5})
		mustRun(t, w.filer(func(c *config.File) {
			c.Rules = []config.Rule{{From: config.Patterns{"boss@example.com"}, Action: config.ActionKeep}}
		}), Options{})
		if w.where(kept) != "INBOX" {
			t.Errorf("kept mail moved to %q", w.where(kept))
		}
		if got := w.where(reply); got != "2026/12" {
			t.Errorf("the reply went to %q, want its own month 2026/12", got)
		}
	})
	t.Run("sent = false leaves Sent alone", func(t *testing.T) {
		w := newWorld(t)
		inbox := w.add(gmailRef, "INBOX", mailSpec{received: day(2026, 12, 1)})
		sent := w.add(gmailRef, gmailSent, mailSpec{from: "dana@example.com", received: day(2026, 12, 1)})
		rep := mustRun(t, w.filer(func(c *config.File) { c.Sent = false }), Options{})
		if rep.Moved != 1 || w.where(inbox) != "2026/12" || w.where(sent) != gmailSent {
			t.Errorf("moved %d; inbox mail in %q, sent mail in %q", rep.Moved, w.where(inbox), w.where(sent))
		}
	})
}

func TestBatching(t *testing.T) {
	w := newWorld(t)
	for i := 0; i < 450; i++ {
		w.add(gmailRef, "INBOX", mailSpec{received: day(2026, 11, 1).Add(time.Duration(i) * time.Minute)})
	}
	for i := 0; i < 450; i++ {
		w.add(gmailRef, gmailSent, mailSpec{from: "dana@example.com", received: day(2026, 11, 2).Add(time.Duration(i) * time.Minute)})
	}
	client := &counting{inner: w.client}
	f := w.filer(nil)
	f.Client = client
	var events []Event
	f.Progress = func(e Event) { events = append(events, e) }
	rep := mustRun(t, f, Options{})
	if rep.Moved != 900 {
		t.Fatalf("moved %d, want 900", rep.Moved)
	}
	// 450 messages make three requests per mailbox: 200, 200 and 50.
	if want := []int{200, 200, 50, 200, 200, 50}; !reflect.DeepEqual(client.moves, want) {
		t.Errorf("move requests carried %v, want %v", client.moves, want)
	}
	// The mail client counts requests itself: six reached it, carrying 900 messages between them.
	if w.client.MoveCalls != 6 {
		t.Errorf("the mail client took %d move requests, want 6", w.client.MoveCalls)
	}
	movedMessages := 0
	for _, call := range w.client.Calls {
		if strings.HasPrefix(call, "move ") {
			movedMessages++
		}
	}
	if movedMessages != 900 {
		t.Errorf("the mail client was asked to move %d messages, want 900", movedMessages)
	}
	for i, source := range client.sources {
		want := gmailRef + ":INBOX"
		if i >= 3 {
			want = gmailRef + ":" + gmailSent
		}
		if source != want {
			t.Errorf("request %d took from %q, want %q: one mailbox per request", i+1, source, want)
		}
	}
	ensures := 0
	for _, call := range w.client.Calls {
		if strings.HasPrefix(call, "ensure ") {
			ensures++
		}
	}
	if ensures != 1 {
		t.Errorf("the folder was ensured %d times, want once", ensures)
	}
	if len(events) != 6 || events[0].Moved != 200 || events[5].Moved != 900 || events[5].Total != 900 {
		t.Errorf("progress = %+v", events)
	}
	if want := []FolderCount{{Folder: "2026/11", Inbox: 450, Sent: 450}}; !reflect.DeepEqual(rep.Plan.Accounts[0].Folders, want) || rep.Plan.Accounts[0].Folders[0].Total() != 900 {
		t.Errorf("plan folders = %+v", rep.Plan.Accounts[0].Folders)
	}

	t.Run("a smaller batch size from the settings", func(t *testing.T) {
		w := newWorld(t)
		for i := 0; i < 7; i++ {
			w.add(outlookRef, "INBOX", mailSpec{received: day(2026, 11, 1)})
		}
		client := &counting{inner: w.client}
		f := w.filer(func(c *config.File) { c.Batch = 3 })
		f.Client = client
		mustRun(t, f, Options{})
		if want := []int{3, 3, 1}; !reflect.DeepEqual(client.moves, want) {
			t.Errorf("move requests carried %v, want %v", client.moves, want)
		}
		if w.client.MoveCalls != 3 {
			t.Errorf("the mail client took %d move requests, want 3", w.client.MoveCalls)
		}
	})
}

func TestClientDown(t *testing.T) {
	w := newWorld(t)
	ids := []int64{
		w.add(gmailRef, "INBOX", mailSpec{received: day(2026, 12, 1)}),
		w.add(gmailRef, "INBOX", mailSpec{received: day(2026, 12, 2)}),
		w.add(outlookRef, "INBOX", mailSpec{received: day(2026, 12, 3)}),
	}
	f := w.filer(nil)
	w.client.Down = true
	rep, err := f.Run(bg(), Options{})
	if !errors.Is(err, bridge.ErrClientNotRunning) {
		t.Fatalf("err = %v, want the client-not-running error", err)
	}
	if !strings.Contains(err.Error(), "Open your mail app") {
		t.Errorf("the error should say what to do next: %v", err)
	}
	if !rep.ClientDown || rep.Moved != 0 || rep.Failed != 0 || len(rep.Failures) != 0 || rep.Remaining != 3 {
		t.Errorf("report = %+v", rep)
	}
	if len(w.store.log) != 0 || len(w.store.writes) != 0 {
		t.Errorf("a closed client must leave no trace in the index: log %v, writes %v", w.store.log, w.store.writes)
	}
	// Nothing is lost: once the client is open the same mail is filed, without any wait.
	w.client.Down = false
	rep = mustRun(t, f, Options{})
	if rep.Moved != 3 || rep.Plan.Retrying != 0 {
		t.Errorf("after reopening: %+v", rep)
	}
	for _, id := range ids {
		if w.where(id) != "2026/12" {
			t.Errorf("message %d is in %q", id, w.where(id))
		}
	}
}

func TestClientGoesDownMidRun(t *testing.T) {
	w := newWorld(t)
	for i := 0; i < 5; i++ {
		w.add(gmailRef, "INBOX", mailSpec{received: day(2026, 12, 1).Add(time.Duration(i) * time.Hour)})
	}
	client := &counting{inner: w.client}
	client.beforeMove = func(n int) { w.client.Down = n == 2 } // closed for the second request only
	f := w.filer(func(c *config.File) { c.Batch = 2 })
	f.Client = client

	rep, err := f.Run(bg(), Options{})
	if !errors.Is(err, bridge.ErrClientNotRunning) || !rep.ClientDown {
		t.Fatalf("err = %v, report = %+v", err, rep)
	}
	if rep.Moved != 2 || rep.Failed != 0 || len(rep.Failures) != 0 || rep.Remaining != 3 {
		t.Errorf("report = %+v", rep)
	}
	// The two rows logged for the batch that was never attempted say why; nothing is left hanging.
	notRun := 0
	for _, e := range w.store.log {
		switch {
		case !e.ConfirmedAt.IsZero():
		case strings.Contains(e.Error, "not running"):
			notRun++
		default:
			t.Errorf("a log entry was left hanging: %+v", e)
		}
	}
	if notRun != 2 {
		t.Errorf("%d entries marked as not attempted, want 2", notRun)
	}
	// The client is open again: the rest is filed straight away, each message exactly once.
	client.beforeMove = nil
	w.client.Down = false
	rep = mustRun(t, f, Options{})
	if rep.Moved != 3 || rep.Plan.Retrying != 0 {
		t.Errorf("second run: %+v", rep)
	}
	seen := map[string]int{}
	for _, call := range w.client.Calls {
		if strings.HasPrefix(call, "move ") {
			seen[call]++
		}
	}
	if len(seen) != 5 {
		t.Errorf("%d different messages were moved, want 5", len(seen))
	}
	for call, n := range seen {
		if n != 1 {
			t.Errorf("%q was asked %d times", call, n)
		}
	}
}

func TestOneFailedMoveInABatch(t *testing.T) {
	w := newWorld(t)
	var ids []int64
	for i := 0; i < 5; i++ {
		ids = append(ids, w.add(outlookRef, "INBOX", mailSpec{id: fmt.Sprintf("m%d@contoso.example", i), received: day(2026, 12, 1).Add(time.Duration(i) * time.Hour)}))
	}
	w.client.FailMove["m2@contoso.example"] = errBoom
	client := &counting{inner: w.client}
	f := w.filer(nil)
	f.Client = client

	rep := mustRun(t, f, Options{})
	if rep.Moved != 4 || rep.Failed != 1 || rep.Remaining != 0 {
		t.Fatalf("report = %+v", rep)
	}
	if len(client.moves) != 1 || client.moves[0] != 5 {
		t.Errorf("move requests = %v, want one of 5", client.moves)
	}
	failed := ids[2]
	want := Failure{AccountID: 2, MessageID: failed, FromFolder: "INBOX", ToFolder: "2026/12", Reason: "the mail app could not move it: made-up failure"}
	if len(rep.Failures) != 1 || rep.Failures[0] != want {
		t.Errorf("failures = %+v, want %+v", rep.Failures, want)
	}
	for i, id := range ids {
		wantFolder := "2026/12"
		if i == 2 {
			wantFolder = "INBOX"
		}
		if got := w.where(id); got != wantFolder {
			t.Errorf("message %d is in %q, want %q", id, got, wantFolder)
		}
	}
	entries := w.store.entriesFor(failed)
	if len(entries) != 1 || !entries[0].ConfirmedAt.IsZero() || entries[0].Error != want.Reason {
		t.Errorf("log for the failed message = %+v", entries)
	}
	if m := w.store.msg(failed); m.FolderPath != "INBOX" {
		t.Errorf("the index moved a message the client did not: %+v", m)
	}

	// The watcher checks again a few seconds later: sully does not ask again at once, so the log does
	// not fill up with the same failure.
	w.now = w.now.Add(15 * time.Second)
	rep = mustRun(t, f, Options{})
	if rep.Moved != 0 || rep.Failed != 0 || rep.Plan.Retrying != 1 || len(w.store.entriesFor(failed)) != 1 {
		t.Errorf("15 seconds later: %+v, %d log entries", rep, len(w.store.entriesFor(failed)))
	}
	// A minute after the failure it tries again; still failing, it then waits longer.
	w.now = w.now.Add(time.Minute)
	rep = mustRun(t, f, Options{})
	if rep.Failed != 1 || len(w.store.entriesFor(failed)) != 2 {
		t.Errorf("after a minute: %+v, %d log entries", rep, len(w.store.entriesFor(failed)))
	}
	w.now = w.now.Add(90 * time.Second)
	if rep = mustRun(t, f, Options{}); rep.Plan.Retrying != 1 {
		t.Errorf("the second wait should be longer than the first: %+v", rep)
	}
	// The trouble clears; the next try files it.
	delete(w.client.FailMove, "m2@contoso.example")
	w.now = w.now.Add(time.Hour)
	rep = mustRun(t, f, Options{})
	if rep.Moved != 1 || w.where(failed) != "2026/12" {
		t.Errorf("after the trouble cleared: %+v, message in %q", rep, w.where(failed))
	}
}

func TestMessageGoneFromTheClient(t *testing.T) {
	w := newWorld(t)
	id := w.add(gmailRef, "INBOX", mailSpec{received: day(2026, 12, 1)})
	w.store.msg(id).MessageHdr = "deleted-meanwhile@example.net" // the client no longer has it
	rep := mustRun(t, w.filer(nil), Options{})
	if rep.Failed != 1 || !strings.Contains(rep.Failures[0].Reason, "could not find this message") {
		t.Errorf("report = %+v", rep)
	}
}

func TestPauseAndResume(t *testing.T) {
	w := newWorld(t)
	for i := 0; i < 450; i++ {
		w.add(gmailRef, "INBOX", mailSpec{received: day(2026, 1, 1).Add(time.Duration(i) * time.Hour)}) // January into the next months
	}
	ctx, cancel := context.WithCancel(bg())
	client := &counting{inner: w.client}
	client.beforeMove = func(n int) {
		if n == 2 {
			cancel() // the person presses pause while the second batch is on its way
		}
	}
	f := w.filer(nil)
	f.Client = client

	rep, err := f.Run(ctx, Options{Backfill: true})
	if !errors.Is(err, context.Canceled) || !rep.Paused {
		t.Fatalf("err = %v, report paused = %v", err, rep.Paused)
	}
	if rep.Moved == 0 || rep.Moved >= 450 || rep.Remaining != 450-rep.Moved || rep.Failed != 0 {
		t.Fatalf("paused report = %+v", rep)
	}
	requestsBeforePause := len(client.moves)

	// Resuming is just running again.
	client.beforeMove = nil
	rest := mustRun(t, f, Options{Backfill: true})
	if rest.Plan.Due != 450-rep.Moved || rest.Moved != 450-rep.Moved || rest.Remaining != 0 {
		t.Errorf("resumed report = %+v after %d moved before the pause", rest, rep.Moved)
	}
	if len(client.moves) <= requestsBeforePause {
		t.Error("the resumed run made no move requests")
	}
	// Every message was moved exactly once, and none is left in the Inbox.
	seen := map[string]int{}
	for _, call := range w.client.Calls {
		if strings.HasPrefix(call, "move ") {
			seen[call]++
		}
	}
	if len(seen) != 450 {
		t.Errorf("%d different messages moved, want 450", len(seen))
	}
	for call, n := range seen {
		if n != 1 {
			t.Errorf("%q was asked %d times", call, n)
		}
	}
	for _, m := range w.store.msgs {
		if m.FolderRole != bridge.RoleYearMonth {
			t.Fatalf("message %d is still in %s", m.MessageID, m.FolderPath)
		}
	}

	t.Run("already stopped before it starts", func(t *testing.T) {
		w := newWorld(t)
		id := w.add(gmailRef, "INBOX", mailSpec{received: day(2026, 12, 1)})
		ctx, cancel := context.WithCancel(bg())
		cancel()
		rep, err := w.filer(nil).Run(ctx, Options{})
		if !errors.Is(err, context.Canceled) || !rep.Paused || rep.Moved != 0 || len(w.client.Calls) != 0 {
			t.Errorf("err = %v, report = %+v, calls = %v", err, rep, w.client.Calls)
		}
		if w.where(id) != "INBOX" {
			t.Errorf("message moved to %q", w.where(id))
		}
	})
}

func TestPlanCounts(t *testing.T) {
	w := newWorld(t)
	week := config.Duration(7 * 24 * time.Hour)
	change := func(c *config.File) {
		c.KeepUnread = true
		c.Rules = []config.Rule{
			{From: config.Patterns{"boss@example.com", "*@school.example.org"}, Action: config.ActionKeep},
			{Flagged: ptr(true), Delay: &week},
			{Label: config.Patterns{"Taxes"}, Action: config.ActionKeep},
		}
	}
	old := day(2026, 10, 15)
	w.add(gmailRef, "INBOX", mailSpec{from: "boss@example.com", received: old})
	w.add(gmailRef, "INBOX", mailSpec{from: "office@school.example.org", received: old})
	w.add(gmailRef, "INBOX", mailSpec{from: "office@school.example.org", received: old, flagged: true})
	w.add(gmailRef, "INBOX", mailSpec{labels: []string{"Taxes"}, received: old})
	w.add(gmailRef, "INBOX", mailSpec{flagged: true, received: w.now.Add(-48 * time.Hour)}) // starred two days ago
	w.add(gmailRef, "INBOX", mailSpec{received: w.now.Add(-10 * time.Second)})              // just arrived
	w.add(gmailRef, "INBOX", mailSpec{unread: true, received: old})
	w.add(gmailRef, "INBOX", mailSpec{received: time.Time{}, firstSeen: old}) // no date
	w.add(gmailRef, "INBOX", mailSpec{received: old})
	w.add(gmailRef, "INBOX", mailSpec{received: day(2026, 11, 3)})
	w.add(gmailRef, gmailSent, mailSpec{from: "dana@example.com", received: day(2026, 11, 4)})
	w.add(outlookRef, "INBOX", mailSpec{received: day(2026, 11, 5)})

	// add() fills in "an hour ago" for a missing date; put the undated one back.
	for _, m := range w.store.msgs {
		if m.MessageID == 8 {
			m.Received = time.Time{}
		}
	}

	f := w.filer(change)
	plan := mustPlan(t, f, Options{})
	want := Plan{
		Accounts: []AccountPlan{
			{
				AccountID: 1, Email: "dana@example.com", Provider: bridge.ProviderGmail,
				Folders: []FolderCount{{Folder: "2026/10", Inbox: 1}, {Folder: "2026/11", Inbox: 1, Sent: 1}},
				Kept: []RuleCount{
					{Rule: 1, Summary: "from boss@example.com, *@school.example.org", Count: 3},
					{Rule: 3, Summary: "label Taxes", Count: 1},
				},
				Due: 3, KeptCount: 4, NotDue: 2, Unread: 1, Undated: 1,
			},
			{
				AccountID: 2, Email: "dana@example.org", Provider: bridge.ProviderOutlook,
				Folders: []FolderCount{{Folder: "2026/11", Inbox: 1}},
				Due:     1,
			},
		},
		Due: 4, KeptCount: 4, NotDue: 2, Unread: 1, Undated: 1,
	}
	if !reflect.DeepEqual(plan, want) {
		t.Errorf("plan =\n%+v\nwant\n%+v", plan, want)
	}
	if len(w.client.Calls) != 0 || len(w.store.writes) != 0 {
		t.Errorf("a plan must change nothing: %v %v", w.client.Calls, w.store.writes)
	}
	for _, limit := range w.store.candidateLimits {
		if limit != 0 {
			t.Errorf("the filer asked the index for only %d candidates: kept mail would crowd out due mail", limit)
		}
	}

	t.Run("a limit caps the run and reports what is left", func(t *testing.T) {
		limited := mustPlan(t, f, Options{Limit: 2})
		if limited.Due != 2 || limited.Deferred != 2 || limited.Accounts[1].Due != 0 || limited.Accounts[1].Deferred != 1 {
			t.Errorf("limited plan = %+v", limited)
		}
		rep := mustRun(t, f, Options{Limit: 2})
		if rep.Moved != 2 || rep.Remaining != 2 {
			t.Errorf("limited run = %+v", rep)
		}
		rep = mustRun(t, f, Options{Limit: 2})
		if rep.Moved != 2 || rep.Remaining != 0 {
			t.Errorf("second limited run = %+v", rep)
		}
	})
}

func TestWhichAccounts(t *testing.T) {
	w := newWorld(t)
	other := w.addAccount("acct-other", bridge.ProviderOther, "dana@mail.example")
	off := w.addAccount("acct-off", bridge.ProviderGmail, "old@example.com")
	w.store.accounts[off.ID-1].Enabled = false
	g := w.add(gmailRef, "INBOX", mailSpec{received: day(2026, 12, 1)})
	o := w.add(outlookRef, "INBOX", mailSpec{received: day(2026, 12, 1)})
	x := w.add("acct-other", "INBOX", mailSpec{received: day(2026, 12, 1)})
	y := w.add("acct-off", "INBOX", mailSpec{received: day(2026, 12, 1)})
	_ = other

	plan := mustPlan(t, w.filer(nil), Options{})
	if len(plan.Accounts) != 2 || plan.Due != 2 {
		t.Errorf("only Gmail and Outlook accounts in use are filed: %+v", plan)
	}
	rep := mustRun(t, w.filer(nil), Options{AccountIDs: []int64{2}})
	if rep.Moved != 1 || w.where(o) != "2026/12" || w.where(g) != "INBOX" {
		t.Errorf("one account only: %+v", rep)
	}
	mustRun(t, w.filer(nil), Options{})
	if w.where(g) != "2026/12" || w.where(x) != "INBOX" || w.where(y) != "INBOX" {
		t.Errorf("gmail %q, other provider %q, account not in use %q", w.where(g), w.where(x), w.where(y))
	}
}

func TestRunRefusesBadSettings(t *testing.T) {
	w := newWorld(t)
	w.add(gmailRef, "INBOX", mailSpec{received: day(2026, 12, 1)})
	for name, change := range map[string]func(c *config.File){
		"folders without a month": func(c *config.File) { c.Folders = "{yyyy}" },
		"rule with no condition":  func(c *config.File) { c.Rules = []config.Rule{{Action: config.ActionKeep}} },
	} {
		if _, err := w.filer(change).Run(bg(), Options{}); err == nil {
			t.Errorf("%s: Run should refuse", name)
		}
	}
	if len(w.client.Calls) != 0 {
		t.Errorf("nothing may be asked of the client with bad settings: %v", w.client.Calls)
	}
}

func TestIndexErrorStopsTheRun(t *testing.T) {
	w := newWorld(t)
	id := w.add(gmailRef, "INBOX", mailSpec{received: day(2026, 12, 1)})
	w.store.failLog = errBoom
	_, err := w.filer(nil).Run(bg(), Options{})
	if !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
	if w.where(id) != "INBOX" {
		t.Error("a message must not move when the move can't be logged first")
	}
}

func TestFilerOnlyEnsuresAndMoves(t *testing.T) {
	w := newWorld(t)
	w.now = day(2027, 1, 15)
	for i := 0; i < 30; i++ {
		received := day(2026, time.Month(1+i%12), 1+i%27)
		w.add(gmailRef, "INBOX", mailSpec{received: received, thread: int64(i)})
		w.add(outlookRef, "INBOX", mailSpec{received: received, flagged: i%5 == 0, unread: i%3 == 0})
		w.add(gmailRef, gmailSent, mailSpec{from: "dana@example.com", received: received.Add(time.Hour), thread: int64(i)})
		w.add(outlookRef, "Sent", mailSpec{from: "dana@example.org", received: received})
	}
	f := w.filer(func(c *config.File) {
		c.Batch = 7
		c.Rules = []config.Rule{{Flagged: ptr(true), Action: config.ActionKeep}}
	})
	if _, err := f.Plan(bg(), Options{Backfill: true}); err != nil {
		t.Fatal(err)
	}
	rep := mustRun(t, f, Options{Backfill: true})
	if rep.Moved != 114 { // 120 minus the 6 starred ones a rule keeps
		t.Fatalf("moved %d, want 114", rep.Moved)
	}
	back, err := f.Unfile(bg(), UnfileOptions{All: true})
	if err != nil || back.Moved != 114 {
		t.Fatalf("unfile: %+v, %v", back, err)
	}
	if len(w.client.Calls) < 228 {
		t.Fatalf("expected at least 228 requests, got %d", len(w.client.Calls))
	}
	for _, call := range w.client.Calls {
		if !strings.HasPrefix(call, "ensure ") && !strings.HasPrefix(call, "move ") {
			t.Errorf("the filer asked the mail client for something other than a folder or a move: %q", call)
		}
	}
}

// The filer's client is typed as the two-method Organizer, so it has no way to read mail text, list
// messages or do anything else, whatever it is handed.
func TestFilerClientIsOnlyAnOrganizer(t *testing.T) {
	field, ok := reflect.TypeOf(Filer{}).FieldByName("Client")
	if !ok {
		t.Fatal("Filer has no Client field")
	}
	if field.Type != reflect.TypeOf((*bridge.Organizer)(nil)).Elem() {
		t.Errorf("Filer.Client is %v, want bridge.Organizer", field.Type)
	}
	if n := field.Type.NumMethod(); n != 2 {
		t.Errorf("bridge.Organizer has %d methods, want 2 (EnsureFolder, Move)", n)
	}
}
