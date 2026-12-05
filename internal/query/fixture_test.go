package query

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/embed"
	"github.com/agentic-incubator/sully/internal/store"
	"github.com/agentic-incubator/sully/internal/store/storetest"
)

// Everything below is made up. Dana Reyes, Acme, Northwind, Contoso, Fabrikam, Tailspin, Litware and
// every address, subject and file name were invented for these tests.

const (
	day       = 24 * time.Hour
	meGmail   = "dana@example.com"
	meWork    = "dana.reyes@contoso.example"
	testModel = "test-embed"
)

// fixedNow is "now" in every test: Saturday 5 December 2026, 09:00 UTC.
var fixedNow = time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)

func ago(d time.Duration) time.Time { return fixedNow.Add(-d) }

var (
	dana     = bridge.Address{Name: "Dana Reyes", Email: meGmail}
	danaWork = bridge.Address{Name: "Dana Reyes", Email: meWork}
	sam      = bridge.Address{Name: "Sam Okafor", Email: "sam@acme.example"}
	morgan   = bridge.Address{Name: "Morgan Blake", Email: "morgan@acme.example"}
	priya    = bridge.Address{Name: "Priya Nair", Email: "priya@northwind.example"}
	lee      = bridge.Address{Name: "Lee Wong", Email: "lee@fabrikam.example"}
	riley    = bridge.Address{Name: "Riley Chen", Email: "riley@tailspin.example"}
	landlord = bridge.Address{Name: "Litware Homes", Email: "office@litware.example"}
)

// Topics give the made-up embeddings a meaning: every message of a topic points the same way.
const (
	topicKitchen = iota
	topicTax
	topicTravel
	topicGo
	topicDeals
	topicSecurity
	topicBills
	topicOther
	topicCount
)

// topicWords is how the made-up query embedder understands a question. None of these words is in a
// subject line of the mailbox, so a hit for them can only come from the vectors.
var topicWords = map[string]int{
	"renovation": topicKitchen, "contractor": topicKitchen,
	"accountant": topicTax, "taxes": topicTax,
	"holiday": topicTravel, "trip": topicTravel,
	"programming": topicGo,
	"bargains":    topicDeals,
	"intruder":    topicSecurity,
	"utilities":   topicBills,
}

func topicVector(topic int, wobble int64) []float32 {
	v := make([]float32, topicCount+1)
	v[topic] = 1
	v[topicCount] = float32(wobble%7) * 0.01 // a little different per message, on an axis no topic uses
	return v
}

// topicEmbedder stands in for the embedding model.
type topicEmbedder struct {
	calls int
	err   error
}

func (t *topicEmbedder) EmbedQuery(_ context.Context, text string) ([]int8, float64, error) {
	t.calls++
	if t.err != nil {
		return nil, 0, t.err
	}
	topic := topicOther
	for _, word := range strings.Fields(strings.ToLower(text)) {
		if n, ok := topicWords[strings.Trim(word, "?.,!")]; ok {
			topic = n
			break
		}
	}
	q, norm := embed.Quantize(topicVector(topic, 0))
	return q, norm, nil
}

// msg is one made-up message.
type msg struct {
	account string // "g" (Gmail), "o" (Outlook) or "x" (an account that is turned off)
	folder  string // folder path
	id      string // Message-ID
	from    bridge.Address
	to, cc  []bridge.Address
	subject string
	at      time.Time
	replyTo string // Message-ID this answers

	seen, answered, flagged bool
	listID, unsub           string
	unsubPost               bool
	precedence, auto        string
	labels                  []string
	atts                    []bridge.Attachment
	topic                   int // 0 = no embedding; otherwise topic+1
}

// mailbox is a temporary index filled with a made-up mailbox through the store's own write API.
type mailbox struct {
	t        *testing.T
	db       *store.DB
	accounts map[string]store.Account
	folders  map[string]store.Folder // by "account:path"
	ids      map[string]int64        // index id by Message-ID
	total    int                     // messages in accounts that are turned on
	embedder *topicEmbedder
}

var ctx = context.Background()

func newMailbox(t *testing.T) *mailbox {
	t.Helper()
	mb := &mailbox{
		t: t, db: storetest.OpenTemp(t), accounts: map[string]store.Account{}, folders: map[string]store.Folder{},
		ids: map[string]int64{}, embedder: &topicEmbedder{},
	}
	mb.db.SetClock(func() time.Time { return fixedNow })
	mb.account("g", bridge.ProviderGmail, meGmail, "INBOX:inbox", "[Gmail]/Sent Mail:sent", "[Gmail]/Trash:trash",
		"[Gmail]/Drafts:drafts", "2026/11:year_month", "2026/12:year_month")
	mb.account("o", bridge.ProviderOutlook, meWork, "Inbox:inbox", "Sent Items:sent", "2026/12:year_month")
	mb.account("x", bridge.ProviderOther, "dana@fastmail.example", "INBOX:inbox") // not Gmail or Outlook: stays off

	mb.conversations()
	mb.automated()
	mb.newsletters()
	mb.filler()
	mb.filing()
	if err := mb.db.RebuildSenderStats(ctx); err != nil {
		t.Fatal(err)
	}
	return mb
}

func (mb *mailbox) account(ref, provider, email string, folders ...string) {
	mb.t.Helper()
	a, err := mb.db.UpsertAccount(ctx, bridge.Account{Ref: ref, Client: bridge.ClientAppleMail, Provider: provider, Email: email, Name: "Dana Reyes"})
	if err != nil {
		mb.t.Fatal(err)
	}
	mb.accounts[ref] = a
	for _, spec := range folders {
		path, role, _ := strings.Cut(spec, ":")
		f, err := mb.db.UpsertFolder(ctx, a.ID, bridge.Folder{AccountRef: ref, Ref: ref + ":" + path, Path: path, Role: role})
		if err != nil {
			mb.t.Fatal(err)
		}
		mb.folders[ref+":"+path] = f
	}
}

// put records a message and returns its id in the index.
func (mb *mailbox) put(m msg) int64 {
	mb.t.Helper()
	bm := bridge.Message{
		AccountRef: m.account, FolderRef: m.account + ":" + m.folder, Ref: "ref-" + m.id, MessageID: m.id,
		InReplyTo: m.replyTo, Date: m.at, Received: m.at, Subject: m.subject, From: m.from, To: m.to, Cc: m.cc, Size: 2048,
		Seen: m.seen, Answered: m.answered, Flagged: m.flagged,
		ListID: m.listID, ListUnsubscribe: m.unsub, ListUnsubscribePost: m.unsubPost, Precedence: m.precedence, AutoSubmitted: m.auto,
		Labels: m.labels, Attachments: m.atts,
	}
	if m.replyTo != "" {
		bm.References = []string{m.replyTo}
	}
	id, created, err := mb.db.UpsertMessage(ctx, mb.accounts[m.account].ID, bm, "message://%3C"+m.id+"%3E", m.at)
	if err != nil {
		mb.t.Fatalf("record %s: %v", m.id, err)
	}
	if !created {
		mb.t.Fatalf("the fixture uses Message-ID %s twice", m.id)
	}
	mb.ids[m.id] = id
	if m.account != "x" {
		mb.total++
	}
	if m.topic > 0 {
		q, norm := embed.Quantize(topicVector(m.topic-1, id))
		if err := mb.db.PutEmbedding(ctx, id, testModel, q, norm, m.at); err != nil {
			mb.t.Fatal(err)
		}
	}
	return id
}

// id returns the index id of a fixture message.
func (mb *mailbox) id(messageID string) int64 {
	mb.t.Helper()
	id, ok := mb.ids[messageID]
	if !ok {
		mb.t.Fatalf("the fixture has no message %s", messageID)
	}
	return id
}

// engine returns an Engine over the mailbox with the clock fixed and the made-up embedder.
func (mb *mailbox) engine(opts Options) *Engine {
	mb.t.Helper()
	if opts.Now == nil {
		opts.Now = func() time.Time { return fixedNow }
	}
	if opts.Embedder == nil {
		opts.Embedder = mb.embedder
	}
	if opts.EmbedModel == "" {
		opts.EmbedModel = testModel
	}
	e, err := New(mb.db.Reader(), opts)
	if err != nil {
		mb.t.Fatal(err)
	}
	return e
}

func pdf(name string, size int64) bridge.Attachment {
	return bridge.Attachment{Part: "2", Filename: name, MIMEType: "application/pdf", Size: size}
}

// conversations are threads between Dana and real people, in both accounts.
func (mb *mailbox) conversations() {
	g, sent := "INBOX", "[Gmail]/Sent Mail"
	// Kitchen remodel: five messages, the last from Priya two hours ago. Dana has not answered it.
	mb.put(msg{account: "g", folder: g, id: "k1@northwind.example", from: priya, to: []bridge.Address{dana}, subject: "Kitchen remodel quote",
		at: ago(10 * day), seen: true, labels: []string{"Clients"}, topic: topicKitchen + 1})
	mb.put(msg{account: "g", folder: sent, id: "k2@example.com", from: dana, to: []bridge.Address{priya}, subject: "Re: Kitchen remodel quote",
		at: ago(9 * day), seen: true, replyTo: "k1@northwind.example", topic: topicKitchen + 1})
	mb.put(msg{account: "g", folder: g, id: "k3@northwind.example", from: priya, to: []bridge.Address{dana}, subject: "Re: Kitchen remodel quote",
		at: ago(8 * day), seen: true, replyTo: "k2@example.com", labels: []string{"Clients"}, topic: topicKitchen + 1,
		atts: []bridge.Attachment{pdf("quote-v2.pdf", 240_000)}})
	mb.put(msg{account: "g", folder: sent, id: "k4@example.com", from: dana, to: []bridge.Address{priya}, subject: "Re: Kitchen remodel quote",
		at: ago(7 * day), seen: true, replyTo: "k3@northwind.example", topic: topicKitchen + 1})
	mb.put(msg{account: "g", folder: g, id: "k5@northwind.example", from: priya, to: []bridge.Address{dana}, subject: "Re: Kitchen remodel quote",
		at: ago(2 * time.Hour), replyTo: "k4@example.com", labels: []string{"Clients"}, topic: topicKitchen + 1})

	// Q3 VAT return: Dana wrote last, almost 18 days ago, and Lee has not answered.
	mb.put(msg{account: "g", folder: g, id: "v1@fabrikam.example", from: lee, to: []bridge.Address{dana}, subject: "Q3 VAT return",
		at: ago(20 * day), seen: true, flagged: true, topic: topicTax + 1,
		atts: []bridge.Attachment{pdf("vat-return-q3.pdf", 95_000), {Part: "3", Filename: "logo.png", MIMEType: "image/png", Size: 4_000, Inline: true}}})
	mb.put(msg{account: "g", folder: sent, id: "v2@example.com", from: dana, to: []bridge.Address{lee}, subject: "Re: Q3 VAT return",
		at: ago(19 * day), seen: true, replyTo: "v1@fabrikam.example", topic: topicTax + 1})
	mb.put(msg{account: "g", folder: g, id: "v3@fabrikam.example", from: lee, to: []bridge.Address{dana}, subject: "Re: Q3 VAT return",
		at: ago(18 * day), seen: true, replyTo: "v2@example.com", topic: topicTax + 1})
	mb.put(msg{account: "g", folder: sent, id: "v4@example.com", from: dana, to: []bridge.Address{lee}, subject: "Re: Q3 VAT return",
		at: ago(18*day - 2*time.Hour), seen: true, replyTo: "v3@fabrikam.example", topic: topicTax + 1})

	// A signed lease sent five days ago, with no answer.
	mb.put(msg{account: "g", folder: sent, id: "l1@example.com", from: dana, to: []bridge.Address{landlord}, subject: "Signed lease attached",
		at: ago(5 * day), seen: true, atts: []bridge.Attachment{pdf("lease-signed.pdf", 310_000)}})

	// Someone new, half an hour ago.
	mb.put(msg{account: "g", folder: g, id: "r1@tailspin.example", from: riley, to: []bridge.Address{dana}, subject: "Lunch on Friday?", at: ago(30 * time.Minute)})

	// Dana answered Priya 26 hours ago.
	mb.put(msg{account: "g", folder: g, id: "p1@northwind.example", from: priya, to: []bridge.Address{dana}, subject: "Paint colours", at: ago(30 * time.Hour), seen: true})
	mb.put(msg{account: "g", folder: sent, id: "p2@example.com", from: dana, to: []bridge.Address{priya}, subject: "Re: Paint colours",
		at: ago(26 * time.Hour), seen: true, replyTo: "p1@northwind.example"})

	// Answered according to the mail client, though the reply is not in the index.
	mb.put(msg{account: "g", folder: g, id: "a1@northwind.example", from: priya, to: []bridge.Address{dana}, subject: "Parking permit",
		at: ago(2 * day), seen: true, answered: true})
	// Thrown away, a note to self, and a draft: none of these is an open loop.
	mb.put(msg{account: "g", folder: "[Gmail]/Trash", id: "t1@acme.example", from: sam, to: []bridge.Address{dana}, subject: "Old proposal", at: ago(day)})
	mb.put(msg{account: "g", folder: g, id: "n1@example.com", from: dana, to: []bridge.Address{dana}, subject: "Note to self", at: ago(3 * day), seen: true})
	mb.put(msg{account: "g", folder: "[Gmail]/Drafts", id: "d1@example.com", from: dana, to: []bridge.Address{sam}, subject: "Draft: proposal", at: ago(day), seen: true})

	// Outlook. Sam is a client (a VIP in the tests) and wrote three hours ago.
	in, out := "Inbox", "Sent Items"
	mb.put(msg{account: "o", folder: in, id: "s1@acme.example", from: sam, to: []bridge.Address{danaWork}, subject: "Venue deposit",
		at: ago(3 * time.Hour), labels: []string{"Blue"}})
	// Dana is only copied on this one.
	mb.put(msg{account: "o", folder: in, id: "m1@acme.example", from: morgan, to: []bridge.Address{sam}, cc: []bridge.Address{danaWork},
		subject: "Quarterly review agenda", at: ago(5 * time.Hour)})
	// A thread that moved in the last day: three messages, Dana's the latest.
	mb.put(msg{account: "o", folder: in, id: "o1@acme.example", from: sam, to: []bridge.Address{danaWork, morgan}, subject: "Offsite planning", at: ago(20 * time.Hour), seen: true})
	mb.put(msg{account: "o", folder: in, id: "o2@acme.example", from: morgan, to: []bridge.Address{sam, danaWork}, subject: "Re: Offsite planning",
		at: ago(10 * time.Hour), seen: true, replyTo: "o1@acme.example"})
	mb.put(msg{account: "o", folder: out, id: "o3@contoso.example", from: danaWork, to: []bridge.Address{sam, morgan}, subject: "Re: Offsite planning",
		at: ago(2 * time.Hour), seen: true, replyTo: "o2@acme.example"})
	// An older thread Sam still waits on: his last mail is 38 days old.
	mb.put(msg{account: "o", folder: in, id: "c1@acme.example", from: sam, to: []bridge.Address{danaWork}, subject: "Statement of work", at: ago(40 * day), seen: true,
		atts: []bridge.Attachment{{Part: "2", Filename: "SOW-acme-2026.docx", MIMEType: "application/vnd.openxmlformats-officedocument.wordprocessingml.document", Size: 88_000}}})
	mb.put(msg{account: "o", folder: out, id: "c2@contoso.example", from: danaWork, to: []bridge.Address{sam}, subject: "Re: Statement of work",
		at: ago(39 * day), seen: true, replyTo: "c1@acme.example"})
	mb.put(msg{account: "o", folder: in, id: "c3@acme.example", from: sam, to: []bridge.Address{danaWork}, subject: "Re: Statement of work",
		at: ago(38 * day), seen: true, replyTo: "c2@contoso.example", atts: []bridge.Attachment{pdf("contract-signed.pdf", 150_000)}})

	// The account that is turned off. Nothing may ever find this.
	mb.put(msg{account: "x", folder: "INBOX", id: "x1@litware.example", from: landlord, to: []bridge.Address{{Email: "dana@fastmail.example"}},
		subject: "Hidden pension statement", at: ago(time.Hour), atts: []bridge.Attachment{pdf("pension-hidden.pdf", 50_000)}, topic: topicTax + 1})
}

// automated is mail written by machines to Dana alone: bookings, shipping, security, receipts.
func (mb *mailbox) automated() {
	auto := "auto-generated"
	mb.put(msg{account: "g", folder: "INBOX", id: "f1@contoso-air.example", from: bridge.Address{Name: "Contoso Air", Email: "no-reply@contoso-air.example"},
		to: []bridge.Address{dana}, subject: "Your flight itinerary: SEA to LIS", at: ago(4 * time.Hour), auto: auto, topic: topicTravel + 1,
		atts: []bridge.Attachment{pdf("itinerary.pdf", 60_000)}})
	mb.put(msg{account: "g", folder: "INBOX", id: "h1@tailspin-hotels.example", from: bridge.Address{Name: "Tailspin Hotels", Email: "reservations@tailspin-hotels.example"},
		to: []bridge.Address{dana}, subject: "Your hotel reservation is confirmed", at: ago(6 * time.Hour), precedence: "bulk", topic: topicTravel + 1})
	// No list or automation headers at all: only the address says a machine wrote it.
	mb.put(msg{account: "g", folder: "INBOX", id: "sh1@fabrikam.example", from: bridge.Address{Name: "Fabrikam Store", Email: "noreply@fabrikam.example"},
		to: []bridge.Address{dana}, subject: "Your order has shipped", at: ago(8 * time.Hour)})
	mb.put(msg{account: "g", folder: "INBOX", id: "sh2@northwind-parcel.example", from: bridge.Address{Name: "Northwind Parcel", Email: "tracking@northwind-parcel.example"},
		to: []bridge.Address{dana}, subject: "Out for delivery: your package arrives today", at: ago(2 * time.Hour), auto: auto})
	mb.put(msg{account: "o", folder: "Inbox", id: "sec1@contoso.example", from: bridge.Address{Name: "Contoso Account", Email: "security@contoso.example"},
		to: []bridge.Address{danaWork}, subject: "New sign-in to your account", at: ago(6 * time.Hour), auto: auto, topic: topicSecurity + 1})
	mb.put(msg{account: "o", folder: "Inbox", id: "sec2@contoso.example", from: bridge.Address{Name: "Contoso Account", Email: "security@contoso.example"},
		to: []bridge.Address{danaWork}, subject: "Your verification code", at: ago(7 * time.Hour), auto: auto, seen: true, topic: topicSecurity + 1})
	mb.put(msg{account: "g", folder: "INBOX", id: "sec3@accounts.example.com", from: bridge.Address{Name: "Example Mail", Email: "no-reply@accounts.example.com"},
		to: []bridge.Address{dana}, subject: "Password reset requested", at: ago(30 * time.Hour), auto: auto, topic: topicSecurity + 1})
	mb.put(msg{account: "g", folder: "INBOX", id: "rc1@fablebooks.example", from: bridge.Address{Name: "Fable Books", Email: "orders@fablebooks.example"},
		to: []bridge.Address{dana}, subject: "Your order #1042 receipt", at: ago(5 * time.Hour), auto: auto, labels: []string{"Receipts"}, topic: topicBills + 1,
		atts: []bridge.Attachment{pdf("receipt-1042.pdf", 31_000)}})
	mb.put(msg{account: "g", folder: "INBOX", id: "rf1@contoso-air.example", from: bridge.Address{Name: "Contoso Air", Email: "no-reply@contoso-air.example"},
		to: []bridge.Address{dana}, subject: "Refund issued for booking ABC123", at: ago(50 * time.Hour), auto: auto, seen: true})
}

// newsletters are the recurring senders: weekly, daily, monthly and yearly, read and unread.
func (mb *mailbox) newsletters() {
	// Weekly, with a one-click unsubscribe. Dana opens one in four.
	for i := range 12 {
		mb.put(msg{account: "g", folder: "INBOX", id: fmt.Sprintf("digest%02d@godigest.example", i),
			from: bridge.Address{Name: "The Go Digest", Email: "digest@godigest.example"}, to: []bridge.Address{dana},
			subject: fmt.Sprintf("Go Digest #%d: release notes and proposals", 300-i), at: ago(2*day + time.Duration(i)*7*day), seen: i%4 == 0,
			listID: "<digest.godigest.example>", unsub: "<https://godigest.example/unsubscribe?u=123>, <mailto:unsubscribe@godigest.example>", unsubPost: true,
			topic: topicGo + 1})
	}
	// Daily, never opened. The subject never changes, so the index sees one long thread.
	for i := range 30 {
		mb.put(msg{account: "g", folder: "INBOX", id: fmt.Sprintf("deals%02d@shop.example", i),
			from: bridge.Address{Name: "Shop Deals", Email: "deals@shop.example"}, to: []bridge.Address{dana},
			subject: "Today's deals", at: ago(3*time.Hour + time.Duration(i)*day),
			listID: "<deals.shop.example>", unsub: "<https://shop.example/unsub>", topic: topicDeals + 1})
	}
	// A monthly bill with a PDF. No unsubscribe link: it is not a newsletter.
	months := []string{"November", "October", "September", "August", "July", "June", "May", "April"}
	for i, month := range months {
		mb.put(msg{account: "g", folder: "INBOX", id: fmt.Sprintf("bill%02d@northwind-internet.example", i),
			from: bridge.Address{Name: "Northwind Internet", Email: "billing@northwind-internet.example"}, to: []bridge.Address{dana},
			subject: "Your Northwind Internet invoice for " + month, at: ago(27*day + time.Duration(i)*30*day), seen: true, auto: "auto-generated",
			labels: []string{"Receipts"}, atts: []bridge.Attachment{pdf("invoice-"+strings.ToLower(month)+".pdf", 42_000)}, topic: topicBills + 1})
	}
	// A monthly newsletter that can only be left by email.
	for i := range 6 {
		mb.put(msg{account: "g", folder: "INBOX", id: fmt.Sprintf("climate%02d@climate.example", i),
			from: bridge.Address{Name: "Climate Monthly", Email: "news@climate.example"}, to: []bridge.Address{dana},
			subject: fmt.Sprintf("Climate Monthly: issue %d", 40-i), at: ago(12*day + time.Duration(i)*30*day), seen: i%2 == 0,
			listID: "<news.climate.example>", unsub: "<mailto:leave@climate.example?subject=unsubscribe>"})
	}
	// Yearly, last seen 340 days ago: due again within a month.
	for i, age := range []time.Duration{340 * day, 705 * day} {
		mb.put(msg{account: "o", folder: "Inbox", id: fmt.Sprintf("domain%d@fabrikam-domains.example", i),
			from: bridge.Address{Name: "Fabrikam Domains", Email: "renewals@fabrikam-domains.example"}, to: []bridge.Address{danaWork},
			subject: "Your domain renewal receipt", at: ago(age), seen: true, precedence: "bulk"})
	}
	// Yearly, renewed 100 days ago: not due.
	for i, age := range []time.Duration{100 * day, 465 * day} {
		mb.put(msg{account: "g", folder: "INBOX", id: fmt.Sprintf("policy%d@tailspin-insurance.example", i),
			from: bridge.Address{Name: "Tailspin Insurance", Email: "policy@tailspin-insurance.example"}, to: []bridge.Address{dana},
			subject: "Policy renewal payment received", at: ago(age), seen: true, precedence: "bulk"})
	}
	// A monthly subscription charged 10 days ago: next due in about 20 days.
	for i := range 5 {
		mb.put(msg{account: "g", folder: "INBOX", id: fmt.Sprintf("stream%02d@streamco.example", i),
			from: bridge.Address{Name: "StreamCo", Email: "billing@streamco.example"}, to: []bridge.Address{dana},
			subject: "Your StreamCo subscription payment", at: ago(10*day + time.Duration(i)*30*day), seen: true,
			listID: "<billing.streamco.example>", unsub: "<https://streamco.example/account/email>", unsubPost: true, topic: topicBills + 1})
	}
}

// filler is four months of ordinary work mail from six colleagues, all read and answered.
func (mb *mailbox) filler() {
	colleagues := []bridge.Address{
		{Name: "Alex Kim", Email: "alex@contoso.example"}, {Name: "Jo Bauer", Email: "jo@contoso.example"},
		{Name: "Noor Haddad", Email: "noor@contoso.example"}, {Name: "Tomás Silva", Email: "tomas@contoso.example"},
		{Name: "Ines Moreau", Email: "ines@contoso.example"}, {Name: "Kofi Mensah", Email: "kofi@contoso.example"},
	}
	for i := range 120 {
		from := colleagues[i%len(colleagues)]
		mb.put(msg{account: "o", folder: "Inbox", id: fmt.Sprintf("status%03d@contoso.example", i), from: from, to: []bridge.Address{danaWork},
			subject: fmt.Sprintf("Status update %d", i), at: ago(2*day + time.Duration(i)*day), seen: true, answered: true})
	}
}

// filing records what the filer did: moves into month folders, one undone and one that never happened.
func (mb *mailbox) filing() {
	file := func(messageID, to string, requested time.Duration, confirm bool, undone time.Duration) {
		mb.t.Helper()
		id := mb.id(messageID)
		account := strings.SplitN(mb.refOf(id), ":", 2)[0]
		from := mb.folderOf(id)
		logID, err := mb.db.LogFiling(ctx, id, from, to, ago(requested))
		if err != nil {
			mb.t.Fatal(err)
		}
		if !confirm {
			if err := mb.db.FailFiling(ctx, logID, "the mail client was closed"); err != nil {
				mb.t.Fatal(err)
			}
			return
		}
		if err := mb.db.ConfirmFiling(ctx, logID, ago(requested-time.Minute)); err != nil {
			mb.t.Fatal(err)
		}
		if undone > 0 {
			if err := mb.db.MarkUndone(ctx, logID, ago(undone)); err != nil {
				mb.t.Fatal(err)
			}
			return
		}
		if err := mb.db.MessageMoved(ctx, id, mb.folders[account+":"+to].ID, "moved-"+messageID); err != nil {
			mb.t.Fatal(err)
		}
	}
	file("f1@contoso-air.example", "2026/12", 3*time.Hour, true, 0)                 // Inbox, in the last day
	file("rc1@fablebooks.example", "2026/12", 4*time.Hour, true, 0)                 // Inbox, in the last day
	file("p2@example.com", "2026/12", 20*time.Hour, true, 0)                        // Sent, in the last day
	file("sec2@contoso.example", "2026/12", 5*time.Hour, true, 0)                   // Outlook Inbox, in the last day
	file("sh1@fabrikam.example", "2026/12", 7*time.Hour, true, 6*time.Hour)         // moved back an hour later
	file("deals00@shop.example", "2026/12", 2*time.Hour, false, 0)                  // never happened
	file("digest01@godigest.example", "2026/11", 9*day-time.Hour, true, 0)          // long before the last day
	file("bill00@northwind-internet.example", "2026/11", 27*day-time.Hour, true, 0) // long before the last day
}

func (mb *mailbox) refOf(id int64) string {
	mb.t.Helper()
	var ref string
	if err := mb.db.Reader().QueryRow(`SELECT f.client_ref FROM message m JOIN folder f ON f.id = m.folder_id WHERE m.id = ?`, id).Scan(&ref); err != nil {
		mb.t.Fatal(err)
	}
	return ref
}

func (mb *mailbox) folderOf(id int64) string {
	mb.t.Helper()
	var path string
	if err := mb.db.Reader().QueryRow(`SELECT f.path FROM message m JOIN folder f ON f.id = m.folder_id WHERE m.id = ?`, id).Scan(&path); err != nil {
		mb.t.Fatal(err)
	}
	return path
}

// subjects lists the subjects of summaries, for short assertions.
func subjects(ms []MessageSummary) []string {
	out := make([]string, len(ms))
	for i, m := range ms {
		out[i] = m.Subject
	}
	return out
}

func boolPtr(b bool) *bool { return &b }
