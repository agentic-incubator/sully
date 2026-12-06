package thunderbird_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/thunderbird"
	"github.com/agentic-incubator/sully/internal/bridge/thunderbird/thunderbirdtest"
	"github.com/agentic-incubator/sully/internal/bridge/thunderbird/wire"
)

const (
	gmail   = "account1"
	outlook = "account2"
	other   = "account3"
)

// clock is a clock the test moves by hand. It starts the day after the newest made-up message.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

type fixture struct {
	t     *testing.T
	addon *thunderbirdtest.FakeAddon
	b     *thunderbird.Bridge
	clock *clock
	ctx   context.Context
}

func setup(t *testing.T) *fixture {
	t.Helper()
	a := thunderbirdtest.NewFakeAddon(t)
	c := &clock{now: time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)}
	o := a.Options()
	o.Now = c.Now
	b, err := thunderbird.New(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return &fixture{t: t, addon: a, b: b, clock: c, ctx: ctx}
}

// readAll reads an account (or one folder) from a cursor to the end, with pages of limit.
func (f *fixture) readAll(account, folderRef, cursor string, limit int) (msgs []bridge.Message, next string) {
	f.t.Helper()
	for range 1000 {
		page, err := f.b.Messages(f.ctx, bridge.ListQuery{AccountRef: account, FolderRef: folderRef, Cursor: cursor, Limit: limit})
		if err != nil {
			f.t.Fatalf("Messages: %v", err)
		}
		if limit > 0 && len(page.Messages) > limit {
			f.t.Fatalf("a page of %d messages, more than the %d asked for", len(page.Messages), limit)
		}
		msgs = append(msgs, page.Messages...)
		if page.Done {
			return msgs, page.Next
		}
		if page.Next == cursor {
			f.t.Fatal("more mail is said to be waiting but the cursor did not change")
		}
		if len(page.Messages) == 0 {
			f.t.Fatal("an empty page that is not the last one")
		}
		cursor = page.Next
	}
	f.t.Fatal("the listing never ended")
	return nil, ""
}

func ids(msgs []bridge.Message) []string {
	out := make([]string, len(msgs))
	for i, m := range msgs {
		out[i] = m.MessageID
	}
	return out
}

func byID(t *testing.T, msgs []bridge.Message, id string) bridge.Message {
	t.Helper()
	for _, m := range msgs {
		if m.MessageID == id {
			return m
		}
	}
	t.Fatalf("no message %s among %v", id, ids(msgs))
	return bridge.Message{}
}

func TestClient(t *testing.T) {
	f := setup(t)
	if f.b.Client() != bridge.ClientThunderbird {
		t.Errorf("Client() = %q", f.b.Client())
	}
}

func TestAccounts(t *testing.T) {
	f := setup(t)
	got, err := f.b.Accounts(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []bridge.Account{
		{Ref: gmail, Client: bridge.ClientThunderbird, Provider: bridge.ProviderGmail, Email: "dana.reyes@example.com", Name: "Dana at home"},
		{Ref: outlook, Client: bridge.ClientThunderbird, Provider: bridge.ProviderOutlook, Email: "dana@contoso.example", Name: "Dana at Contoso"},
		{Ref: other, Client: bridge.ClientThunderbird, Provider: bridge.ProviderOther, Email: "dana@fabrikam.example", Name: "Dana at Fabrikam"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Accounts =\n%+v\nwant (Local Folders left out)\n%+v", got, want)
	}
}

func TestFolders(t *testing.T) {
	f := setup(t)
	got, err := f.b.Folders(f.ctx, gmail)
	if err != nil {
		t.Fatal(err)
	}
	roles := map[string]string{}
	for _, folder := range got {
		roles[folder.Path] = folder.Role
		if folder.AccountRef != gmail || folder.Ref != gmail+":/"+folder.Path {
			t.Errorf("folder %q has AccountRef %q and Ref %q", folder.Path, folder.AccountRef, folder.Ref)
		}
	}
	want := map[string]string{
		"INBOX": bridge.RoleInbox, "[Gmail]": bridge.RoleOther, "[Gmail]/All Mail": bridge.RoleAll,
		"[Gmail]/Sent Mail": bridge.RoleSent, "[Gmail]/Drafts": bridge.RoleDrafts, "[Gmail]/Spam": bridge.RoleJunk,
		"[Gmail]/Trash": bridge.RoleTrash, "[Gmail]/Trash/2026": bridge.RoleOther, "Receipts": bridge.RoleOther,
		"2026": bridge.RoleOther, "2026/11": bridge.RoleYearMonth,
	}
	if !reflect.DeepEqual(roles, want) {
		t.Errorf("roles =\n%v\nwant\n%v", roles, want)
	}

	o, err := f.b.Folders(f.ctx, outlook)
	if err != nil {
		t.Fatal(err)
	}
	for _, folder := range o {
		if folder.Path == "Archive" && folder.Role != bridge.RoleArchive {
			t.Errorf("Outlook's Archive has role %q", folder.Role)
		}
	}
	x, err := f.b.Folders(f.ctx, other)
	if err != nil {
		t.Fatal(err)
	}
	for _, folder := range x {
		if folder.Path == "Saved Search" {
			t.Error("a saved search was listed as a folder")
		}
	}
	if _, err := f.b.Folders(f.ctx, "account99"); !errors.Is(err, bridge.ErrNotFound) {
		t.Errorf("an unknown account: %v, want ErrNotFound", err)
	}
	if _, err := f.b.Folders(f.ctx, ""); !errors.Is(err, bridge.ErrNotFound) {
		t.Errorf("no account: %v, want ErrNotFound", err)
	}
}

func TestMessagesWholeAccount(t *testing.T) {
	f := setup(t)
	msgs, next := f.readAll(gmail, "", "", 0)
	want := []string{
		"g6.archived@lists.example.org",        // 20 Oct, only in All Mail
		"g5.filed@mail.contoso.example",        // 3 Nov, in 2026/11
		"g3.receipt@shop.fabrikam.example",     // 15 Nov, in Receipts
		"g1.invoice@mail.acme.example",         // 28 Nov, in the Inbox
		"g2.newsletter@news.northwind.example", // 1 Dec 07:00, Inbox
		"g9.notlocal@mail.contoso.example",     // 1 Dec 07:00, Inbox (same time: ordered by id)
		"g4.reply@example.com",                 // 2 Dec, Sent
	}
	if got := ids(msgs); !reflect.DeepEqual(got, want) {
		t.Fatalf("messages = %v\nwant     = %v (oldest first, each once, no Junk, none without a Message-ID)", got, want)
	}
	if next == "" {
		t.Error("the last page has no cursor to keep")
	}
	folders, err := f.b.Folders(f.ctx, gmail)
	if err != nil {
		t.Fatal(err)
	}
	known := map[string]string{}
	for _, folder := range folders {
		known[folder.Ref] = folder.Path
	}
	wantPath := map[string]string{
		"g6.archived@lists.example.org": "[Gmail]/All Mail", "g5.filed@mail.contoso.example": "2026/11",
		"g3.receipt@shop.fabrikam.example": "Receipts", "g1.invoice@mail.acme.example": "INBOX",
		"g4.reply@example.com": "[Gmail]/Sent Mail",
	}
	for _, m := range msgs {
		path, ok := known[m.FolderRef]
		if !ok {
			t.Errorf("%s is in %q, which Folders() does not list", m.MessageID, m.FolderRef)
		}
		if w, check := wantPath[m.MessageID]; check && path != w {
			t.Errorf("%s is reported in %q, want %q", m.MessageID, path, w)
		}
		if m.Ref != m.MessageID || m.AccountRef != gmail {
			t.Errorf("%s: Ref %q, AccountRef %q", m.MessageID, m.Ref, m.AccountRef)
		}
		if !m.Received.Equal(m.Date) || m.Date.IsZero() {
			t.Errorf("%s: Date %v, Received %v", m.MessageID, m.Date, m.Received)
		}
	}

	g1 := byID(t, msgs, "g1.invoice@mail.acme.example")
	wantG1 := bridge.Message{
		AccountRef: gmail, FolderRef: gmail + ":/INBOX", Ref: g1.Ref, MessageID: "g1.invoice@mail.acme.example",
		Date: time.Date(2026, 11, 28, 8, 15, 0, 0, time.UTC), Received: time.Date(2026, 11, 28, 8, 15, 0, 0, time.UTC),
		Subject: "Your November invoice from Acme",
		From:    bridge.Address{Name: "Acme Billing", Email: "billing@acme.example"},
		To:      []bridge.Address{{Name: "Dana Reyes", Email: "dana.reyes@example.com"}},
		Size:    18250, Seen: false, Flagged: true,
		ListID:              "Acme billing notices <billing.acme.example>",
		ListUnsubscribe:     "<https://acme.example/unsubscribe?u=4711>, <mailto:leave@acme.example>",
		ListUnsubscribePost: true,
		Precedence:          "bulk",
	}
	if !reflect.DeepEqual(g1, wantG1) {
		t.Errorf("g1 =\n%+v\nwant\n%+v", g1, wantG1)
	}
	g4 := byID(t, msgs, "g4.reply@example.com")
	if g4.InReplyTo != "g1.invoice@mail.acme.example" ||
		!reflect.DeepEqual(g4.References, []string{"g0.first@mail.acme.example", "g1.invoice@mail.acme.example"}) ||
		!reflect.DeepEqual(g4.ReplyTo, []bridge.Address{{Name: "Dana Reyes", Email: "dana.reyes@example.com"}}) || !g4.Seen {
		t.Errorf("g4 = %+v", g4)
	}
	if g2 := byID(t, msgs, "g2.newsletter@news.northwind.example"); g2.ListID != "<weekly.news.northwind.example>" || g2.AutoSubmitted != "auto-generated" {
		t.Errorf("g2 = %+v", g2)
	}
	// A message whose headers Thunderbird cannot read keeps what the list gave.
	if g9 := byID(t, msgs, "g9.notlocal@mail.contoso.example"); g9.Subject != "Your itinerary" || len(g9.Cc) != 1 || g9.ListID != "" {
		t.Errorf("g9 = %+v", g9)
	}
	// On the first read, only recent mail gets the second look: g6 is older than 30 days.
	if g6 := byID(t, msgs, "g6.archived@lists.example.org"); g6.ListID != "" {
		t.Errorf("g6 is from October and should not have been asked about again; ListID = %q", g6.ListID)
	}
	if got := f.addon.Count(wire.OpGet); got != 5 {
		t.Errorf("%d messages got a second look, want 5 (all but the two older than 30 days)", got)
	}

	// The Outlook account, with a sender header.
	o, _ := f.readAll(outlook, "", "", 0)
	if got, want := ids(o), []string{"o1.meeting@contoso.example", "o2.report@contoso.example", "o3.sent@contoso.example"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Outlook messages = %v, want %v (nothing from Deleted Items)", got, want)
	}
	o1 := byID(t, o, "o1.meeting@contoso.example")
	if o1.Sender == nil || *o1.Sender != (bridge.Address{Name: "Calendar", Email: "calendar@contoso.example"}) {
		t.Errorf("o1.Sender = %+v", o1.Sender)
	}
	if len(o1.Cc) != 1 || o1.Cc[0].Email != "team@contoso.example" {
		t.Errorf("o1.Cc = %+v", o1.Cc)
	}
}

func TestMessagesPages(t *testing.T) {
	f := setup(t)
	whole, _ := f.readAll(gmail, "", "", 0)
	for _, limit := range []int{1, 2, 3, 6, 7, 500, 100000} {
		t.Run(fmt.Sprintf("pages of %d", limit), func(t *testing.T) {
			f := setup(t)
			got, _ := f.readAll(gmail, "", "", limit)
			if !reflect.DeepEqual(ids(got), ids(whole)) {
				t.Errorf("read in pages: %v\nread at once:  %v", ids(got), ids(whole))
			}
		})
	}
}

func TestMessagesCursor(t *testing.T) {
	f := setup(t)
	_, cursor := f.readAll(gmail, "", "", 3)
	gets := f.addon.Count(wire.OpGet)

	t.Run("nothing new: nothing is handed over twice", func(t *testing.T) {
		f.clock.add(time.Minute)
		msgs, next := f.readAll(gmail, "", cursor, 3)
		if len(msgs) != 0 {
			t.Errorf("got %v again", ids(msgs))
		}
		if f.addon.Count(wire.OpGet) != gets {
			t.Error("mail that was already read got a second look again")
		}
		cursor = next
	})

	t.Run("new mail is handed over once, with its headers", func(t *testing.T) {
		f.clock.add(time.Minute)
		f.addon.Deliver(gmail, "INBOX", thunderbirdtest.Message{
			ID: "n1.new@lists.example.org", Date: f.clock.Now().Add(-10 * time.Second), Author: "Garden Club <club@lists.example.org>",
			To: []string{"dana.reyes@example.com"}, Subject: "December meeting",
			Headers: map[string][]string{"List-Id": {"<club.lists.example.org>"}},
		})
		f.clock.add(time.Minute)
		msgs, next := f.readAll(gmail, "", cursor, 3)
		if got := ids(msgs); !reflect.DeepEqual(got, []string{"n1.new@lists.example.org"}) {
			t.Fatalf("got %v, want only the new message", got)
		}
		if msgs[0].ListID != "<club.lists.example.org>" || msgs[0].FolderRef != gmail+":/INBOX" {
			t.Errorf("the new message = %+v", msgs[0])
		}
		again, next2 := f.readAll(gmail, "", next, 3)
		if len(again) != 0 {
			t.Errorf("got %v a second time", ids(again))
		}
		cursor = next2
	})

	t.Run("mail that arrives late, dated before the last read, is still found", func(t *testing.T) {
		f.clock.add(time.Hour)
		f.addon.Put(gmail, "INBOX", thunderbirdtest.Message{
			ID: "n2.late@example.org", Date: f.clock.Now().Add(-30 * time.Hour), Author: "Late <late@example.org>", Subject: "Held up on the way",
		})
		msgs, next := f.readAll(gmail, "", cursor, 3)
		if got := ids(msgs); !reflect.DeepEqual(got, []string{"n2.late@example.org"}) {
			t.Errorf("got %v, want the late message", got)
		}
		cursor = next
	})

	t.Run("mail that moved is reported in its new folder", func(t *testing.T) {
		f.clock.add(time.Minute)
		to, err := f.b.EnsureFolder(f.ctx, gmail, "2026/12")
		if err != nil {
			t.Fatal(err)
		}
		ref := bridge.MessageRef{AccountRef: gmail, FolderRef: gmail + ":/INBOX", Ref: "n1.new@lists.example.org"}
		if res, err := f.b.Move(f.ctx, []bridge.MessageRef{ref}, to); err != nil || res[0].Err != nil {
			t.Fatalf("Move: %v, %+v", err, res)
		}
		msgs, next := f.readAll(gmail, "", cursor, 3)
		if len(msgs) != 1 || msgs[0].MessageID != "n1.new@lists.example.org" || msgs[0].FolderRef != gmail+":/2026/12" {
			t.Errorf("got %+v, want the moved message in 2026/12", msgs)
		}
		cursor = next
	})

	t.Run("a cursor of another account or folder is not used", func(t *testing.T) {
		msgs, _ := f.readAll(outlook, "", cursor, 0)
		if len(msgs) != 3 {
			t.Errorf("the Outlook account read with Gmail's cursor gave %d messages, want all 3", len(msgs))
		}
		inbox, _ := f.readAll(gmail, gmail+":/INBOX", cursor, 0)
		if len(inbox) != 4 { // g1, g2, g9 and the late one
			t.Errorf("the Inbox read with the account's cursor gave %v, want its 4 messages", ids(inbox))
		}
	})

	t.Run("a cursor that is not one starts from the beginning", func(t *testing.T) {
		for _, bad := range []string{"garbage", "e30", "eyJ2Ijo5OX0", "!!!"} {
			msgs, _ := f.readAll(outlook, "", bad, 0)
			if len(msgs) != 3 {
				t.Errorf("cursor %q gave %d messages, want all 3", bad, len(msgs))
			}
		}
	})

	t.Run("an empty cursor reads everything again", func(t *testing.T) {
		msgs, _ := f.readAll(gmail, "", "", 0)
		if len(msgs) != 9 {
			t.Errorf("a full read gave %d messages, want 9: %v", len(msgs), ids(msgs))
		}
	})
}

func TestMessagesOneFolder(t *testing.T) {
	f := setup(t)
	msgs, _ := f.readAll(gmail, gmail+":/INBOX", "", 2)
	want := []string{"g1.invoice@mail.acme.example", "g2.newsletter@news.northwind.example", "g9.notlocal@mail.contoso.example"}
	if got := ids(msgs); !reflect.DeepEqual(got, want) {
		t.Errorf("the Inbox = %v, want %v", got, want)
	}
	for _, m := range msgs {
		if m.FolderRef != gmail+":/INBOX" {
			t.Errorf("%s is reported in %q", m.MessageID, m.FolderRef)
		}
	}
	// All Mail is listed as it is when asked for by name.
	all, _ := f.readAll(gmail, gmail+":/[Gmail]/All Mail", "", 0)
	if len(all) != 7 {
		t.Errorf("All Mail = %v, want its 7 messages", ids(all))
	}
	// Reading one folder again is for catching up on flags; it never takes the second look.
	if got := f.addon.Count(wire.OpGet); got != 0 {
		t.Errorf("%d messages got a second look during a folder read, want none", got)
	}

	for name, q := range map[string]bridge.ListQuery{
		"no account":                   {},
		"a folder of another account":  {AccountRef: gmail, FolderRef: outlook + ":/Inbox"},
		"a folder ref that is not one": {AccountRef: gmail, FolderRef: "INBOX"},
		"a folder that is not there":   {AccountRef: gmail, FolderRef: gmail + ":/Nowhere"},
		"an account that is not there": {AccountRef: "account99"},
	} {
		if _, err := f.b.Messages(f.ctx, q); !errors.Is(err, bridge.ErrNotFound) {
			t.Errorf("%s: %v, want ErrNotFound", name, err)
		}
	}
}

func TestBody(t *testing.T) {
	f := setup(t)
	inbox := func(id string) bridge.MessageRef {
		return bridge.MessageRef{AccountRef: gmail, FolderRef: gmail + ":/INBOX", Ref: id, MessageID: id}
	}

	t.Run("plain text is used when the message has it", func(t *testing.T) {
		body, err := f.b.Body(f.ctx, inbox("g1.invoice@mail.acme.example"), 0)
		if err != nil {
			t.Fatal(err)
		}
		want := "Hello Dana,\n\nYour invoice 2026-1107 for 42.00 EUR is ready.\nView it at https://acme.example/invoices/2026-1107\n\nAcme Billing"
		if body.Text != want || body.Truncated {
			t.Errorf("Text = %q, Truncated = %v", body.Text, body.Truncated)
		}
		if !reflect.DeepEqual(body.Links, []string{"https://acme.example/invoices/2026-1107"}) {
			t.Errorf("Links = %v", body.Links)
		}
	})

	t.Run("HTML is turned into text", func(t *testing.T) {
		body, err := f.b.Body(f.ctx, inbox("g2.newsletter@news.northwind.example"), 0)
		if err != nil {
			t.Fatal(err)
		}
		want := "Winter timetable\n\nTrains run every 20 minutes & buses every 10.\n\n- Full timetable (https://news.northwind.example/timetable)\n- Contact: help (mailto:help@northwind.example)"
		if body.Text != want {
			t.Errorf("Text =\n%q\nwant\n%q", body.Text, want)
		}
		if !reflect.DeepEqual(body.Links, []string{"https://news.northwind.example/timetable", "mailto:help@northwind.example"}) {
			t.Errorf("Links = %v", body.Links)
		}
	})

	t.Run("the text is cut at the limit", func(t *testing.T) {
		body, err := f.b.Body(f.ctx, inbox("g1.invoice@mail.acme.example"), 11)
		if err != nil {
			t.Fatal(err)
		}
		if body.Text != "Hello Dana," || !body.Truncated {
			t.Errorf("Text = %q, Truncated = %v", body.Text, body.Truncated)
		}
		if len(body.Links) != 1 {
			t.Errorf("the links of the whole message are still wanted: %v", body.Links)
		}
	})

	t.Run("a message found by its Message-ID alone", func(t *testing.T) {
		body, err := f.b.Body(f.ctx, bridge.MessageRef{FolderRef: gmail + ":/Receipts", MessageID: "<g3.receipt@shop.fabrikam.example>"}, 0)
		if err != nil || !strings.Contains(body.Text, "order 10042") {
			t.Errorf("Body = %+v, %v", body, err)
		}
	})

	t.Run("attachments are not read", func(t *testing.T) {
		body, err := f.b.Body(f.ctx, bridge.MessageRef{AccountRef: outlook, FolderRef: outlook + ":/Inbox", Ref: "o2.report@contoso.example"}, 0)
		if err != nil {
			t.Fatal(err)
		}
		if body.Text != "The weekly report is attached." {
			t.Errorf("Text = %q", body.Text)
		}
	})

	t.Run("a body that is not downloaded", func(t *testing.T) {
		if _, err := f.b.Body(f.ctx, inbox("g9.notlocal@mail.contoso.example"), 0); !errors.Is(err, bridge.ErrBodyNotLocal) {
			t.Errorf("err = %v, want ErrBodyNotLocal", err)
		}
	})

	t.Run("not found", func(t *testing.T) {
		for name, ref := range map[string]bridge.MessageRef{
			"a message that is not there": inbox("nobody@example.org"),
			"the wrong folder":            {AccountRef: gmail, FolderRef: gmail + ":/Receipts", Ref: "g1.invoice@mail.acme.example"},
			"no folder":                   {AccountRef: gmail, Ref: "g1.invoice@mail.acme.example"},
			"no id":                       {AccountRef: gmail, FolderRef: gmail + ":/INBOX"},
			"another account's folder":    {AccountRef: outlook, FolderRef: gmail + ":/INBOX", Ref: "g1.invoice@mail.acme.example"},
		} {
			if _, err := f.b.Body(f.ctx, ref, 0); !errors.Is(err, bridge.ErrNotFound) {
				t.Errorf("%s: %v, want ErrNotFound", name, err)
			}
		}
	})
}

func TestEnsureFolder(t *testing.T) {
	f := setup(t)

	existing, err := f.b.EnsureFolder(f.ctx, gmail, "2026/11")
	if err != nil {
		t.Fatal(err)
	}
	if want := (bridge.Folder{AccountRef: gmail, Ref: gmail + ":/2026/11", Path: "2026/11", Role: bridge.RoleYearMonth}); existing != want {
		t.Errorf("an existing month = %+v, want %+v", existing, want)
	}
	inbox, err := f.b.EnsureFolder(f.ctx, gmail, "INBOX")
	if err != nil || inbox.Role != bridge.RoleInbox || inbox.Ref != gmail+":/INBOX" {
		t.Errorf("the Inbox (an undo asks for it) = %+v, %v", inbox, err)
	}
	before := f.addon.FolderPaths(gmail)

	created, err := f.b.EnsureFolder(f.ctx, gmail, "2027/01")
	if err != nil {
		t.Fatal(err)
	}
	if created.Path != "2027/01" || created.Role != bridge.RoleYearMonth || created.Ref != gmail+":/2027/01" {
		t.Errorf("a new month = %+v", created)
	}
	after := f.addon.FolderPaths(gmail)
	if len(after) != len(before)+2 {
		t.Errorf("folders before: %v\nafter: %v\nwant exactly 2027 and 2027/01 added", before, after)
	}
	listed, _ := f.b.Folders(f.ctx, gmail)
	found := false
	for _, folder := range listed {
		found = found || folder == created
	}
	if !found {
		t.Errorf("Folders() does not list the new folder exactly as EnsureFolder returned it: %+v", created)
	}
	if again, err := f.b.EnsureFolder(f.ctx, gmail, "2027/01"); err != nil || again != created {
		t.Errorf("asking again = %+v, %v", again, err)
	}

	refused := map[string]struct {
		account, path string
		want          error
	}{
		"an ordinary folder that is not there": {gmail, "Receipts/New", bridge.ErrNotFound},
		"a month folder inside Trash":          {gmail, "[Gmail]/Trash/2026/12", thunderbird.ErrRefused},
		"a month folder inside Sent":           {gmail, "[Gmail]/Sent Mail/2026/12", thunderbird.ErrRefused},
		"a broken path":                        {gmail, "2026/../12", thunderbird.ErrRefused},
		"an empty path":                        {gmail, "", thunderbird.ErrRefused},
		"an unknown account":                   {"account99", "2026/12", bridge.ErrNotFound},
		"no account":                           {"", "2026/12", bridge.ErrNotFound},
	}
	for name, tc := range refused {
		if _, err := f.b.EnsureFolder(f.ctx, tc.account, tc.path); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	if got := f.addon.FolderPaths(gmail); !reflect.DeepEqual(got, after) {
		t.Errorf("a refused request created a folder: %v", got)
	}
}

func ref(account, path, id string) bridge.MessageRef {
	return bridge.MessageRef{AccountRef: account, FolderRef: account + ":/" + path, Ref: id, MessageID: id}
}

func TestMove(t *testing.T) {
	f := setup(t)
	month, err := f.b.EnsureFolder(f.ctx, gmail, "2026/12")
	if err != nil {
		t.Fatal(err)
	}

	t.Run("mail from two folders, one result each, in order", func(t *testing.T) {
		refs := []bridge.MessageRef{
			ref(gmail, "INBOX", "g2.newsletter@news.northwind.example"),
			ref(gmail, "Receipts", "g3.receipt@shop.fabrikam.example"),
			ref(gmail, "INBOX", "nobody@example.org"),
			ref(gmail, "INBOX", "g1.invoice@mail.acme.example"),
		}
		res, err := f.b.Move(f.ctx, refs, month)
		if err != nil {
			t.Fatal(err)
		}
		if len(res) != len(refs) {
			t.Fatalf("%d results for %d messages", len(res), len(refs))
		}
		for i, r := range res {
			if r.Ref != refs[i] {
				t.Errorf("result %d is for %+v", i, r.Ref)
			}
		}
		for _, i := range []int{0, 1, 3} {
			if res[i].Err != nil || res[i].NewRef != refs[i].Ref {
				t.Errorf("result %d = %+v, want moved with the same ref", i, res[i])
			}
		}
		if !errors.Is(res[2].Err, bridge.ErrNotFound) || res[2].NewRef != "" {
			t.Errorf("the message that is not there: %+v", res[2])
		}
		if got := f.addon.Where(gmail, "g1.invoice@mail.acme.example"); !reflect.DeepEqual(got, []string{"2026/12", "[Gmail]/All Mail"}) {
			t.Errorf("g1 is now in %v", got)
		}
		if got := f.addon.Where(gmail, "g3.receipt@shop.fabrikam.example"); !reflect.DeepEqual(got, []string{"2026/12", "[Gmail]/All Mail"}) {
			t.Errorf("g3 is now in %v", got)
		}
	})

	t.Run("moving again reports the mail as already there", func(t *testing.T) {
		res, err := f.b.Move(f.ctx, []bridge.MessageRef{ref(gmail, "INBOX", "g1.invoice@mail.acme.example")}, month)
		if err != nil || res[0].Err != nil {
			t.Errorf("res = %+v, err = %v", res, err)
		}
	})

	t.Run("copied, not moved, is an error", func(t *testing.T) {
		// Gmail keeps sent mail in Sent: Thunderbird can only copy it.
		res, err := f.b.Move(f.ctx, []bridge.MessageRef{ref(gmail, "[Gmail]/Sent Mail", "g4.reply@example.com")}, month)
		if err != nil {
			t.Fatal(err)
		}
		if !errors.Is(res[0].Err, thunderbird.ErrCopiedNotMoved) || res[0].NewRef != "" {
			t.Errorf("res = %+v, want ErrCopiedNotMoved", res[0])
		}
		// It is in both folders now, and a second try would not change that: the filer, which
		// knows only package bridge, is told so by bridge.ErrUnsupported and does not ask again.
		if got := f.addon.Where(gmail, "g4.reply@example.com"); !reflect.DeepEqual(got, []string{"2026/12", "[Gmail]/All Mail", "[Gmail]/Sent Mail"}) {
			t.Errorf("g4 is now in %v, want it in the month folder and still in Sent", got)
		}
		if !errors.Is(res[0].Err, bridge.ErrUnsupported) {
			t.Errorf("%v is not a bridge.ErrUnsupported", res[0].Err)
		}
		if !strings.Contains(res[0].Err.Error(), "it is now in both folders") || strings.Contains(res[0].Err.Error(), bridge.ErrUnsupported.Error()) {
			t.Errorf("the error does not say what happened in its own words: %v", res[0].Err)
		}
		for _, other := range []error{bridge.ErrClientNotRunning, bridge.ErrPermission, bridge.ErrNotFound, thunderbird.ErrRefused} {
			if errors.Is(res[0].Err, other) {
				t.Errorf("%v is also %v", res[0].Err, other)
			}
		}
	})

	t.Run("each way a move can go wrong is reported for its message", func(t *testing.T) {
		f.addon.SetMoveOutcome(func(id string) string {
			switch id {
			case "x.stays@example.org":
				return wire.MoveNotMoved
			case "x.lost@example.org":
				return wire.MoveUnconfirmed
			case "x.copied@example.org":
				return wire.MoveCopiedNotMoved
			}
			return ""
		})
		defer f.addon.SetMoveOutcome(nil)
		var refs []bridge.MessageRef
		for _, id := range []string{"x.fine@example.org", "x.stays@example.org", "x.lost@example.org", "x.copied@example.org"} {
			f.addon.Put(gmail, "INBOX", thunderbirdtest.Message{ID: id, Date: f.clock.Now(), Subject: id})
			refs = append(refs, ref(gmail, "INBOX", id))
		}
		res, err := f.b.Move(f.ctx, refs, month)
		if err != nil {
			t.Fatal(err)
		}
		if res[0].Err != nil {
			t.Errorf("the ordinary one: %v", res[0].Err)
		}
		if res[1].Err == nil || !strings.Contains(res[1].Err.Error(), "did not move") {
			t.Errorf("the one that stayed: %v", res[1].Err)
		}
		if res[2].Err == nil || !strings.Contains(res[2].Err.Error(), "not shown up") {
			t.Errorf("the one that got lost: %v", res[2].Err)
		}
		if !errors.Is(res[3].Err, thunderbird.ErrCopiedNotMoved) || !errors.Is(res[3].Err, bridge.ErrUnsupported) {
			t.Errorf("the one that was copied: %v", res[3].Err)
		}
		if got := f.addon.Where(gmail, "x.copied@example.org"); !reflect.DeepEqual(got, []string{"2026/12", "INBOX"}) {
			t.Errorf("the one that was copied is in %v, want both folders", got)
		}
		// The other two may go better another time, so they are ordinary failures: worth a later try.
		for _, i := range []int{1, 2} {
			if errors.Is(res[i].Err, bridge.ErrUnsupported) {
				t.Errorf("result %d (%v) says another try can never help", i, res[i].Err)
			}
		}
		for i := 1; i < 4; i++ {
			if res[i].NewRef != "" {
				t.Errorf("result %d failed but has a new ref", i)
			}
		}
	})

	t.Run("a refs problem is reported for that message only", func(t *testing.T) {
		f.addon.Put(gmail, "INBOX", thunderbirdtest.Message{ID: "y.ok@example.org", Date: f.clock.Now()})
		refs := []bridge.MessageRef{
			{AccountRef: gmail, FolderRef: "", Ref: "y.nowhere@example.org"},
			{AccountRef: gmail, FolderRef: gmail + ":/INBOX"},
			ref(outlook, "Inbox", "o1.meeting@contoso.example"),
			ref(gmail, "INBOX", "y.ok@example.org"),
		}
		res, err := f.b.Move(f.ctx, refs, month)
		if err != nil {
			t.Fatal(err)
		}
		if !errors.Is(res[0].Err, bridge.ErrNotFound) || !errors.Is(res[1].Err, bridge.ErrNotFound) || !errors.Is(res[2].Err, thunderbird.ErrRefused) {
			t.Errorf("results = %+v", res[:3])
		}
		if res[3].Err != nil {
			t.Errorf("the good one: %v", res[3].Err)
		}
		if got := f.addon.Where(outlook, "o1.meeting@contoso.example"); !reflect.DeepEqual(got, []string{"Inbox"}) {
			t.Errorf("mail of another account was touched: %v", got)
		}
	})
}

func TestMoveGuardRails(t *testing.T) {
	f := setup(t)
	g1 := []bridge.MessageRef{ref(gmail, "INBOX", "g1.invoice@mail.acme.example")}
	folders, err := f.b.Folders(f.ctx, gmail)
	if err != nil {
		t.Fatal(err)
	}
	byPath := map[string]bridge.Folder{}
	for _, folder := range folders {
		byPath[folder.Path] = folder
	}

	t.Run("never into Trash, Junk, Drafts or All Mail, and Thunderbird is not even asked", func(t *testing.T) {
		for _, path := range []string{"[Gmail]/Trash", "[Gmail]/Spam", "[Gmail]/Drafts", "[Gmail]/All Mail"} {
			res, err := f.b.Move(f.ctx, g1, byPath[path])
			if !errors.Is(err, thunderbird.ErrRefused) || res != nil {
				t.Errorf("into %s: %+v, %v; want ErrRefused", path, res, err)
			}
		}
		if n := f.addon.Count(wire.OpMove); n != 0 {
			t.Errorf("%d move requests reached Thunderbird", n)
		}
	})

	t.Run("the add-on refuses what a wrong role would let through", func(t *testing.T) {
		// The same folders, described without their role, as a careless caller might.
		for _, path := range []string{"[Gmail]/Trash", "[Gmail]/Spam", "[Gmail]/Drafts", "[Gmail]/All Mail", "[Gmail]/Trash/2026"} {
			to := bridge.Folder{AccountRef: gmail, Ref: gmail + ":/" + path, Path: path, Role: bridge.RoleOther}
			res, err := f.b.Move(f.ctx, g1, to)
			if err != nil {
				t.Fatalf("into %s: %v", path, err)
			}
			if !errors.Is(res[0].Err, thunderbird.ErrRefused) {
				t.Errorf("into %s: %v, want ErrRefused", path, res[0].Err)
			}
			// The rules are fixed, so the filer must not ask again; and a refusal is neither a
			// closed Thunderbird nor a missing permission.
			if !errors.Is(res[0].Err, bridge.ErrUnsupported) || errors.Is(res[0].Err, bridge.ErrClientNotRunning) || errors.Is(res[0].Err, bridge.ErrPermission) {
				t.Errorf("into %s: %v, want a bridge.ErrUnsupported and nothing about the client as a whole", path, res[0].Err)
			}
		}
		if got := f.addon.Where(gmail, "g1.invoice@mail.acme.example"); !reflect.DeepEqual(got, []string{"INBOX", "[Gmail]/All Mail"}) {
			t.Errorf("g1 moved to %v", got)
		}
	})

	t.Run("a folder that cannot be named", func(t *testing.T) {
		for name, to := range map[string]bridge.Folder{
			"nothing":            {},
			"the account":        {AccountRef: gmail},
			"a broken path":      {AccountRef: gmail, Path: "2026/../12"},
			"mismatched ref":     {AccountRef: outlook, Ref: gmail + ":/2026/11", Path: "2026/11"},
			"a folder not there": {AccountRef: gmail, Ref: gmail + ":/2031/01", Path: "2031/01"},
		} {
			res, err := f.b.Move(f.ctx, g1, to)
			failed := err != nil || (len(res) == 1 && res[0].Err != nil)
			if !failed {
				t.Errorf("%s: the move went ahead: %+v", name, res)
			}
		}
	})

	t.Run("an undo may put mail back into the Inbox, Sent or an ordinary folder", func(t *testing.T) {
		month := byPath["2026/11"]
		filed := []bridge.MessageRef{ref(gmail, "2026/11", "g5.filed@mail.contoso.example")}
		for _, back := range []string{"INBOX", "Receipts"} {
			res, err := f.b.Move(f.ctx, filed, byPath[back])
			if err != nil || res[0].Err != nil {
				t.Fatalf("back into %s: %+v, %v", back, res, err)
			}
			if got := f.addon.Where(gmail, "g5.filed@mail.contoso.example"); !reflect.DeepEqual(got, []string{back, "[Gmail]/All Mail"}) {
				t.Errorf("after the undo into %s it is in %v", back, got)
			}
			again := []bridge.MessageRef{ref(gmail, back, "g5.filed@mail.contoso.example")}
			if res, err := f.b.Move(f.ctx, again, month); err != nil || res[0].Err != nil {
				t.Fatalf("filing again: %+v, %v", res, err)
			}
		}
	})
}

func TestMoveInChunks(t *testing.T) {
	f := setup(t)
	const n = 250
	refs := make([]bridge.MessageRef, n)
	for i := range refs {
		id := fmt.Sprintf("bulk%03d@example.org", i)
		f.addon.Put(outlook, "Inbox", thunderbirdtest.Message{ID: id, Date: f.clock.Now().Add(time.Duration(i) * time.Second)})
		refs[i] = ref(outlook, "Inbox", id)
	}
	month, err := f.b.EnsureFolder(f.ctx, outlook, "2026/12")
	if err != nil {
		t.Fatal(err)
	}
	res, err := f.b.Move(f.ctx, refs, month)
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range res {
		if r.Err != nil || r.NewRef != refs[i].Ref || r.Ref != refs[i] {
			t.Fatalf("result %d = %+v", i, r)
		}
	}
	if got := f.addon.Count(wire.OpMove); got != 3 {
		t.Errorf("%d move requests for %d messages, want 3 (at most 100 each)", got, n)
	}
	if got := f.addon.Where(outlook, "bulk249@example.org"); !reflect.DeepEqual(got, []string{"2026/12"}) {
		t.Errorf("the last one is in %v", got)
	}
	if res, err := f.b.Move(f.ctx, nil, month); err != nil || len(res) != 0 {
		t.Errorf("moving nothing: %+v, %v", res, err)
	}
}

func TestThunderbirdClosed(t *testing.T) {
	f := setup(t)
	if _, err := f.b.Accounts(f.ctx); err != nil {
		t.Fatal(err)
	}
	month, err := f.b.EnsureFolder(f.ctx, gmail, "2026/12")
	if err != nil {
		t.Fatal(err)
	}

	f.addon.Stop() // Thunderbird is closed
	if _, err := f.b.Accounts(f.ctx); !errors.Is(err, bridge.ErrClientNotRunning) {
		t.Errorf("Accounts: %v, want ErrClientNotRunning", err)
	}
	if _, err := f.b.Messages(f.ctx, bridge.ListQuery{AccountRef: gmail}); !errors.Is(err, bridge.ErrClientNotRunning) {
		t.Errorf("Messages: %v, want ErrClientNotRunning", err)
	}
	if _, err := f.b.EnsureFolder(f.ctx, gmail, "2027/02"); !errors.Is(err, bridge.ErrClientNotRunning) {
		t.Errorf("EnsureFolder: %v, want ErrClientNotRunning", err)
	}
	res, err := f.b.Move(f.ctx, []bridge.MessageRef{ref(gmail, "INBOX", "g1.invoice@mail.acme.example")}, month)
	if !errors.Is(err, bridge.ErrClientNotRunning) || res != nil {
		t.Errorf("Move: %+v, %v; want nothing attempted and ErrClientNotRunning", res, err)
	}
	if err == nil || !strings.Contains(err.Error(), "Open Thunderbird") {
		t.Errorf("the error does not say what to do: %v", err)
	}

	f.addon.Start() // and opened again
	accounts, err := f.b.Accounts(f.ctx)
	if err != nil || len(accounts) != 3 {
		t.Errorf("after Thunderbird is opened again: %v, %v", accounts, err)
	}
}

// Mail that Thunderbird reports before sully is connected, or while it is only just connecting, is
// not announced to it: the host passes "new mail" on only to a sully whose connection it has taken
// up. The wake-up sully gets on connecting stands in for that announcement, and a look after it
// shows the mail. The message is in the mailbox before any wake-up for it can exist, so this holds
// whichever of the two wake-ups comes first.
func TestMailFromBeforeConnectingIsSeenAfterTheConnectWakeUp(t *testing.T) {
	f := setup(t) // the bridge has not connected yet: it does so on first use
	const id = "early.bird@example.org"
	f.addon.Deliver(gmail, "INBOX", thunderbirdtest.Message{
		ID: id, Date: f.clock.Now().Add(-time.Minute), Author: "Early Bird <early@example.org>", Subject: "Before you were listening",
	})

	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()
	select {
	case <-f.b.NewMail(ctx):
	case <-time.After(10 * time.Second):
		t.Fatal("no wake-up on connecting")
	}
	msgs, _ := f.readAll(gmail, gmail+":/INBOX", "", 0)
	if got := byID(t, msgs, id); got.Subject != "Before you were listening" {
		t.Errorf("the message from before connecting = %+v", got)
	}
}

func TestSeveralRequestsAtOnce(t *testing.T) {
	f := setup(t)
	var wg sync.WaitGroup
	errs := make(chan error, 40)
	for i := range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			switch i % 4 {
			case 0:
				got, err := f.b.Accounts(f.ctx)
				if err == nil && len(got) != 3 {
					err = fmt.Errorf("%d accounts", len(got))
				}
				errs <- err
			case 1:
				got, err := f.b.Folders(f.ctx, outlook)
				if err == nil && len(got) != 8 {
					err = fmt.Errorf("%d folders", len(got))
				}
				errs <- err
			case 2:
				page, err := f.b.Messages(f.ctx, bridge.ListQuery{AccountRef: outlook, FolderRef: outlook + ":/Inbox"})
				if err == nil && len(page.Messages) != 2 {
					err = fmt.Errorf("%d messages", len(page.Messages))
				}
				errs <- err
			default:
				body, err := f.b.Body(f.ctx, ref(outlook, "Sent Items", "o3.sent@contoso.example"), 0)
				if err == nil && body.Text != "Thursday works for me." {
					err = fmt.Errorf("body %q", body.Text)
				}
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Error(err)
		}
	}
}

func TestClientLink(t *testing.T) {
	f := setup(t)
	cases := map[string]string{
		"g1.invoice@mail.acme.example":   "mid:g1.invoice@mail.acme.example",
		"<g1.invoice@mail.acme.example>": "mid:g1.invoice@mail.acme.example",
		" <a+b_c-d.e=f@example.com> ":    "mid:a+b_c-d.e=f@example.com",
		"odd id%with space@example.com":  "mid:odd%20id%25with%20space@example.com",
		"quote\"and'tick@example.com":    "mid:quote%22and%27tick@example.com",
		"a/b?c#d@example.com":            "mid:a%2Fb%3Fc%23d@example.com",
		"":                               "",
		"<>":                             "",
	}
	for id, want := range cases {
		if got := f.b.ClientLink(id); got != want {
			t.Errorf("ClientLink(%q) = %q, want %q", id, got, want)
		}
	}
}

func TestNewRejectsNegativeOptions(t *testing.T) {
	for _, o := range []thunderbird.Options{{Socket: "/tmp/x.sock", Timeout: -1}, {Socket: "/tmp/x.sock", Overlap: -1}, {Socket: "/tmp/x.sock", HeaderWindow: -1}} {
		if _, err := thunderbird.New(o); err == nil {
			t.Errorf("New(%+v) succeeded", o)
		}
	}
}
