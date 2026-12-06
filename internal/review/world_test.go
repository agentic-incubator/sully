package review

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/fake"
	"github.com/agentic-incubator/sully/internal/query"
	"github.com/agentic-incubator/sully/internal/store"
	"github.com/agentic-incubator/sully/internal/store/storetest"
)

// Everything in these tests is made up: Dana Reyes, Acme, Northwind, Contoso, Fabrikam, Tailspin,
// Litware, StreamCo, CloudBox and every address, subject, order number and amount.

const (
	meGmail = "dana@gmail.example"
	meWork  = "dana.reyes@contoso.example"
)

// testNow is "now" in every test: Monday 5 January 2026, 09:00 UTC, just after the made-up year.
var testNow = time.Date(2026, 1, 5, 9, 0, 0, 0, time.UTC)

func fixedNow() time.Time { return testNow }

func on(year int, month time.Month, day int) time.Time {
	return time.Date(year, month, day, 10, 0, 0, 0, time.UTC)
}

// world is a made-up mail client and a temporary index that has recorded its messages.
type world struct {
	t        *testing.T
	db       *store.DB
	mail     *fake.Client
	accounts map[string]store.Account // by the client's account ref: "g" (Gmail) and "w" (work, Outlook)
	seq      int
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, db: storetest.OpenTemp(t), mail: fake.New(""), accounts: map[string]store.Account{}}
	ctx := context.Background()
	for _, a := range [][3]string{{"g", bridge.ProviderGmail, meGmail}, {"w", bridge.ProviderOutlook, meWork}} {
		acct, err := w.db.UpsertAccount(ctx, w.mail.AddAccount(a[0], a[1], a[2]))
		if err != nil {
			t.Fatal(err)
		}
		w.accounts[a[0]] = acct
	}
	if err := w.db.MarkMe(ctx, []string{meGmail, meWork}); err != nil {
		t.Fatal(err)
	}
	return w
}

// letter is one made-up message.
type letter struct {
	Account   string // "g" (the default) or "w"
	Folder    string // "INBOX" by default
	ID        string // Message-ID; made up when empty
	From      bridge.Address
	To        []bridge.Address // the account's own address by default
	Subject   string
	Body      string
	At        time.Time
	List      bool // carries list headers, as newsletters do
	Seen      bool
	Answered  bool
	InReplyTo string
	Files     []string // attachment names
}

// deliver puts a message in the made-up client and records its metadata in the index, as a sync
// would. The body stays in the client.
func (w *world) deliver(l letter) int64 {
	w.t.Helper()
	ctx := context.Background()
	if l.Account == "" {
		l.Account = "g"
	}
	if l.Folder == "" {
		l.Folder = "INBOX"
	}
	w.seq++
	if l.ID == "" {
		l.ID = fmt.Sprintf("m%04d@mail.example", w.seq)
	}
	acct := w.accounts[l.Account]
	if len(l.To) == 0 {
		l.To = []bridge.Address{{Name: "Dana Reyes", Email: acct.Email}}
	}
	m := bridge.Message{
		MessageID: l.ID, Subject: l.Subject, Date: l.At, From: l.From, To: l.To,
		Seen: l.Seen, Answered: l.Answered, InReplyTo: l.InReplyTo, Size: int64(len(l.Body)),
	}
	if l.List {
		m.ListID = "<news." + bridge.DomainOf(l.From.Email) + ">"
		m.ListUnsubscribe = "<https://" + bridge.DomainOf(l.From.Email) + "/unsubscribe>"
	}
	for i, name := range l.Files {
		m.Attachments = append(m.Attachments, bridge.Attachment{Part: fmt.Sprint(i + 2), Filename: name, MIMEType: "application/octet-stream", Size: 2048})
	}
	if _, err := w.mail.EnsureFolder(ctx, l.Account, l.Folder); err != nil {
		w.t.Fatal(err)
	}
	m = w.mail.Deliver(l.Account, l.Folder, m, l.Body)
	folders, err := w.mail.Folders(ctx, l.Account)
	if err != nil {
		w.t.Fatal(err)
	}
	for _, f := range folders {
		if f.Path == "Trash" {
			f.Role = bridge.RoleTrash // the made-up client does not know what a trash folder is
		}
		if _, err := w.db.UpsertFolder(ctx, acct.ID, f); err != nil {
			w.t.Fatal(err)
		}
	}
	id, _, err := w.db.UpsertMessage(ctx, acct.ID, m, w.mail.ClientLink(m.MessageID), testNow)
	if err != nil {
		w.t.Fatal(err)
	}
	return id
}

// engine returns the read API over the index, with the test's clock.
func (w *world) engine() *query.Engine {
	w.t.Helper()
	if err := w.db.RebuildSenderStats(context.Background()); err != nil {
		w.t.Fatal(err)
	}
	e, err := query.New(w.db.Reader(), query.Options{Now: fixedNow})
	if err != nil {
		w.t.Fatal(err)
	}
	return e
}

func addr(name, email string) bridge.Address { return bridge.Address{Name: name, Email: email} }

// file records that sully moved a message out of the Inbox into its month folder, as the filer would.
func (w *world) file(id int64, account string, received, filed time.Time) {
	w.t.Helper()
	ctx := context.Background()
	acct := w.accounts[account]
	path := received.Format("2006/01")
	folder, err := w.db.UpsertFolder(ctx, acct.ID, bridge.Folder{AccountRef: account, Ref: account + ":" + path, Path: path, Role: bridge.RoleYearMonth})
	if err != nil {
		w.t.Fatal(err)
	}
	logID, err := w.db.LogFiling(ctx, id, "INBOX", path, filed)
	if err != nil {
		w.t.Fatal(err)
	}
	if err := w.db.ConfirmFiling(ctx, logID, filed); err != nil {
		w.t.Fatal(err)
	}
	var ref string
	if err := w.db.Reader().QueryRow(`SELECT client_ref FROM message WHERE id = ?`, id).Scan(&ref); err != nil {
		w.t.Fatal(err)
	}
	if err := w.db.MessageMoved(ctx, id, folder.ID, ref); err != nil {
		w.t.Fatal(err)
	}
}
