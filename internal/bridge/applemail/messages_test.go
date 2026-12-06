package applemail

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/applemail/applemailtest"
)

func TestParseMailboxURL(t *testing.T) {
	cases := []struct {
		url     string
		ok      bool
		scheme  string
		account string
		path    string
	}{
		{"imap://3F2A9C41-7B6D-4E18-9A55-0C1D2E3F4A5B/INBOX", true, "imap", "3F2A9C41-7B6D-4E18-9A55-0C1D2E3F4A5B", "INBOX"},
		{"imap://3F2A9C41-7B6D-4E18-9A55-0C1D2E3F4A5B/%5BGmail%5D/All%20Mail", true, "imap", "3F2A9C41-7B6D-4E18-9A55-0C1D2E3F4A5B", "[Gmail]/All Mail"},
		{"ews://A81B5D20-4C3E-4F7A-8B19-6D5E4F3A2B1C/Deleted%20Items", true, "ews", "A81B5D20-4C3E-4F7A-8B19-6D5E4F3A2B1C", "Deleted Items"},
		{"local://0D9E8F7A-6B5C-4D3E-9F2A-1B0C9D8E7F6A/Recovered%20Messages%20(%F0%9F%8C%88)", true, "local", "0D9E8F7A-6B5C-4D3E-9F2A-1B0C9D8E7F6A", "Recovered Messages (🌈)"},
		{"imap://3F2A9C41-7B6D-4E18-9A55-0C1D2E3F4A5B/2026/12", true, "imap", "3F2A9C41-7B6D-4E18-9A55-0C1D2E3F4A5B", "2026/12"},
		{"IMAP://ACCOUNT/Bad%ZZescape", true, "imap", "ACCOUNT", "Bad%ZZescape"},
		{"imap://3F2A9C41-7B6D-4E18-9A55-0C1D2E3F4A5B/", false, "", "", ""},
		{"imap://", false, "", "", ""},
		{"not a url", false, "", "", ""},
		{"", false, "", "", ""},
	}
	for _, c := range cases {
		mb, ok := parseMailboxURL(c.url)
		if ok != c.ok || mb.scheme != c.scheme || mb.account != c.account || mb.path != c.path {
			t.Errorf("parseMailboxURL(%q) = %+v, %v", c.url, mb, ok)
		}
		if ok && mb.url != c.url {
			t.Errorf("the URL itself must be kept as the folder's reference: %q", mb.url)
		}
	}

	// A URL built for a new folder reads back to the same account and path.
	built := buildMailboxURL("imap", "3F2A9C41-7B6D-4E18-9A55-0C1D2E3F4A5B", "[Gmail]/Sent Mail")
	if built != "imap://3F2A9C41-7B6D-4E18-9A55-0C1D2E3F4A5B/%5BGmail%5D/Sent%20Mail" {
		t.Errorf("built %q", built)
	}
}

func TestFolderRoles(t *testing.T) {
	cases := map[string]string{
		"INBOX":             bridge.RoleInbox,
		"Inbox":             bridge.RoleInbox,
		"Sent Messages":     bridge.RoleSent,
		"Sent Items":        bridge.RoleSent,
		"[Gmail]/Sent Mail": bridge.RoleSent,
		"Drafts":            bridge.RoleDrafts,
		"[Gmail]/Drafts":    bridge.RoleDrafts,
		"Deleted Messages":  bridge.RoleTrash,
		"Deleted Items":     bridge.RoleTrash,
		"[Gmail]/Trash":     bridge.RoleTrash,
		"Junk":              bridge.RoleJunk,
		"Junk Email":        bridge.RoleJunk,
		"[Gmail]/Spam":      bridge.RoleJunk,
		"Archive":           bridge.RoleArchive,
		"[Gmail]/All Mail":  bridge.RoleAll,
		"[Gmail]/Starred":   bridge.RoleOther,
		"2026/12":           bridge.RoleYearMonth,
		"2026/01":           bridge.RoleYearMonth,
		"2026/12 Dec":       bridge.RoleYearMonth,
		"2026/13":           bridge.RoleOther,
		"2026/00":           bridge.RoleOther,
		"2026/123":          bridge.RoleOther,
		"2026":              bridge.RoleOther,
		"Projects/2026/12":  bridge.RoleOther,
		"Receipts":          bridge.RoleOther,
		"Inbox/Later":       bridge.RoleOther,
	}
	for path, want := range cases {
		if got := roleOfPath(path); got != want {
			t.Errorf("roleOfPath(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestFolders(t *testing.T) {
	f := newFixture(t, applemailtest.VariantMacOS26, nil)
	folders, err := f.b.Folders(ctx, applemailtest.GmailAccount)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bridge.Folder{}
	for _, fo := range folders {
		got[fo.Path] = fo
	}
	want := map[string]string{
		"INBOX": bridge.RoleInbox, "[Gmail]/All Mail": bridge.RoleAll, "[Gmail]/Sent Mail": bridge.RoleSent,
		"[Gmail]/Drafts": bridge.RoleDrafts, "[Gmail]/Trash": bridge.RoleTrash, "[Gmail]/Spam": bridge.RoleJunk,
		"Receipts": bridge.RoleOther, "2026/11": bridge.RoleYearMonth,
	}
	if len(got) != len(want) {
		t.Errorf("got %d folders, want %d: %v", len(got), len(want), got)
	}
	for path, role := range want {
		fo, ok := got[path]
		if !ok {
			t.Errorf("folder %q missing", path)
			continue
		}
		if fo.Role != role || fo.AccountRef != applemailtest.GmailAccount || fo.Ref != f.md.MailboxURL(applemailtest.GmailAccount, path) {
			t.Errorf("folder %q = %+v", path, fo)
		}
	}

	// Another account's folders are not mixed in, and an unknown account is "not found".
	outlook, err := f.b.Folders(ctx, applemailtest.OutlookAccount)
	if err != nil || len(outlook) != 6 {
		t.Errorf("Outlook folders: %d %v", len(outlook), err)
	}
	if _, err := f.b.Folders(ctx, "NO-SUCH-ACCOUNT"); !errors.Is(err, bridge.ErrNotFound) {
		t.Errorf("unknown account: %v", err)
	}
}

func TestAccounts(t *testing.T) {
	want := []bridge.Account{
		{Ref: applemailtest.GmailAccount, Client: bridge.ClientAppleMail, Provider: bridge.ProviderGmail, Email: applemailtest.GmailAddress, Name: "Google"},
		{Ref: applemailtest.OutlookAccount, Client: bridge.ClientAppleMail, Provider: bridge.ProviderOutlook, Email: applemailtest.OutlookAddress, Name: "Contoso"},
		{Ref: applemailtest.OtherAccount, Client: bridge.ClientAppleMail, Provider: bridge.ProviderOther, Email: applemailtest.OtherAddress, Name: "Fabrikam Mail"},
	}

	t.Run("from the accounts file", func(t *testing.T) {
		f := newFixture(t, applemailtest.VariantMacOS26, nil)
		got, err := f.b.Accounts(ctx)
		if err != nil {
			t.Fatal(err)
		}
		// Mail's own "On My Mac" storage is not an account.
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got  %+v\nwant %+v", got, want)
		}
		if f.runner.calls("accounts") != 0 {
			t.Error("Mail was asked although the accounts file was readable")
		}
	})

	t.Run("from Mail when the accounts file is unreadable", func(t *testing.T) {
		f := newFixture(t, applemailtest.VariantMacOS26, nil)
		f.b.accountsDB = f.md.AccountsDB + ".missing"
		got, err := f.b.Accounts(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got  %+v\nwant %+v", got, want)
		}
		if f.runner.calls("accounts") != 1 {
			t.Errorf("the accounts script ran %d times, want 1", f.runner.calls("accounts"))
		}
	})

	t.Run("neither is available", func(t *testing.T) {
		f := newFixture(t, applemailtest.VariantMacOS26, nil)
		f.b.accountsDB = f.md.AccountsDB + ".missing"
		f.runner.state.Running = false
		launched := false
		f.b.launch = func(context.Context) error { launched = true; return nil }
		got, err := f.b.Accounts(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if launched {
			t.Error("a read must never open Mail")
		}
		// The accounts are still listed, and what the index alone shows is still used.
		if len(got) != 3 || got[0].Email != "" || got[0].Provider != bridge.ProviderGmail || got[1].Provider != bridge.ProviderOutlook || got[2].Provider != bridge.ProviderOther {
			t.Errorf("got %+v", got)
		}
	})
}

func TestClassifyProvider(t *testing.T) {
	cases := []struct {
		name         string
		scheme       string
		gmailFolders bool
		hints        []string
		server       string
		email        string
		want         string
	}{
		{"exchange scheme", "ews", false, nil, "", "dana@contoso.example", bridge.ProviderOutlook},
		{"gmail folders with a custom domain", "imap", true, nil, "", "dana@northwind.example", bridge.ProviderGmail},
		{"google description", "imap", false, []string{"Google"}, "", "dana@northwind.example", bridge.ProviderGmail},
		{"exchange type", "imap", false, []string{"Work", "Exchange"}, "", "dana@northwind.example", bridge.ProviderOutlook},
		{"hotmail description", "imap", false, []string{"Hotmail"}, "", "", bridge.ProviderOutlook},
		{"gmail server", "imap", false, nil, "imap.gmail.com", "dana@northwind.example", bridge.ProviderGmail},
		{"office 365 server", "imap", false, nil, "outlook.office365.com", "dana@northwind.example", bridge.ProviderOutlook},
		{"gmail address", "imap", false, nil, "", "made-up-name-for-a-test@gmail.com", bridge.ProviderGmail},
		{"outlook address", "imap", false, nil, "", "made-up-name-for-a-test@outlook.com", bridge.ProviderOutlook},
		{"hotmail country address", "imap", false, nil, "", "made-up-name-for-a-test@hotmail.co.uk", bridge.ProviderOutlook},
		{"live address", "imap", false, nil, "", "made-up-name-for-a-test@live.com", bridge.ProviderOutlook},
		{"icloud", "imap", false, []string{"iCloud"}, "imap.mail.me.com", "dana@icloud.example", bridge.ProviderOther},
		{"a word that only contains live", "imap", false, []string{"Delivery Mail"}, "mail.delivery.example", "dana@delivery.example", bridge.ProviderOther},
	}
	for _, c := range cases {
		if got := classifyProvider(c.scheme, c.gmailFolders, c.hints, c.server, c.email); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestMessagesMetadata(t *testing.T) {
	sent := time.Date(2026, 12, 3, 14, 5, 0, 0, time.UTC)
	var id int64
	f := newFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) {
		id = md.AddMessage(applemailtest.Message{
			Account: applemailtest.OutlookAccount, Mailbox: "Inbox",
			MessageID: "invoice-2291@billing.acme.example",
			Prefix:    "Re: ", Subject: "Invoice 2291",
			From: "Billing@Acme.Example", FromName: "Acme Billing",
			To:   []string{applemailtest.OutlookAddress, "second@contoso.example"},
			Cc:   []string{"accounts@contoso.example"},
			Bcc:  []string{"audit@contoso.example"},
			Date: sent, Received: sent.Add(42 * time.Second),
			Read: true, Flagged: true, Answered: true, Size: 48213, Thread: 7781,
			Attachments: []string{"invoice-2291.pdf", "terms.pdf"},
		})
		// A deleted row stays in Mail's table and must never be reported.
		md.AddMessage(applemailtest.Message{Account: applemailtest.OutlookAccount, Mailbox: "Inbox", Subject: "Gone", Deleted: true})
	})
	page, err := f.b.Messages(ctx, bridge.ListQuery{AccountRef: applemailtest.OutlookAccount})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Messages) != 1 {
		t.Fatalf("got %d messages, want 1 (the deleted one must be left out)", len(page.Messages))
	}
	got := page.Messages[0]
	want := bridge.Message{
		AccountRef:       applemailtest.OutlookAccount,
		FolderRef:        f.md.MailboxURL(applemailtest.OutlookAccount, "Inbox"),
		Ref:              itoa(id),
		MessageID:        "invoice-2291@billing.acme.example",
		ProviderThreadID: "7781",
		Date:             sent,
		Received:         sent.Add(42 * time.Second),
		Subject:          "Re: Invoice 2291",
		From:             bridge.Address{Name: "Acme Billing", Email: "billing@acme.example"},
		To:               []bridge.Address{{Email: applemailtest.OutlookAddress}, {Email: "second@contoso.example"}},
		Cc:               []bridge.Address{{Email: "accounts@contoso.example"}},
		Bcc:              []bridge.Address{{Email: "audit@contoso.example"}},
		Size:             48213,
		Seen:             true,
		Answered:         true,
		Flagged:          true,
		Attachments:      []bridge.Attachment{{Part: "2", Filename: "invoice-2291.pdf"}, {Part: "3", Filename: "terms.pdf"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	if !page.Done || page.Next == "" {
		t.Errorf("page: Done %v Next %q", page.Done, page.Next)
	}
}

func TestMessagesErrors(t *testing.T) {
	f := newFixture(t, applemailtest.VariantMacOS26, nil)
	inbox := f.md.MailboxURL(applemailtest.GmailAccount, "INBOX")
	cases := []struct {
		name     string
		q        bridge.ListQuery
		notFound bool
	}{
		{"no account", bridge.ListQuery{}, false},
		{"unknown account", bridge.ListQuery{AccountRef: "NO-SUCH-ACCOUNT"}, true},
		{"unknown folder", bridge.ListQuery{AccountRef: applemailtest.GmailAccount, FolderRef: "imap://x/Nope"}, true},
		{"folder of another account", bridge.ListQuery{AccountRef: applemailtest.OutlookAccount, FolderRef: inbox}, true},
		{"bad cursor", bridge.ListQuery{AccountRef: applemailtest.GmailAccount, Cursor: "abc"}, false},
	}
	for _, c := range cases {
		_, err := f.b.Messages(ctx, c.q)
		if err == nil {
			t.Errorf("%s: no error", c.name)
			continue
		}
		if errors.Is(err, bridge.ErrNotFound) != c.notFound {
			t.Errorf("%s: err = %v", c.name, err)
		}
	}
	// A folder reference alone is enough: it names its account.
	if _, err := f.b.Messages(ctx, bridge.ListQuery{FolderRef: inbox}); err != nil {
		t.Errorf("folder only: %v", err)
	}
}

// TestGmailLabelFolders: Gmail keeps every message in All Mail and marks its folders with labels.
// The folder sully reports is the best label (Inbox, then Sent, then a Year/Month folder, then any
// other), and every label is listed.
func TestGmailLabelFolders(t *testing.T) {
	ids := map[string]int64{}
	f := newFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) {
		add := func(name string, labels ...string) {
			ids[name] = md.AddMessage(applemailtest.Message{Mailbox: "[Gmail]/All Mail", Labels: labels, Subject: name})
		}
		add("inbox only", "INBOX")
		add("inbox and receipts", "Receipts", "INBOX")
		add("sent and filed", "2026/11", "[Gmail]/Sent Mail")
		add("filed", "2026/11")
		add("filed and labelled", "Receipts", "2026/11")
		add("label only", "Receipts")
		add("archived")
		// Not in All Mail at all: stored in Trash, as Gmail does.
		ids["trashed"] = md.AddMessage(applemailtest.Message{Mailbox: "[Gmail]/Trash", Subject: "trashed"})
	})
	url := func(path string) string { return f.md.MailboxURL(applemailtest.GmailAccount, path) }

	page, err := f.b.Messages(ctx, bridge.ListQuery{AccountRef: applemailtest.GmailAccount})
	if err != nil {
		t.Fatal(err)
	}
	type folderAndLabels struct {
		folder string
		labels []string
	}
	want := map[string]folderAndLabels{
		"inbox only":         {url("INBOX"), []string{"INBOX"}},
		"inbox and receipts": {url("INBOX"), []string{"INBOX", "Receipts"}},
		"sent and filed":     {url("[Gmail]/Sent Mail"), []string{"2026/11", "[Gmail]/Sent Mail"}},
		"filed":              {url("2026/11"), []string{"2026/11"}},
		"filed and labelled": {url("2026/11"), []string{"2026/11", "Receipts"}},
		"label only":         {url("Receipts"), []string{"Receipts"}},
		"archived":           {url("[Gmail]/All Mail"), nil},
		"trashed":            {url("[Gmail]/Trash"), nil},
	}
	if len(page.Messages) != len(want) {
		t.Fatalf("got %d messages, want %d", len(page.Messages), len(want))
	}
	for _, m := range page.Messages {
		w := want[m.Subject]
		if m.FolderRef != w.folder || !reflect.DeepEqual(m.Labels, w.labels) {
			t.Errorf("%q: folder %q labels %v, want %q %v", m.Subject, m.FolderRef, m.Labels, w.folder, w.labels)
		}
	}

	// Asking for one folder returns the messages whose reported folder is that one, and no others.
	perFolder := map[string][]string{
		"INBOX":             {"inbox only", "inbox and receipts"},
		"[Gmail]/Sent Mail": {"sent and filed"},
		"2026/11":           {"filed", "filed and labelled"},
		"Receipts":          {"label only"},
		"[Gmail]/All Mail":  {"archived"},
		"[Gmail]/Trash":     {"trashed"},
		"[Gmail]/Drafts":    nil,
	}
	for path, subjects := range perFolder {
		page, err := f.b.Messages(ctx, bridge.ListQuery{AccountRef: applemailtest.GmailAccount, FolderRef: url(path)})
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		var got []string
		for _, m := range page.Messages {
			got = append(got, m.Subject)
			if m.FolderRef != url(path) {
				t.Errorf("%s: message %q reports folder %q", path, m.Subject, m.FolderRef)
			}
		}
		if !reflect.DeepEqual(got, subjects) {
			t.Errorf("%s: got %v, want %v", path, got, subjects)
		}
		if !page.Done {
			t.Errorf("%s: Done should be true", path)
		}
	}
}

func TestMessagesPagingAndNewSince(t *testing.T) {
	const total = 23
	var first int64
	f := newFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) {
		for i := 0; i < total; i++ {
			id := md.AddMessage(applemailtest.Message{Labels: []string{"INBOX"}, Subject: "Message", NoFile: true})
			if i == 0 {
				first = id
			}
			// Mail of another account in between must not disturb the paging.
			md.AddMessage(applemailtest.Message{Account: applemailtest.OutlookAccount, Mailbox: "Inbox", Subject: "Other account", NoFile: true})
		}
	})
	q := bridge.ListQuery{AccountRef: applemailtest.GmailAccount, Limit: 10}
	var refs []string
	pages := 0
	for {
		page, err := f.b.Messages(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		pages++
		for _, m := range page.Messages {
			refs = append(refs, m.Ref)
		}
		wantLen, wantDone := 10, false
		if pages == 3 {
			wantLen, wantDone = 3, true
		}
		if len(page.Messages) != wantLen || page.Done != wantDone {
			t.Fatalf("page %d: %d messages, Done %v", pages, len(page.Messages), page.Done)
		}
		q.Cursor = page.Next
		if page.Done {
			break
		}
	}
	if len(refs) != total || refs[0] != itoa(first) {
		t.Fatalf("got %d refs starting at %s", len(refs), refs[0])
	}
	for i := 1; i < len(refs); i++ {
		a, b := refs[i-1], refs[i]
		if len(a) > len(b) || len(a) == len(b) && a >= b {
			t.Fatalf("not oldest first: %s before %s", a, b)
		}
	}

	// Nothing new: an empty page, and the cursor stays where it was.
	page, err := f.b.Messages(ctx, q)
	if err != nil || len(page.Messages) != 0 || !page.Done || page.Next != q.Cursor {
		t.Fatalf("nothing new: %+v %v", page, err)
	}

	// "What is new since": two more arrive, plus one in another account.
	a := f.md.AddMessage(applemailtest.Message{Labels: []string{"INBOX"}, Subject: "New one", NoFile: true})
	f.md.AddMessage(applemailtest.Message{Account: applemailtest.OutlookAccount, Mailbox: "Inbox", Subject: "Other account", NoFile: true})
	b := f.md.AddMessage(applemailtest.Message{Labels: []string{"INBOX"}, Subject: "New two", NoFile: true})
	page, err = f.b.Messages(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Messages) != 2 || page.Messages[0].Ref != itoa(a) || page.Messages[1].Ref != itoa(b) || !page.Done {
		t.Fatalf("new since: %+v", page)
	}
	if page.Next != itoa(b) {
		t.Errorf("cursor %q, want %q", page.Next, itoa(b))
	}
}

func TestMessagesPagingWithAFolderFilter(t *testing.T) {
	// Most Inbox-labelled messages here are reported in the Inbox, but the caller asks for Receipts:
	// the scan must keep going past the ones that do not count, and say Done only at the end.
	var receipts []string
	f := newFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) {
		for i := 0; i < 30; i++ {
			switch i % 10 {
			case 9: // 3 messages only in Receipts
				receipts = append(receipts, itoa(md.AddMessage(applemailtest.Message{Labels: []string{"Receipts"}, Subject: "Receipt", NoFile: true})))
			default: // labelled Receipts AND Inbox: reported in the Inbox
				md.AddMessage(applemailtest.Message{Labels: []string{"INBOX", "Receipts"}, Subject: "In the inbox", NoFile: true})
			}
		}
	})
	q := bridge.ListQuery{AccountRef: applemailtest.GmailAccount, FolderRef: f.md.MailboxURL(applemailtest.GmailAccount, "Receipts"), Limit: 2}
	var got []string
	for i := 0; i < 10; i++ {
		page, err := f.b.Messages(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range page.Messages {
			got = append(got, m.Ref)
		}
		q.Cursor = page.Next
		if page.Done {
			break
		}
		if len(page.Messages) == 0 {
			t.Fatal("an empty page that is not Done would make a caller stop early")
		}
	}
	if !reflect.DeepEqual(got, receipts) {
		t.Errorf("got %v, want %v", got, receipts)
	}
}

func TestHeaderOnlyReads(t *testing.T) {
	f := newFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) {
		md.AddMessage(applemailtest.Message{
			Labels: []string{"INBOX"}, MessageID: "news-441@lists.northwind.example", Subject: "This week at Northwind",
			From: "news@lists.northwind.example", FromName: "Northwind News",
			Headers: map[string]string{
				"List-Id":               "Northwind Weekly <weekly.lists.northwind.example>",
				"List-Unsubscribe":      "<mailto:leave@lists.northwind.example?subject=unsubscribe>,\r\n <https://northwind.example/unsubscribe?u=4411>",
				"List-Unsubscribe-Post": "List-Unsubscribe=One-Click",
				"Precedence":            "bulk",
				"Auto-Submitted":        "auto-generated",
				"In-Reply-To":           "<root-1@mail.example.org>",
				"References":            "<root-1@mail.example.org>\r\n <reply-2@mail.example.org>",
				"Reply-To":              "=?utf-8?q?Ren=C3=A9e_Editor?= <Editor@Northwind.Example>",
				"Sender":                "Mailer <bounce@lists.northwind.example>",
			},
			Body: "THE-BODY-MUST-NOT-LEAK\r\n",
		})
		md.AddMessage(applemailtest.Message{Labels: []string{"INBOX"}, Subject: "Plain note"})
		md.AddMessage(applemailtest.Message{Labels: []string{"INBOX"}, Subject: "Not downloaded", NoFile: true})
	})
	page, err := f.b.Messages(ctx, bridge.ListQuery{AccountRef: applemailtest.GmailAccount})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Messages) != 3 {
		t.Fatalf("got %d messages", len(page.Messages))
	}
	m := page.Messages[0]
	if m.ListID != "weekly.lists.northwind.example" {
		t.Errorf("ListID %q", m.ListID)
	}
	if want := "<mailto:leave@lists.northwind.example?subject=unsubscribe>, <https://northwind.example/unsubscribe?u=4411>"; m.ListUnsubscribe != want {
		t.Errorf("ListUnsubscribe %q", m.ListUnsubscribe)
	}
	if !m.ListUnsubscribePost || m.Precedence != "bulk" || m.AutoSubmitted != "auto-generated" {
		t.Errorf("post %v precedence %q auto %q", m.ListUnsubscribePost, m.Precedence, m.AutoSubmitted)
	}
	if m.InReplyTo != "root-1@mail.example.org" || !reflect.DeepEqual(m.References, []string{"root-1@mail.example.org", "reply-2@mail.example.org"}) {
		t.Errorf("in-reply-to %q references %v", m.InReplyTo, m.References)
	}
	if want := []bridge.Address{{Name: "Renée Editor", Email: "editor@northwind.example"}}; !reflect.DeepEqual(m.ReplyTo, want) {
		t.Errorf("ReplyTo %+v", m.ReplyTo)
	}
	if m.Sender == nil || *m.Sender != (bridge.Address{Name: "Mailer", Email: "bounce@lists.northwind.example"}) {
		t.Errorf("Sender %+v", m.Sender)
	}

	// A message with none of those headers, and one with no file, simply have them empty.
	for _, plain := range page.Messages[1:] {
		if plain.ListID != "" || plain.ListUnsubscribe != "" || plain.ListUnsubscribePost || plain.InReplyTo != "" || plain.Sender != nil || len(plain.ReplyTo) != 0 {
			t.Errorf("%q: unexpected header fields %+v", plain.Subject, plain)
		}
	}

	// Metadata never carries body text.
	if dump := strings.ToUpper(mustJSON(t, page)); strings.Contains(dump, "THE-BODY-MUST-NOT-LEAK") {
		t.Error("body text found in message metadata")
	}
}

func TestHeaderReadStopsAtTheBlankLine(t *testing.T) {
	md := applemailtest.NewMailDir(t, applemailtest.VariantMacOS26)
	raw := "Subject: Hello\r\nList-Id: <a.example.org>\r\n\r\nList-Unsubscribe: <https://in-the-body.example/>\r\n"
	path := md.WriteEmlx(applemailtest.GmailAccount, "INBOX", 7, []byte(raw), false)
	h, err := readEmlxHeader(path)
	if err != nil {
		t.Fatal(err)
	}
	if h.Get("List-Id") != "<a.example.org>" {
		t.Errorf("List-Id %q", h.Get("List-Id"))
	}
	if h.Get("List-Unsubscribe") != "" {
		t.Error("a header-looking line in the body was read as a header")
	}

	// A damaged file is an error for the caller to ignore, never a panic.
	bad := md.WriteEmlxBytes(applemailtest.GmailAccount, "INBOX", 8, []byte("no newline at all"), false)
	if _, err := readEmlxHeader(bad); err == nil {
		t.Error("a file with no first line should be an error")
	}
}
