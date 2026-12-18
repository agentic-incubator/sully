package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/store/schema"
)

// Label kinds.
const (
	LabelGmail   = "gmail_label"
	LabelOutlook = "outlook_category"
)

// UpsertMessage records one message's metadata in a single transaction: addresses, recipients, labels,
// attachments, references, its thread, its search row and its links. It never sees body text.
//
// A message is identified by its account and Message-ID. Seeing it again updates where it is (folder,
// client ref), its flags, labels and size, and fills in anything that was blank; it never resets
// first_seen_at, the embedding or the purchase extraction. created is true only the first time.
//
// One listing is not believed about where a message is: one that still shows it in the folder sully
// itself moved it out of less than OwnMoveGrace before now (see ownmove.go). The mail client's index is
// then behind its own move; the folder and client ref on record stay, and the rest is updated.
func (d *DB) UpsertMessage(ctx context.Context, accountID int64, m bridge.Message, clientLink string, now time.Time) (id int64, created bool, err error) {
	err = d.inTx(ctx, func(tx *sql.Tx) error {
		var err error
		id, created, err = upsertMessage(ctx, tx, accountID, m, clientLink, now)
		return err
	})
	if err != nil {
		return 0, false, err
	}
	return id, created, nil
}

// Upserted is what UpsertMessages reports for one message it recorded.
type Upserted struct {
	ID      int64
	Created bool // new to the index
}

// UpsertMessages records a page of messages as UpsertMessage does, in one transaction instead of one
// per message: a page of 500 goes to disk once rather than 500 times.
//
// clientLinks[i] is the client link of msgs[i]. The guarantees are those of calling UpsertMessage for
// each message in turn and stopping at the first error:
//
//   - each message is recorded whole or not at all: one that fails leaves no row behind, not even an
//     address only it named;
//   - the messages before it stay recorded and come back in the result, in order;
//   - the messages after it are not tried.
//
// The error is then that of the failing message, and len(result) is how many were recorded.
//
// How: the page is first tried as one transaction, all or nothing. If anything in it fails, that
// transaction is undone and the page is recorded again one message per transaction, exactly as
// UpsertMessage would, which is what gives the guarantees above. A cancelled ctx is noticed between
// messages: the page is given up, and what was recorded of it is returned with ctx's error. That is
// nothing, unless the page was already being recorded one message at a time.
func (d *DB) UpsertMessages(ctx context.Context, accountID int64, msgs []bridge.Message, clientLinks []string, now time.Time) ([]Upserted, error) {
	if len(clientLinks) != len(msgs) {
		return nil, fmt.Errorf("UpsertMessages: %d messages but %d client links", len(msgs), len(clientLinks))
	}
	if len(msgs) == 0 {
		return nil, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out, err := d.upsertPage(ctx, accountID, msgs, clientLinks, now)
	if err == nil || errors.Is(err, ErrReadOnly) {
		return out, err
	}
	out = out[:0]
	for i, m := range msgs {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		id, created, err := d.UpsertMessage(ctx, accountID, m, clientLinks[i], now)
		if err != nil {
			return out, err
		}
		out = append(out, Upserted{ID: id, Created: created})
	}
	return out, nil
}

// upsertPage records every message of a page in one transaction, or none of them. It checks ctx
// between messages (see inQuietTx).
func (d *DB) upsertPage(ctx context.Context, accountID int64, msgs []bridge.Message, clientLinks []string, now time.Time) ([]Upserted, error) {
	out := make([]Upserted, 0, len(msgs))
	err := d.inQuietTx(ctx, func(quiet context.Context, conn preparer) error {
		tx := newStmtCache(conn)
		defer tx.Close()
		for i, m := range msgs {
			if err := ctx.Err(); err != nil {
				return err
			}
			id, created, err := upsertMessage(quiet, tx, accountID, m, clientLinks[i], now)
			if err != nil {
				return err
			}
			out = append(out, Upserted{ID: id, Created: created})
		}
		return ctx.Err()
	})
	return out, err
}

// RefreshMessages records a page from a folder refresh in one transaction. For messages already in
// the index, it updates only what can change on a refresh (folder, client ref, read/starred/answered
// flags and labels), skipping listing_hash hashing and immutable header columns so large Inbox/Sent
// refreshes stay fast even when the bridge skips per-message file reads. Any message new to the index
// is recorded in full via upsertMessage.
func (d *DB) RefreshMessages(ctx context.Context, accountID int64, msgs []bridge.Message, clientLinks []string, now time.Time) ([]Upserted, error) {
	if len(clientLinks) != len(msgs) {
		return nil, fmt.Errorf("RefreshMessages: %d messages but %d client links", len(msgs), len(clientLinks))
	}
	if len(msgs) == 0 {
		return nil, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out, err := d.refreshPage(ctx, accountID, msgs, clientLinks, now)
	if err == nil || errors.Is(err, ErrReadOnly) {
		return out, err
	}
	// Fall back to one-by-one UpsertMessage on page failure for the same partial-progress guarantees.
	return d.UpsertMessages(ctx, accountID, msgs, clientLinks, now)
}

func (d *DB) refreshPage(ctx context.Context, accountID int64, msgs []bridge.Message, clientLinks []string, now time.Time) ([]Upserted, error) {
	out := make([]Upserted, 0, len(msgs))
	err := d.inQuietTx(ctx, func(quiet context.Context, conn preparer) error {
		tx := newStmtCache(conn)
		defer tx.Close()
		var provider string
		err := tx.QueryRowContext(quiet, `SELECT provider FROM account WHERE id = ?`, accountID).Scan(&provider)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("account %d: %w", accountID, ErrNotFound)
		} else if err != nil {
			return err
		}
		// Preload all existing messages for this page by Message-ID in one query, and all of their
		// labels in one query (2 queries per 500-message page instead of 1,000).
		keys := make([]string, len(msgs))
		for i, m := range msgs {
			hdr := MessageKey(m)
			if hdr == "" {
				return errors.New("a message with no Message-ID needs the mail client's own id for it")
			}
			keys[i] = hdr
		}
		knownByHdr, err := findMessagesByHeader(quiet, tx, accountID, keys)
		if err != nil {
			return err
		}
		knownIDs := make([]int64, 0, len(knownByHdr))
		for _, k := range knownByHdr {
			knownIDs = append(knownIDs, k.id)
		}
		haveLabels, err := loadPageLabels(quiet, tx, knownIDs)
		if err != nil {
			return err
		}
		folders := map[string]int64{}
		for i, m := range msgs {
			if err := ctx.Err(); err != nil {
				return err
			}
			folderID, ok := folders[m.FolderRef]
			if !ok {
				err := tx.QueryRowContext(quiet, `SELECT id FROM folder WHERE account_id = ? AND client_ref = ? AND client_ref <> '' ORDER BY id LIMIT 1`,
					accountID, m.FolderRef).Scan(&folderID)
				if errors.Is(err, sql.ErrNoRows) {
					return fmt.Errorf("the folder of this message (%q) is not in the index yet; run `sully sync` to list folders again: %w", m.FolderRef, ErrNotFound)
				} else if err != nil {
					return err
				}
				folders[m.FolderRef] = folderID
			}
			hdr := keys[i]
			old, found := knownByHdr[hdr]
			if !found {
				old, err = findMessage(quiet, tx, accountID, hdr, m.Ref)
				if err != nil {
					return err
				}
			}
			if old.id == 0 {
				id, created, err := upsertMessage(quiet, tx, accountID, m, clientLinks[i], now)
				if err != nil {
					return err
				}
				out = append(out, Upserted{ID: id, Created: created})
				continue
			}
			targetFolder, clientRef := folderID, m.Ref
			if old.folderID != targetFolder {
				stale, err := listedBeforeOwnMove(quiet, tx, old.id, old.folderID, targetFolder, now)
				if err != nil {
					return err
				}
				if stale {
					targetFolder, clientRef = old.folderID, old.clientRef
				}
			}
			if old.folderID != targetFolder || old.clientRef != clientRef || old.seen != m.Seen || old.answered != m.Answered || old.flagged != m.Flagged {
				if _, err := tx.ExecContext(quiet, `
					UPDATE message SET folder_id = ?, client_ref = ?, seen = ?, answered = ?, flagged = ?
					WHERE id = ?`,
					targetFolder, clientRef, schema.BoolInt(m.Seen), schema.BoolInt(m.Answered), schema.BoolInt(m.Flagged), old.id); err != nil {
					return fmt.Errorf("update message flags: %w", err)
				}
			}
			have, loaded := haveLabels[old.id]
			if !loaded && !found {
				if err := syncLabelsIfChanged(quiet, tx, accountID, old.id, provider, m.Labels); err != nil {
					return err
				}
			} else if !slices.Equal(have, cleanSortedLabels(m.Labels)) {
				if err := setLabels(quiet, tx, accountID, old.id, provider, m.Labels, false); err != nil {
					return err
				}
			}
			if err := markInInbox(quiet, tx, old.id); err != nil {
				return err
			}
			out = append(out, Upserted{ID: old.id, Created: false})
		}
		return ctx.Err()
	})
	return out, err
}

func findMessagesByHeader(ctx context.Context, tx sqlRunner, accountID int64, hdrs []string) (map[string]knownMessage, error) {
	out := make(map[string]knownMessage, len(hdrs))
	if len(hdrs) == 0 {
		return out, nil
	}
	list, err := jsonList(hdrs)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT message_id_hdr, id, folder_id, client_ref, subject, list_id, from_address_id IS NOT NULL, listing_hash, seen, answered, flagged
		FROM message WHERE account_id = ? AND message_id_hdr IN (SELECT value FROM json_each(?))`, accountID, list)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var hdr string
		var k knownMessage
		var seen, answered, flagged int
		if err := rows.Scan(&hdr, &k.id, &k.folderID, &k.clientRef, &k.subject, &k.listID, &k.hasFrom, &k.hash, &seen, &answered, &flagged); err != nil {
			return nil, err
		}
		k.seen, k.answered, k.flagged = seen != 0, answered != 0, flagged != 0
		out[hdr] = k
	}
	return out, rows.Err()
}

func loadPageLabels(ctx context.Context, tx sqlRunner, ids []int64) (map[int64][]string, error) {
	out := make(map[int64][]string, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	list, err := jsonList(ids)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT ml.message_id, l.name FROM message_label ml JOIN label l ON l.id = ml.label_id
		WHERE ml.message_id IN (SELECT value FROM json_each(?)) ORDER BY ml.message_id, l.name`, list)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out[id] = append(out[id], name)
	}
	return out, rows.Err()
}

func cleanSortedLabels(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	var want []string
	seen := map[string]bool{}
	for _, s := range raw {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		want = append(want, s)
	}
	slices.Sort(want)
	return want
}

func syncLabelsIfChanged(ctx context.Context, tx sqlRunner, accountID, messageID int64, provider string, raw []string) error {
	want := cleanSortedLabels(raw)
	rows, err := tx.QueryContext(ctx, `SELECT l.name FROM message_label ml JOIN label l ON l.id = ml.label_id WHERE ml.message_id = ? ORDER BY l.name`, messageID)
	if err != nil {
		return err
	}
	var have []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			_ = rows.Close()
			return err
		}
		have = append(have, name)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if slices.Equal(have, want) {
		return nil
	}
	return setLabels(ctx, tx, accountID, messageID, provider, raw, false)
}

// MessageMoved records that the client moved a message: its folder and its new client ref.
//
// An empty newClientRef means the client did not say what the message is called in its new folder
// (Apple Mail never does). The ref on record is kept then: wiping it would leave sully with no way to
// point at the message again, and `sully unfile` could not move it back.
func (d *DB) MessageMoved(ctx context.Context, messageID, folderID int64, newClientRef string) error {
	return d.changed(ctx, `
		UPDATE message SET folder_id = ?, client_ref = CASE WHEN ? <> '' THEN ? ELSE client_ref END
		WHERE id = ? AND EXISTS (SELECT 1 FROM folder f WHERE f.id = ? AND f.account_id = message.account_id)`,
		folderID, newClientRef, newClientRef, messageID, folderID)
}

type recipient struct {
	id   int64
	role string
}

func upsertMessage(ctx context.Context, tx sqlRunner, accountID int64, m bridge.Message, clientLink string, now time.Time) (int64, bool, error) {
	var provider, accountEmail string
	err := tx.QueryRowContext(ctx, `SELECT provider, email FROM account WHERE id = ?`, accountID).Scan(&provider, &accountEmail)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, fmt.Errorf("account %d: %w", accountID, ErrNotFound)
	} else if err != nil {
		return 0, false, err
	}
	var folderID int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM folder WHERE account_id = ? AND client_ref = ? AND client_ref <> '' ORDER BY id LIMIT 1`,
		accountID, m.FolderRef).Scan(&folderID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, fmt.Errorf("the folder of this message (%q) is not in the index yet; run `sully sync` to list folders again: %w", m.FolderRef, ErrNotFound)
	} else if err != nil {
		return 0, false, err
	}

	hdr := MessageKey(m)
	if hdr == "" {
		return 0, false, errors.New("a message with no Message-ID needs the mail client's own id for it")
	}
	old, err := findMessage(ctx, tx, accountID, hdr, m.Ref)
	if err != nil {
		return 0, false, err
	}
	hash, err := listingHash(provider, accountEmail, clientLink, m)
	if err != nil {
		return 0, false, err
	}
	if old.unchanged(hash, folderID, m) {
		// The same listing as last time, and the message is still where and as it was then: recording
		// it again would change nothing. Most of a repeat sync is this.
		return old.id, false, nil
	}

	book := addressBook{ctx: ctx, tx: tx, ids: map[string]int64{}}
	fromID, err := book.id(m.From)
	if err != nil {
		return 0, false, err
	}
	rcpts, err := book.recipients(m)
	if err != nil {
		return 0, false, err
	}
	fromEmail := cleanEmail(m.From.Email)
	inReplyTo := bridge.CleanMessageID(m.InReplyTo)
	received := unix(m.Received)
	if received == 0 {
		received = unix(m.Date)
	}
	link := webLink(provider, accountEmail, headerOf(hdr), m.Subject, fromEmail)
	from := sql.NullInt64{Int64: fromID, Valid: fromID != 0}

	created := old.id == 0
	id := old.id
	searchStale := created
	if created {
		participants := make([]int64, 0, len(rcpts)+1)
		if fromID != 0 {
			participants = append(participants, fromID)
		}
		for _, r := range rcpts {
			participants = append(participants, r.id)
		}
		threadID, err := assignThread(ctx, tx, threadInput{
			accountID: accountID, hdr: hdr, providerThreadID: m.ProviderThreadID, refs: referenceIDs(m),
			subjectNorm: NormalizeSubject(m.Subject), received: received, participants: participants,
		})
		if err != nil {
			return 0, false, err
		}
		res, err := tx.ExecContext(ctx, `
			INSERT INTO message (account_id, folder_id, client_ref, thread_id, message_id_hdr, provider_msg_id, in_reply_to,
			  date_hdr, received_at, subject, from_address_id, size_bytes, seen, answered, flagged,
			  list_id, list_unsubscribe, list_unsubscribe_post, precedence, auto_submitted,
			  attachment_count, web_link, client_link, first_seen_at, listing_hash)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			accountID, folderID, m.Ref, threadID, hdr, m.ProviderMsgID, inReplyTo,
			unix(m.Date), received, m.Subject, from, m.Size, schema.BoolInt(m.Seen), schema.BoolInt(m.Answered), schema.BoolInt(m.Flagged),
			m.ListID, m.ListUnsubscribe, schema.BoolInt(m.ListUnsubscribePost), m.Precedence, m.AutoSubmitted,
			len(m.Attachments), link, clientLink, unix(now), hash)
		if err != nil {
			return 0, false, fmt.Errorf("record message: %w", err)
		}
		if id, err = res.LastInsertId(); err != nil {
			return 0, false, err
		}
		if err := threadAdd(ctx, tx, threadID, hdr, received); err != nil {
			return 0, false, err
		}
	} else {
		// Where it is and how it is flagged follow the client. Everything else is only filled in when
		// blank, so a thinner second look at a message never loses what the first one recorded.
		folderID, clientRef := folderID, m.Ref
		if old.folderID != folderID {
			stale, err := listedBeforeOwnMove(ctx, tx, id, old.folderID, folderID, now)
			if err != nil {
				return 0, false, err
			}
			if stale { // the client has not caught up with a move sully just made
				folderID, clientRef = old.folderID, old.clientRef
			}
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE message SET folder_id = ?, client_ref = ?, seen = ?, answered = ?, flagged = ?,
			  size_bytes       = CASE WHEN ? > 0 THEN ? ELSE size_bytes END,
			  subject          = CASE WHEN subject = '' THEN ? ELSE subject END,
			  from_address_id  = coalesce(from_address_id, ?),
			  provider_msg_id  = CASE WHEN provider_msg_id = '' THEN ? ELSE provider_msg_id END,
			  in_reply_to      = CASE WHEN in_reply_to = '' THEN ? ELSE in_reply_to END,
			  date_hdr         = CASE WHEN date_hdr = 0 THEN ? ELSE date_hdr END,
			  list_id          = CASE WHEN list_id = '' THEN ? ELSE list_id END,
			  list_unsubscribe = CASE WHEN list_unsubscribe = '' THEN ? ELSE list_unsubscribe END,
			  list_unsubscribe_post = max(list_unsubscribe_post, ?),
			  precedence       = CASE WHEN precedence = '' THEN ? ELSE precedence END,
			  auto_submitted   = CASE WHEN auto_submitted = '' THEN ? ELSE auto_submitted END,
			  web_link         = CASE WHEN ? <> '' THEN ? ELSE web_link END,
			  client_link      = CASE WHEN ? <> '' THEN ? ELSE client_link END,
			  listing_hash     = ?
			WHERE id = ?`,
			folderID, clientRef, schema.BoolInt(m.Seen), schema.BoolInt(m.Answered), schema.BoolInt(m.Flagged),
			m.Size, m.Size, m.Subject, from, m.ProviderMsgID, inReplyTo, unix(m.Date),
			m.ListID, m.ListUnsubscribe, schema.BoolInt(m.ListUnsubscribePost), m.Precedence, m.AutoSubmitted,
			link, link, clientLink, clientLink, hash, id); err != nil {
			return 0, false, fmt.Errorf("update message: %w", err)
		}
		searchStale = (old.subject == "" && m.Subject != "") || (!old.hasFrom && fromID != 0) || (old.listID == "" && m.ListID != "")
	}

	added, err := addRecipients(ctx, tx, id, rcpts)
	if err != nil {
		return 0, false, err
	}
	if err := addReferences(ctx, tx, id, inReplyTo, m.References); err != nil {
		return 0, false, err
	}
	if err := setLabels(ctx, tx, accountID, id, provider, m.Labels, created); err != nil {
		return 0, false, err
	}
	if err := markInInbox(ctx, tx, id); err != nil {
		return 0, false, err
	}
	replaced, err := setAttachments(ctx, tx, id, m.Attachments, created)
	if err != nil {
		return 0, false, err
	}
	if searchStale || added || replaced {
		if err := writeSearchRow(ctx, tx, id, created); err != nil {
			return 0, false, err
		}
	}
	return id, created, nil
}

// knownMessage is what an update needs to know about the row already in the index.
type knownMessage struct {
	id        int64 // 0 when the message is new
	folderID  int64
	clientRef string
	subject   string
	listID    string
	hasFrom   bool
	hash      string // listing_hash
	seen      bool
	answered  bool
	flagged   bool
}

// unchanged reports whether recording m again would change nothing: the listing is the one last
// recorded for this row (same fingerprint), and the row is still in the folder, under the ref and with
// the flags that listing gave it. The second half catches a row that something other than a listing
// changed since: sully's own move, MarkLeftFolder, or an older sully that does not keep fingerprints.
func (k knownMessage) unchanged(hash string, folderID int64, m bridge.Message) bool {
	return k.id != 0 && k.hash != "" && k.hash == hash &&
		k.folderID == folderID && k.clientRef == m.Ref &&
		k.seen == m.Seen && k.answered == m.Answered && k.flagged == m.Flagged
}

// findMessage looks a message up by its identity. Mail without a Message-ID is known by the client's
// ref instead, so it is also looked up by the ref it has now (it changes when the mail moves).
func findMessage(ctx context.Context, tx sqlRunner, accountID int64, hdr, clientRef string) (knownMessage, error) {
	const cols = `SELECT id, folder_id, client_ref, subject, list_id, from_address_id IS NOT NULL, listing_hash, seen, answered, flagged
		FROM message WHERE account_id = ? AND `
	var k knownMessage
	scan := func(row *sql.Row) error {
		return row.Scan(&k.id, &k.folderID, &k.clientRef, &k.subject, &k.listID, &k.hasFrom, &k.hash, &k.seen, &k.answered, &k.flagged)
	}
	err := scan(tx.QueryRowContext(ctx, cols+`message_id_hdr = ?`, accountID, hdr))
	if errors.Is(err, sql.ErrNoRows) && headerOf(hdr) == "" && clientRef != "" {
		err = scan(tx.QueryRowContext(ctx, cols+`client_ref = ? AND message_id_hdr LIKE 'noid:%' ORDER BY id LIMIT 1`, accountID, clientRef))
	}
	if errors.Is(err, sql.ErrNoRows) {
		return knownMessage{}, nil
	}
	return k, err
}

// referenceIDs returns In-Reply-To and References as clean ids, without repeats, oldest ancestor first.
func referenceIDs(m bridge.Message) []string {
	var out []string
	for _, r := range append(append([]string(nil), m.References...), m.InReplyTo) {
		if r = bridge.CleanMessageID(r); r != "" && !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	return out
}

// addressBook upserts addresses within one transaction, remembering ids so each is written once.
type addressBook struct {
	ctx context.Context
	tx  sqlRunner
	ids map[string]int64
}

// id returns the address row for a, or 0 when a has no email address. A display name replaces the one
// on record only when it is not empty.
func (b *addressBook) id(a bridge.Address) (int64, error) {
	email := cleanEmail(a.Email)
	if email == "" {
		return 0, nil
	}
	if id, ok := b.ids[email]; ok {
		return id, nil
	}
	var id int64
	err := b.tx.QueryRowContext(b.ctx, `
		INSERT INTO address (email, display_name, domain) VALUES (?, ?, ?)
		ON CONFLICT (email) DO UPDATE SET
		  display_name = CASE WHEN excluded.display_name <> '' THEN excluded.display_name ELSE address.display_name END
		RETURNING id`, email, strings.TrimSpace(a.Name), bridge.DomainOf(email)).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("record address: %w", err)
	}
	b.ids[email] = id
	return id, nil
}

func (b *addressBook) recipients(m bridge.Message) ([]recipient, error) {
	var out []recipient
	add := func(role string, list []bridge.Address) error {
		for _, a := range list {
			id, err := b.id(a)
			if err != nil {
				return err
			}
			if id != 0 {
				out = append(out, recipient{id: id, role: role})
			}
		}
		return nil
	}
	groups := []struct {
		role string
		list []bridge.Address
	}{{"to", m.To}, {"cc", m.Cc}, {"bcc", m.Bcc}, {"reply_to", m.ReplyTo}}
	if m.Sender != nil {
		groups = append(groups, struct {
			role string
			list []bridge.Address
		}{"sender", []bridge.Address{*m.Sender}})
	}
	for _, g := range groups {
		if err := add(g.role, g.list); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// addRecipients links the message to its recipients and reports whether any link was new.
func addRecipients(ctx context.Context, tx sqlRunner, id int64, rcpts []recipient) (bool, error) {
	added := false
	for _, r := range rcpts {
		res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO message_recipient (message_id, address_id, role) VALUES (?, ?, ?)`, id, r.id, r.role)
		if err != nil {
			return false, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			added = true
		}
	}
	return added, nil
}

func addReferences(ctx context.Context, tx sqlRunner, id int64, inReplyTo string, references []string) error {
	const q = `INSERT OR IGNORE INTO message_reference (message_id, ref_message_id_hdr, kind) VALUES (?, ?, ?)`
	if inReplyTo != "" {
		if _, err := tx.ExecContext(ctx, q, id, inReplyTo, "in_reply_to"); err != nil {
			return err
		}
	}
	for _, r := range references {
		if r = bridge.CleanMessageID(r); r == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, q, id, r, "references"); err != nil {
			return err
		}
	}
	return nil
}

// setLabels makes the message's labels exactly the given set. Gmail accounts have labels; anything
// else a client reports here (Outlook categories) is recorded as a category.
func setLabels(ctx context.Context, tx sqlRunner, accountID, id int64, provider string, labels []string, created bool) error {
	kind := LabelOutlook
	if provider == bridge.ProviderGmail {
		kind = LabelGmail
	}
	if !created {
		if _, err := tx.ExecContext(ctx, `DELETE FROM message_label WHERE message_id = ?`, id); err != nil {
			return err
		}
	}
	for _, name := range labels {
		if name = strings.TrimSpace(name); name == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO label (account_id, name, kind) VALUES (?, ?, ?) ON CONFLICT (account_id, name, kind) DO NOTHING`,
			accountID, name, kind); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO message_label (message_id, label_id)
			SELECT ?, id FROM label WHERE account_id = ? AND name = ? AND kind = ?`, id, accountID, name, kind); err != nil {
			return err
		}
	}
	return nil
}

// setAttachments replaces the message's attachment rows when the client reports a different set, and
// says whether it did. A second look that lists no attachments keeps the ones on record.
func setAttachments(ctx context.Context, tx sqlRunner, id int64, atts []bridge.Attachment, created bool) (bool, error) {
	if len(atts) == 0 {
		return false, nil
	}
	if !created {
		have, err := attachmentsOf(ctx, tx, id)
		if err != nil {
			return false, err
		}
		if slices.Equal(have, atts) {
			return false, nil
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM attachment WHERE message_id = ?`, id); err != nil {
			return false, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE message SET attachment_count = ? WHERE id = ?`, len(atts), id); err != nil {
			return false, err
		}
	}
	for _, a := range atts {
		if _, err := tx.ExecContext(ctx, `INSERT INTO attachment (message_id, part, filename, mime_type, size_bytes, is_inline) VALUES (?, ?, ?, ?, ?, ?)`,
			id, a.Part, a.Filename, a.MIMEType, a.Size, schema.BoolInt(a.Inline)); err != nil {
			return false, err
		}
	}
	return true, nil
}

func attachmentsOf(ctx context.Context, tx sqlRunner, id int64) ([]bridge.Attachment, error) {
	rows, err := tx.QueryContext(ctx, `SELECT part, filename, mime_type, size_bytes, is_inline FROM attachment WHERE message_id = ? ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []bridge.Attachment
	for rows.Next() {
		var a bridge.Attachment
		if err := rows.Scan(&a.Part, &a.Filename, &a.MIMEType, &a.Size, &a.Inline); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// writeSearchRow (re)writes the message's row in message_fts from what the index holds: subject, sender,
// recipients, attachment names and list id. Metadata only.
func writeSearchRow(ctx context.Context, tx sqlRunner, id int64, created bool) error {
	if !created {
		if _, err := tx.ExecContext(ctx, `DELETE FROM message_fts WHERE rowid = ?`, id); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO message_fts (rowid, subject, from_name, from_email, recipients, attachment_names, list_id)
		SELECT m.id, m.subject, coalesce(a.display_name, ''), coalesce(a.email, ''),
		  coalesce((SELECT group_concat(trim(ad.display_name || ' ' || ad.email), ' ')
		            FROM message_recipient r JOIN address ad ON ad.id = r.address_id
		            WHERE r.message_id = m.id AND r.role IN ('to', 'cc', 'bcc')), ''),
		  coalesce((SELECT group_concat(filename, ' ') FROM attachment WHERE message_id = m.id AND filename <> ''), ''),
		  m.list_id
		FROM message m LEFT JOIN address a ON a.id = m.from_address_id
		WHERE m.id = ?`, id)
	return err
}
