package applemail

import (
	"os"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/applemail/applemailtest"
)

// richMessage has every header the listing reads from the file, so a difference in any of them shows.
func richMessage(account, mailbox string, n int) applemailtest.Message {
	return applemailtest.Message{
		Account: account, Mailbox: mailbox,
		MessageID: "news-" + strconv.Itoa(n) + "@lists.example.com",
		Subject:   "Weekly news " + strconv.Itoa(n),
		From:      "news@lists.example.com", FromName: "Example News",
		To:   []string{applemailtest.OutlookAddress},
		Date: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC).Add(time.Duration(n) * time.Minute),
		Headers: map[string]string{
			"In-Reply-To":           "<earlier-" + strconv.Itoa(n) + "@lists.example.com>",
			"References":            "<first@lists.example.com> <earlier-" + strconv.Itoa(n) + "@lists.example.com>",
			"List-Id":               "Example News <news.lists.example.com>",
			"List-Unsubscribe":      "<https://lists.example.com/u/" + strconv.Itoa(n) + ">",
			"List-Unsubscribe-Post": "List-Unsubscribe=One-Click",
			"Precedence":            "bulk",
			"Auto-Submitted":        "auto-generated",
			"Reply-To":              "Help Desk <help@lists.example.com>, other@lists.example.com",
			"Sender":                "Bounces <bounces@lists.example.com>",
		},
	}
}

func listAll(t testing.TB, b *Bridge, account string) []bridge.Message {
	t.Helper()
	var out []bridge.Message
	cursor := ""
	for {
		page, err := b.Messages(ctx, bridge.ListQuery{AccountRef: account, Cursor: cursor, Limit: 7})
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, page.Messages...)
		cursor = page.Next
		if page.Done {
			return out
		}
	}
}

// TestUnchangedMessageListsTheSame: sully's index fingerprints every listed message, so a message
// that has not changed must come back exactly as before, whether its headers were read from the file
// or remembered. It is also compared with a bridge that never remembers anything.
func TestUnchangedMessageListsTheSame(t *testing.T) {
	var ids []int64
	f := newFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) {
		for n := range 12 {
			ids = append(ids, md.AddMessage(richMessage(applemailtest.OutlookAccount, "Inbox", n)))
		}
		// A Gmail message is stored in All Mail and listed in the Inbox; its file is in All Mail.
		md.AddMessage(applemailtest.Message{Labels: []string{"INBOX"}, Subject: "Gmail one", Headers: map[string]string{"List-Id": "<g.example.com>"}})
	})
	fresh, err := New(Options{MailDir: f.md.Dir, AccountsDB: f.md.AccountsDB, Runner: f.runner})
	if err != nil {
		t.Fatal(err)
	}
	fresh.headers.off = true
	t.Cleanup(func() { _ = fresh.Close() })

	for _, account := range []string{applemailtest.OutlookAccount, applemailtest.GmailAccount} {
		first := listAll(t, f.b, account)
		second := listAll(t, f.b, account)
		never := listAll(t, fresh, account)
		if !reflect.DeepEqual(first, second) {
			t.Errorf("%s: the second listing differs from the first:\n%+v\n%+v", account, first, second)
		}
		if !reflect.DeepEqual(first, never) {
			t.Errorf("%s: a listing with remembered headers differs from one that reads every file:\n%+v\n%+v", account, first, never)
		}
		if first[0].ListID == "" {
			t.Fatalf("%s: the headers were not read at all: %+v", account, first[0])
		}
	}
	if n := f.b.headers.size(); n != len(ids)+1 {
		t.Errorf("remembered %d messages, want %d", n, len(ids)+1)
	}

	// A message handed out shares nothing with what is remembered.
	again := listAll(t, f.b, applemailtest.OutlookAccount)
	again[0].References[0] = "changed"
	again[0].ReplyTo[0].Email = "changed"
	again[0].Sender.Email = "changed"
	if third := listAll(t, f.b, applemailtest.OutlookAccount); third[0].References[0] == "changed" || third[0].ReplyTo[0].Email == "changed" || third[0].Sender.Email == "changed" {
		t.Error("changing a listed message changed what the bridge remembers")
	}
}

// TestRepeatListingReadsNoFiles: once a message's file has been read, listing it again does not
// open the file. The files are taken away to prove it; the listing still carries their headers.
func TestRepeatListingReadsNoFiles(t *testing.T) {
	var ids []int64
	f := newFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) {
		for n := range 5 {
			ids = append(ids, md.AddMessage(richMessage(applemailtest.OutlookAccount, "Inbox", n)))
		}
	})
	first := listAll(t, f.b, applemailtest.OutlookAccount)
	for _, id := range ids {
		if err := os.Remove(f.md.EmlxPath(applemailtest.OutlookAccount, "Inbox", id, false)); err != nil {
			t.Fatal(err)
		}
	}
	if second := listAll(t, f.b, applemailtest.OutlookAccount); !reflect.DeepEqual(first, second) {
		t.Errorf("without the files the listing changed:\n%+v\n%+v", first, second)
	}
}

// TestHeaderMemoryFollowsTheRow: what is remembered is used only while the index row is the same, a
// message whose file arrives later gets its headers then, and a partial file is read again.
func TestHeaderMemoryFollowsTheRow(t *testing.T) {
	var later, partial, reused int64
	f := newFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) {
		m := richMessage(applemailtest.OutlookAccount, "Inbox", 1)
		m.NoFile = true
		later = md.AddMessage(m)
		p := richMessage(applemailtest.OutlookAccount, "Inbox", 2)
		p.Partial = true
		partial = md.AddMessage(p)
		reused = md.AddMessage(richMessage(applemailtest.OutlookAccount, "Inbox", 3))
	})
	byRef := func() map[string]bridge.Message {
		out := map[string]bridge.Message{}
		for _, m := range listAll(t, f.b, applemailtest.OutlookAccount) {
			out[m.Ref] = m
		}
		return out
	}
	got := byRef()
	if got[itoa(later)].ListID != "" || got[itoa(partial)].ListID == "" {
		t.Fatalf("first listing: %+v", got)
	}

	// Mail downloads the missing message: its headers show on the next listing.
	f.md.WriteEmlx(applemailtest.OutlookAccount, "Inbox", later, []byte("Message-ID: <news-1@lists.example.com>\r\nList-Id: <late.example.com>\r\n\r\nhi\r\n"), false)
	if got := byRef(); got[itoa(later)].ListID != "late.example.com" {
		t.Errorf("a file that arrived later was not read: %+v", got[itoa(later)])
	}
	// The partial file was not remembered: it is read again (here it has become a whole one).
	f.md.WriteEmlx(applemailtest.OutlookAccount, "Inbox", partial, []byte("Message-ID: <news-2@lists.example.com>\r\nList-Id: <whole.example.com>\r\n\r\nhi\r\n"), false)
	if got := byRef(); got[itoa(partial)].ListID != "whole.example.com" {
		t.Errorf("a partial file was remembered: %+v", got[itoa(partial)])
	}
	// Mail gives the row a new Message-ID (as if the number were reused for another message): the
	// remembered headers no longer apply and the file is read again.
	f.md.Exec(`UPDATE message_global_data SET message_id_header = '<other@example.com>' WHERE ROWID = (SELECT global_message_id FROM messages WHERE ROWID = ?)`, reused)
	f.md.WriteEmlx(applemailtest.OutlookAccount, "Inbox", reused, []byte("Message-ID: <other@example.com>\r\nList-Id: <other.example.com>\r\n\r\nhi\r\n"), false)
	if got := byRef(); got[itoa(reused)].ListID != "other.example.com" {
		t.Errorf("headers remembered for another message were used: %+v", got[itoa(reused)])
	}
}

// BenchmarkRepeatListing lists a 2,000-message Inbox again and again, as the watcher does, with and
// without remembered header reads.
func BenchmarkRepeatListing(b *testing.B) {
	md := applemailtest.NewMailDir(b, applemailtest.VariantMacOS26)
	for n := range 2000 {
		md.AddMessage(richMessage(applemailtest.OutlookAccount, "Inbox", n))
	}
	for _, remember := range []bool{true, false} {
		name := "remembered"
		if !remember {
			name = "read-every-file"
		}
		b.Run(name, func(b *testing.B) {
			br, err := New(Options{MailDir: md.Dir, AccountsDB: md.AccountsDB, Runner: &stateRunner{state: md.FakeMail()}})
			if err != nil {
				b.Fatal(err)
			}
			defer func() { _ = br.Close() }()
			br.headers.off = !remember
			folder := md.MailboxURL(applemailtest.OutlookAccount, "Inbox")
			list := func() {
				if _, err := br.Messages(ctx, bridge.ListQuery{AccountRef: applemailtest.OutlookAccount, FolderRef: folder, Limit: maxPageSize}); err != nil {
					b.Fatal(err)
				}
			}
			list() // the first listing reads every file either way
			for b.Loop() {
				list()
			}
		})
	}
}
