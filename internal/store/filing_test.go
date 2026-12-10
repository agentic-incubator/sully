package store

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
)

// hdrs returns the Message-IDs of the candidates, in order.
func hdrs(cs []Candidate) []string {
	out := make([]string, 0, len(cs))
	for _, c := range cs {
		out = append(out, c.MessageHdr)
	}
	return out
}

func TestCandidatesCarryWhatRulesLookAt(t *testing.T) {
	f := newFixture(t)
	m := mail("c1@acme.example", "Billing@Acme.example", "Invoice 2291", 0)
	m.InReplyTo, m.ListID, m.Seen, m.Flagged = "ask@example.com", "billing.acme.example", true, true
	m.Labels = []string{"Work", "Clients"}
	m.To = []bridge.Address{{Name: "Dana Reyes", Email: "Dana@Example.com"}, {Email: "team@lists.example.org"}}
	m.Cc = []bridge.Address{{Email: "Sam@Northwind.example"}, {Email: "team@lists.example.org"}} // one address twice
	m.Bcc = []bridge.Address{{Email: "hidden@example.net"}}
	m.ReplyTo = []bridge.Address{{Email: "replies@acme.example"}}
	m.Sender = &bridge.Address{Email: "mailer@acme.example"}
	id := f.put(t, m)
	other := mail("c2@acme.example", "billing@acme.example", "Bcc only", time.Minute)
	other.To, other.Bcc = nil, []bridge.Address{{Email: me}}
	f.put(t, other)

	cs, err := f.Candidates(ctx, f.gmail.ID, nil, 0)
	if err != nil || len(cs) != 2 {
		t.Fatalf("Candidates = %v, %v; want two", cs, err)
	}
	// Recipients are the To and Cc lines: lowercase, each address once. Bcc, Reply-To and Sender are not.
	if want := []string{me, "sam@northwind.example", "team@lists.example.org"}; !slices.Equal(cs[0].To, want) {
		t.Errorf("To = %v, want %v", cs[0].To, want)
	}
	if len(cs[1].To) != 0 {
		t.Errorf("a message with no To or Cc line has To = %v", cs[1].To)
	}
	inbox, _ := f.FolderByPath(ctx, f.gmail.ID, "INBOX")
	want := Candidate{
		MessageID: id, AccountID: f.gmail.ID, AccountRef: "g", Provider: bridge.ProviderGmail,
		FolderID: inbox.ID, FolderPath: "INBOX", FolderRef: inboxG, FolderRole: bridge.RoleInbox,
		ClientRef: "ref-c1@acme.example", MessageHdr: "c1@acme.example", InReplyTo: "ask@example.com",
		ThreadID: cs[0].ThreadID, From: "billing@acme.example", Subject: "Invoice 2291",
		Labels: []string{"Clients", "Work"}, ListID: "billing.acme.example", Seen: true, Flagged: true,
		Received: t0, FirstSeenAt: t0,
	}
	got := cs[0]
	if got.ThreadID == 0 || !slices.Equal(got.Labels, want.Labels) {
		t.Errorf("thread %d, labels %v", got.ThreadID, got.Labels)
	}
	got.Labels, want.Labels = nil, nil
	if !got.Received.Equal(want.Received) || !got.FirstSeenAt.Equal(want.FirstSeenAt) || !got.UndoneAt.IsZero() {
		t.Errorf("times: %v %v %v", got.Received, got.FirstSeenAt, got.UndoneAt)
	}
	got.Received, got.FirstSeenAt, want.Received, want.FirstSeenAt = time.Time{}, time.Time{}, time.Time{}, time.Time{}
	if !equalCandidate(got, want) {
		t.Errorf("candidate:\n got %+v\nwant %+v", got, want)
	}
	if ref := cs[0].Ref(); ref != (bridge.MessageRef{AccountRef: "g", FolderRef: inboxG, Ref: "ref-c1@acme.example", MessageID: "c1@acme.example"}) {
		t.Errorf("Ref() = %+v", ref)
	}
}

func equalCandidate(a, b Candidate) bool {
	a.Labels, b.Labels = nil, nil
	return a.MessageID == b.MessageID && a.AccountID == b.AccountID && a.AccountRef == b.AccountRef && a.Provider == b.Provider &&
		a.FolderID == b.FolderID && a.FolderPath == b.FolderPath && a.FolderRef == b.FolderRef && a.FolderRole == b.FolderRole &&
		a.ClientRef == b.ClientRef && a.MessageHdr == b.MessageHdr && a.InReplyTo == b.InReplyTo && a.ThreadID == b.ThreadID &&
		a.From == b.From && a.Subject == b.Subject && a.ListID == b.ListID && a.Seen == b.Seen && a.Flagged == b.Flagged
}

func TestCandidatesWhichMessages(t *testing.T) {
	f := newFixture(t)
	old := f.put(t, mail("old@example.org", "a@example.org", "Oldest", -2*time.Hour))
	f.put(t, mail("new@example.org", "a@example.org", "Newest", time.Hour))
	sent := mail("sent@example.com", me, "Re: Oldest", 0)
	sent.FolderRef = sentG
	f.put(t, sent)
	filed := mail("filed@example.org", "a@example.org", "Already in a month folder", 0)
	filed.FolderRef = monthG
	f.put(t, filed)
	elsewhere := mail("receipts@example.org", "a@example.org", "In another folder", 0)
	elsewhere.FolderRef = "g:Receipts"
	f.put(t, elsewhere)
	work := mail("work@acme.example", "billing@acme.example", "Outlook inbox", -time.Hour)
	work.AccountRef, work.FolderRef = "o", inboxO
	f.putIn(t, f.outlook.ID, work)

	check := func(name string, accountID int64, roles []string, limit int, want ...string) {
		t.Helper()
		cs, err := f.Candidates(ctx, accountID, roles, limit)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := hdrs(cs); !slices.Equal(got, want) {
			t.Errorf("%s:\n got %v\nwant %v", name, got, want)
		}
	}
	check("inbox and sent by default, oldest first", f.gmail.ID, nil, 0, "old@example.org", "sent@example.com", "new@example.org")
	check("inbox only", f.gmail.ID, []string{bridge.RoleInbox}, 0, "old@example.org", "new@example.org")
	check("sent only", f.gmail.ID, []string{bridge.RoleSent}, 0, "sent@example.com")
	check("limit", f.gmail.ID, nil, 2, "old@example.org", "sent@example.com")
	check("account 0 is every account", 0, []string{bridge.RoleInbox}, 0, "old@example.org", "work@acme.example", "new@example.org")

	if err := f.SetAccountEnabled(ctx, f.outlook.ID, false); err != nil {
		t.Fatal(err)
	}
	check("an account that is turned off is left alone", 0, []string{bridge.RoleInbox}, 0, "old@example.org", "new@example.org")
	check("also when asked for by id", f.outlook.ID, nil, 0)

	// Filing: a requested move hides the message for ten minutes, a confirmed one for good, a failed
	// one not at all, and an undone one brings it back with UndoneAt set.
	now := t0.Add(24 * time.Hour)
	f.SetClock(func() time.Time { return now })
	logID, err := f.LogFiling(ctx, old, "INBOX", "2026/12", now.Add(-9*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	inboxOnly := []string{bridge.RoleInbox}
	check("a move in flight", f.gmail.ID, inboxOnly, 0, "new@example.org")
	now = now.Add(2 * time.Minute) // 11 minutes after the request, still no answer
	check("a move that never got an answer", f.gmail.ID, inboxOnly, 0, "old@example.org", "new@example.org")
	if err := f.FailFiling(ctx, logID, "the mail client is not running"); err != nil {
		t.Fatal(err)
	}
	now = t0.Add(24 * time.Hour)
	check("a failed move", f.gmail.ID, inboxOnly, 0, "old@example.org", "new@example.org")

	logID, err = f.LogFiling(ctx, old, "INBOX", "2026/12", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.ConfirmFiling(ctx, logID, now); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Hour)
	// In Gmail, Sent mail stays in Sent after filing, and a person may drag filed mail back to the
	// Inbox: either way a confirmed filing means "done", wherever the message sits.
	check("a confirmed filing", f.gmail.ID, inboxOnly, 0, "new@example.org")
	if err := f.MarkUndone(ctx, logID, now); err != nil {
		t.Fatal(err)
	}
	cs, err := f.Candidates(ctx, f.gmail.ID, inboxOnly, 0)
	if err != nil || len(cs) != 2 || cs[0].MessageHdr != "old@example.org" {
		t.Fatalf("after undo: %v, %v", hdrs(cs), err)
	}
	if !cs[0].UndoneAt.Equal(now) || !cs[1].UndoneAt.IsZero() {
		t.Errorf("UndoneAt = %v and %v, want %v and zero", cs[0].UndoneAt, cs[1].UndoneAt, now)
	}
}

func TestCandidateWithoutMessageIDHasEmptyHeader(t *testing.T) {
	f := newFixture(t)
	m := mail("", "a@example.org", "No id", 0)
	m.Ref = "900"
	f.put(t, m)
	cs, err := f.Candidates(ctx, f.gmail.ID, nil, 0)
	if err != nil || len(cs) != 1 {
		t.Fatal(cs, err)
	}
	if cs[0].MessageHdr != "" || cs[0].Ref().Ref != "900" {
		t.Errorf("candidate = %+v: the made-up noid: key must not be passed to the mail client as a Message-ID", cs[0])
	}
}

func TestThreadFolder(t *testing.T) {
	f := newFixture(t)
	first := f.put(t, mail("q1@example.org", "sam@northwind.example", "Quote", 0))
	second := f.put(t, mail("q2@example.org", "sam@northwind.example", "Re: Quote", time.Hour))
	reply := mail("q3@example.com", me, "Re: Quote", 2*time.Hour)
	reply.FolderRef, reply.InReplyTo = sentG, "q2@example.org"
	f.put(t, reply)
	thread := threadOf(t, f, first)
	if threadOf(t, f, second) != thread {
		t.Fatal("test setup: the messages must share a thread")
	}

	folder := func() string {
		t.Helper()
		p, err := f.ThreadFolder(ctx, thread)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if got := folder(); got != "" {
		t.Errorf("nothing filed yet: %q", got)
	}
	a, _ := f.LogFiling(ctx, first, "INBOX", "2026/11", t0)
	if got := folder(); got != "" {
		t.Errorf("a move that is only requested must not count: %q", got)
	}
	if err := f.ConfirmFiling(ctx, a, t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got := folder(); got != "2026/11" {
		t.Errorf("after one filing: %q", got)
	}
	b, _ := f.LogFiling(ctx, second, "INBOX", "2026/12", t0.Add(time.Hour))
	if err := f.ConfirmFiling(ctx, b, t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := folder(); got != "2026/12" {
		t.Errorf("the most recent filing wins: %q", got)
	}
	if err := f.MarkUndone(ctx, b, t0.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := folder(); got != "2026/11" {
		t.Errorf("an undone filing must not count: %q", got)
	}
	if got, err := f.ThreadFolder(ctx, 0); got != "" || err != nil {
		t.Errorf("thread 0: %q, %v", got, err)
	}
}

func TestFilingLog(t *testing.T) {
	f := newFixture(t)
	a := f.put(t, mail("l1@example.org", "a@example.org", "One", 0))
	b := f.put(t, mail("l2@example.org", "a@example.org", "Two", 0))
	work := mail("l3@acme.example", "billing@acme.example", "Three", 0)
	work.AccountRef, work.FolderRef = "o", inboxO
	c := f.putIn(t, f.outlook.ID, work)

	la, _ := f.LogFiling(ctx, a, "INBOX", "2026/11", t0)
	lb, _ := f.LogFiling(ctx, b, "INBOX", "2026/12", t0.Add(time.Hour))
	lc, _ := f.LogFiling(ctx, c, "Inbox", "2026/12", t0.Add(2*time.Hour))
	for _, id := range []int64{la, lb} {
		if err := f.ConfirmFiling(ctx, id, t0.Add(3*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.MarkUndone(ctx, la, t0.Add(4*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := f.FailFiling(ctx, lc, ""); err != nil {
		t.Fatal(err)
	}
	month, _ := f.FolderByPath(ctx, f.gmail.ID, "2026/12")
	if err := f.MessageMoved(ctx, b, month.ID, "b-moved"); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name   string
		filter FilingFilter
		want   []int64
	}{
		{"everything, newest first", FilingFilter{}, []int64{lc, lb, la}},
		{"one account", FilingFilter{AccountID: f.gmail.ID}, []int64{lb, la}},
		{"since", FilingFilter{Since: t0.Add(time.Hour)}, []int64{lc, lb}},
		{"to a folder", FilingFilter{ToFolder: "2026/12"}, []int64{lc, lb}},
		{"only filings in force", FilingFilter{OnlyActive: true}, []int64{lb}},
		{"limit", FilingFilter{Limit: 1}, []int64{lc}},
	} {
		entries, err := f.FilingLog(ctx, tc.filter)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		var got []int64
		for _, e := range entries {
			got = append(got, e.ID)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}

	entries, _ := f.FilingLog(ctx, FilingFilter{})
	failed, active, undone := entries[0], entries[1], entries[2]
	if failed.Error == "" || !failed.ConfirmedAt.IsZero() || failed.AccountRef != "o" || failed.AccountID != f.outlook.ID {
		t.Errorf("failed entry: %+v", failed)
	}
	if active.ClientRef != "b-moved" || active.MessageHdr != "l2@example.org" || active.MessageID != b ||
		active.FromFolder != "INBOX" || active.ToFolder != "2026/12" || !active.RequestedAt.Equal(t0.Add(time.Hour)) ||
		!active.ConfirmedAt.Equal(t0.Add(3*time.Hour)) || !active.UndoneAt.IsZero() || active.Error != "" {
		t.Errorf("active entry must carry the message's current client ref: %+v", active)
	}
	if !undone.UndoneAt.Equal(t0.Add(4 * time.Hour)) {
		t.Errorf("undone entry: %+v", undone)
	}
}

func TestFilingLogUnknownRows(t *testing.T) {
	f := newFixture(t)
	if _, err := f.LogFiling(ctx, 999, "INBOX", "2026/12", t0); !errors.Is(err, ErrNotFound) {
		t.Errorf("LogFiling for an unknown message = %v, want ErrNotFound", err)
	}
	for name, err := range map[string]error{
		"ConfirmFiling": f.ConfirmFiling(ctx, 999, t0),
		"FailFiling":    f.FailFiling(ctx, 999, "no"),
		"MarkUndone":    f.MarkUndone(ctx, 999, t0),
	} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s for an unknown log row = %v, want ErrNotFound", name, err)
		}
	}
}

func TestLogAndFinishFilingBatch(t *testing.T) {
	f := newFixture(t)
	a := f.put(t, mail("b1@example.org", "s@example.org", "One", 0))
	b := f.put(t, mail("b2@example.org", "s@example.org", "Two", 0))
	ids, err := f.LogFilingBatch(ctx, []FilingRequest{
		{MessageID: a, FromFolder: "INBOX", ToFolder: "2026/12", At: t0},
		{MessageID: b, FromFolder: "INBOX", ToFolder: "2026/12", At: t0},
	})
	if err != nil || len(ids) != 2 {
		t.Fatalf("LogFilingBatch = %v, %v", ids, err)
	}
	month, err := f.FolderByPath(ctx, f.gmail.ID, "2026/12")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.FinishFilingBatch(ctx, []FilingOutcome{
		{LogID: ids[0], MessageID: a, FolderID: month.ID, NewClientRef: "a-new", ConfirmedAt: t0.Add(time.Minute)},
		{LogID: ids[1], FailReason: "could not move"},
	}); err != nil {
		t.Fatal(err)
	}
	entries, err := f.FilingLog(ctx, FilingFilter{})
	if err != nil || len(entries) != 2 {
		t.Fatalf("FilingLog = %+v, %v", entries, err)
	}
	if entries[0].Error != "could not move" || !entries[0].ConfirmedAt.IsZero() {
		t.Errorf("failed entry = %+v", entries[0])
	}
	if entries[1].ConfirmedAt.IsZero() || entries[1].ClientRef != "a-new" {
		t.Errorf("confirmed entry = %+v", entries[1])
	}
}

func TestRefreshMessagesPreservesHeadersAndUpdatesFlags(t *testing.T) {
	f := newFixture(t)
	m := mail("rf1@example.org", "news@example.org", "Digest", 0)
	m.ListID = "digest.example.org"
	m.InReplyTo = "parent@example.org"
	m.Labels = []string{"News"}
	id := f.put(t, m)

	// A thin refresh listing has empty immutable headers (skipped .emlx read) but flips Seen and Labels.
	thin := mail("rf1@example.org", "news@example.org", "Digest", 0)
	thin.Seen = true
	thin.Flagged = true
	thin.Labels = []string{"News", "2026/12"}
	fresh := mail("rf2@example.org", "new@example.org", "Brand new", time.Minute)
	fresh.ListID = "fresh.example.org"

	got, err := f.RefreshMessages(ctx, f.gmail.ID, []bridge.Message{thin, fresh}, []string{"", ""}, t0.Add(time.Hour))
	if err != nil || len(got) != 2 {
		t.Fatalf("RefreshMessages = %+v, %v", got, err)
	}
	if got[0].ID != id || got[0].Created {
		t.Errorf("existing message = %+v, want id %d created=false", got[0], id)
	}
	if !got[1].Created {
		t.Errorf("new message = %+v, want created=true", got[1])
	}
	var listID, inReplyTo string
	var seen, flagged int
	if err := f.ro.QueryRowContext(ctx, `SELECT list_id, in_reply_to, seen, flagged FROM message WHERE id = ?`, id).Scan(&listID, &inReplyTo, &seen, &flagged); err != nil {
		t.Fatal(err)
	}
	if listID != "digest.example.org" || inReplyTo != "parent@example.org" {
		t.Errorf("immutable headers clobbered: list_id=%q in_reply_to=%q", listID, inReplyTo)
	}
	if seen != 1 || flagged != 1 {
		t.Errorf("flags not updated: seen=%d flagged=%d", seen, flagged)
	}
}
