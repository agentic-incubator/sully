package query

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/agentic-incubator/sully/internal/store/schema"
)

// WindowData is everything a brief needs to know about a span of time, from one call. It is metadata
// only: the caller reads the bodies it wants from the mail client, using each message's id.
//
// Mail in the trash, in junk and in drafts is left out throughout.
type WindowData struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"` // not included
	// Total is every message of the window: personal, bulk and sent together.
	Total    int            `json:"total"`
	Accounts []AccountCount `json:"accounts"` // every account that is turned on, even with no mail

	// The messages, newest first, each in exactly one of three lists.
	//
	// In a window, a message counts as bulk when its headers say so (a list, an automated sender) or when
	// it comes from an address nobody writes from by hand, such as no-reply@. Every message in a window
	// carries that answer in its Bulk flag, whichever list it is in.
	Personal MessageList `json:"personal"` // received from people
	Bulk     MessageList `json:"bulk"`     // received from lists and machines
	Sent     MessageList `json:"sent"`     // written by the person

	// Received mail picked out by its subject or sender (see heuristics.go). A message can be in several
	// of these, or none.
	Security   MessageList `json:"security"`   // sign-ins, password resets, codes
	Receipts   MessageList `json:"receipts"`   // receipts, invoices, orders, renewals, refunds
	Travel     MessageList `json:"travel"`     // flights, hotels, bookings
	Deliveries MessageList `json:"deliveries"` // parcels

	// Filed is what the filer moved in the window, per folder it moved mail into. Moves that were undone
	// or that failed are not counted.
	Filed      []FiledCount `json:"filed"`
	FiledTotal int          `json:"filed_total"`
	// InInbox is how many of the window's messages are in an inbox now.
	InInbox int `json:"in_inbox"`
	// Kept is for the caller. The index does not know which rule kept a message out of the month folder;
	// the filer does, so whoever builds the brief fills this in. Window always returns it empty.
	Kept []KeptCount `json:"kept"`

	// NewSenders wrote for the first time in the window: people first, then lists and machines.
	NewSenders      []NewSender `json:"new_senders"`
	NewSendersCount int         `json:"new_senders_count"`
	// AttachmentsReceived counts the files on received mail by kind, most first. Inline images are left out.
	AttachmentsReceived []KindCount `json:"attachments_received"`
	// ThreadsMoved are conversations with two or more new messages that are not bulk, the latest first.
	ThreadsMoved      []ThreadMove `json:"threads_moved"`
	ThreadsMovedCount int          `json:"threads_moved_count"`

	// Truncated is true when a list was cut at the engine's WindowLimit. Counts are always exact.
	Truncated bool `json:"truncated"`
}

// MessageList is some of a window's messages: how many there are, and the newest of them (all of them
// unless there are more than the engine's WindowLimit).
type MessageList struct {
	Count    int              `json:"count"`
	Messages []MessageSummary `json:"messages"`
}

// AccountCount is one account's mail in a window.
type AccountCount struct {
	Account  string `json:"account"`  // the account's email address
	Provider string `json:"provider"` // gmail | outlook
	Received int    `json:"received"` // mail from others
	Sent     int    `json:"sent"`     // mail the person wrote
	Unread   int    `json:"unread"`   // received and never opened
	Bulk     int    `json:"bulk"`     // received from lists and machines
}

// FiledCount is how much mail the filer moved into one folder.
type FiledCount struct {
	Folder string `json:"folder"` // "2026/12"
	Inbox  int    `json:"inbox"`  // moved out of an inbox
	Sent   int    `json:"sent"`   // moved out of sent mail
	Other  int    `json:"other"`  // moved out of anywhere else
	Total  int    `json:"total"`
}

// KeptCount is how many messages one rule kept out of the month folder. See WindowData.Kept.
type KeptCount struct {
	Rule  string `json:"rule"`
	Count int    `json:"count"`
}

// NewSender is an address that wrote for the first time in a window.
type NewSender struct {
	Name            string    `json:"name"`
	Email           string    `json:"email"`
	Domain          string    `json:"domain"`
	Count           int       `json:"count"` // their mails in the window
	FirstSeen       time.Time `json:"first_seen"`
	Bulk            bool      `json:"bulk"` // a list or a machine
	LatestMessageID int64     `json:"latest_message_id"`
}

// KindCount is how many files of one kind there are, and their total size in bytes.
type KindCount struct {
	Kind  string `json:"kind"` // pdf | image | document | spreadsheet | presentation | archive | calendar | audio | video | other
	Count int    `json:"count"`
	Size  int64  `json:"size"`
}

// ThreadMove is a conversation that moved in a window.
type ThreadMove struct {
	ThreadID     int64          `json:"thread_id"`
	Subject      string         `json:"subject"`       // without "Re:" and "Fwd:"
	NewMessages  int            `json:"new_messages"`  // in the window, bulk mail not counted
	MessageCount int            `json:"message_count"` // in the whole conversation
	Latest       MessageSummary `json:"latest"`
}

// windowRow is one message of the window as the scan reads it.
type windowRow struct {
	id, threadID, accountID, addressID int64
	at                                 int64
	subject                            string
	fromEmail, fromName, fromDomain    string
	fromMe, seen, bulk                 bool
	folderRole                         string
	threadCount                        int
}

// idList collects the first few ids of a list and counts all of them.
type idList struct {
	count int
	ids   []int64
}

func (l *idList) add(id int64, limit int) {
	l.count++
	if len(l.ids) < limit {
		l.ids = append(l.ids, id)
	}
}

// Window gathers the mail between start (included) and end (not included).
func (e *Engine) Window(ctx context.Context, start, end time.Time) (WindowData, error) {
	if start.IsZero() || end.IsZero() || !end.After(start) {
		return WindowData{}, errors.New("a window needs a start and a later end")
	}
	limit := e.opts.WindowLimit
	data := WindowData{Start: start, End: end, Kept: []KeptCount{}}

	// The accounts, so that one with no mail in the window is still listed.
	accounts := map[int64]*AccountCount{}
	var accountOrder []int64
	err := e.each(ctx, `SELECT id, email, provider FROM account WHERE enabled = 1 ORDER BY id`, nil,
		func(scan func(...any) error) error {
			var id int64
			a := &AccountCount{}
			if err := scan(&id, &a.Account, &a.Provider); err != nil {
				return err
			}
			accounts[id] = a
			accountOrder = append(accountOrder, id)
			return nil
		})
	if err != nil {
		return WindowData{}, err
	}

	type thread struct {
		id, latest  int64
		subject     string
		fresh       int
		total       int
		latestOrder int
	}
	var personal, bulk, sent, security, receipts, travel, deliveries idList
	threads := map[int64]*thread{}
	senders := map[int64]*NewSender{}
	var senderOrder []int64
	position := 0

	err = e.each(ctx, schema.Lines(`
		SELECT m.id, coalesce(m.thread_id, 0), m.account_id, coalesce(m.from_address_id, 0), m.received_at, m.subject,
		  coalesce(fa.email, ''), coalesce(fa.display_name, ''), coalesce(fa.domain, ''), coalesce(fa.is_me, 0), m.seen,`, bulkExpr, `,
		  f.role, coalesce(t.message_count, 1)`,
		messageFrom, `
		LEFT JOIN thread t ON t.id = m.thread_id
		WHERE`, visible, `AND f.role NOT IN ('trash', 'junk', 'drafts') AND m.received_at >= ? AND m.received_at < ?
		ORDER BY m.received_at DESC, m.id DESC`), []any{start.Unix(), end.Unix()},
		func(scan func(...any) error) error {
			var r windowRow
			if err := scan(&r.id, &r.threadID, &r.accountID, &r.addressID, &r.at, &r.subject, &r.fromEmail, &r.fromName, &r.fromDomain,
				&r.fromMe, &r.seen, &r.bulk, &r.folderRole, &r.threadCount); err != nil {
				return err
			}
			position++
			data.Total++
			// A machine's address is bulk even when its mail carries no list header.
			r.bulk = IsBulk(r.bulk, r.fromEmail)
			account := accounts[r.accountID]
			if account == nil {
				account = &AccountCount{}
			}
			if r.folderRole == "inbox" {
				data.InInbox++
			}
			if !r.bulk && r.threadID != 0 {
				th := threads[r.threadID]
				if th == nil {
					th = &thread{id: r.threadID, latest: r.id, subject: stripReply(r.subject), total: r.threadCount, latestOrder: position}
					threads[r.threadID] = th
				}
				th.fresh++
			}
			if r.fromMe {
				account.Sent++
				sent.add(r.id, limit)
				return nil
			}
			account.Received++
			if !r.seen {
				account.Unread++
			}
			if r.bulk {
				account.Bulk++
				bulk.add(r.id, limit)
			} else {
				personal.add(r.id, limit)
			}
			if securitySignal.match(r.subject, r.fromEmail) {
				security.add(r.id, limit)
			}
			if receiptSignal.match(r.subject, r.fromEmail) {
				receipts.add(r.id, limit)
			}
			if travelSignal.match(r.subject, r.fromEmail) {
				travel.add(r.id, limit)
			}
			if deliverySignal.match(r.subject, r.fromEmail) {
				deliveries.add(r.id, limit)
			}
			if r.addressID != 0 {
				s := senders[r.addressID]
				if s == nil {
					s = &NewSender{Name: r.fromName, Email: r.fromEmail, Domain: r.fromDomain, LatestMessageID: r.id}
					senders[r.addressID] = s
					senderOrder = append(senderOrder, r.addressID)
				}
				s.Count++
				s.FirstSeen = fromUnix(r.at) // rows come newest first, so the last one seen is the earliest
				s.Bulk = s.Bulk || r.bulk
			}
			return nil
		})
	if err != nil {
		return WindowData{}, err
	}
	for _, id := range accountOrder {
		data.Accounts = append(data.Accounts, *accounts[id])
	}
	if data.Accounts == nil {
		data.Accounts = []AccountCount{}
	}

	// The message lists.
	for _, l := range []struct {
		from *idList
		to   *MessageList
	}{
		{&personal, &data.Personal}, {&bulk, &data.Bulk}, {&sent, &data.Sent}, {&security, &data.Security},
		{&receipts, &data.Receipts}, {&travel, &data.Travel}, {&deliveries, &data.Deliveries},
	} {
		l.to.Count = l.from.count
		if l.to.Messages, err = e.summaries(ctx, l.from.ids); err != nil {
			return WindowData{}, err
		}
		markAutomated(l.to.Messages)
		if l.from.count > len(l.from.ids) {
			data.Truncated = true
		}
	}

	// New senders: those with no mail before the window.
	old, err := e.wroteBefore(ctx, senderOrder, start)
	if err != nil {
		return WindowData{}, err
	}
	data.NewSenders = []NewSender{}
	for _, id := range senderOrder {
		if !old[id] {
			data.NewSenders = append(data.NewSenders, *senders[id])
		}
	}
	// senderOrder is newest first; a stable sort keeps that within people and within machines.
	sort.SliceStable(data.NewSenders, func(i, j int) bool { return !data.NewSenders[i].Bulk && data.NewSenders[j].Bulk })
	data.NewSendersCount = len(data.NewSenders)
	if len(data.NewSenders) > limit {
		data.NewSenders, data.Truncated = data.NewSenders[:limit], true
	}

	// Threads that moved.
	var moved []*thread
	for _, th := range threads {
		if th.fresh >= 2 {
			moved = append(moved, th)
		}
	}
	sort.Slice(moved, func(i, j int) bool { return moved[i].latestOrder < moved[j].latestOrder })
	data.ThreadsMovedCount = len(moved)
	if len(moved) > limit {
		moved, data.Truncated = moved[:limit], true
	}
	latestIDs := make([]int64, len(moved))
	for i, th := range moved {
		latestIDs[i] = th.latest
	}
	latest, err := e.summaries(ctx, latestIDs)
	if err != nil {
		return WindowData{}, err
	}
	markAutomated(latest)
	byID := make(map[int64]MessageSummary, len(latest))
	for _, s := range latest {
		byID[s.ID] = s
	}
	data.ThreadsMoved = make([]ThreadMove, 0, len(moved))
	for _, th := range moved {
		s, ok := byID[th.latest]
		if !ok {
			continue // gone between the two reads
		}
		data.ThreadsMoved = append(data.ThreadsMoved, ThreadMove{
			ThreadID: th.id, Subject: th.subject, NewMessages: th.fresh, MessageCount: max(th.total, th.fresh), Latest: s,
		})
	}

	if data.AttachmentsReceived, err = e.attachmentsReceived(ctx, start, end); err != nil {
		return WindowData{}, err
	}
	if data.Filed, data.FiledTotal, err = e.filed(ctx, start, end); err != nil {
		return WindowData{}, err
	}
	return data, nil
}

// markAutomated sets the Bulk flag of mail from a machine's address (no-reply@ and the like), so that a
// message says the same thing about itself in every list of a window. Elsewhere the flag is read from
// the mail's headers alone.
func markAutomated(messages []MessageSummary) {
	for i := range messages {
		messages[i].Bulk = IsBulk(messages[i].Bulk, messages[i].From.Email)
	}
}

// wroteBefore reports which of the given addresses sent mail before a moment, to any account that is
// turned on, in any folder. Mail that was put aside since counts too: somebody whose earlier mail was
// deleted is still not a new sender.
func (e *Engine) wroteBefore(ctx context.Context, addressIDs []int64, before time.Time) (map[int64]bool, error) {
	out := map[int64]bool{}
	for start := 0; start < len(addressIDs); start += chunk {
		part := addressIDs[start:min(start+chunk, len(addressIDs))]
		found, err := e.ids(ctx, schema.Lines(`
			SELECT DISTINCT m.from_address_id FROM message m JOIN account ac ON ac.id = m.account_id
			WHERE ac.enabled = 1 AND m.received_at < ? AND m.from_address_id IN (`, schema.Marks(len(part)), `)`),
			append([]any{before.Unix()}, anyIDs(part)...)...)
		if err != nil {
			return nil, err
		}
		for _, id := range found {
			out[id] = true
		}
	}
	return out, nil
}

// attachmentsReceived counts the files on mail received in a window, by kind.
func (e *Engine) attachmentsReceived(ctx context.Context, start, end time.Time) ([]KindCount, error) {
	byKind := map[string]*KindCount{}
	err := e.each(ctx, schema.Lines(`
		SELECT at.filename, at.mime_type, at.size_bytes
		FROM attachment at JOIN message m ON m.id = at.message_id
		JOIN account ac ON ac.id = m.account_id
		JOIN folder f ON f.id = m.folder_id
		LEFT JOIN address fa ON fa.id = m.from_address_id
		WHERE`, visible, `AND at.is_inline = 0 AND coalesce(fa.is_me, 0) = 0
		  AND f.role NOT IN ('trash', 'junk', 'drafts') AND m.received_at >= ? AND m.received_at < ?`),
		[]any{start.Unix(), end.Unix()},
		func(scan func(...any) error) error {
			var name, mime string
			var size int64
			if err := scan(&name, &mime, &size); err != nil {
				return err
			}
			kind := fileKindOf(name, mime)
			k := byKind[kind]
			if k == nil {
				k = &KindCount{Kind: kind}
				byKind[kind] = k
			}
			k.Count++
			k.Size += size
			return nil
		})
	if err != nil {
		return nil, err
	}
	out := make([]KindCount, 0, len(byKind))
	for _, k := range byKind {
		out = append(out, *k)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Kind < out[j].Kind
	})
	return out, nil
}

// filed counts what the filer moved in a window, from its own log: moves it confirmed between start and
// end that were not undone afterwards.
func (e *Engine) filed(ctx context.Context, start, end time.Time) ([]FiledCount, int, error) {
	byFolder := map[string]*FiledCount{}
	total := 0
	err := e.each(ctx, `
		SELECT l.to_folder, coalesce(ff.role, ''), count(*)
		FROM filing_log l JOIN message m ON m.id = l.message_id
		JOIN account ac ON ac.id = m.account_id
		LEFT JOIN folder ff ON ff.account_id = m.account_id AND ff.path = l.from_folder
		WHERE ac.enabled = 1 AND l.confirmed_at >= ? AND l.confirmed_at < ? AND l.undone_at = 0 AND l.error = ''
		GROUP BY l.to_folder, coalesce(ff.role, '')`, []any{start.Unix(), end.Unix()},
		func(scan func(...any) error) error {
			var folder, role string
			var n int
			if err := scan(&folder, &role, &n); err != nil {
				return err
			}
			c := byFolder[folder]
			if c == nil {
				c = &FiledCount{Folder: folder}
				byFolder[folder] = c
			}
			switch role {
			case "inbox":
				c.Inbox += n
			case "sent":
				c.Sent += n
			default:
				c.Other += n
			}
			c.Total += n
			total += n
			return nil
		})
	if err != nil {
		return nil, 0, err
	}
	out := make([]FiledCount, 0, len(byFolder))
	for _, c := range byFolder {
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Folder < out[j].Folder })
	return out, total, nil
}
