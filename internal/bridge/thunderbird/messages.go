package thunderbird

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"net/mail"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/thunderbird/wire"
)

// How Messages keeps its place.
//
// Thunderbird can list a folder's messages from a date on, by the date written in each message. It
// cannot say "what arrived since I last asked". So sully reads in passes:
//
//   - The first pass reads everything, oldest first, a page at a time.
//   - Each later pass asks for messages dated after the start of the pass before, minus Overlap
//     (two days unless set otherwise). The overlap is there for mail that was sent before the last
//     pass but only arrived after it.
//   - The overlap would hand the same messages back again and again, so the cursor remembers a
//     short fingerprint of each message it already handed over inside that window, and leaves
//     those out.
//
// The cursor is all of that packed into one string: where the pass under way has got to, when the
// last finished pass began, and the fingerprints. A cursor made for one account or folder is not
// used for another; reading simply starts again.
//
// What this cannot catch: mail that arrives more than Overlap after the date it carries. Reading
// with an empty cursor (a full sync) reads everything again.
type cursor struct {
	V     int            `json:"v"`
	Scope string         `json:"s"`
	Mark  int64          `json:"m,omitempty"` // when the last finished pass began, in ms; 0 = none yet
	Seen  []string       `json:"k,omitempty"` // fingerprints from the last finished pass, inside its window
	Start int64          `json:"p,omitempty"` // when the pass under way began, in ms; 0 = none under way
	Since int64          `json:"f,omitempty"` // the pass under way reads messages dated from here on
	After *wire.Position `json:"a,omitempty"` // the last message the pass under way handed over
	Snap  string         `json:"n,omitempty"` // the add-on's name for the listing it keeps
	Fresh []string       `json:"w,omitempty"` // fingerprints collected by the pass under way
}

const (
	cursorVersion = 1
	// maxFingerprints bounds the cursor's size. Past it, mail in the overlap may be handed over
	// twice, which costs time but loses nothing.
	maxFingerprints = 20000
)

func decodeCursor(s, scope string) cursor {
	fresh := cursor{V: cursorVersion, Scope: scope}
	if s == "" {
		return fresh
	}
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return fresh
	}
	var c cursor
	if err := json.Unmarshal(raw, &c); err != nil || c.V != cursorVersion || c.Scope != scope {
		return fresh
	}
	return c
}

func (c cursor) encode() string {
	raw, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

// fingerprint is a short stand-in for "this message in this folder".
func fingerprint(id, path string) string {
	h := fnv.New64a()
	_, _ = h.Write([]byte(id))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(path))
	return strconv.FormatUint(h.Sum64(), 36)
}

// Messages lists message details, oldest first, after the cursor. With no FolderRef it reads the
// whole account and reports each message once, in the best folder it is in (Inbox, then Sent, then
// a month folder, then any other, then All Mail): Gmail shows one message in several folders.
// Trash, Junk, Drafts, Templates and the Outbox are not read, and mail without a Message-ID is
// left out, because sully could not find it again.
//
// For the whole-account read, messages that are new to the cursor get a second look for the header
// lines Thunderbird's list does not carry (mailing list, unsubscribe, reply threading). On the
// very first read that is limited to mail from the last HeaderWindow.
func (b *Bridge) Messages(ctx context.Context, q bridge.ListQuery) (bridge.Page, error) {
	if q.AccountRef == "" {
		return bridge.Page{}, fmt.Errorf("%w: no account was named", bridge.ErrNotFound)
	}
	path := ""
	if q.FolderRef != "" {
		account, p, ok := parseFolderRef(q.FolderRef)
		if !ok || account != q.AccountRef {
			return bridge.Page{}, fmt.Errorf("%w: sully does not know the folder %q in this account", bridge.ErrNotFound, q.FolderRef)
		}
		path = p
	}
	limit := q.Limit
	if limit <= 0 {
		limit = wire.DefaultLimit
	}
	limit = min(limit, wire.MaxLimit)

	now := b.o.Now()
	cur := decodeCursor(q.Cursor, q.AccountRef+"\x00"+path)
	if cur.Start == 0 { // begin a new pass
		cur.Start = now.UnixMilli()
		cur.Since = 0
		if cur.Mark > 0 {
			cur.Since = max(cur.Mark-b.o.Overlap.Milliseconds(), 0)
		}
		cur.After, cur.Snap, cur.Fresh = nil, "", nil
	}
	firstRead := cur.Mark == 0
	window := cur.Start - b.o.Overlap.Milliseconds() - 1000 // Thunderbird compares dates by the second
	seen := make(map[string]bool, len(cur.Seen))
	for _, k := range cur.Seen {
		seen[k] = true
	}

	var out []bridge.Message
	done := false
	for len(out) == 0 && !done {
		if err := ctx.Err(); err != nil {
			return bridge.Page{}, err
		}
		var res wire.ListResult
		args := wire.ListArgs{Account: q.AccountRef, Path: path, Since: cur.Since, After: cur.After, Snap: cur.Snap, Limit: limit}
		if err := b.call(ctx, wire.OpList, args, &res); err != nil {
			return bridge.Page{}, err
		}
		for _, m := range res.Messages {
			if _, ok := wire.Levels(m.Path); !ok || bridge.CleanMessageID(m.ID) == "" {
				continue
			}
			key := fingerprint(m.ID, m.Path)
			if m.Date >= window && len(cur.Fresh) < maxFingerprints {
				cur.Fresh = append(cur.Fresh, key)
			}
			if seen[key] {
				continue
			}
			out = append(out, toMessage(q.AccountRef, m))
		}
		if res.Next == nil {
			cur = cursor{V: cursorVersion, Scope: cur.Scope, Mark: cur.Start, Seen: cur.Fresh}
			done = true
			break
		}
		cur.After = &wire.Position{Date: res.Next.Date, ID: res.Next.ID}
		cur.Snap = res.Next.Snap
	}

	if path == "" {
		oldest := time.Time{} // a later pass: every message new to the cursor
		if firstRead {
			oldest = now.Add(-b.o.HeaderWindow)
		}
		if err := b.addHeaders(ctx, out, oldest); err != nil {
			return bridge.Page{}, err
		}
	}
	return bridge.Page{Messages: out, Next: cur.encode(), Done: done}, nil
}

// addHeaders asks for the extra header lines of each message dated oldest or later. A message
// whose headers cannot be read keeps what the list gave. Only losing Thunderbird itself is an
// error: then the page is not handed over, so the same messages are read again next time.
func (b *Bridge) addHeaders(ctx context.Context, msgs []bridge.Message, oldest time.Time) error {
	for i := range msgs {
		m := &msgs[i]
		if m.Date.Before(oldest) {
			continue
		}
		_, path, ok := parseFolderRef(m.FolderRef)
		if !ok {
			continue
		}
		var res wire.GetResult
		err := b.call(ctx, wire.OpGet, wire.GetArgs{Account: m.AccountRef, Path: path, ID: m.Ref, Headers: true}, &res)
		switch {
		case err == nil:
			applyHeaders(m, res.Headers)
		case ctx.Err() != nil:
			return ctx.Err()
		case errors.Is(err, bridge.ErrClientNotRunning), errors.Is(err, bridge.ErrPermission), errors.Is(err, context.DeadlineExceeded):
			return err
		}
	}
	return nil
}

func toMessage(account string, m wire.Message) bridge.Message {
	var date time.Time
	if m.Date > 0 {
		date = time.UnixMilli(m.Date).UTC()
	}
	return bridge.Message{
		AccountRef: account,
		FolderRef:  folderRef(account, m.Path),
		Ref:        m.ID, // the Message-ID is the only name that lasts in Thunderbird
		MessageID:  bridge.CleanMessageID(m.ID),
		Date:       date,
		Received:   date, // UNVERIFIED: the add-on API gives one date per message; sully uses it for both
		Subject:    m.Subject,
		From:       firstAddress(m.Author),
		To:         addresses(m.To),
		Cc:         addresses(m.Cc),
		Bcc:        addresses(m.Bcc),
		Size:       m.Size,
		Seen:       m.Read,
		Flagged:    m.Flagged,
		// Answered stays false and Labels empty: Thunderbird's add-on API reports neither.
	}
}

// parseAddresses reads "Name <a@example.com>" forms, one or several, and never fails: text that
// is not an address becomes a name without an email.
func parseAddresses(s string) []bridge.Address {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	if list, err := mail.ParseAddressList(s); err == nil {
		if len(list) == 0 {
			return nil // an empty group, such as "undisclosed-recipients:;"
		}
		out := make([]bridge.Address, 0, len(list))
		for _, a := range list {
			out = append(out, bridge.Address{Name: a.Name, Email: strings.ToLower(a.Address)})
		}
		return out
	}
	// Not strict RFC 5322, which real mail often is not: take what stands in angle brackets.
	if open, shut := strings.LastIndex(s, "<"), strings.LastIndex(s, ">"); open >= 0 && shut > open {
		email := strings.ToLower(strings.TrimSpace(s[open+1 : shut]))
		name := strings.Trim(strings.TrimSpace(s[:open]), `"`)
		if strings.Contains(email, "@") {
			return []bridge.Address{{Name: name, Email: email}}
		}
	}
	if strings.Contains(s, "@") && !strings.ContainsAny(s, " \t") {
		return []bridge.Address{{Email: strings.ToLower(s)}}
	}
	return []bridge.Address{{Name: s}}
}

func firstAddress(s string) bridge.Address {
	if list := parseAddresses(s); len(list) > 0 {
		return list[0]
	}
	return bridge.Address{}
}

func addresses(list []string) []bridge.Address {
	var out []bridge.Address
	for _, s := range list {
		out = append(out, parseAddresses(s)...)
	}
	return out
}

var bracketedID = regexp.MustCompile(`<([^<>\s]+)>`)

// messageIDs pulls the Message-IDs out of header values such as References.
func messageIDs(values []string) []string {
	var out []string
	for _, v := range values {
		hits := bracketedID.FindAllStringSubmatch(v, -1)
		if len(hits) == 0 {
			for _, word := range strings.Fields(v) {
				if strings.Contains(word, "@") {
					out = append(out, bridge.CleanMessageID(word))
				}
			}
			continue
		}
		for _, h := range hits {
			out = append(out, h[1])
		}
	}
	return out
}

func firstValue(headers map[string][]string, name string) string {
	if v := headers[name]; len(v) > 0 {
		return strings.TrimSpace(v[0])
	}
	return ""
}

// applyHeaders fills in what only the header lines say. Names are lowercase (the add-on sees to
// that).
func applyHeaders(m *bridge.Message, headers map[string][]string) {
	if len(headers) == 0 {
		return
	}
	m.ListID = firstValue(headers, "list-id")
	m.ListUnsubscribe = firstValue(headers, "list-unsubscribe")
	m.ListUnsubscribePost = strings.Contains(strings.ToLower(firstValue(headers, "list-unsubscribe-post")), "one-click")
	m.Precedence = firstValue(headers, "precedence")
	m.AutoSubmitted = firstValue(headers, "auto-submitted")
	if ids := messageIDs(headers["in-reply-to"]); len(ids) > 0 {
		m.InReplyTo = ids[0]
	}
	m.References = messageIDs(headers["references"])
	m.ReplyTo = addresses(headers["reply-to"])
	if sender := addresses(headers["sender"]); len(sender) > 0 {
		m.Sender = &sender[0]
	}
}
