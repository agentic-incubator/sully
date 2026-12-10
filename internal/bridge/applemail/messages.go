package applemail

import (
	"context"
	"database/sql"
	"fmt"
	"net/mail"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
)

const (
	defaultPageSize = 500
	maxPageSize     = 5000
)

// Bit 2 of messages.flags means "answered". There is no column for it.
//
// UNVERIFIED: taken from imbue-ai/datalib (MIT), which reads FLAG_ANSWERED = 1 << 2, and from the
// long-documented .emlx flag bits. Not checked against a macOS 27 store.
const flagAnswered = 1 << 2

// recipients.type values. To and Cc are confirmed by apple-tools and apple-pim.
//
// UNVERIFIED: 2 for Bcc is a guess; no source states it.
const (
	recipientTo  = 0
	recipientCc  = 1
	recipientBcc = 2
)

// indexRow is one message as the index describes it.
type indexRow struct {
	rowid        int64
	physical     mailbox
	labels       []mailbox
	folder       mailbox
	fromAddress  string
	fromName     string
	prefix       string
	subject      string
	dateSent     int64
	dateReceived int64
	read         bool
	flagged      bool
	flags        int64
	size         int64
	conversation int64
	messageID    string
}

// Messages implements bridge.Source: metadata from the index only, oldest first.
//
// "Oldest first" is the order Mail recorded the messages in (the index ROWID), and the cursor is the
// last ROWID looked at. Keeping the cursor of the final page and passing it later returns exactly
// what Mail has recorded since.
//
// UNVERIFIED: that Mail gives a message that arrives later a higher ROWID in every case, and whether
// a message keeps its ROWID when Mail moves it (if it does not, a moved message shows up again as new).
func (b *Bridge) Messages(ctx context.Context, q bridge.ListQuery) (bridge.Page, error) {
	ix, err := b.index(ctx)
	if err != nil {
		return bridge.Page{}, err
	}
	boxes, err := ix.mailboxes(ctx)
	if err != nil {
		return bridge.Page{}, err
	}
	byID := make(map[int64]mailbox, len(boxes))
	for _, mb := range boxes {
		byID[mb.rowid] = mb
	}

	account := q.AccountRef
	var folder *mailbox
	if q.FolderRef != "" {
		for i := range boxes {
			if boxes[i].url == q.FolderRef {
				folder = &boxes[i]
				break
			}
		}
		if folder == nil || (account != "" && folder.account != account) {
			return bridge.Page{}, fmt.Errorf("%w: Mail has no such folder in that account", bridge.ErrNotFound)
		}
		account = folder.account
	}
	if account == "" {
		return bridge.Page{}, fmt.Errorf("which account? Pass the account to list messages for")
	}
	var accountBoxes []int64
	for _, mb := range boxes {
		if mb.account == account {
			accountBoxes = append(accountBoxes, mb.rowid)
		}
	}
	if len(accountBoxes) == 0 {
		return bridge.Page{}, fmt.Errorf("%w: Mail has no account with the id %q", bridge.ErrNotFound, account)
	}

	var after int64
	if q.Cursor != "" {
		after, err = strconv.ParseInt(q.Cursor, 10, 64)
		if err != nil || after < 0 {
			return bridge.Page{}, fmt.Errorf("the place to continue from (%q) is not one this mail client gave out", q.Cursor)
		}
	}
	limit := q.Limit
	if limit <= 0 {
		limit = defaultPageSize
	}
	if limit > maxPageSize {
		limit = maxPageSize
	}

	// Scan forward from the cursor until limit+1 messages belong to the folder asked for, or the
	// index runs dry. Looking one past the limit is how Done is known without a second call.
	var picked []indexRow
	scanned := after
	dry := false
	for len(picked) <= limit && !dry {
		rows, err := ix.scan(ctx, scanned, accountBoxes, folder, byID, limit+1)
		if err != nil {
			return bridge.Page{}, err
		}
		dry = len(rows) <= limit
		if err := ix.attachLabels(ctx, rows, byID); err != nil {
			return bridge.Page{}, err
		}
		for i := range rows {
			scanned = rows[i].rowid
			rows[i].folder = effectiveFolder(rows[i].physical, rows[i].labels)
			if folder != nil && rows[i].folder.rowid != folder.rowid {
				continue
			}
			picked = append(picked, rows[i])
			if len(picked) > limit {
				break
			}
		}
	}

	page := bridge.Page{Next: q.Cursor, Done: true}
	if len(picked) > limit {
		picked = picked[:limit]
		page.Done = false
		page.Next = strconv.FormatInt(picked[limit-1].rowid, 10)
	} else if scanned > after {
		page.Next = strconv.FormatInt(scanned, 10)
	}
	if len(picked) == 0 {
		return page, nil
	}

	var knownThrough int64
	if q.KnownThrough != "" {
		if n, parseErr := strconv.ParseInt(q.KnownThrough, 10, 64); parseErr == nil && n > 0 {
			knownThrough = n
		}
	}

	msgs := make([]bridge.Message, len(picked))
	position := make(map[int64]int, len(picked))
	var fullIDs []int64
	for i, r := range picked {
		msgs[i] = r.message()
		if knownThrough == 0 || r.rowid > knownThrough || r.messageID == "" {
			position[r.rowid] = i
			fullIDs = append(fullIDs, r.rowid)
		}
	}
	if len(fullIDs) > 0 {
		if err := ix.attachRecipients(ctx, fullIDs, position, msgs); err != nil {
			return bridge.Page{}, err
		}
		if err := ix.attachAttachments(ctx, fullIDs, position, msgs); err != nil {
			return bridge.Page{}, err
		}
		lister := storeLister{}
		for _, id := range fullIDs {
			i := position[id]
			r := picked[i]
			if fields, ok := b.headers.get(r); ok {
				fields.apply(&msgs[i])
				continue
			}
			// The file belongs to the folder the message is stored in, which for Gmail is All Mail, not
			// the folder it is reported in. A message that is not downloaded simply has no extra headers.
			if path, partial, ok := findEmlx(ix.vdir, r.physical, r.rowid, lister); ok {
				if h, err := readEmlxHeader(path); err == nil {
					fields := headerFieldsOf(h)
					fields.apply(&msgs[i])
					if !partial {
						b.headers.put(r, fields)
					}
				}
			}
		}
	}
	page.Messages = msgs
	return page, nil
}

// ---- remembering header reads ----
//
// Every listing of the Inbox or Sent used to open and read the file of every message it returned,
// to pick up the few headers the index does not hold. On a repeat sync nearly all of those messages
// were listed before and their files have not changed, so this was most of the bridge's work, and it
// grew faster than the mailbox. The bridge now remembers what it read, per message, for as long as
// it runs (the watcher keeps one bridge for its whole life; a one-off `sully sync` starts empty).
//
// A message's headers never change once Mail has the file. What is remembered is keyed by the index
// row number and checked against the row (its folder, Message-ID, size and dates), because SQLite may
// give a number to a new message after the old one is gone. Only a complete file is remembered: a
// message with no file yet, or only a partial one, is looked at again next time, so a download that
// finishes later is still seen. What is applied from memory is exactly what a fresh read applies, so
// the listing of an unchanged message is identical either way.

// maxRememberedHeaders bounds the memory: past it, everything is forgotten and read again once.
const maxRememberedHeaders = 250_000

// headerKey is what must match for a remembered read to be used.
type headerKey struct {
	physical     int64
	messageID    string
	size         int64
	dateSent     int64
	dateReceived int64
}

func headerKeyOf(r indexRow) headerKey {
	return headerKey{physical: r.physical.rowid, messageID: r.messageID, size: r.size, dateSent: r.dateSent, dateReceived: r.dateReceived}
}

type rememberedHeaders struct {
	key    headerKey
	fields headerFields
}

// headerCache remembers header reads by index row number. The zero value is ready to use.
type headerCache struct {
	mu    sync.Mutex
	byRow map[int64]rememberedHeaders
	off   bool // for tests and the benchmark: never remember
}

func (c *headerCache) get(r indexRow) (headerFields, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	got, ok := c.byRow[r.rowid]
	if !ok || got.key != headerKeyOf(r) {
		return headerFields{}, false
	}
	return got.fields, true
}

func (c *headerCache) put(r indexRow, f headerFields) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.off {
		return
	}
	if c.byRow == nil || len(c.byRow) >= maxRememberedHeaders {
		c.byRow = map[int64]rememberedHeaders{}
	}
	c.byRow[r.rowid] = rememberedHeaders{key: headerKeyOf(r), fields: f}
}

func (c *headerCache) size() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.byRow)
}

// scan reads the next batch of index rows after a ROWID for one account, oldest first.
func (ix *index) scan(ctx context.Context, after int64, accountBoxes []int64, folder *mailbox, byID map[int64]mailbox, limit int) ([]indexRow, error) {
	s := ix.schema
	cols := []string{"m.ROWID", "m.mailbox", "a.address", "a.comment", "s.subject", "m.date_received", "m.read", "m.flagged"}
	optional := func(column string) {
		if s.has("messages", column) {
			cols = append(cols, "m."+column)
		} else {
			cols = append(cols, "NULL")
		}
	}
	optional("subject_prefix")
	optional("date_sent")
	optional("flags")
	optional("size")
	optional("conversation_id")
	join := ""
	if s.hasMessageIDHeader() {
		cols = append(cols, "g.message_id_header")
		join = " LEFT JOIN message_global_data g ON m.global_message_id = g.ROWID"
	} else {
		cols = append(cols, "NULL")
	}

	where := "m.deleted = 0 AND m.ROWID > ? AND m.mailbox IN (" + intList(accountBoxes) + ")"
	args := []any{after}
	if folder != nil {
		// A Gmail message is stored in All Mail and only labelled with its folder.
		if s.hasLabels() {
			where += " AND (m.mailbox = ? OR m.ROWID IN (SELECT l.message_id FROM labels l WHERE l.mailbox_id = ?))"
			args = append(args, folder.rowid, folder.rowid)
		} else {
			where += " AND m.mailbox = ?"
			args = append(args, folder.rowid)
		}
	}
	args = append(args, limit)
	// The text of the query is put together only from fixed column names picked by the layout check.
	// Every value (row numbers, the limit) is passed as a parameter.
	query := "SELECT " + strings.Join(cols, ", ") + //nolint:gosec // G202: fixed column names only, values are parameters
		" FROM messages m" + join +
		" LEFT JOIN subjects s ON m.subject = s.ROWID" +
		" LEFT JOIN addresses a ON m.sender = a.ROWID" +
		" WHERE " + where + " ORDER BY m.ROWID LIMIT ?"

	rows, err := ix.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("could not read messages from Mail's index: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []indexRow
	for rows.Next() {
		var (
			r                                         indexRow
			box                                       int64
			address, comment, subject, prefix, header sql.NullString
			received, sent, flags, size, conversation sql.NullInt64
			read, flagged                             sql.NullInt64
		)
		if err := rows.Scan(&r.rowid, &box, &address, &comment, &subject, &received, &read, &flagged,
			&prefix, &sent, &flags, &size, &conversation, &header); err != nil {
			return nil, fmt.Errorf("could not read a message row from Mail's index: %w", err)
		}
		r.physical = byID[box]
		r.fromAddress, r.fromName = address.String, comment.String
		r.prefix, r.subject = prefix.String, subject.String
		r.dateSent, r.dateReceived = sent.Int64, received.Int64
		r.read, r.flagged = read.Int64 != 0, flagged.Int64 != 0
		r.flags, r.size, r.conversation = flags.Int64, size.Int64, conversation.Int64
		r.messageID = bridge.CleanMessageID(header.String)
		out = append(out, r)
	}
	return out, rows.Err()
}

// attachLabels fills in the Gmail labels (folders) of each row.
func (ix *index) attachLabels(ctx context.Context, rows []indexRow, byID map[int64]mailbox) error {
	if len(rows) == 0 || !ix.schema.hasLabels() {
		return nil
	}
	ids := make([]int64, len(rows))
	position := make(map[int64]int, len(rows))
	for i, r := range rows {
		ids[i] = r.rowid
		position[r.rowid] = i
	}
	//nolint:gosec // G202: intList writes whole numbers only (row numbers read from the index just before)
	res, err := ix.db.QueryContext(ctx, "SELECT message_id, mailbox_id FROM labels WHERE message_id IN ("+intList(ids)+") ORDER BY message_id, mailbox_id")
	if err != nil {
		return fmt.Errorf("could not read labels from Mail's index: %w", err)
	}
	defer func() { _ = res.Close() }()
	for res.Next() {
		var msg, box int64
		if err := res.Scan(&msg, &box); err != nil {
			return err
		}
		i, ok := position[msg]
		mb, known := byID[box]
		if !ok || !known || mb.rowid == rows[i].physical.rowid {
			continue
		}
		rows[i].labels = append(rows[i].labels, mb)
	}
	return res.Err()
}

func (ix *index) attachRecipients(ctx context.Context, ids []int64, position map[int64]int, msgs []bridge.Message) error {
	if !ix.schema.hasRecipients() {
		return nil
	}
	order := "r.message, r.type"
	if ix.schema.has("recipients", "position") {
		order += ", r.position"
	}
	//nolint:gosec // G202: whole numbers from intList and a fixed column list
	res, err := ix.db.QueryContext(ctx, "SELECT r.message, r.type, a.address, a.comment FROM recipients r"+
		" JOIN addresses a ON r.address = a.ROWID WHERE r.message IN ("+intList(ids)+") ORDER BY "+order)
	if err != nil {
		return fmt.Errorf("could not read recipients from Mail's index: %w", err)
	}
	defer func() { _ = res.Close() }()
	for res.Next() {
		var (
			msg              int64
			kind             sql.NullInt64
			address, comment sql.NullString
		)
		if err := res.Scan(&msg, &kind, &address, &comment); err != nil {
			return err
		}
		i, ok := position[msg]
		if !ok {
			continue
		}
		a := bridge.Address{Name: comment.String, Email: strings.ToLower(address.String)}
		switch kind.Int64 {
		case recipientTo:
			msgs[i].To = append(msgs[i].To, a)
		case recipientCc:
			msgs[i].Cc = append(msgs[i].Cc, a)
		case recipientBcc:
			msgs[i].Bcc = append(msgs[i].Bcc, a)
		}
	}
	return res.Err()
}

func (ix *index) attachAttachments(ctx context.Context, ids []int64, position map[int64]int, msgs []bridge.Message) error {
	if !ix.schema.hasAttachments() {
		return nil
	}
	part := "NULL"
	if ix.schema.has("attachments", "attachment_id") {
		part = "attachment_id"
	}
	//nolint:gosec // G202: whole numbers from intList and one of two fixed column names
	res, err := ix.db.QueryContext(ctx, "SELECT message, "+part+", name FROM attachments WHERE message IN ("+intList(ids)+") ORDER BY message, ROWID")
	if err != nil {
		return fmt.Errorf("could not read attachments from Mail's index: %w", err)
	}
	defer func() { _ = res.Close() }()
	for res.Next() {
		var (
			msg      int64
			id, name sql.NullString
		)
		if err := res.Scan(&msg, &id, &name); err != nil {
			return err
		}
		i, ok := position[msg]
		if !ok {
			continue
		}
		// UNVERIFIED: that attachment_id is the MIME part number. The index holds no type or size.
		msgs[i].Attachments = append(msgs[i].Attachments, bridge.Attachment{Part: id.String, Filename: name.String})
	}
	return res.Err()
}

// message turns an index row into the metadata sully keeps. It never carries body text.
func (r indexRow) message() bridge.Message {
	m := bridge.Message{
		AccountRef: r.folder.account,
		FolderRef:  r.folder.url,
		Ref:        strconv.FormatInt(r.rowid, 10),
		MessageID:  r.messageID,
		Subject:    r.prefix + r.subject,
		From:       bridge.Address{Name: r.fromName, Email: strings.ToLower(r.fromAddress)},
		Size:       r.size,
		Seen:       r.read,
		Flagged:    r.flagged,
		Answered:   r.flags&flagAnswered != 0,
	}
	// Dates in the index are Unix seconds, not Apple's 2001-based time.
	if r.dateSent > 0 {
		m.Date = time.Unix(r.dateSent, 0).UTC()
	}
	if r.dateReceived > 0 {
		m.Received = time.Unix(r.dateReceived, 0).UTC()
	}
	if m.Received.IsZero() {
		m.Received = m.Date
	}
	if m.Date.IsZero() {
		m.Date = m.Received
	}
	if r.conversation != 0 {
		// UNVERIFIED: this is Mail's own conversation number, not Gmail's thread id. Messages with the
		// same value are in the same thread; nothing more is known about it.
		m.ProviderThreadID = strconv.FormatInt(r.conversation, 10)
	}
	for _, l := range r.labels {
		m.Labels = append(m.Labels, l.path)
	}
	sort.Strings(m.Labels)
	return m
}

var messageIDPattern = regexp.MustCompile(`<([^<>\s]+)>`)

// headerFields is what only the message's own headers hold: header values only, never body text.
type headerFields struct {
	messageID           string
	inReplyTo           string
	references          []string
	listID              string
	listUnsubscribe     string
	listUnsubscribePost bool
	precedence          string
	autoSubmitted       string
	replyTo             []bridge.Address
	sender              *bridge.Address
}

// headerFieldsOf reads the fields sully keeps from a header block.
func headerFieldsOf(h mail.Header) headerFields {
	var f headerFields
	f.messageID = firstMessageID(h.Get("Message-ID"))
	f.inReplyTo = firstMessageID(h.Get("In-Reply-To"))
	for _, found := range messageIDPattern.FindAllStringSubmatch(h.Get("References"), -1) {
		f.references = append(f.references, found[1])
	}
	if v := decodeHeaderValue(h.Get("List-Id")); v != "" {
		// "Acme News <news.acme.example>": the part in angle brackets is the list's id.
		if found := messageIDPattern.FindStringSubmatch(v); found != nil {
			v = found[1]
		}
		f.listID = v
	}
	f.listUnsubscribe = strings.TrimSpace(h.Get("List-Unsubscribe"))
	f.listUnsubscribePost = strings.Contains(strings.ToLower(h.Get("List-Unsubscribe-Post")), "list-unsubscribe=one-click")
	f.precedence = strings.TrimSpace(h.Get("Precedence"))
	f.autoSubmitted = strings.TrimSpace(h.Get("Auto-Submitted"))
	f.replyTo = parseAddresses(h.Get("Reply-To"))
	if sender := parseAddresses(h.Get("Sender")); len(sender) > 0 {
		f.sender = &sender[0]
	}
	return f
}

// apply adds the fields to a message. It copies every list and pointer, so a message handed out
// never shares memory with what the bridge remembers, and a fresh read and a remembered one give
// the same message.
func (f headerFields) apply(m *bridge.Message) {
	if m.MessageID == "" {
		m.MessageID = f.messageID
	}
	m.InReplyTo = f.inReplyTo
	if f.references != nil {
		m.References = append(m.References, f.references...)
	}
	m.ListID = f.listID
	m.ListUnsubscribe = f.listUnsubscribe
	m.ListUnsubscribePost = f.listUnsubscribePost
	m.Precedence = f.precedence
	m.AutoSubmitted = f.autoSubmitted
	m.ReplyTo = nil
	if f.replyTo != nil {
		m.ReplyTo = append(make([]bridge.Address, 0, len(f.replyTo)), f.replyTo...)
	}
	if f.sender != nil {
		s := *f.sender
		m.Sender = &s
	}
}

func firstMessageID(v string) string {
	if found := messageIDPattern.FindStringSubmatch(v); found != nil {
		return found[1]
	}
	return bridge.CleanMessageID(v)
}

var addressParser = mail.AddressParser{WordDecoder: headerWords}

func parseAddresses(v string) []bridge.Address {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	list, err := addressParser.ParseList(v)
	if err != nil {
		return nil
	}
	out := make([]bridge.Address, 0, len(list))
	for _, a := range list {
		out = append(out, bridge.Address{Name: a.Name, Email: strings.ToLower(a.Address)})
	}
	return out
}
