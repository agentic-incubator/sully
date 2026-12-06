package query

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/store"
)

// Mail that left the folder the index had it in is put aside under "(elsewhere)" until a sync finds it
// again; most of it was deleted. Nothing may list, count or search it meanwhile. The test adds a few
// made-up mails about Zanzibar to the mailbox, checks that every method finds them, has them leave
// their folders, and checks that every method has stopped finding them.

var (
	pat      = bridge.Address{Name: "Pat Vance", Email: "pat@wingtip.example"}
	zanzibar = bridge.Address{Name: "Zanzibar Weekly", Email: "news@zanzibar-weekly.example"}
)

// addZanzibar adds the mail that will leave and returns its Message-IDs.
func addZanzibar(mb *mailbox) []string {
	mb.t.Helper()
	var ids []string
	put := func(m msg) {
		mb.t.Helper()
		mb.put(m)
		ids = append(ids, m.id)
	}
	// A conversation of two, the latest unanswered: it needs Dana.
	put(msg{account: "g", folder: "INBOX", id: "z1@wingtip.example", from: pat, to: []bridge.Address{dana}, subject: "Zanzibar ferry tickets",
		at: ago(3 * time.Hour), topic: topicKitchen + 1, atts: []bridge.Attachment{pdf("zanzibar-tickets.pdf", 70_000)}})
	put(msg{account: "g", folder: "INBOX", id: "z2@wingtip.example", from: pat, to: []bridge.Address{dana}, subject: "Re: Zanzibar ferry tickets",
		at: ago(2 * time.Hour), replyTo: "z1@wingtip.example"})
	// Dana asked three days ago and Pat has not answered: Dana is waiting.
	put(msg{account: "g", folder: "[Gmail]/Sent Mail", id: "z3@example.com", from: dana, to: []bridge.Address{pat}, subject: "Zanzibar visa question",
		at: ago(3 * day), seen: true})
	// A weekly newsletter.
	for i := range 3 {
		put(msg{account: "g", folder: "INBOX", id: fmt.Sprintf("zw%d@zanzibar-weekly.example", i), from: zanzibar, to: []bridge.Address{dana},
			subject: fmt.Sprintf("Zanzibar Weekly: issue %d", 9-i), at: ago(4*time.Hour + time.Duration(i)*7*day),
			listID: "<news.zanzibar-weekly.example>", unsub: "<https://zanzibar-weekly.example/leave>"})
	}
	return ids
}

// leave has the given mails leave their folders, the way a sync notices it: the folder's listing no
// longer holds them.
func (mb *mailbox) leave(messageIDs []string) {
	mb.t.Helper()
	for _, folder := range []string{"g:INBOX", "g:[Gmail]/Sent Mail"} {
		f := mb.folders[folder]
		var still []string
		rows, err := mb.db.Reader().Query(`SELECT message_id_hdr FROM message WHERE folder_id = ?`, f.ID)
		if err != nil {
			mb.t.Fatal(err)
		}
		for rows.Next() {
			var key string
			if err := rows.Scan(&key); err != nil {
				mb.t.Fatal(err)
			}
			if !slices.Contains(messageIDs, key) {
				still = append(still, key)
			}
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			mb.t.Fatal(err)
		}
		if _, err := mb.db.MarkLeftFolder(ctx, mb.accounts["g"].ID, f.ID, still); err != nil {
			mb.t.Fatal(err)
		}
	}
	if err := mb.db.RebuildSenderStats(ctx); err != nil {
		mb.t.Fatal(err)
	}
}

// zanzibarSeen returns the name of every way of asking that turns up one of the Zanzibar mails.
func zanzibarSeen(t *testing.T, mb *mailbox, e *Engine) []string {
	t.Helper()
	var seen []string
	note := func(name string, found bool) {
		if found {
			seen = append(seen, name)
		}
	}
	about := func(ms []MessageSummary) bool {
		return slices.ContainsFunc(ms, func(m MessageSummary) bool { return strings.Contains(m.Subject, "Zanzibar") })
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	byWords, err := e.Search(ctx, SearchRequest{Query: "zanzibar", Limit: 50})
	must(err)
	note("search by words", about(byWords))
	byMeaning, err := e.Search(ctx, SearchRequest{Query: "contractor", Limit: 50}) // no filter: the vectors alone
	must(err)
	note("search by meaning", about(byMeaning))
	listed, err := e.Search(ctx, SearchRequest{Filters: Filters{From: "pat@wingtip.example"}})
	must(err)
	note("search by filter", about(listed))
	filtered, err := e.Search(ctx, SearchRequest{Query: "contractor", Filters: Filters{Account: "gmail"}, Limit: 50})
	must(err)
	note("search by meaning with a filter", about(filtered))

	similar, err := e.Similar(ctx, mb.id("k1@northwind.example"), 20)
	must(err)
	note("similar", about(similar))

	thread, err := e.Thread(ctx, threadOf(t, mb, "z1@wingtip.example"))
	if err != nil && !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	note("thread", about(thread))

	w, err := e.Window(ctx, ago(day), fixedNow)
	must(err)
	note("window: personal", about(w.Personal.Messages))
	note("window: bulk", about(w.Bulk.Messages))
	note("window: new senders", slices.ContainsFunc(w.NewSenders, func(s NewSender) bool { return s.Email == pat.Email || s.Email == zanzibar.Email }))
	note("window: threads moved", slices.ContainsFunc(w.ThreadsMoved, func(m ThreadMove) bool { return strings.Contains(m.Subject, "Zanzibar") }))

	needs, err := e.NeedsYou(ctx, LoopOptions{})
	must(err)
	note("needs you", slices.ContainsFunc(needs, func(l Loop) bool { return strings.Contains(l.Subject, "Zanzibar") }))
	waiting, err := e.WaitingOn(ctx, 0)
	must(err)
	note("waiting on", slices.ContainsFunc(waiting, func(l Loop) bool { return strings.Contains(l.Subject, "Zanzibar") }))

	subs, err := e.Subscriptions(ctx, SubFilters{Limit: maxLimit})
	must(err)
	note("subscriptions", slices.ContainsFunc(subs, func(s Subscription) bool { return s.Email == zanzibar.Email }))
	senders, err := e.Senders(ctx, SenderFilters{Limit: maxLimit})
	must(err)
	note("senders", slices.ContainsFunc(senders, func(s Sender) bool { return s.Email == pat.Email || s.Email == zanzibar.Email }))
	recent, err := e.Senders(ctx, SenderFilters{Since: ago(30 * day), Limit: maxLimit})
	must(err)
	note("senders in a window", slices.ContainsFunc(recent, func(s Sender) bool { return s.Email == pat.Email || s.Email == zanzibar.Email }))

	files, err := e.Attachments(ctx, AttachmentFilters{Name: "zanzibar"})
	must(err)
	note("attachments", len(files) > 0)

	for _, group := range []string{"sender", "domain", "folder", "label", "month"} {
		rows, err := e.Stats(ctx, group, Range{})
		must(err)
		note("stats by "+group, slices.ContainsFunc(rows, func(r StatRow) bool {
			return strings.Contains(r.Key, "wingtip") || strings.Contains(r.Key, "zanzibar") || r.Key == store.ElsewherePath
		}))
	}
	return seen
}

func threadOf(t *testing.T, mb *mailbox, messageID string) int64 {
	t.Helper()
	var id int64
	if err := mb.db.Reader().QueryRow(`SELECT coalesce(thread_id, 0) FROM message WHERE id = ?`, mb.id(messageID)).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestMailThatLeftItsFolderIsNotShown(t *testing.T) {
	mb := newMailbox(t)
	e := mb.engine(Options{})

	// What the mailbox counts without the Zanzibar mail.
	count := func() (total, month int) {
		t.Helper()
		w, err := e.Window(ctx, ago(400*day), fixedNow)
		if err != nil {
			t.Fatal(err)
		}
		rows, err := e.Stats(ctx, "month", Range{})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			month += r.Count
		}
		return w.Total, month
	}
	totalBefore, monthBefore := count()

	left := addZanzibar(mb)
	if err := mb.db.RebuildSenderStats(ctx); err != nil {
		t.Fatal(err)
	}
	// While the mail is in its folders, every way of asking finds it (so the checks below mean something).
	wantSeen := []string{
		"search by words", "search by meaning", "search by filter", "search by meaning with a filter", "similar", "thread",
		"window: personal", "window: bulk", "window: new senders", "window: threads moved", "needs you", "waiting on",
		"subscriptions", "senders", "senders in a window", "attachments", "stats by sender", "stats by domain",
	}
	if got := zanzibarSeen(t, mb, e); !slices.Equal(got, wantSeen) {
		t.Fatalf("with the mail in its folders it turns up in\n%q\nwant\n%q", got, wantSeen)
	}
	if total, month := count(); total != totalBefore+len(left) || month != monthBefore+len(left) {
		t.Fatalf("with the mail in its folders: %d in the window and %d by month, want %d more than %d and %d",
			total, month, len(left), totalBefore, monthBefore)
	}

	mb.leave(left)
	for _, id := range left {
		if got := mb.folderOf(mb.id(id)); got != store.ElsewherePath {
			t.Fatalf("%s is in %q, want it put aside", id, got)
		}
	}
	if got := zanzibarSeen(t, mb, e); len(got) != 0 {
		t.Errorf("mail that left its folder still turns up in %q", got)
	}
	if total, month := count(); total != totalBefore || month != monthBefore {
		t.Errorf("mail that left its folder is still counted: %d in the window (want %d), %d by month (want %d)",
			total, totalBefore, month, monthBefore)
	}
	// The window's counts per account and its attachment counts leave it out as well.
	w, err := e.Window(ctx, ago(day), fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	clean := newMailbox(t).engine(Options{})
	want, err := clean.Window(ctx, ago(day), fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(w.Accounts) != fmt.Sprint(want.Accounts) || fmt.Sprint(w.AttachmentsReceived) != fmt.Sprint(want.AttachmentsReceived) ||
		w.Total != want.Total || w.InInbox != want.InInbox {
		t.Errorf("the window counts\n%+v %+v\nwant what a mailbox that never had the mail counts\n%+v %+v",
			w.Accounts, w.AttachmentsReceived, want.Accounts, want.AttachmentsReceived)
	}

	// A caller that already holds an id still gets an answer, and is told where the mail is.
	m, err := e.Message(ctx, mb.id("z1@wingtip.example"))
	if err != nil || m.Folder != store.ElsewherePath {
		t.Errorf("Message = %+v, %v; want it answered, in %q", m, err, store.ElsewherePath)
	}
	// A conversation with nothing left to show is not found.
	if _, err := e.Thread(ctx, threadOf(t, mb, "z1@wingtip.example")); !errors.Is(err, ErrNotFound) {
		t.Errorf("a conversation whose every mail left: err = %v, want ErrNotFound", err)
	}

	// A sync that finds one of them in a real folder puts it right, and it is shown again.
	back := bridge.Message{
		AccountRef: "g", FolderRef: "g:2026/12", Ref: "ref-z2-moved", MessageID: "z2@wingtip.example", InReplyTo: "z1@wingtip.example",
		References: []string{"z1@wingtip.example"}, Date: ago(2 * time.Hour), Received: ago(2 * time.Hour),
		Subject: "Re: Zanzibar ferry tickets", From: pat, To: []bridge.Address{dana}, Size: 2048,
	}
	if _, created, err := mb.db.UpsertMessage(ctx, mb.accounts["g"].ID, back, "", fixedNow); err != nil || created {
		t.Fatalf("recording the mail again: created %v, %v", created, err)
	}
	found, err := e.Search(ctx, SearchRequest{Query: "zanzibar", Limit: 50})
	if err != nil || len(found) != 1 || found[0].ID != mb.id("z2@wingtip.example") || found[0].Folder != "2026/12" {
		t.Errorf("after it was seen in a real folder the search finds %v, %v; want that one mail in 2026/12", subjects(found), err)
	}
	thread, err := e.Thread(ctx, threadOf(t, mb, "z1@wingtip.example"))
	if err != nil || len(thread) != 1 || thread[0].ID != mb.id("z2@wingtip.example") {
		t.Errorf("the conversation now shows %v, %v; want the one mail that is back", subjects(thread), err)
	}
}

// A reply the person wrote still counts as a reply after it left the Sent folder: the conversation does
// not start needing an answer again because the answer was tidied away.
func TestAReplyThatLeftItsFolderIsStillAReply(t *testing.T) {
	mb := newMailbox(t)
	e := mb.engine(Options{})
	needs := func() []string {
		t.Helper()
		loops, err := e.NeedsYou(ctx, LoopOptions{})
		if err != nil {
			t.Fatal(err)
		}
		out := make([]string, len(loops))
		for i, l := range loops {
			out[i] = l.Subject
		}
		return out
	}
	before := needs()
	if slices.Contains(before, "Paint colours") {
		t.Fatalf("the fixture changed: Dana answered Priya about the paint, yet it needs her: %q", before)
	}
	mb.leave([]string{"p2@example.com"}) // Dana's answer
	if got := needs(); !slices.Equal(got, before) {
		t.Errorf("after the answer left the Sent folder, needs-you lists %q, want it unchanged: %q", got, before)
	}
	senders, err := e.Senders(ctx, SenderFilters{Domain: "northwind.example"})
	if err != nil || len(senders) != 1 || !senders[0].YouReplied {
		t.Errorf("senders = %+v, %v; want Priya, answered", senders, err)
	}
}
