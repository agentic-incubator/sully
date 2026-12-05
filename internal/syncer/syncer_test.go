package syncer

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/fake"
	"github.com/agentic-incubator/sully/internal/store"
	"github.com/agentic-incubator/sully/internal/store/storetest"
)

// Every name, address and subject here is made up.

var (
	ctx = context.Background()
	t0  = time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
)

const (
	gmailAddr   = "dana@example.com"
	outlookAddr = "dana.reyes@contoso.example"
	otherAddr   = "dana@fabrikam.example"
)

// world is a made-up mail client with a Gmail, an Outlook and an other-provider account, and an index
// that already knows them.
type world struct {
	client *fake.Client
	db     *store.DB
}

func newWorld(t *testing.T) world {
	t.Helper()
	w := world{client: fake.New(bridge.ClientAppleMail), db: storetest.OpenTemp(t)}
	w.client.AddAccount("g", bridge.ProviderGmail, gmailAddr)
	w.client.AddAccount("o", bridge.ProviderOutlook, outlookAddr)
	w.client.AddAccount("x", bridge.ProviderOther, otherAddr)
	if _, err := Discover(ctx, w.client, w.db); err != nil {
		t.Fatal(err)
	}
	return w
}

// deliver puts a made-up message into a folder of an account, n minutes after t0.
func (w world) deliver(account, folder, id, from, subject string, n int) bridge.Message {
	at := t0.Add(time.Duration(n) * time.Minute)
	return w.client.Deliver(account, folder, bridge.Message{
		MessageID: id, Date: at, Received: at, Subject: subject,
		From: bridge.Address{Email: from}, To: []bridge.Address{{Email: gmailAddr}},
	}, "Body text that must never reach the index.")
}

func (w world) run(t *testing.T, opts Options) Result {
	t.Helper()
	if opts.Now == nil {
		opts.Now = func() time.Time { return t0 }
	}
	res, err := Run(ctx, w.client, w.db, opts)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return res
}

func one[T any](t *testing.T, db *store.DB, query string, args ...any) T {
	t.Helper()
	var v T
	if err := db.Reader().QueryRow(query, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return v
}

// subjects lists the subjects in the index, oldest first.
func subjects(t *testing.T, db *store.DB) []string {
	t.Helper()
	rows, err := db.Reader().Query(`SELECT subject FROM message ORDER BY received_at, id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func account(t *testing.T, db *store.DB, email string) store.Account {
	t.Helper()
	all, err := db.Accounts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range all {
		if a.Email == email {
			return a
		}
	}
	t.Fatalf("no account %s in the index", email)
	return store.Account{}
}

func TestDiscover(t *testing.T) {
	client := fake.New(bridge.ClientThunderbird)
	client.AddAccount("g", bridge.ProviderGmail, "Dana@Example.com")
	client.AddAccount("o", bridge.ProviderOutlook, outlookAddr)
	client.AddAccount("x", bridge.ProviderOther, otherAddr)
	db := storetest.OpenTemp(t)

	got, err := Discover(ctx, client, db)
	if err != nil || len(got) != 3 {
		t.Fatalf("Discover = %v, %v", got, err)
	}
	for i, want := range []struct {
		email, provider string
		enabled         bool
		folders         int
	}{
		{gmailAddr, bridge.ProviderGmail, true, 2},
		{outlookAddr, bridge.ProviderOutlook, true, 2},
		{otherAddr, bridge.ProviderOther, false, 0}, // not chosen, so not even its folder names are read
	} {
		a := got[i]
		if a.Email != want.email || a.Provider != want.provider || a.Enabled != want.enabled || a.Client != bridge.ClientThunderbird {
			t.Errorf("account %d = %+v, want %+v", i, a, want)
		}
		if n := one[int](t, db, `SELECT count(*) FROM folder WHERE account_id = ?`, a.ID); n != want.folders {
			t.Errorf("%s: %d folders recorded, want %d", a.Email, n, want.folders)
		}
	}
	if got := one[string](t, db, `SELECT group_concat(path || ':' || role, ' ') FROM (SELECT * FROM folder WHERE account_id = ? ORDER BY path)`, got[0].ID); got != "INBOX:inbox [Gmail]/Sent Mail:sent" {
		t.Errorf("Gmail folders = %q", got)
	}

	// The person turns Gmail off and the other account on; looking again must not undo that.
	if err := db.SetAccountEnabled(ctx, got[0].ID, false); err != nil {
		t.Fatal(err)
	}
	if err := db.SetAccountEnabled(ctx, got[2].ID, true); err != nil {
		t.Fatal(err)
	}
	client.AddAccount("n", bridge.ProviderGmail, "new@example.com")
	again, err := Discover(ctx, client, db)
	if err != nil || len(again) != 4 {
		t.Fatalf("second Discover = %v, %v", again, err)
	}
	if again[0].Enabled || !again[1].Enabled || !again[2].Enabled || !again[3].Enabled {
		t.Errorf("second Discover changed a choice: %+v", again)
	}
	if n := one[int](t, db, `SELECT count(*) FROM folder WHERE account_id = ?`, again[2].ID); n != 2 {
		t.Errorf("an account that was turned on must get its folders listed, got %d", n)
	}
	if len(client.Calls) != 0 {
		t.Errorf("Discover asked the mail client to change something: %v", client.Calls)
	}
}

func TestRunRecordsOnlyNewMail(t *testing.T) {
	w := newWorld(t)
	w.deliver("g", "INBOX", "g1@example.org", "sam@northwind.example", "Venue deposit", 1)
	w.deliver("g", "INBOX", "g2@example.org", "news@tailspin.example", "The week in climate", 2)
	sentAt := t0.Add(3 * time.Minute)
	w.client.Deliver("g", "[Gmail]/Sent Mail", bridge.Message{
		MessageID: "g3@example.com", Date: sentAt, Subject: "Re: Venue deposit",
		From: bridge.Address{Email: gmailAddr}, To: []bridge.Address{{Email: "sam@northwind.example"}},
	}, "Body text that must never reach the index.")
	w.deliver("o", "INBOX", "o1@acme.example", "billing@acme.example", "Invoice 2291", 4)
	w.deliver("o", "Sent", "o2@contoso.example", outlookAddr, "Re: Invoice 2291", 5)
	w.deliver("x", "INBOX", "x1@example.org", "a@example.org", "Not a chosen account", 6)

	if got, want := w.run(t, Options{}), (Result{Accounts: 2, Folders: 4, Seen: 5, New: 5}); got != want {
		t.Fatalf("first run = %+v, want %+v", got, want)
	}
	if got, want := subjects(t, w.db), []string{"Venue deposit", "The week in climate", "Re: Venue deposit", "Invoice 2291", "Re: Invoice 2291"}; !slices.Equal(got, want) {
		t.Errorf("index holds %v, want %v", got, want)
	}
	for name, tc := range map[string]struct{ query, want string }{
		"each message under its account": {`SELECT group_concat(n, ' ') FROM (SELECT a.provider || ':' || count(*) AS n FROM message m JOIN account a ON a.id = m.account_id GROUP BY a.id ORDER BY a.id)`, "gmail:3 outlook:2"},
		"folders":                        {`SELECT group_concat(n, ' ') FROM (SELECT f.role || ':' || count(*) AS n FROM message m JOIN folder f ON f.id = m.folder_id GROUP BY f.role ORDER BY f.role)`, "inbox:3 sent:2"},
		"desktop link from the bridge":   {`SELECT client_link FROM message WHERE message_id_hdr = 'g1@example.org'`, "message://%3Cg1@example.org%3E"},
		"Gmail web link":                 {`SELECT web_link FROM message WHERE message_id_hdr = 'g1@example.org'`, "https://mail.google.com/mail/u/0/#search/rfc822msgid%3Ag1%40example.org"},
		"Outlook web link is a search":   {`SELECT web_link LIKE 'https://outlook.office.com/mail/%' FROM message WHERE message_id_hdr = 'o1@acme.example'`, "1"},
		"first seen":                     {`SELECT count(*) FROM message WHERE first_seen_at = ` + fmt.Sprint(t0.Unix()), "5"},
		"own addresses are me":           {`SELECT group_concat(email, ' ') FROM (SELECT email FROM address WHERE is_me = 1 ORDER BY email)`, "dana.reyes@contoso.example dana@example.com dana@fabrikam.example"},
		"the reply joined its thread":    {`SELECT count(DISTINCT thread_id) FROM message WHERE subject LIKE '%Venue deposit'`, "1"},
	} {
		if got := one[string](t, w.db, tc.query); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}

	// Nothing new: nothing read.
	if got, want := w.run(t, Options{}), (Result{Accounts: 2, Folders: 4}); got != want {
		t.Errorf("run with nothing new = %+v, want %+v", got, want)
	}

	// More mail arrives; only that is recorded.
	w.deliver("g", "INBOX", "g4@example.org", "sam@northwind.example", "Kitchen remodel", 10)
	w.deliver("o", "INBOX", "o3@acme.example", "billing@acme.example", "Invoice 2292", 11)
	later := t0.Add(time.Hour)
	if got, want := w.run(t, Options{Now: func() time.Time { return later }}), (Result{Accounts: 2, Folders: 4, Seen: 2, New: 2}); got != want {
		t.Errorf("second run = %+v, want %+v", got, want)
	}
	if n := one[int](t, w.db, `SELECT count(*) FROM message`); n != 7 {
		t.Errorf("index holds %d messages, want 7", n)
	}
	if n := one[int](t, w.db, `SELECT count(*) FROM message WHERE first_seen_at = ?`, later.Unix()); n != 2 {
		t.Errorf("%d messages carry the second run's time, want 2", n)
	}

	// Reading only ever reads: no folder was made, no message moved, and no body was kept.
	if len(w.client.Calls) != 0 {
		t.Errorf("sync asked the mail client to change something: %v", w.client.Calls)
	}
	if n := one[int](t, w.db, `SELECT count(*) FROM message_fts WHERE message_fts MATCH 'reach'`); n != 0 {
		t.Error("a word from a message body is in the search index")
	}
}

func TestRunRecordsLabelsPerProvider(t *testing.T) {
	w := newWorld(t)
	at := t0
	w.client.Deliver("g", "INBOX", bridge.Message{MessageID: "l1@example.org", Date: at, Subject: "Labelled", From: bridge.Address{Email: "a@example.org"}, Labels: []string{"Clients"}}, "")
	w.client.Deliver("o", "INBOX", bridge.Message{MessageID: "l2@example.org", Date: at, Subject: "Categorised", From: bridge.Address{Email: "a@example.org"}, Labels: []string{"Red category"}}, "")
	w.run(t, Options{})
	if got := one[string](t, w.db, `SELECT group_concat(n, ' ') FROM (SELECT name || ':' || kind AS n FROM label ORDER BY name)`); got != "Clients:gmail_label Red category:outlook_category" {
		t.Errorf("labels = %q", got)
	}
}

func TestRunFollowsAMove(t *testing.T) {
	w := newWorld(t)
	m := w.deliver("g", "INBOX", "mv1@example.org", "sam@northwind.example", "To be filed", 1)
	w.deliver("g", "INBOX", "mv2@example.org", "sam@northwind.example", "Stays put", 2)
	w.run(t, Options{})

	// The mail client moves the message, as it does when sully files it or the person drags it.
	month, err := w.client.EnsureFolder(ctx, "g", "2026/12")
	if err != nil {
		t.Fatal(err)
	}
	moved, err := w.client.Move(ctx, []bridge.MessageRef{bridge.RefOf(m)}, month)
	if err != nil || moved[0].Err != nil {
		t.Fatal(moved, err)
	}

	// The fake client does not report a move as new mail, so the index catches up on a full read.
	if got, want := w.run(t, Options{Full: true}), (Result{Accounts: 2, Folders: 6, Seen: 2, New: 0}); got != want {
		t.Errorf("full run = %+v, want %+v", got, want)
	}
	if got := one[string](t, w.db, `SELECT f.path || '|' || f.role || '|' || m.client_ref FROM message m JOIN folder f ON f.id = m.folder_id WHERE m.message_id_hdr = 'mv1@example.org'`); got != "2026/12|year_month|"+moved[0].NewRef {
		t.Errorf("after the move the index says %q, want the month folder and the new ref %q", got, moved[0].NewRef)
	}
	if got := one[string](t, w.db, `SELECT f.path FROM message m JOIN folder f ON f.id = m.folder_id WHERE m.message_id_hdr = 'mv2@example.org'`); got != "INBOX" {
		t.Errorf("the other message is now in %q", got)
	}
	if n := one[int](t, w.db, `SELECT count(*) FROM message`); n != 2 {
		t.Errorf("a move must not add a row: %d messages", n)
	}
}

func TestRunFullReadsEverythingAgainWithoutDuplicates(t *testing.T) {
	w := newWorld(t)
	for i := range 5 {
		w.deliver("g", "INBOX", fmt.Sprintf("f%d@example.org", i), "sam@northwind.example", fmt.Sprintf("Message %d", i), i)
	}
	w.run(t, Options{})
	before := account(t, w.db, gmailAddr).SyncCursor
	if got, want := w.run(t, Options{Full: true, Accounts: []string{" Dana@Example.com "}}), (Result{Accounts: 1, Folders: 2, Seen: 5}); got != want {
		t.Errorf("full run = %+v, want %+v", got, want)
	}
	if n := one[int](t, w.db, `SELECT count(*) FROM message`); n != 5 {
		t.Errorf("%d messages after a full run, want 5", n)
	}
	if after := account(t, w.db, gmailAddr).SyncCursor; after != before || after == "" {
		t.Errorf("cursor after a full run = %q, want %q", after, before)
	}
}

func TestRunPagesSavesTheCursorAndResumes(t *testing.T) {
	w := newWorld(t)
	for i := range 5 {
		w.deliver("g", "INBOX", fmt.Sprintf("p%d@example.org", i), "sam@northwind.example", fmt.Sprintf("Message %d", i), i)
	}
	stopCtx, stop := context.WithCancel(ctx)
	defer stop()
	var progress []Progress
	res, err := Run(stopCtx, w.client, w.db, Options{PageSize: 2, Accounts: []string{gmailAddr}, Progress: func(p Progress) {
		progress = append(progress, p)
		stop() // the person presses Ctrl-C during the first page
	}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run after cancel = %v, want context.Canceled", err)
	}
	if want := (Result{Folders: 2, Seen: 2, New: 2}); res != want {
		t.Errorf("stopped run = %+v, want %+v", res, want)
	}
	if want := []Progress{{Account: gmailAddr, Folder: "INBOX", Seen: 2, New: 2}}; !slices.Equal(progress, want) {
		t.Errorf("progress = %+v, want %+v", progress, want)
	}
	if got := account(t, w.db, gmailAddr).SyncCursor; got != "2" {
		t.Errorf("cursor after the first page = %q, want it saved at 2", got)
	}

	// The next run picks up after the page that was saved.
	progress = nil
	res, err = Run(ctx, w.client, w.db, Options{PageSize: 2, Accounts: []string{gmailAddr}, Progress: func(p Progress) { progress = append(progress, p) }})
	if err != nil {
		t.Fatal(err)
	}
	if want := (Result{Accounts: 1, Folders: 2, Seen: 3, New: 3}); res != want {
		t.Errorf("resumed run = %+v, want %+v", res, want)
	}
	if want := []Progress{{gmailAddr, "INBOX", 2, 2}, {gmailAddr, "INBOX", 3, 3}}; !slices.Equal(progress, want) {
		t.Errorf("progress = %+v, want %+v", progress, want)
	}
	if got := subjects(t, w.db); len(got) != 5 {
		t.Errorf("index holds %v", got)
	}
}

func TestRunChoosesAccounts(t *testing.T) {
	w := newWorld(t)
	w.deliver("g", "INBOX", "c1@example.org", "a@example.org", "Gmail", 1)
	w.deliver("o", "INBOX", "c2@example.org", "a@example.org", "Outlook", 2)
	w.deliver("x", "INBOX", "c3@example.org", "a@example.org", "Other", 3)
	other := account(t, w.db, otherAddr)

	// A turned-on account of another provider is still left out unless it is named.
	if err := w.db.SetAccountEnabled(ctx, other.ID, true); err != nil {
		t.Fatal(err)
	}
	if got, want := w.run(t, Options{}), (Result{Accounts: 2, Folders: 4, Seen: 2, New: 2}); got != want {
		t.Errorf("default run = %+v, want %+v", got, want)
	}
	if got, want := w.run(t, Options{Accounts: []string{otherAddr}}), (Result{Accounts: 1, Folders: 2, Seen: 1, New: 1}); got != want {
		t.Errorf("named other account = %+v, want %+v", got, want)
	}

	// Turned off: skipped by default, refused by name.
	if err := w.db.SetAccountEnabled(ctx, account(t, w.db, outlookAddr).ID, false); err != nil {
		t.Fatal(err)
	}
	w.deliver("o", "INBOX", "c4@example.org", "a@example.org", "Outlook while off", 4)
	if got, want := w.run(t, Options{}), (Result{Accounts: 1, Folders: 2}); got != want {
		t.Errorf("run with Outlook off = %+v, want %+v", got, want)
	}
	for name, tc := range map[string]struct {
		accounts []string
		want     string
	}{
		"turned off": {[]string{outlookAddr}, "turned off"},
		"unknown":    {[]string{"nobody@example.org"}, "no account nobody@example.org"},
	} {
		res, err := Run(ctx, w.client, w.db, Options{Accounts: tc.accounts})
		if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "sully accounts") {
			t.Errorf("%s: err = %v, want one that says %q and what to do", name, err, tc.want)
		}
		if res != (Result{}) {
			t.Errorf("%s: %+v was synced before the refusal", name, res)
		}
	}
	if n := one[int](t, w.db, `SELECT count(*) FROM message WHERE subject = 'Outlook while off'`); n != 0 {
		t.Error("mail of an account that is turned off was recorded")
	}

	// An account that belongs to another mail client is not this bridge's to read.
	thunderbird := fake.New(bridge.ClientThunderbird)
	thunderbird.AddAccount("g", bridge.ProviderGmail, gmailAddr)
	if got, err := Run(ctx, thunderbird, w.db, Options{}); err != nil || got != (Result{}) {
		t.Errorf("run through another client = %+v, %v; want nothing synced", got, err)
	}
}

// lateFolders is a mail client that leaves a folder out of its first folder lists, as when a folder is
// made between sync's look at the folders and its read of the messages.
type lateFolders struct {
	bridge.Source
	hide      string
	hideCalls int // how many Folders calls leave it out; -1 = always
	calls     int
}

func (l *lateFolders) Folders(ctx context.Context, accountRef string) ([]bridge.Folder, error) {
	l.calls++
	fs, err := l.Source.Folders(ctx, accountRef)
	if l.hideCalls >= 0 && l.calls > l.hideCalls {
		return fs, err
	}
	return slices.DeleteFunc(fs, func(f bridge.Folder) bool { return f.Path == l.hide }), err
}

func TestRunListsFoldersAgainForAnUnknownFolder(t *testing.T) {
	w := newWorld(t)
	w.deliver("g", "INBOX", "n1@example.org", "a@example.org", "In the Inbox", 1)
	w.deliver("g", "Receipts", "n2@example.org", "a@example.org", "In a new folder", 2)
	w.deliver("g", "Receipts", "n3@example.org", "a@example.org", "Also in the new folder", 3)
	src := &lateFolders{Source: w.client, hide: "Receipts", hideCalls: 1}

	res, err := Run(ctx, src, w.db, Options{Accounts: []string{gmailAddr}})
	if err != nil {
		t.Fatal(err)
	}
	if want := (Result{Accounts: 1, Folders: 3, Seen: 3, New: 3}); res != want {
		t.Errorf("run = %+v, want %+v", res, want)
	}
	if src.calls != 2 {
		t.Errorf("the folder list was read %d times, want 2 (once at the start, once for the unknown folder)", src.calls)
	}
	if got := one[int](t, w.db, `SELECT count(*) FROM message m JOIN folder f ON f.id = m.folder_id WHERE f.path = 'Receipts'`); got != 2 {
		t.Errorf("%d messages recorded in the new folder, want 2", got)
	}
}

func TestRunStopsAtAFolderTheClientNeverLists(t *testing.T) {
	w := newWorld(t)
	w.deliver("g", "INBOX", "u1@example.org", "a@example.org", "In the Inbox", 1)
	w.run(t, Options{})
	cursor := account(t, w.db, gmailAddr).SyncCursor
	w.deliver("g", "INBOX", "u2@example.org", "a@example.org", "Before the odd one", 2)
	w.deliver("g", "Ghost", "u3@example.org", "a@example.org", "In a folder nobody lists", 3)
	w.deliver("g", "Ghost", "u4@example.org", "a@example.org", "Same folder", 4)
	w.deliver("o", "INBOX", "u5@example.org", "a@example.org", "Another account", 5)
	src := &lateFolders{Source: w.client, hide: "Ghost", hideCalls: -1}

	res, err := Run(ctx, src, w.db, Options{})
	if err == nil || !strings.Contains(err.Error(), gmailAddr) || !strings.Contains(err.Error(), "sully sync") {
		t.Fatalf("err = %v, want one that names the account and says what to do", err)
	}
	// The other account is still synced, and the failed one will be read again from the same place.
	if want := (Result{Accounts: 1, Folders: 4, Seen: 2, New: 2}); res != want {
		t.Errorf("run = %+v, want %+v", res, want)
	}
	if got := account(t, w.db, gmailAddr).SyncCursor; got != cursor {
		t.Errorf("cursor moved to %q past a message that was not recorded (was %q)", got, cursor)
	}
	if src.calls != 3 { // Gmail: at the start and once more for the unknown folder; Outlook: at the start
		t.Errorf("the folder list was read %d times, want 3", src.calls)
	}
}

// stuck is a mail client that keeps saying more mail is waiting without ever moving its cursor.
type stuck struct{ bridge.Source }

func (stuck) Messages(context.Context, bridge.ListQuery) (bridge.Page, error) {
	return bridge.Page{Next: "", Done: false}, nil
}

func TestRunDoesNotLoopOnAClientThatMakesNoProgress(t *testing.T) {
	w := newWorld(t)
	done := make(chan error, 1)
	go func() {
		_, err := Run(ctx, stuck{w.client}, w.db, Options{Accounts: []string{gmailAddr}})
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "did not move forward") {
			t.Errorf("err = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run is still looping")
	}
}

// broken is a mail client that cannot read one account.
type broken struct {
	bridge.Source
	account string
}

func (b broken) Messages(ctx context.Context, q bridge.ListQuery) (bridge.Page, error) {
	if q.AccountRef == b.account {
		return bridge.Page{}, bridge.ErrPermission
	}
	return b.Source.Messages(ctx, q)
}

func TestRunKeepsGoingWhenOneAccountFails(t *testing.T) {
	w := newWorld(t)
	w.deliver("g", "INBOX", "b1@example.org", "a@example.org", "Gmail", 1)
	w.deliver("o", "INBOX", "b2@example.org", "a@example.org", "Outlook", 2)
	res, err := Run(ctx, broken{w.client, "g"}, w.db, Options{})
	if !errors.Is(err, bridge.ErrPermission) || !strings.Contains(err.Error(), gmailAddr) {
		t.Errorf("err = %v, want the permission error with the account's name", err)
	}
	if want := (Result{Accounts: 1, Folders: 4, Seen: 1, New: 1}); res != want {
		t.Errorf("run = %+v, want %+v", res, want)
	}
	if got := subjects(t, w.db); !slices.Equal(got, []string{"Outlook"}) {
		t.Errorf("index holds %v", got)
	}
}
