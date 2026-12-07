package fakemail

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	_ "modernc.org/sqlite" // the pure-Go SQLite driver, registered as "sqlite"
)

// How a made-up account's server treats a move, as Mail's index then shows it. The default (no
// habit) keeps the message's number; a Gmail message has its folder label swapped.
const (
	// HabitRenumber is Exchange: the moved message gets a new number in the index, and Mail does not
	// say which.
	HabitRenumber = "renumber"
	// HabitKeepsSource is Gmail as seen on a real Mac: the move only adds the destination label, and
	// the message stays in the folder it came from too.
	HabitKeepsSource = "keeps-source"
)

// StoreFolder is the made-up store folder (a UUID in real Mail) every mailbox keeps its files under.
const StoreFolder = "6E5D4C3B-2A19-4087-9F6E-5D4C3B2A1908"

// EmlxPath returns where Mail keeps the file of a message stored in a folder, under a version folder
// such as .../Mail/V10.
func EmlxPath(versionDir, account, mailbox string, rowid int64, partial bool) string {
	dir := filepath.Join(versionDir, account)
	for _, p := range strings.Split(mailbox, "/") {
		dir = filepath.Join(dir, p+".mbox")
	}
	dir = filepath.Join(dir, StoreFolder, "Data")
	for n := rowid / 1000; n > 0; n /= 10 {
		dir = filepath.Join(dir, strconv.FormatInt(n%10, 10))
	}
	name := strconv.FormatInt(rowid, 10) + ".emlx"
	if partial {
		name = strconv.FormatInt(rowid, 10) + ".partial.emlx"
	}
	return filepath.Join(dir, "Messages", name)
}

// PendingMove is a move Mail has made but not yet written into its index (see State.HoldSync).
type PendingMove struct {
	ID          int64  `json:"id"`
	Account     string `json:"account"`
	Source      string `json:"source"`
	Destination string `json:"destination"`
}

// SyncIndex writes the moves held back by HoldSync into the index, as Mail does a moment after a
// move. It changes the numbers of renumbered messages in the State too.
func (s *State) SyncIndex() error {
	pending := s.Pending
	s.Pending = nil
	for _, p := range pending {
		if err := s.writeMove(p); err != nil {
			return err
		}
	}
	return nil
}

// afterMove records a move Mail made in the index, now or (with HoldSync) when SyncIndex is called.
func (s *State) afterMove(p PendingMove) error {
	if s.Index == "" {
		return nil
	}
	if s.HoldSync {
		s.Pending = append(s.Pending, p)
		return nil
	}
	return s.writeMove(p)
}

func (s *State) openIndex() (*sql.DB, error) {
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "journal_mode(WAL)")
	db, err := sql.Open("sqlite", "file:"+(&url.URL{Path: s.Index}).EscapedPath()+"?"+q.Encode())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// mailboxURL returns the index's URL for a folder, with the scheme the account's other folders use.
func mailboxURL(db *sql.DB, account, path string) (string, error) {
	var known string
	err := db.QueryRow(`SELECT url FROM mailboxes WHERE url LIKE ? LIMIT 1`, "%://"+account+"/%").Scan(&known)
	if err != nil {
		return "", fmt.Errorf("fakemail: the index has no folder of account %s: %w", account, err)
	}
	scheme, _, _ := strings.Cut(known, "://")
	parts := strings.Split(path, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return scheme + "://" + account + "/" + strings.Join(parts, "/"), nil
}

// mailboxRow returns the ROWID of a folder in the index, adding the folder when it is missing.
func mailboxRow(db *sql.DB, account, path string) (int64, error) {
	u, err := mailboxURL(db, account, path)
	if err != nil {
		return 0, err
	}
	if _, err := db.Exec(`INSERT OR IGNORE INTO mailboxes (url) VALUES (?)`, u); err != nil {
		return 0, err
	}
	var id int64
	err = db.QueryRow(`SELECT ROWID FROM mailboxes WHERE url = ?`, u).Scan(&id)
	return id, err
}

// addFolder records a folder Mail created in the index.
func (s *State) addFolder(account, path string) error {
	if s.Index == "" {
		return nil
	}
	db, err := s.openIndex()
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	s.wrote(s.Index)
	_, err = mailboxRow(db, account, path)
	return err
}

func (s *State) writeMove(p PendingMove) (err error) {
	s.wrote(s.Index)
	db, err := s.openIndex()
	if err != nil {
		return err
	}
	defer func() {
		if cerr := db.Close(); err == nil {
			err = cerr
		}
	}()
	src, err := mailboxRow(db, p.Account, p.Source)
	if err != nil {
		return err
	}
	dst, err := mailboxRow(db, p.Account, p.Destination)
	if err != nil {
		return err
	}
	habit := s.Habits[p.Account]

	var labels int
	if err := db.QueryRow(`SELECT COUNT(*) FROM labels WHERE message_id = ?`, p.ID).Scan(&labels); err != nil {
		return err
	}
	if labels > 0 {
		// Gmail: the message stays in All Mail; only its labels say which folders show it.
		if habit != HabitKeepsSource {
			if _, err := db.Exec(`DELETE FROM labels WHERE message_id = ? AND mailbox_id = ?`, p.ID, src); err != nil {
				return err
			}
		}
		_, err := db.Exec(`INSERT OR IGNORE INTO labels (message_id, mailbox_id) VALUES (?, ?)`, p.ID, dst)
		return err
	}

	versionDir := filepath.Dir(filepath.Dir(s.Index))
	if habit != HabitRenumber {
		if _, err := db.Exec(`UPDATE messages SET mailbox = ? WHERE ROWID = ?`, dst, p.ID); err != nil {
			return err
		}
		return s.moveFile(EmlxPath(versionDir, p.Account, p.Source, p.ID, false), EmlxPath(versionDir, p.Account, p.Destination, p.ID, false))
	}

	// Exchange: a new row with a new number, and the old one gone.
	var cols []string
	rows, err := db.Query(`SELECT name FROM pragma_table_info('messages')`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			_ = rows.Close()
			return err
		}
		if !strings.EqualFold(name, "ROWID") {
			cols = append(cols, name)
		}
	}
	if err := rows.Close(); err != nil {
		return err
	}
	list := strings.Join(cols, ", ")
	res, err := db.Exec(`INSERT INTO messages (`+list+`) SELECT `+list+` FROM messages WHERE ROWID = ?`, p.ID) //nolint:gosec // test tool: column names read from the table itself
	if err != nil {
		return err
	}
	newID, err := res.LastInsertId()
	if err != nil {
		return err
	}
	if _, err := db.Exec(`UPDATE messages SET mailbox = ? WHERE ROWID = ?`, dst, newID); err != nil {
		return err
	}
	for _, q := range []string{
		`UPDATE recipients SET message = ? WHERE message = ?`,
		`UPDATE attachments SET message = ? WHERE message = ?`,
	} {
		if _, err := db.Exec(q, newID, p.ID); err != nil {
			return err
		}
	}
	if _, err := db.Exec(`DELETE FROM messages WHERE ROWID = ?`, p.ID); err != nil {
		return err
	}
	for i := range s.Messages {
		if s.Messages[i].ID == p.ID && s.Messages[i].Account == p.Account {
			s.Messages[i].ID = newID
		}
	}
	return s.moveFile(EmlxPath(versionDir, p.Account, p.Source, p.ID, false), EmlxPath(versionDir, p.Account, p.Destination, newID, false))
}

// moveFile moves a message's file along with it, when there is one.
func (s *State) moveFile(from, to string) error {
	if _, err := os.Stat(from); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	s.wrote(from, to)
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	return os.Rename(from, to)
}

// wrote notes files the made-up Mail changed, so a test can tell Mail's own writes from sully's.
func (s *State) wrote(paths ...string) {
	for _, p := range paths {
		if !slices.Contains(s.Wrote, p) {
			s.Wrote = append(s.Wrote, p)
		}
	}
}
