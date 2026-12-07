// Package applemailtest builds a made-up Apple Mail data folder for tests: an Envelope Index with
// the layout of a chosen macOS version, an Accounts4.sqlite, and .emlx message files, all inside
// the test's temporary folder. Nothing in it comes from real mail.
//
// It also builds tools/fakeosascript, the stand-in for osascript, and prepares the made-up Mail it
// plays scripts against.
//
// Typical use from another package's test:
//
//	md := applemailtest.NewMailDir(t, applemailtest.VariantMacOS26)
//	id := md.AddMessage(applemailtest.Message{Mailbox: "[Gmail]/All Mail", Labels: []string{"INBOX"}, Subject: "Hello"})
//	b, err := applemail.New(applemail.Options{MailDir: md.Dir, AccountsDB: md.AccountsDB, Runner: myRunner})
//
// This package does not import applemail, so applemail's own tests can use it.
package applemailtest

import (
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite" // the pure-Go SQLite driver, registered as "sqlite"

	"github.com/agentic-incubator/sully/tools/fakeosascript/fakemail"
)

// Index layouts a fixture can have. They match the schema files in testdata/applemail.
const (
	VariantMacOS15 = "macos15" // no message_global_data.message_id_header
	VariantMacOS26 = "macos26" // macOS 26 and 27
)

// The made-up accounts every fixture starts with.
const (
	GmailAccount   = "3F2A9C41-7B6D-4E18-9A55-0C1D2E3F4A5B" // imap://, has [Gmail]/ folders
	GmailAddress   = "dana.reyes@example.com"
	OutlookAccount = "A81B5D20-4C3E-4F7A-8B19-6D5E4F3A2B1C" // ews://
	OutlookAddress = "dana@contoso.example"
	OtherAccount   = "5C7E1F93-2A4B-4D6C-8E0F-1A2B3C4D5E6F" // imap://, neither Gmail nor Outlook
	OtherAddress   = "dana@fabrikam.example"
	LocalAccount   = "0D9E8F7A-6B5C-4D3E-9F2A-1B0C9D8E7F6A" // local://, Mail's "On My Mac"
)

// MailDir is a made-up Mail data folder.
type MailDir struct {
	tb testing.TB

	Dir        string // pass as applemail.Options.MailDir
	AccountsDB string // pass as applemail.Options.AccountsDB
	Variant    string
	VersionDir string // Dir/V10
	IndexPath  string // VersionDir/MailData/Envelope Index

	schemes  map[string]string // account -> URL scheme
	messages []stored
}

type stored struct {
	rowid   int64
	account string
	shown   string // the folder scripting would show the message in
	body    string
}

// Message describes one made-up message to add. Zero values get sensible made-up defaults.
type Message struct {
	RowID   int64    // force the index ROWID (0 = next free)
	Account string   // default GmailAccount
	Mailbox string   // folder the message is stored in; default "INBOX" ("[Gmail]/All Mail" when Labels is set)
	Labels  []string // Gmail: folders the message is labelled with

	MessageID   string // without angle brackets; default "<rowid>@mail.example.com" style
	NoMessageID bool   // record no Message-ID in the index (the .emlx still has it)
	Subject     string
	Prefix      string // "Re: " or "Fwd: "
	FromName    string
	From        string
	To, Cc, Bcc []string // addresses
	Date        time.Time
	Received    time.Time
	Read        bool
	Flagged     bool
	Answered    bool
	Deleted     bool
	Size        int64
	Thread      int64    // conversation id
	Attachments []string // file names

	Headers map[string]string // extra header lines for the .emlx, e.g. "List-Unsubscribe"
	Body    string            // plain text body for the .emlx
	Raw     []byte            // a whole RFC 822 message for the .emlx, instead of one built from the fields
	NoFile  bool              // index row only: Mail has not downloaded the message
	Partial bool              // write <rowid>.partial.emlx
}

// NewMailDir builds a made-up Mail folder in tb.TempDir() with the index layout of variant.
//
// It starts with three accounts and their usual folders and no messages:
// a Gmail account (INBOX, [Gmail]/All Mail, [Gmail]/Sent Mail, [Gmail]/Drafts, [Gmail]/Trash,
// [Gmail]/Spam, Receipts, 2026/11), an Outlook account over Exchange (Inbox, Sent Items, Drafts,
// Deleted Items, Junk Email, Archive), one other IMAP account (INBOX, Sent Messages), and Mail's
// local "On My Mac" storage.
func NewMailDir(tb testing.TB, variant string) *MailDir {
	tb.Helper()
	if variant != VariantMacOS15 && variant != VariantMacOS26 {
		tb.Fatalf("applemailtest: unknown variant %q", variant)
	}
	root := tb.TempDir()
	m := &MailDir{
		tb:         tb,
		Dir:        filepath.Join(root, "Mail"),
		AccountsDB: filepath.Join(root, "Accounts", "Accounts4.sqlite"),
		Variant:    variant,
		schemes: map[string]string{
			GmailAccount: "imap", OutlookAccount: "ews", OtherAccount: "imap", LocalAccount: "local",
		},
	}
	m.VersionDir = filepath.Join(m.Dir, "V10")
	m.IndexPath = filepath.Join(m.VersionDir, "MailData", "Envelope Index")
	mustMkdir(tb, filepath.Dir(m.IndexPath))
	mustMkdir(tb, filepath.Dir(m.AccountsDB))
	// An older, empty data folder beside it: the newest one with an index must win.
	mustMkdir(tb, filepath.Join(m.Dir, "V9", "MailData"))

	m.Exec(readTestdata(tb, "schema_"+variant+".sql"))
	m.ExecAccounts(readTestdata(tb, "schema_accounts4.sql"))
	m.ExecAccounts(`INSERT INTO ZACCOUNTTYPE (Z_PK, ZACCOUNTTYPEDESCRIPTION, ZIDENTIFIER) VALUES
		(1, 'Google', 'com.google'), (2, 'IMAP', 'com.apple.account.IMAP'),
		(3, 'Exchange', 'com.apple.account.Exchange'), (4, 'On My Mac', 'com.apple.account.OnMyDevice')`)
	// As on a real Mac, the Gmail mail account is a child row with no name of its own; the address
	// and the description sit on its parent.
	m.ExecAccounts(`INSERT INTO ZACCOUNT (Z_PK, ZACCOUNTTYPE, ZPARENTACCOUNT, ZIDENTIFIER, ZUSERNAME, ZACCOUNTDESCRIPTION) VALUES
		(1, 1, NULL, '9B8A7C6D-5E4F-4A3B-8C2D-1E0F9A8B7C6D', ?, 'Google'),
		(2, 2, 1, ?, NULL, NULL),
		(3, 3, NULL, ?, ?, 'Contoso'),
		(4, 2, NULL, ?, ?, 'Fabrikam Mail'),
		(5, 4, NULL, ?, NULL, 'On My Mac')`,
		GmailAddress, GmailAccount, OutlookAccount, OutlookAddress, OtherAccount, OtherAddress, LocalAccount)

	for _, p := range []string{"INBOX", "[Gmail]/All Mail", "[Gmail]/Sent Mail", "[Gmail]/Drafts", "[Gmail]/Trash", "[Gmail]/Spam", "Receipts", "2026/11"} {
		m.AddMailbox(GmailAccount, p)
	}
	for _, p := range []string{"Inbox", "Sent Items", "Drafts", "Deleted Items", "Junk Email", "Archive"} {
		m.AddMailbox(OutlookAccount, p)
	}
	for _, p := range []string{"INBOX", "Sent Messages"} {
		m.AddMailbox(OtherAccount, p)
	}
	m.AddMailbox(LocalAccount, "Recovered Messages")
	return m
}

// MailboxURL returns the URL Mail's index uses for a folder: scheme://ACCOUNT/percent-encoded path.
func (m *MailDir) MailboxURL(account, path string) string {
	scheme := m.schemes[account]
	if scheme == "" {
		scheme = "imap"
	}
	parts := strings.Split(path, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return scheme + "://" + account + "/" + strings.Join(parts, "/")
}

// AddMailbox adds a folder to the index if it is not there and returns its URL.
func (m *MailDir) AddMailbox(account, path string) string {
	m.tb.Helper()
	u := m.MailboxURL(account, path)
	m.Exec(`INSERT OR IGNORE INTO mailboxes (url) VALUES (?)`, u)
	return u
}

// AddMessage adds a message to the index and, unless NoFile is set, writes its .emlx file where
// Mail would keep it. It returns the message's index ROWID, which is also its number in scripting.
func (m *MailDir) AddMessage(msg Message) int64 {
	m.tb.Helper()
	if msg.Account == "" {
		msg.Account = GmailAccount
	}
	if msg.Mailbox == "" {
		msg.Mailbox = "INBOX"
		if len(msg.Labels) > 0 {
			msg.Mailbox = "[Gmail]/All Mail"
		}
	}
	if msg.From == "" {
		msg.From, msg.FromName = "sender@example.org", "Sam Sender"
	}
	if msg.Date.IsZero() {
		msg.Date = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	}
	if msg.Received.IsZero() {
		msg.Received = msg.Date.Add(30 * time.Second)
	}
	if msg.Body == "" && msg.Raw == nil {
		msg.Body = "Hello,\r\nthis is a made-up message.\r\n"
	}
	m.AddMailbox(msg.Account, msg.Mailbox)
	for _, l := range msg.Labels {
		m.AddMailbox(msg.Account, l)
	}

	var rowid int64
	m.withDB(m.IndexPath, func(db *sql.DB) {
		subject := lookupOrInsert(m.tb, db, `SELECT ROWID FROM subjects WHERE subject = ?`, `INSERT INTO subjects (subject) VALUES (?)`, msg.Subject)
		sender := lookupOrInsert(m.tb, db, `SELECT ROWID FROM addresses WHERE address = ? AND comment = ?`, `INSERT INTO addresses (address, comment) VALUES (?, ?)`, msg.From, msg.FromName)
		box := mailboxID(m.tb, db, m.MailboxURL(msg.Account, msg.Mailbox))

		res := mustExec(m.tb, db, `INSERT INTO message_global_data (message_id) VALUES (0)`)
		global, _ := res.LastInsertId()

		flags := int64(0)
		if msg.Read {
			flags |= 1 << 0
		}
		if msg.Answered {
			flags |= 1 << 2
		}
		if msg.Flagged {
			flags |= 1 << 4
		}
		var forced any
		if msg.RowID != 0 {
			forced = msg.RowID
		}
		res = mustExec(m.tb, db, `INSERT INTO messages (ROWID, global_message_id, sender, subject_prefix, subject, date_sent, date_received,
			mailbox, flags, read, flagged, deleted, size, conversation_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			forced, global, sender, msg.Prefix, subject, msg.Date.Unix(), msg.Received.Unix(), box, flags,
			boolInt(msg.Read), boolInt(msg.Flagged), boolInt(msg.Deleted), msg.Size, msg.Thread)
		rowid, _ = res.LastInsertId()

		if msg.MessageID == "" {
			msg.MessageID = fmt.Sprintf("made-up-%d@mail.example.com", rowid)
		}
		if m.Variant == VariantMacOS26 && !msg.NoMessageID {
			// Mail stores the header value with its angle brackets.
			mustExec(m.tb, db, `UPDATE message_global_data SET message_id_header = ? WHERE ROWID = ?`, "<"+msg.MessageID+">", global)
		}
		for kind, list := range [][]string{msg.To, msg.Cc, msg.Bcc} {
			for pos, addr := range list {
				a := lookupOrInsert(m.tb, db, `SELECT ROWID FROM addresses WHERE address = ? AND comment = ?`, `INSERT INTO addresses (address, comment) VALUES (?, ?)`, addr, "")
				mustExec(m.tb, db, `INSERT INTO recipients (message, address, type, position) VALUES (?, ?, ?, ?)`, rowid, a, kind, pos)
			}
		}
		for i, name := range msg.Attachments {
			mustExec(m.tb, db, `INSERT INTO attachments (message, attachment_id, name) VALUES (?, ?, ?)`, rowid, strconv.Itoa(i+2), name)
		}
		for _, l := range msg.Labels {
			mustExec(m.tb, db, `INSERT INTO labels (message_id, mailbox_id) VALUES (?, ?)`, rowid, mailboxID(m.tb, db, m.MailboxURL(msg.Account, l)))
		}
	})

	if !msg.NoFile {
		raw := msg.Raw
		if raw == nil {
			raw = buildRaw(msg)
		}
		m.WriteEmlx(msg.Account, msg.Mailbox, rowid, raw, msg.Partial)
	}
	shown := msg.Mailbox
	if len(msg.Labels) > 0 {
		shown = msg.Labels[0]
	}
	m.messages = append(m.messages, stored{rowid: rowid, account: msg.Account, shown: shown, body: msg.Body})
	return rowid
}

// EmlxPath returns where Mail would keep the file of a message stored in a folder.
func (m *MailDir) EmlxPath(account, mailbox string, rowid int64, partial bool) string {
	// The store folder is a UUID that Mail records nowhere readable; the made-up one is fixed, and
	// shared with the made-up Mail, which moves the files along with the messages.
	return fakemail.EmlxPath(m.VersionDir, account, mailbox, rowid, partial)
}

// WriteEmlx writes raw (an RFC 822 message) as the .emlx file of a message: a byte count line, the
// message, and a small made-up property list. It returns the file's path.
func (m *MailDir) WriteEmlx(account, mailbox string, rowid int64, raw []byte, partial bool) string {
	m.tb.Helper()
	return m.WriteEmlxBytes(account, mailbox, rowid, EmlxBytes(raw), partial)
}

// WriteEmlxBytes writes data, unchanged, as the .emlx file of a message. Use it for damaged files.
func (m *MailDir) WriteEmlxBytes(account, mailbox string, rowid int64, data []byte, partial bool) string {
	m.tb.Helper()
	path := m.EmlxPath(account, mailbox, rowid, partial)
	mustMkdir(m.tb, filepath.Dir(path))
	if err := os.WriteFile(path, data, 0o600); err != nil {
		m.tb.Fatal(err)
	}
	return path
}

// Plist is the made-up property list Mail appends to every .emlx file.
const Plist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>date-received</key>
	<integer>1796115630</integer>
	<key>flags</key>
	<integer>8590195713</integer>
	<key>remote-id</key>
	<string>4242</string>
</dict>
</plist>
`

// EmlxBytes wraps an RFC 822 message the way Mail stores it.
func EmlxBytes(raw []byte) []byte {
	out := []byte(strconv.Itoa(len(raw)) + "\n")
	out = append(out, raw...)
	return append(out, Plist...)
}

func buildRaw(msg Message) []byte {
	var sb strings.Builder
	header := func(k, v string) {
		if v != "" {
			sb.WriteString(k + ": " + v + "\r\n")
		}
	}
	from := msg.From
	if msg.FromName != "" {
		from = msg.FromName + " <" + msg.From + ">"
	}
	header("From", from)
	header("To", strings.Join(msg.To, ", "))
	header("Cc", strings.Join(msg.Cc, ", "))
	header("Subject", msg.Prefix+msg.Subject)
	header("Date", msg.Date.Format(time.RFC1123Z))
	header("Message-ID", "<"+msg.MessageID+">")
	header("MIME-Version", "1.0")
	header("Content-Type", "text/plain; charset=utf-8")
	for k, v := range msg.Headers {
		header(k, v)
	}
	sb.WriteString("\r\n")
	sb.WriteString(msg.Body)
	return []byte(sb.String())
}

// Exec runs SQL against the made-up Envelope Index (to add rows, or to break the layout on purpose).
func (m *MailDir) Exec(query string, args ...any) {
	m.tb.Helper()
	m.withDB(m.IndexPath, func(db *sql.DB) { mustExec(m.tb, db, query, args...) })
}

// ExecAccounts runs SQL against the made-up Accounts4.sqlite.
func (m *MailDir) ExecAccounts(query string, args ...any) {
	m.tb.Helper()
	m.withDB(m.AccountsDB, func(db *sql.DB) { mustExec(m.tb, db, query, args...) })
}

// withDB opens the file for writing, as Mail itself would (WAL mode), runs fn and closes it again,
// so the file is complete on disk when a test reads it.
func (m *MailDir) withDB(path string, fn func(db *sql.DB)) {
	m.tb.Helper()
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "journal_mode(WAL)")
	db, err := sql.Open("sqlite", "file:"+(&url.URL{Path: path}).EscapedPath()+"?"+q.Encode())
	if err != nil {
		m.tb.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	fn(db)
	if err := db.Close(); err != nil {
		m.tb.Fatal(err)
	}
}

// FakeMail returns the made-up Mail that matches this folder: its three accounts, every folder in
// the index, and every message added so far (each in the folder scripting would show it in: the
// first label for a Gmail message, otherwise the folder it is stored in). Mail starts open.
//
// It is tied to this folder's index: a folder it creates and a move it makes are written into the
// index at once, as Mail's own sync would. A move keeps the message's number and swaps a Gmail
// label; RealHabits makes the accounts behave as they did on a real Mac instead.
func (m *MailDir) FakeMail() *fakemail.State {
	m.tb.Helper()
	s := &fakemail.State{
		Index:   m.IndexPath,
		Running: true,
		Version: "16.0",
		Accounts: []fakemail.Account{
			{ID: GmailAccount, Name: "Google", Emails: []string{GmailAddress}, Type: "imap", Server: "imap.gmail.com"},
			{ID: OutlookAccount, Name: "Contoso", Emails: []string{OutlookAddress}, Type: "unknown", Server: "outlook.office365.com"},
			{ID: OtherAccount, Name: "Fabrikam Mail", Emails: []string{OtherAddress}, Type: "imap", Server: "mail.fabrikam.example"},
		},
	}
	m.withDB(m.IndexPath, func(db *sql.DB) {
		rows, err := db.Query(`SELECT url FROM mailboxes ORDER BY ROWID`)
		if err != nil {
			m.tb.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var raw string
			if err := rows.Scan(&raw); err != nil {
				m.tb.Fatal(err)
			}
			u, err := url.Parse(raw)
			if err != nil || u.Scheme == "local" {
				continue
			}
			s.Mailboxes = append(s.Mailboxes, fakemail.Mailbox{Account: u.Host, Path: strings.TrimPrefix(u.Path, "/")})
		}
	})
	for _, msg := range m.messages {
		s.Messages = append(s.Messages, fakemail.Message{ID: msg.rowid, Account: msg.account, Mailbox: msg.shown, Content: msg.body})
	}
	return s
}

// RealHabits makes the made-up Mail's accounts treat a move the way they did on a real Mac (macOS 27):
// the Outlook account over Exchange gives a moved message a new number, and the Gmail account only
// adds the destination label, so the message stays in the folder it came from as well.
func RealHabits(s *fakemail.State) *fakemail.State {
	if s.Habits == nil {
		s.Habits = map[string]string{}
	}
	s.Habits[OutlookAccount] = fakemail.HabitRenumber
	s.Habits[GmailAccount] = fakemail.HabitKeepsSource
	return s
}

// WriteState saves a made-up Mail to a file in tb.TempDir() and returns the path, ready for the
// FAKE_MAIL_STATE environment variable of tools/fakeosascript.
func WriteState(tb testing.TB, s *fakemail.State) string {
	tb.Helper()
	path := filepath.Join(tb.TempDir(), "fake-mail.json")
	if err := s.Save(path); err != nil {
		tb.Fatal(err)
	}
	return path
}

// ReadState loads a made-up Mail back from its file.
func ReadState(tb testing.TB, path string) *fakemail.State {
	tb.Helper()
	s, err := fakemail.Load(path)
	if err != nil {
		tb.Fatal(err)
	}
	return s
}

// BuildFakeOsascript builds tools/fakeosascript into tb.TempDir() and returns the program's path,
// ready for applemail.Options.Osascript. It needs the go command, as every test run has.
func BuildFakeOsascript(tb testing.TB) string {
	tb.Helper()
	return BuildFakeOsascriptIn(tb, tb.TempDir())
}

// BuildFakeOsascriptIn is BuildFakeOsascript with the folder chosen by the caller, for a test run
// that builds the program once and removes the folder itself at the end.
func BuildFakeOsascriptIn(tb testing.TB, dir string) string {
	tb.Helper()
	out := filepath.Join(dir, "osascript")
	cmd := exec.Command("go", "build", "-o", out, "github.com/agentic-incubator/sully/tools/fakeosascript")
	cmd.Dir = ModuleRoot(tb)
	if msg, err := cmd.CombinedOutput(); err != nil {
		tb.Fatalf("building tools/fakeosascript: %v\n%s", err, msg)
	}
	return out
}

// ModuleRoot returns the folder that holds go.mod, found by walking up from the working directory.
func ModuleRoot(tb testing.TB) string {
	tb.Helper()
	dir, err := os.Getwd()
	if err != nil {
		tb.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			tb.Fatal("applemailtest: go.mod not found above the working directory")
		}
		dir = parent
	}
}

func readTestdata(tb testing.TB, name string) string {
	tb.Helper()
	data, err := os.ReadFile(filepath.Join(ModuleRoot(tb), "testdata", "applemail", name))
	if err != nil {
		tb.Fatal(err)
	}
	return string(data)
}

func mustMkdir(tb testing.TB, dir string) {
	tb.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		tb.Fatal(err)
	}
}

func mustExec(tb testing.TB, db *sql.DB, query string, args ...any) sql.Result {
	tb.Helper()
	res, err := db.Exec(query, args...)
	if err != nil {
		tb.Fatalf("applemailtest: %v\n%s", err, query)
	}
	return res
}

func lookupOrInsert(tb testing.TB, db *sql.DB, find, insert string, args ...any) int64 {
	tb.Helper()
	var id int64
	if err := db.QueryRow(find, args...).Scan(&id); err == nil {
		return id
	}
	res := mustExec(tb, db, insert, args...)
	id, _ = res.LastInsertId()
	return id
}

func mailboxID(tb testing.TB, db *sql.DB, mailboxURL string) int64 {
	tb.Helper()
	var id int64
	if err := db.QueryRow(`SELECT ROWID FROM mailboxes WHERE url = ?`, mailboxURL).Scan(&id); err != nil {
		tb.Fatalf("applemailtest: no mailbox %s: %v", mailboxURL, err)
	}
	return id
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
