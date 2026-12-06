package query

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/store/schema"
)

// AttachmentFilters narrow Attachments. Zero values mean "any".
type AttachmentFilters struct {
	// Name is a pattern ("lease*.pdf") or part of a file name ("lease").
	Name string `json:"name,omitempty"`
	// Type is a kind (pdf, image, document, spreadsheet, presentation, archive, calendar, audio, video,
	// other), a file extension ("docx") or a MIME type ("application/pdf").
	Type string `json:"type,omitempty"`
	// MinSize is in bytes.
	MinSize int64 `json:"min_size,omitempty"`
	// From is the sender: an address, a pattern ("*@acme.example") or part of a name.
	From  string    `json:"from,omitempty"`
	Since time.Time `json:"since,omitzero"`
	Until time.Time `json:"until,omitzero"`
	// Sort is "date" (newest first, the default) or "size" (largest first).
	Sort  string `json:"sort,omitempty"`
	Limit int    `json:"limit,omitempty"`
}

// AttachmentHit is one file on one message. sully knows the file's name, type and size, never its contents.
type AttachmentHit struct {
	Filename   string    `json:"filename"`
	MIMEType   string    `json:"mime_type"`
	Kind       string    `json:"kind"` // pdf | image | document | spreadsheet | presentation | archive | calendar | audio | video | other
	Size       int64     `json:"size"`
	MessageID  int64     `json:"message_id"`
	ThreadID   int64     `json:"thread_id"`
	Date       time.Time `json:"date"`
	From       Address   `json:"from"`
	Subject    string    `json:"subject"`
	Folder     string    `json:"folder"`
	ClientLink string    `json:"client_link"`
	WebLink    string    `json:"web_link"`
}

// Attachments finds files by name, type, size, sender and date, in mail received and mail sent. Inline
// images (logos in signatures) are left out.
func (e *Engine) Attachments(ctx context.Context, f AttachmentFilters) ([]AttachmentHit, error) {
	w := &where{}
	w.add(visible)
	w.add(`at.is_inline = 0`)
	if name := strings.TrimSpace(f.Name); name != "" {
		if strings.Contains(name, "*") {
			w.add(`at.filename LIKE ? ESCAPE '\'`, likeGlob(name))
		} else {
			w.add(`at.filename LIKE ? ESCAPE '\'`, likeContains(name))
		}
	}
	if f.MinSize > 0 {
		w.add(`at.size_bytes >= ?`, f.MinSize)
	}
	if strings.TrimSpace(f.From) != "" {
		cond, args := addressMatch("fa", f.From)
		w.add(cond, args...)
	}
	if !f.Since.IsZero() {
		w.add(`m.received_at >= ?`, f.Since.Unix())
	}
	if !f.Until.IsZero() {
		w.add(`m.received_at < ?`, f.Until.Unix())
	}
	var order string
	switch strings.ToLower(strings.TrimSpace(f.Sort)) {
	case "", "date":
		order = `m.received_at DESC, at.id`
	case "size":
		order = `at.size_bytes DESC, m.received_at DESC, at.id`
	default:
		return nil, fmt.Errorf("sort must be date or size, not %q", f.Sort)
	}
	// The type is checked here, not in SQL: a kind such as "spreadsheet" is a list of extensions and MIME
	// types (see fileKinds), and rows are read only until the limit is reached.
	matches := fileTypeMatcher(f.Type)
	limit := e.limit(f.Limit)
	out := []AttachmentHit{}
	rows, err := e.ro.QueryContext(ctx, schema.Lines(`
		SELECT at.filename, at.mime_type, at.size_bytes, m.id, coalesce(m.thread_id, 0), m.received_at,
		  coalesce(fa.display_name, ''), coalesce(fa.email, ''), m.subject, f.path, m.client_link, m.web_link
		FROM attachment at JOIN message m ON m.id = at.message_id
		JOIN account ac ON ac.id = m.account_id
		JOIN folder f ON f.id = m.folder_id
		LEFT JOIN address fa ON fa.id = m.from_address_id
		WHERE`, w.sql(), `ORDER BY`, order), w.args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() && len(out) < limit {
		var h AttachmentHit
		var received int64
		if err := rows.Scan(&h.Filename, &h.MIMEType, &h.Size, &h.MessageID, &h.ThreadID, &received,
			&h.From.Name, &h.From.Email, &h.Subject, &h.Folder, &h.ClientLink, &h.WebLink); err != nil {
			return nil, err
		}
		if !matches(h.Filename, h.MIMEType) {
			continue
		}
		h.Kind = fileKindOf(h.Filename, h.MIMEType)
		h.Date = fromUnix(received)
		out = append(out, h)
	}
	return out, rows.Err()
}
