package query

import (
	"context"
	"time"

	"github.com/agentic-incubator/sully/internal/store/schema"
)

// Address is a name and an email address.
type Address struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// AttachmentInfo describes a file on a message. The file's contents are never in the index.
type AttachmentInfo struct {
	Filename string `json:"filename"`
	MIMEType string `json:"mime_type"`
	Size     int64  `json:"size"`
}

// MessageSummary is what sully knows about one message without opening it: who, when, what about,
// where it is filed and how to open it. Search, threads, open loops and the brief's window all return it.
type MessageSummary struct {
	ID          int64            `json:"id"`
	ThreadID    int64            `json:"thread_id"`
	Account     string           `json:"account"`  // the account's email address
	Provider    string           `json:"provider"` // gmail | outlook | other
	Date        time.Time        `json:"date"`     // when the mail client received it (UTC)
	From        Address          `json:"from"`
	To          []Address        `json:"to"`
	Cc          []Address        `json:"cc,omitempty"`
	Subject     string           `json:"subject"`
	Folder      string           `json:"folder"`
	Labels      []string         `json:"labels"`
	Attachments []AttachmentInfo `json:"attachments"` // inline images are left out
	Seen        bool             `json:"seen"`
	Flagged     bool             `json:"flagged"`
	Bulk        bool             `json:"bulk"`        // list mail or automated mail
	ClientLink  string           `json:"client_link"` // opens the message in the mail client
	WebLink     string           `json:"web_link"`    // opens it in the browser
	Score       float64          `json:"score,omitempty"`
}

var summaryColumns = `m.id, coalesce(m.thread_id, 0), ac.email, ac.provider, m.received_at,
  coalesce(fa.display_name, ''), coalesce(fa.email, ''), m.subject, f.path, m.seen, m.flagged, ` + bulkExpr + `,
  m.client_link, m.web_link`

// chunk is how many ids go into one IN (...) list.
const chunk = 500

// summaries loads the messages with these ids, in the order given. Ids that are not in the index, or
// whose account is turned off, are left out. It never returns nil.
func (e *Engine) summaries(ctx context.Context, ids []int64) ([]MessageSummary, error) {
	byID := make(map[int64]*MessageSummary, len(ids))
	for start := 0; start < len(ids); start += chunk {
		part := ids[start:min(start+chunk, len(ids))]
		if err := e.loadSummaries(ctx, part, byID); err != nil {
			return nil, err
		}
	}
	out := make([]MessageSummary, 0, len(ids))
	for _, id := range ids {
		if s, ok := byID[id]; ok {
			out = append(out, *s)
			delete(byID, id) // an id listed twice is returned once
		}
	}
	return out, nil
}

func (e *Engine) loadSummaries(ctx context.Context, ids []int64, byID map[int64]*MessageSummary) error {
	in := schema.Marks(len(ids))
	args := anyIDs(ids)
	err := e.each(ctx, schema.Lines(`SELECT`, summaryColumns, messageFrom, `WHERE ac.enabled = 1 AND m.id IN (`, in, `)`), args,
		func(scan func(...any) error) error {
			s := &MessageSummary{To: []Address{}, Labels: []string{}, Attachments: []AttachmentInfo{}}
			var received int64
			if err := scan(&s.ID, &s.ThreadID, &s.Account, &s.Provider, &received, &s.From.Name, &s.From.Email,
				&s.Subject, &s.Folder, &s.Seen, &s.Flagged, &s.Bulk, &s.ClientLink, &s.WebLink); err != nil {
				return err
			}
			s.Date = fromUnix(received)
			byID[s.ID] = s
			return nil
		})
	if err != nil {
		return err
	}
	err = e.each(ctx, schema.Lines(`
		SELECT r.message_id, r.role, a.display_name, a.email
		FROM message_recipient r JOIN address a ON a.id = r.address_id
		WHERE r.role IN ('to', 'cc') AND r.message_id IN (`, in, `)
		ORDER BY r.message_id, a.email`), args,
		func(scan func(...any) error) error {
			var id int64
			var role string
			var a Address
			if err := scan(&id, &role, &a.Name, &a.Email); err != nil {
				return err
			}
			if s, ok := byID[id]; ok {
				if role == "to" {
					s.To = append(s.To, a)
				} else {
					s.Cc = append(s.Cc, a)
				}
			}
			return nil
		})
	if err != nil {
		return err
	}
	err = e.each(ctx, schema.Lines(`
		SELECT ml.message_id, l.name
		FROM message_label ml JOIN label l ON l.id = ml.label_id
		WHERE ml.message_id IN (`, in, `)
		ORDER BY ml.message_id, l.name`), args,
		func(scan func(...any) error) error {
			var id int64
			var name string
			if err := scan(&id, &name); err != nil {
				return err
			}
			if s, ok := byID[id]; ok {
				s.Labels = append(s.Labels, name)
			}
			return nil
		})
	if err != nil {
		return err
	}
	return e.each(ctx, schema.Lines(`
		SELECT message_id, filename, mime_type, size_bytes
		FROM attachment
		WHERE is_inline = 0 AND message_id IN (`, in, `)
		ORDER BY message_id, id`), args,
		func(scan func(...any) error) error {
			var id int64
			var a AttachmentInfo
			if err := scan(&id, &a.Filename, &a.MIMEType, &a.Size); err != nil {
				return err
			}
			if s, ok := byID[id]; ok {
				s.Attachments = append(s.Attachments, a)
			}
			return nil
		})
}
