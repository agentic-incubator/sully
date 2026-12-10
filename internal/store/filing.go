package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/store/schema"
)

// moveInFlight is how long a requested move that has neither been confirmed nor failed keeps its
// message out of Candidates, so a slow client is not asked twice.
const moveInFlight = 10 * time.Minute

// candidateChunk is how many message ids go into one list when labels and recipients are loaded.
const candidateChunk = 500

// CandidateOptions controls which secondary tables CandidatesWithOptions loads.
type CandidateOptions struct {
	NeedLabels     bool
	NeedRecipients bool
}

// Candidates lists the messages the filer may move: mail of an account that is turned on, sitting in a
// folder with one of the given roles (Inbox and Sent when roles is empty), that has no confirmed filing
// still in force and no move in flight. Oldest first. accountID 0 means every account; limit 0 means no
// limit. Labels and recipients are loaded. Mail that was taken back out of a month folder, forgotten and
// read anew is listed with UndoneAt set, like mail sully moved back (see heldback.go).
func (d *DB) Candidates(ctx context.Context, accountID int64, roles []string, limit int) ([]Candidate, error) {
	return d.CandidatesWithOptions(ctx, accountID, roles, limit, CandidateOptions{NeedLabels: true, NeedRecipients: true})
}

// CandidatesWithOptions is Candidates with optional skipping of label and recipient chunk queries
// when no filing rule checks them.
func (d *DB) CandidatesWithOptions(ctx context.Context, accountID int64, roles []string, limit int, opts CandidateOptions) ([]Candidate, error) {
	if len(roles) == 0 {
		roles = []string{bridge.RoleInbox, bridge.RoleSent}
	}
	if limit <= 0 {
		limit = -1
	}
	roleList, err := jsonList(roles)
	if err != nil {
		return nil, err
	}
	// The roles travel as one bound value (a JSON list read by json_each), so the SQL text is fixed.
	rows, err := d.ro.QueryContext(ctx, `
		SELECT m.id, m.account_id, a.client_account_ref, a.provider, f.id, f.path, f.client_ref, f.role,
		       m.client_ref, m.message_id_hdr, m.in_reply_to, coalesce(m.thread_id, 0), coalesce(ad.email, ''),
		       m.subject, m.list_id, m.seen, m.flagged, m.received_at, m.first_seen_at,
		       coalesce((SELECT max(l.undone_at) FROM filing_log l WHERE l.message_id = m.id), 0)
		FROM account a
		CROSS JOIN folder f ON f.account_id = a.id -- CROSS JOIN: start from the few Inbox and Sent folders,
		CROSS JOIN message m ON m.folder_id = f.id -- not from every message in the index
		LEFT JOIN address ad ON ad.id = m.from_address_id
		WHERE a.enabled = 1 AND (? = 0 OR a.id = ?) AND f.role IN (SELECT value FROM json_each(?))
		  AND NOT EXISTS (
		    SELECT 1 FROM filing_log l WHERE l.message_id = m.id
		      AND ((l.confirmed_at > 0 AND l.undone_at = 0)
		        OR (l.confirmed_at = 0 AND l.error = '' AND l.requested_at > ?)))
		ORDER BY m.received_at, m.id
		LIMIT ?`, accountID, accountID, roleList, unix(d.clock().Add(-moveInFlight)), limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Candidate
	for rows.Next() {
		var c Candidate
		var received, firstSeen, undone int64
		if err := rows.Scan(&c.MessageID, &c.AccountID, &c.AccountRef, &c.Provider, &c.FolderID, &c.FolderPath, &c.FolderRef, &c.FolderRole,
			&c.ClientRef, &c.MessageHdr, &c.InReplyTo, &c.ThreadID, &c.From,
			&c.Subject, &c.ListID, &c.Seen, &c.Flagged, &received, &firstSeen, &undone); err != nil {
			return nil, err
		}
		c.MessageHdr = headerOf(c.MessageHdr)
		c.Received, c.FirstSeenAt, c.UndoneAt = fromUnix(received), fromUnix(firstSeen), fromUnix(undone)
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := d.markHeldBack(ctx, out); err != nil {
		return nil, err
	}
	if opts.NeedLabels {
		if err := d.loadLabels(ctx, out); err != nil {
			return nil, err
		}
	}
	if opts.NeedRecipients {
		if err := d.loadRecipients(ctx, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// loadLabels fills Labels on each candidate, a few hundred messages per query.
func (d *DB) loadLabels(ctx context.Context, cs []Candidate) error {
	return d.eachChunk(ctx, cs, `
		SELECT ml.message_id, l.name FROM message_label ml JOIN label l ON l.id = ml.label_id
		WHERE ml.message_id IN (SELECT value FROM json_each(?)) ORDER BY ml.message_id, l.name`,
		func(c *Candidate, name string) { c.Labels = append(c.Labels, name) })
}

// loadRecipients fills To on each candidate: the addresses of its To and Cc lines, each once. Filing
// rules with a `to` condition look at these.
func (d *DB) loadRecipients(ctx context.Context, cs []Candidate) error {
	return d.eachChunk(ctx, cs, `
		SELECT DISTINCT r.message_id, lower(ad.email) FROM message_recipient r JOIN address ad ON ad.id = r.address_id
		WHERE r.message_id IN (SELECT value FROM json_each(?)) AND r.role IN ('to', 'cc') ORDER BY 1, 2`,
		func(c *Candidate, email string) { c.To = append(c.To, email) })
}

// eachChunk runs query once per few hundred candidates, with their message ids bound as one JSON list,
// and hands each (message id, text) row to add together with the candidate it belongs to.
func (d *DB) eachChunk(ctx context.Context, cs []Candidate, query string, add func(c *Candidate, value string)) error {
	at := make(map[int64]int, len(cs))
	for i, c := range cs {
		at[c.MessageID] = i
	}
	for start := 0; start < len(cs); start += candidateChunk {
		chunk := cs[start:min(start+candidateChunk, len(cs))]
		ids := make([]int64, len(chunk))
		for i, c := range chunk {
			ids[i] = c.MessageID
		}
		idList, err := jsonList(ids)
		if err != nil {
			return err
		}
		if err := d.loadChunk(ctx, query, idList, func(id int64, value string) { add(&cs[at[id]], value) }); err != nil {
			return err
		}
	}
	return nil
}

func (d *DB) loadChunk(ctx context.Context, query, idList string, add func(id int64, value string)) error {
	rows, err := d.ro.QueryContext(ctx, query, idList)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var value string
		if err := rows.Scan(&id, &value); err != nil {
			return err
		}
		add(id, value)
	}
	return rows.Err()
}

// ThreadFolder returns the folder the most recent filing of the thread went to (confirmed and still in
// force), so Sent mail lands beside the mail it answers. "" when nothing in the thread is filed.
func (d *DB) ThreadFolder(ctx context.Context, threadID int64) (string, error) {
	if threadID == 0 {
		return "", nil
	}
	var path string
	err := d.ro.QueryRowContext(ctx, `
		SELECT l.to_folder FROM filing_log l JOIN message m ON m.id = l.message_id
		WHERE m.thread_id = ? AND l.confirmed_at > 0 AND l.undone_at = 0
		ORDER BY l.confirmed_at DESC, l.id DESC LIMIT 1`, threadID).Scan(&path)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return path, err
}

// LogFiling writes down that a move is being asked of the client. It returns the log id to confirm or
// fail afterwards.
func (d *DB) LogFiling(ctx context.Context, messageID int64, fromFolder, toFolder string, at time.Time) (int64, error) {
	rw, err := d.writer()
	if err != nil {
		return 0, err
	}
	res, err := rw.ExecContext(ctx, `
		INSERT INTO filing_log (message_id, from_folder, to_folder, requested_at)
		SELECT ?, ?, ?, ? WHERE EXISTS (SELECT 1 FROM message WHERE id = ?)`,
		messageID, fromFolder, toFolder, unix(at), messageID)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, ErrNotFound
	}
	return res.LastInsertId()
}

// FilingRequest is one row to insert in LogFilingBatch.
type FilingRequest struct {
	MessageID  int64
	FromFolder string
	ToFolder   string
	At         time.Time
}

// LogFilingBatch inserts a batch of filing_log rows in one SQLite transaction instead of one
// transaction per message.
func (d *DB) LogFilingBatch(ctx context.Context, reqs []FilingRequest) ([]int64, error) {
	if len(reqs) == 0 {
		return nil, nil
	}
	ids := make([]int64, len(reqs))
	err := d.inTx(ctx, func(tx *sql.Tx) error {
		stmt, err := tx.PrepareContext(ctx, `
			INSERT INTO filing_log (message_id, from_folder, to_folder, requested_at)
			SELECT ?, ?, ?, ? WHERE EXISTS (SELECT 1 FROM message WHERE id = ?)`)
		if err != nil {
			return err
		}
		defer func() { _ = stmt.Close() }()
		for i, r := range reqs {
			res, err := stmt.ExecContext(ctx, r.MessageID, r.FromFolder, r.ToFolder, unix(r.At), r.MessageID)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return ErrNotFound
			}
			id, err := res.LastInsertId()
			if err != nil {
				return err
			}
			ids[i] = id
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return ids, nil
}

// FilingOutcome is the result of one message move to record in FinishFilingBatch.
type FilingOutcome struct {
	LogID        int64
	MessageID    int64
	FolderID     int64
	NewClientRef string
	ConfirmedAt  time.Time
	FailReason   string // non-empty means FailFiling; empty means ConfirmFiling + MessageMoved
}

// FinishFilingBatch records confirmations, failures and message moves for a batch in one SQLite
// transaction instead of two or three transactions per message.
func (d *DB) FinishFilingBatch(ctx context.Context, outcomes []FilingOutcome) error {
	if len(outcomes) == 0 {
		return nil
	}
	return d.inTx(ctx, func(tx *sql.Tx) error {
		confirmStmt, err := tx.PrepareContext(ctx, `UPDATE filing_log SET confirmed_at = ?, error = '' WHERE id = ?`)
		if err != nil {
			return err
		}
		defer func() { _ = confirmStmt.Close() }()
		failStmt, err := tx.PrepareContext(ctx, `UPDATE filing_log SET error = ? WHERE id = ?`)
		if err != nil {
			return err
		}
		defer func() { _ = failStmt.Close() }()
		moveStmt, err := tx.PrepareContext(ctx, `
			UPDATE message SET folder_id = ?, client_ref = CASE WHEN ? <> '' THEN ? ELSE client_ref END
			WHERE id = ? AND EXISTS (SELECT 1 FROM folder f WHERE f.id = ? AND f.account_id = message.account_id)`)
		if err != nil {
			return err
		}
		defer func() { _ = moveStmt.Close() }()
		for _, o := range outcomes {
			if o.FailReason != "" {
				reason := o.FailReason
				if strings.TrimSpace(reason) == "" {
					reason = "the move failed"
				}
				res, err := failStmt.ExecContext(ctx, reason, o.LogID)
				if err != nil {
					return err
				}
				if n, _ := res.RowsAffected(); n == 0 {
					return ErrNotFound
				}
				continue
			}
			res, err := confirmStmt.ExecContext(ctx, unix(o.ConfirmedAt), o.LogID)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return ErrNotFound
			}
			res, err = moveStmt.ExecContext(ctx, o.FolderID, o.NewClientRef, o.NewClientRef, o.MessageID, o.FolderID)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return ErrNotFound
			}
		}
		return nil
	})
}

// ArchiveConfirm is one archived Gmail message to confirm and move in ConfirmArchiveBatch.
type ArchiveConfirm struct {
	LogID       int64
	MessageID   int64
	AccountID   int64
	ToFolder    string
	ConfirmedAt time.Time
	NeedConfirm bool
}

// ConfirmArchiveBatch records confirmations and folder moves for a batch of archived messages in
// one SQLite transaction instead of two transactions per message.
func (d *DB) ConfirmArchiveBatch(ctx context.Context, items []ArchiveConfirm) error {
	if len(items) == 0 {
		return nil
	}
	return d.inTx(ctx, func(tx *sql.Tx) error {
		confirmStmt, err := tx.PrepareContext(ctx, `UPDATE filing_log SET confirmed_at = ?, error = '' WHERE id = ?`)
		if err != nil {
			return err
		}
		defer func() { _ = confirmStmt.Close() }()
		folderStmt, err := tx.PrepareContext(ctx, `SELECT id FROM folder WHERE account_id = ? AND path = ?`)
		if err != nil {
			return err
		}
		defer func() { _ = folderStmt.Close() }()
		moveStmt, err := tx.PrepareContext(ctx, `
			UPDATE message SET folder_id = ?
			WHERE id = ? AND EXISTS (SELECT 1 FROM folder f WHERE f.id = ? AND f.account_id = message.account_id)`)
		if err != nil {
			return err
		}
		defer func() { _ = moveStmt.Close() }()
		type folderKey struct {
			accountID int64
			path      string
		}
		folderCache := map[folderKey]int64{}
		for _, it := range items {
			if it.NeedConfirm {
				res, err := confirmStmt.ExecContext(ctx, unix(it.ConfirmedAt), it.LogID)
				if err != nil {
					return err
				}
				if n, _ := res.RowsAffected(); n == 0 {
					return ErrNotFound
				}
			}
			key := folderKey{it.AccountID, it.ToFolder}
			folderID, ok := folderCache[key]
			if !ok {
				if err := folderStmt.QueryRowContext(ctx, it.AccountID, it.ToFolder).Scan(&folderID); err != nil {
					if errors.Is(err, sql.ErrNoRows) {
						return ErrNotFound
					}
					return err
				}
				folderCache[key] = folderID
			}
			res, err := moveStmt.ExecContext(ctx, folderID, it.MessageID, folderID)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return ErrNotFound
			}
		}
		return nil
	})
}

// ConfirmFiling records that the client accepted the move.
func (d *DB) ConfirmFiling(ctx context.Context, logID int64, at time.Time) error {
	return d.changed(ctx, `UPDATE filing_log SET confirmed_at = ?, error = '' WHERE id = ?`, unix(at), logID)
}

// FailFiling records why a move did not happen. The message becomes a candidate again.
func (d *DB) FailFiling(ctx context.Context, logID int64, reason string) error {
	if strings.TrimSpace(reason) == "" {
		reason = "the move failed"
	}
	return d.changed(ctx, `UPDATE filing_log SET error = ? WHERE id = ?`, reason, logID)
}

// MarkUndone records that the message was moved back.
func (d *DB) MarkUndone(ctx context.Context, logID int64, at time.Time) error {
	return d.changed(ctx, `UPDATE filing_log SET undone_at = ? WHERE id = ?`, unix(at), logID)
}

// FilingLog lists filing_log rows, newest first, with what an undo needs.
func (d *DB) FilingLog(ctx context.Context, f FilingFilter) ([]FilingEntry, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = -1
	}
	// Every filter is a bound value that switches its own condition off when it is zero, so the SQL
	// text never changes with what the caller asks for.
	rows, err := d.ro.QueryContext(ctx, `
		SELECT l.id, l.message_id, m.account_id, a.client_account_ref, m.client_ref, m.message_id_hdr,
		       l.from_folder, l.to_folder, l.requested_at, l.confirmed_at, l.undone_at, l.error
		FROM filing_log l
		JOIN message m ON m.id = l.message_id
		JOIN account a ON a.id = m.account_id
		WHERE (? = 0 OR m.account_id = ?)
		  AND (? = 0 OR l.requested_at >= ?)
		  AND (? = '' OR l.to_folder = ?)
		  AND (? = 0 OR (l.confirmed_at > 0 AND l.undone_at = 0))
		ORDER BY l.requested_at DESC, l.id DESC
		LIMIT ?`,
		f.AccountID, f.AccountID, unix(f.Since), unix(f.Since), f.ToFolder, f.ToFolder, schema.BoolInt(f.OnlyActive), limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []FilingEntry
	for rows.Next() {
		var e FilingEntry
		var requested, confirmed, undone int64
		if err := rows.Scan(&e.ID, &e.MessageID, &e.AccountID, &e.AccountRef, &e.ClientRef, &e.MessageHdr,
			&e.FromFolder, &e.ToFolder, &requested, &confirmed, &undone, &e.Error); err != nil {
			return nil, err
		}
		e.MessageHdr = headerOf(e.MessageHdr)
		e.RequestedAt, e.ConfirmedAt, e.UndoneAt = fromUnix(requested), fromUnix(confirmed), fromUnix(undone)
		out = append(out, e)
	}
	return out, rows.Err()
}
