package store

import (
	"context"
	"fmt"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
)

// MetaInboxSince is the meta key for the moment the index began keeping message.in_inbox_ever: the
// first time this sully opened it, as an RFC 3339 time in UTC. A message first seen before then may
// have been in the Inbox without the index knowing, so the doctor counts only mail first seen after it.
const MetaInboxSince = "inbox_since"

// startInboxTracking writes MetaInboxSince once, the first time an index is opened by a sully that
// keeps in_inbox_ever.
func (d *DB) startInboxTracking(ctx context.Context) error {
	_, err := d.rw.ExecContext(ctx, `INSERT OR IGNORE INTO meta (key, value) VALUES (?, ?)`,
		MetaInboxSince, time.Now().UTC().Truncate(time.Second).Format(time.RFC3339))
	return err
}

// inboxLabels are the label names that mean "in the Inbox" for a Gmail message stored in All Mail.
const inboxLabels = `('inbox')`

// markInInbox sets in_inbox_ever when the message sits in an Inbox folder or carries the Inbox label.
// It never clears it.
func markInInbox(ctx context.Context, tx sqlRunner, id int64) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE message SET in_inbox_ever = 1
		WHERE id = ? AND in_inbox_ever = 0 AND (
		  EXISTS (SELECT 1 FROM folder f WHERE f.id = message.folder_id AND f.role = ?)
		  OR EXISTS (SELECT 1 FROM message_label ml JOIN label l ON l.id = ml.label_id
		             WHERE ml.message_id = message.id AND lower(l.name) IN `+inboxLabels+`))`,
		id, bridge.RoleInbox)
	if err != nil {
		return fmt.Errorf("note that a message reached the Inbox: %w", err)
	}
	return nil
}

// Landing is one message as the doctor's Inbox check needs it: who sent it, its subject and list
// headers, whether it ever reached the Inbox, and the role of the folder it is in now.
type Landing struct {
	From            string
	Subject         string
	ListID          string
	ListUnsubscribe string
	Precedence      string
	AutoSubmitted   string
	InInboxEver     bool
	FolderRole      string
}

// InboxLanding lists the mail an account received from start (included) to end (not included) that
// arrived, and that the index first saw, after MetaInboxSince: older mail a first sync sees late may
// have been in the Inbox and archived by hand before sully looked. Mail in Junk, Spam, Trash, Sent or Drafts, and mail the
// person sent, is left out.
func (d *DB) InboxLanding(ctx context.Context, accountID int64, start, end time.Time) ([]Landing, error) {
	since, err := d.Meta(ctx, MetaInboxSince)
	if err != nil {
		return nil, err
	}
	tracked, err := time.Parse(time.RFC3339, since)
	if err != nil {
		return nil, fmt.Errorf("the index does not say when it began tracking the Inbox: %w", err)
	}
	rows, err := d.ro.QueryContext(ctx, `
		SELECT coalesce(a.email, ''), m.subject, m.list_id, m.list_unsubscribe, m.precedence, m.auto_submitted,
		       m.in_inbox_ever, f.role
		FROM message m
		JOIN folder f ON f.id = m.folder_id
		LEFT JOIN address a ON a.id = m.from_address_id
		WHERE m.account_id = ? AND m.received_at >= ? AND m.received_at < ? AND m.first_seen_at >= ? AND m.received_at >= ?
		  AND f.role NOT IN (?, ?, ?, ?) AND coalesce(a.is_me, 0) = 0
		ORDER BY m.received_at, m.id`,
		accountID, unix(start), unix(end), unix(tracked), unix(tracked),
		bridge.RoleJunk, bridge.RoleTrash, bridge.RoleSent, bridge.RoleDrafts)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Landing
	for rows.Next() {
		var l Landing
		if err := rows.Scan(&l.From, &l.Subject, &l.ListID, &l.ListUnsubscribe, &l.Precedence, &l.AutoSubmitted, &l.InInboxEver, &l.FolderRole); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// FolderSpan is how much of one folder the index holds: how many messages, and the oldest one's
// arrival (zero when the folder is empty).
type FolderSpan struct {
	Path   string
	Role   string
	Count  int
	Oldest time.Time
}

// FolderSpans lists every folder of an account with how many messages the index holds in it and the
// oldest one's arrival, so the doctor can tell whether All Mail or Archive was downloaded (R-READ-3).
func (d *DB) FolderSpans(ctx context.Context, accountID int64) ([]FolderSpan, error) {
	rows, err := d.ro.QueryContext(ctx, `
		SELECT f.path, f.role, count(m.id), coalesce(min(m.received_at), 0)
		FROM folder f LEFT JOIN message m ON m.folder_id = f.id
		WHERE f.account_id = ?
		GROUP BY f.id ORDER BY f.path`, accountID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []FolderSpan
	for rows.Next() {
		var s FolderSpan
		var oldest int64
		if err := rows.Scan(&s.Path, &s.Role, &s.Count, &oldest); err != nil {
			return nil, err
		}
		if oldest != 0 {
			s.Oldest = fromUnix(oldest)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// SenderMail is one received message as the Gmail filter file needs it: who sent it, its subject and
// list headers, whether the person ever wrote to that sender, and whether it is in the Inbox now.
type SenderMail struct {
	From            string
	Subject         string
	ListID          string
	ListUnsubscribe string
	Precedence      string
	AutoSubmitted   string
	Answered        bool
	InInbox         bool
}

// SenderMails lists every message an account received, Sent and Drafts left out, with what
// SenderMail holds. Mail in Trash and Junk is kept: a receipt the person deleted still says the sender
// sends receipts.
func (d *DB) SenderMails(ctx context.Context, accountID int64) ([]SenderMail, error) {
	rows, err := d.ro.QueryContext(ctx, `
		SELECT coalesce(a.email, ''), m.subject, m.list_id, m.list_unsubscribe, m.precedence, m.auto_submitted,
		       coalesce(ss.you_replied, 0) > 0,
		       f.role = ? OR EXISTS (SELECT 1 FROM message_label ml JOIN label l ON l.id = ml.label_id
		                             WHERE ml.message_id = m.id AND lower(l.name) IN `+inboxLabels+`)
		FROM message m
		JOIN folder f ON f.id = m.folder_id
		LEFT JOIN address a ON a.id = m.from_address_id
		LEFT JOIN sender_stats ss ON ss.address_id = m.from_address_id
		WHERE m.account_id = ? AND f.role NOT IN (?, ?) AND coalesce(a.is_me, 0) = 0
		ORDER BY m.id`,
		bridge.RoleInbox, accountID, bridge.RoleSent, bridge.RoleDrafts)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []SenderMail
	for rows.Next() {
		var s SenderMail
		if err := rows.Scan(&s.From, &s.Subject, &s.ListID, &s.ListUnsubscribe, &s.Precedence, &s.AutoSubmitted, &s.Answered, &s.InInbox); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
