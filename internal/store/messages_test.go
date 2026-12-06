package store

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
)

func TestUpsertMessageRecordsMetadata(t *testing.T) {
	f := newFixture(t)
	m := bridge.Message{
		AccountRef: "g", FolderRef: inboxG, Ref: "101", MessageID: " <Lease.1@Acme.example> ",
		ProviderMsgID: "gm-1", InReplyTo: "<ask.0@example.com>", References: []string{"<root@example.com>", "<ask.0@example.com>"},
		Date: t0, Received: t0.Add(time.Minute), Subject: "Re: Signed lease for the Lisbon office",
		From:    bridge.Address{Name: "Acme Billing", Email: "Billing@Acme.example"},
		Sender:  &bridge.Address{Email: "mailer@acme.example"},
		To:      []bridge.Address{{Name: "Dana Reyes", Email: me}},
		Cc:      []bridge.Address{{Name: "Sam Okafor", Email: "sam@northwind.example"}, {Email: ""}},
		Bcc:     []bridge.Address{{Email: "audit@acme.example"}},
		ReplyTo: []bridge.Address{{Email: "replies@acme.example"}},
		Size:    2048, Seen: true, Flagged: true,
		ListID: "billing.acme.example", ListUnsubscribe: "<https://acme.example/unsub>", ListUnsubscribePost: true,
		Precedence: "bulk", AutoSubmitted: "auto-generated",
		Labels:      []string{"Clients", "Important"},
		Attachments: []bridge.Attachment{{Part: "2", Filename: "signed-lease.pdf", MIMEType: "application/pdf", Size: 1500}, {Part: "3", Filename: "logo.png", MIMEType: "image/png", Size: 90, Inline: true}},
	}
	id, created, err := f.UpsertMessage(ctx, f.gmail.ID, m, "message://%3Clease%3E", t0)
	if err != nil || !created || id == 0 {
		t.Fatalf("UpsertMessage = %d, %v, %v", id, created, err)
	}

	for name, tc := range map[string]struct {
		query string
		want  string
	}{
		"message id without brackets": {`SELECT message_id_hdr FROM message`, "Lease.1@Acme.example"},
		"in reply to":                 {`SELECT in_reply_to FROM message`, "ask.0@example.com"},
		"sender address":              {`SELECT a.email || '|' || a.display_name || '|' || a.domain FROM message m JOIN address a ON a.id = m.from_address_id`, "billing@acme.example|Acme Billing|acme.example"},
		"times":                       {`SELECT date_hdr || '|' || received_at || '|' || first_seen_at FROM message`, strings.Join([]string{num(t0.Unix()), num(t0.Add(time.Minute).Unix()), num(t0.Unix())}, "|")},
		"flags and size":              {`SELECT seen || '|' || answered || '|' || flagged || '|' || size_bytes || '|' || attachment_count FROM message`, "1|0|1|2048|2"},
		"list headers":                {`SELECT list_id || '|' || list_unsubscribe_post || '|' || precedence || '|' || auto_submitted FROM message`, "billing.acme.example|1|bulk|auto-generated"},
		"recipients by role":          {`SELECT group_concat(r.role || ':' || a.email, ' ') FROM (SELECT * FROM message_recipient ORDER BY role) r JOIN address a ON a.id = r.address_id`, "bcc:audit@acme.example cc:sam@northwind.example reply_to:replies@acme.example sender:mailer@acme.example to:dana@example.com"},
		"labels":                      {`SELECT group_concat(name || ':' || kind, ' ') FROM (SELECT * FROM label ORDER BY name)`, "Clients:gmail_label Important:gmail_label"},
		"attachments":                 {`SELECT group_concat(filename || ':' || mime_type || ':' || size_bytes || ':' || is_inline, ' ') FROM attachment`, "signed-lease.pdf:application/pdf:1500:0 logo.png:image/png:90:1"},
		"references":                  {`SELECT group_concat(kind || ':' || ref_message_id_hdr, ' ') FROM (SELECT * FROM message_reference ORDER BY kind, ref_message_id_hdr)`, "in_reply_to:ask.0@example.com references:ask.0@example.com references:root@example.com"},
		"links":                       {`SELECT web_link || ' ' || client_link FROM message`, "https://mail.google.com/mail/u/0/#search/rfc822msgid%3ALease.1%40Acme.example message://%3Clease%3E"},
		"provider message id":         {`SELECT provider_msg_id FROM message`, "gm-1"},
		"thread":                      {`SELECT t.subject_norm || '|' || t.message_count || '|' || t.root_message_id FROM thread t JOIN message m ON m.thread_id = t.id`, "signed lease for the lisbon office|1|Lease.1@Acme.example"},
	} {
		if got := one[string](t, f.DB, tc.query); got != tc.want {
			t.Errorf("%s:\n got %q\nwant %q", name, got, tc.want)
		}
	}

	// The search index finds it by subject, sender, recipient, attachment name and list id.
	for _, q := range []string{`subject:lisbon`, `from_name:acme`, `from_email:"billing@acme.example"`, `recipients:okafor`, `attachment_names:"signed-lease.pdf"`, `list_id:"billing.acme.example"`} {
		if got := one[int64](t, f.DB, `SELECT coalesce(max(rowid), 0) FROM message_fts WHERE message_fts MATCH ?`, q); got != id {
			t.Errorf("search %q found message %d, want %d", q, got, id)
		}
	}
}

func TestUpsertMessageAgainUpdatesWhereAndFlagsOnly(t *testing.T) {
	f := newFixture(t)
	m := mail("order.7@northwind.example", "orders@northwind.example", "Your Northwind Market order", 0)
	m.Labels = []string{"Receipts", "Inbox"}
	m.Size = 100
	m.Attachments = []bridge.Attachment{{Filename: "receipt.pdf", MIMEType: "application/pdf", Size: 10}}
	id := f.put(t, m)
	// Pretend the embedder and the purchase extractor have been here.
	exec(t, f.DB, `UPDATE message SET embedded_at = 111, embed_model = 'nomic-embed-text', extracted_at = 222 WHERE id = ?`, id)

	m.FolderRef, m.Ref = monthG, "moved-9"
	m.Seen, m.Answered, m.Flagged = true, true, true
	m.Labels = []string{"Receipts", "2026/12"}
	m.Size = 150
	m.Subject, m.Attachments = "", nil // a thinner second look must not lose what is on record
	id2, created, err := f.UpsertMessage(ctx, f.gmail.ID, m, "", t0.Add(48*time.Hour))
	if err != nil || created || id2 != id {
		t.Fatalf("second UpsertMessage = %d, %v, %v; want %d, false, nil", id2, created, err, id)
	}
	if n := one[int](t, f.DB, `SELECT count(*) FROM message`); n != 1 {
		t.Fatalf("want 1 message row, got %d", n)
	}
	for name, tc := range map[string]struct {
		query string
		want  string
	}{
		"folder and ref":       {`SELECT f.path || '|' || m.client_ref FROM message m JOIN folder f ON f.id = m.folder_id`, "2026/12|moved-9"},
		"flags and size":       {`SELECT seen || '|' || answered || '|' || flagged || '|' || size_bytes FROM message`, "1|1|1|150"},
		"labels replaced":      {`SELECT group_concat(name, ' ') FROM (SELECT l.name FROM message_label ml JOIN label l ON l.id = ml.label_id ORDER BY l.name)`, "2026/12 Receipts"},
		"first seen kept":      {`SELECT first_seen_at FROM message`, num(t0.Unix())},
		"embedding kept":       {`SELECT embedded_at || '|' || embed_model FROM message`, "111|nomic-embed-text"},
		"extraction kept":      {`SELECT extracted_at FROM message`, "222"},
		"subject kept":         {`SELECT subject FROM message`, "Your Northwind Market order"},
		"attachments kept":     {`SELECT group_concat(filename) || '|' || (SELECT attachment_count FROM message) FROM attachment`, "receipt.pdf|1"},
		"client link kept":     {`SELECT client_link FROM message`, "message://%3Corder.7@northwind.example%3E"},
		"one search row":       {`SELECT count(*) FROM message_fts`, "1"},
		"thread counted once":  {`SELECT message_count FROM thread`, "1"},
		"recipients not twice": {`SELECT count(*) FROM message_recipient`, "1"},
	} {
		if got := one[string](t, f.DB, tc.query); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}

func TestUpsertMessageFillsBlanksAndKeepsSearchInStep(t *testing.T) {
	f := newFixture(t)
	m := mail("partial.1@fabrikam.example", "", "", 0) // only half downloaded: no sender, no subject yet
	id := f.put(t, m)
	if got := one[int](t, f.DB, `SELECT count(*) FROM message WHERE from_address_id IS NULL`); got != 1 {
		t.Fatal("a message with no sender address must have no address row, not an empty one")
	}
	m.From = bridge.Address{Name: "Fabrikam Electronics", Email: "sales@fabrikam.example"}
	m.Subject = "Your laptop has shipped"
	m.Attachments = []bridge.Attachment{{Filename: "packing-slip.pdf"}}
	f.put(t, m)
	for _, q := range []string{`subject:laptop`, `from_name:fabrikam`, `attachment_names:"packing-slip.pdf"`} {
		if got := one[int64](t, f.DB, `SELECT coalesce(max(rowid), 0) FROM message_fts WHERE message_fts MATCH ?`, q); got != id {
			t.Errorf("after filling in, search %q found %d, want %d", q, got, id)
		}
	}
	if n := one[int](t, f.DB, `SELECT count(*) FROM message_fts`); n != 1 {
		t.Errorf("want one search row, got %d", n)
	}
}

func TestUpsertMessageWithoutMessageID(t *testing.T) {
	f := newFixture(t)
	m := mail("", "noreply@tailspin.example", "Your stay", 0)
	m.Ref = "555"
	id := f.put(t, m)
	if got := one[string](t, f.DB, `SELECT message_id_hdr || '|' || web_link FROM message`); got != "noid:555|" {
		t.Errorf("got %q, want noid:555 and no web link", got)
	}
	// The filer moves it; the client gives it a new ref; the next sync must find the same row.
	month, err := f.FolderByPath(ctx, f.gmail.ID, "2026/12")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.MessageMoved(ctx, id, month.ID, "777"); err != nil {
		t.Fatal(err)
	}
	m.FolderRef, m.Ref = monthG, "777"
	if again := f.put(t, m); again != id {
		t.Errorf("after the move the message got a second row (%d, first was %d)", again, id)
	}
	m.Ref = ""
	if _, _, err := f.UpsertMessage(ctx, f.gmail.ID, m, "", t0); err == nil {
		t.Error("no Message-ID and no client ref: there is nothing to know the message by, so it must be refused")
	}
}

func TestUpsertMessageNeedsKnownAccountAndFolder(t *testing.T) {
	f := newFixture(t)
	m := mail("a@example.org", "a@example.org", "Hello", 0)
	if _, _, err := f.UpsertMessage(ctx, 999, m, "", t0); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown account: %v, want ErrNotFound", err)
	}
	m.FolderRef = "g:Nowhere"
	if _, _, err := f.UpsertMessage(ctx, f.gmail.ID, m, "", t0); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown folder: %v, want ErrNotFound", err)
	}
	if n := one[int](t, f.DB, `SELECT (SELECT count(*) FROM message) + (SELECT count(*) FROM address WHERE is_me = 0) + (SELECT count(*) FROM thread)`); n != 0 {
		t.Errorf("a refused message left %d rows behind", n)
	}
}

func TestLabelsAreCategoriesInOutlook(t *testing.T) {
	f := newFixture(t)
	m := mail("inv.1@acme.example", "billing@acme.example", "Invoice 2291", 0)
	m.AccountRef, m.FolderRef, m.Labels = "o", inboxO, []string{"Red category"}
	f.putIn(t, f.outlook.ID, m)
	if got := one[string](t, f.DB, `SELECT name || ':' || kind FROM label`); got != "Red category:"+LabelOutlook {
		t.Errorf("label = %q", got)
	}
}

func TestAddressNameIsKeptWhenTheNewOneIsEmpty(t *testing.T) {
	f := newFixture(t)
	a := mail("n1@example.org", "sam@northwind.example", "One", 0)
	a.From.Name = "Sam Okafor"
	f.put(t, a)
	f.put(t, mail("n2@example.org", "SAM@northwind.example", "Two", time.Hour)) // no name, other case
	if got := one[string](t, f.DB, `SELECT count(*) || '|' || max(display_name) FROM address WHERE email = 'sam@northwind.example'`); got != "1|Sam Okafor" {
		t.Errorf("address = %q, want one row that kept its name", got)
	}
}

func TestMessageMoved(t *testing.T) {
	f := newFixture(t)
	id := f.put(t, mail("mv@example.org", "a@example.org", "Hello", 0))
	month, _ := f.FolderByPath(ctx, f.gmail.ID, "2026/12")
	if err := f.MessageMoved(ctx, id, month.ID, "new-ref"); err != nil {
		t.Fatal(err)
	}
	if got := one[string](t, f.DB, `SELECT folder_id || '|' || client_ref FROM message WHERE id = ?`, id); got != num(month.ID)+"|new-ref" {
		t.Errorf("after the move: %q", got)
	}
	otherInbox, _ := f.FolderByPath(ctx, f.outlook.ID, "Inbox")
	for name, err := range map[string]error{
		"unknown message":           f.MessageMoved(ctx, 999, month.ID, "x"),
		"folder of another account": f.MessageMoved(ctx, id, otherInbox.ID, "x"),
	} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v, want ErrNotFound", name, err)
		}
	}
}

func TestWebLink(t *testing.T) {
	for _, tc := range []struct {
		name, provider, account, hdr, subject, from, want string
	}{
		{"gmail", bridge.ProviderGmail, me, "abc@example.com", "Hi", "a@example.org", "https://mail.google.com/mail/u/0/#search/rfc822msgid%3Aabc%40example.com"},
		{"gmail escapes plus and slash", bridge.ProviderGmail, me, "CA+x/y=z@mail.example.com", "", "", "https://mail.google.com/mail/u/0/#search/rfc822msgid%3ACA%2Bx%2Fy%3Dz%40mail.example.com"},
		{"gmail without a message id", bridge.ProviderGmail, me, "", "Hi", "a@example.org", ""},
		{"outlook work", bridge.ProviderOutlook, meWork, "abc@example.com", `Invoice "2291"  due`, "billing@acme.example", "https://outlook.office.com/mail/deeplink/search?query=subject%3A%22Invoice+2291+due%22+from%3Abilling%40acme.example"},
		{"outlook.com", bridge.ProviderOutlook, "made-up-name-for-a-test@outlook.com", "abc@example.com", "", "billing@acme.example", "https://outlook.live.com/mail/0/deeplink/search?query=from%3Abilling%40acme.example"},
		{"outlook with nothing to search for", bridge.ProviderOutlook, meWork, "abc@example.com", "", "", ""},
		{"other provider", bridge.ProviderOther, me, "abc@example.com", "Hi", "a@example.org", ""},
	} {
		if got := webLink(tc.provider, tc.account, tc.hdr, tc.subject, tc.from); got != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", tc.name, got, tc.want)
		}
	}
}
