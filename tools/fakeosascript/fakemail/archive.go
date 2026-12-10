package fakemail

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

// archive plays archive.applescript: find the one message with that Message-ID in the account's
// Inbox and do what Mail's Archive command does to a Gmail message, take its Inbox label off.
func (s *State) archive(argJSON string) (string, error) {
	var req struct {
		AccountID string `json:"accountId"`
		RowID     int64  `json:"rowId"`
		MessageID string `json:"messageId"`
	}
	if err := json.Unmarshal([]byte(argJSON), &req); err != nil || req.MessageID == "" {
		return fail("BAD_REQUEST", "The request could not be read.")
	}
	if req.RowID < 0 {
		return fail("BAD_REQUEST", "No message number was given.")
	}
	if !s.Running {
		return fail("MAIL_NOT_RUNNING", "Mail is closed.")
	}
	if !s.hasAccount(req.AccountID) {
		return fail("-1728", "Mail did not do what was asked.")
	}
	if s.Index == "" {
		return "", fmt.Errorf("fakemail: the archive script needs a made-up index")
	}
	db, err := s.openIndex()
	if err != nil {
		return "", err
	}
	defer func() { _ = db.Close() }()

	inbox, err := mailboxRow(db, req.AccountID, "INBOX")
	if err != nil {
		return "", err
	}
	rows, err := rowsInInbox(db, req.AccountID, req.MessageID, inbox)
	if err != nil {
		return "", err
	}
	switch {
	case len(rows) == 0:
		return fail("NOT_FOUND", "The message is not in the Inbox.")
	case len(rows) > 1:
		return fail("TWO_COPIES", "More than one message in the Inbox has this Message-ID.")
	case req.RowID > 0 && rows[0] != req.RowID:
		return fail("NOT_FOUND", "The message is not in the Inbox.")
	}
	var subject string
	if err := db.QueryRow(`SELECT coalesce(s.subject, '') FROM messages m LEFT JOIN subjects s ON s.ROWID = m.subject WHERE m.ROWID = ?`, rows[0]).Scan(&subject); err != nil {
		return "", err
	}
	if subject == "" {
		return fail("NO_SUBJECT", "The message has no subject.")
	}
	if s.ArchiveFail != "" {
		return fail(s.ArchiveFail, "made-up failure")
	}
	if s.ArchiveDoesNothing {
		return done(map[string]any{"clicked": true, "closed": true})
	}
	s.wrote(s.Index)
	if err := takeOutOfInbox(db, rows[0], inbox); err != nil {
		return "", err
	}
	// What scripting shows moves with it: a Gmail message now shows under a label it kept.
	if shown, err := keptLabel(db, rows[0], req.AccountID); err != nil {
		return "", err
	} else if shown != "" {
		for i := range s.Messages {
			if s.Messages[i].ID == rows[0] && s.Messages[i].Account == req.AccountID {
				s.Messages[i].Mailbox = shown
			}
		}
	}
	if s.ArchiveDropsLabels {
		if _, err := db.Exec(`DELETE FROM labels WHERE message_id = ?`, rows[0]); err != nil {
			return "", err
		}
	}
	if s.ArchiveAlsoTakes != "" {
		if err := alsoTake(db, s.ArchiveAlsoTakes); err != nil {
			return "", err
		}
	}
	return done(map[string]any{"clicked": true, "closed": true})
}

// archiveBatch plays archive_batch.applescript: verify every (rowId, messageId) pair is in the
// account's Inbox, then take the Inbox label off all of them in one click.
func (s *State) archiveBatch(argJSON string) (string, error) {
	var req struct {
		AccountID  string   `json:"accountId"`
		RowIDs     []int64  `json:"rowIds"`
		MessageIDs []string `json:"messageIds"`
	}
	if err := json.Unmarshal([]byte(argJSON), &req); err != nil || len(req.RowIDs) == 0 || len(req.RowIDs) != len(req.MessageIDs) {
		return fail("BAD_REQUEST", "The batch request is empty or mismatched.")
	}
	if !s.Running {
		return fail("MAIL_NOT_RUNNING", "Mail is closed.")
	}
	if !s.hasAccount(req.AccountID) {
		return fail("-1728", "Mail did not do what was asked.")
	}
	if s.Index == "" {
		return "", fmt.Errorf("fakemail: the archive_batch script needs a made-up index")
	}
	db, err := s.openIndex()
	if err != nil {
		return "", err
	}
	defer func() { _ = db.Close() }()

	inbox, err := mailboxRow(db, req.AccountID, "INBOX")
	if err != nil {
		return "", err
	}
	for i := range req.RowIDs {
		if req.RowIDs[i] <= 0 || req.MessageIDs[i] == "" {
			return fail("BAD_REQUEST", "A batch entry is missing its message id.")
		}
		rows, err := rowsInInbox(db, req.AccountID, req.MessageIDs[i], inbox)
		if err != nil {
			return "", err
		}
		if len(rows) != 1 || rows[0] != req.RowIDs[i] {
			return fail("NOT_FOUND", "A message in the batch is no longer in the Inbox.")
		}
	}
	if s.ArchiveBatchFail != "" {
		return fail(s.ArchiveBatchFail, "made-up batch failure")
	}
	if s.ArchiveFail != "" {
		return fail(s.ArchiveFail, "made-up failure")
	}
	if s.ArchiveDoesNothing {
		return done(map[string]any{"clicked": true, "count": len(req.RowIDs)})
	}
	s.wrote(s.Index)
	for _, row := range req.RowIDs {
		if err := takeOutOfInbox(db, row, inbox); err != nil {
			return "", err
		}
		if shown, err := keptLabel(db, row, req.AccountID); err != nil {
			return "", err
		} else if shown != "" {
			for i := range s.Messages {
				if s.Messages[i].ID == row && s.Messages[i].Account == req.AccountID {
					s.Messages[i].Mailbox = shown
				}
			}
		}
		if s.ArchiveDropsLabels {
			if _, err := db.Exec(`DELETE FROM labels WHERE message_id = ?`, row); err != nil {
				return "", err
			}
		}
	}
	if s.ArchiveAlsoTakes != "" {
		if err := alsoTake(db, s.ArchiveAlsoTakes); err != nil {
			return "", err
		}
	}
	return done(map[string]any{"clicked": true, "count": len(req.RowIDs)})
}

// keptLabel returns the path of a label a row still has, "" when it has none.
func keptLabel(db *sql.DB, row int64, account string) (string, error) {
	var u string
	err := db.QueryRow(`SELECT b.url FROM labels l JOIN mailboxes b ON b.ROWID = l.mailbox_id WHERE l.message_id = ? ORDER BY b.ROWID LIMIT 1`, row).Scan(&u)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	_, rest, _ := strings.Cut(u, "://"+account+"/")
	return url.PathUnescape(rest)
}

// rowsInInbox returns the rows of an account that hold a message and show in its Inbox.
func rowsInInbox(db *sql.DB, account, messageID string, inbox int64) ([]int64, error) {
	res, err := db.Query(`SELECT m.ROWID FROM messages m JOIN message_global_data g ON g.ROWID = m.global_message_id
		JOIN mailboxes b ON b.ROWID = m.mailbox
		WHERE m.deleted = 0 AND b.url LIKE ? AND g.message_id_header IN (?, ?)
		  AND (m.mailbox = ? OR EXISTS (SELECT 1 FROM labels l WHERE l.message_id = m.ROWID AND l.mailbox_id = ?))`,
		"%://"+account+"/%", messageID, "<"+messageID+">", inbox, inbox)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Close() }()
	var out []int64
	for res.Next() {
		var id int64
		if err := res.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, res.Err()
}

// takeOutOfInbox removes a row from the Inbox: its Inbox label, or (stored in the Inbox itself) its
// place there, as if Mail had moved it to the account's Archive folder.
func takeOutOfInbox(db *sql.DB, row, inbox int64) error {
	if _, err := db.Exec(`DELETE FROM labels WHERE message_id = ? AND mailbox_id = ?`, row, inbox); err != nil {
		return err
	}
	var url string
	if err := db.QueryRow(`SELECT b.url FROM messages m JOIN mailboxes b ON b.ROWID = m.mailbox WHERE m.ROWID = ? AND m.mailbox = ?`, row, inbox).Scan(&url); err != nil {
		if err == sql.ErrNoRows {
			return nil
		}
		return err
	}
	_, rest, _ := strings.Cut(url, "://")
	account, _, _ := strings.Cut(rest, "/")
	archive, err := mailboxRow(db, account, "Archive")
	if err != nil {
		return err
	}
	_, err = db.Exec(`UPDATE messages SET mailbox = ? WHERE ROWID = ?`, archive, row)
	return err
}

// alsoTake takes every Inbox copy of a message out of its Inbox, in any account.
func alsoTake(db *sql.DB, messageID string) error {
	res, err := db.Query(`SELECT m.ROWID, b.ROWID FROM messages m JOIN message_global_data g ON g.ROWID = m.global_message_id
		JOIN mailboxes b ON b.url LIKE '%/INBOX'
		WHERE m.deleted = 0 AND g.message_id_header IN (?, ?)
		  AND (m.mailbox = b.ROWID OR EXISTS (SELECT 1 FROM labels l WHERE l.message_id = m.ROWID AND l.mailbox_id = b.ROWID))`,
		messageID, "<"+messageID+">")
	if err != nil {
		return err
	}
	type pair struct{ row, inbox int64 }
	var pairs []pair
	for res.Next() {
		var p pair
		if err := res.Scan(&p.row, &p.inbox); err != nil {
			_ = res.Close()
			return err
		}
		pairs = append(pairs, p)
	}
	if err := res.Close(); err != nil {
		return err
	}
	for _, p := range pairs {
		if err := takeOutOfInbox(db, p.row, p.inbox); err != nil {
			return err
		}
	}
	return nil
}
