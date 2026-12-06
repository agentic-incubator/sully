package query

import (
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/store/schema"
)

// Filters narrow a search. Zero values mean "any".
type Filters struct {
	// Account is an account's email address, or "gmail" or "outlook".
	Account string `json:"account,omitempty"`
	// From is the sender: an address ("sam@acme.example"), a pattern ("*@acme.example"), or part of a
	// name or address ("sam").
	From string `json:"from,omitempty"`
	// To is a recipient (To, Cc or Bcc), written like From.
	To string `json:"to,omitempty"`
	// Folder is a folder path ("2026/12", "INBOX"), a pattern ("2026/*"), or a kind of folder: inbox,
	// sent, archive, trash, junk, drafts.
	Folder string `json:"folder,omitempty"`
	// Label is a Gmail label or Outlook category.
	Label string `json:"label,omitempty"`
	// Since and Until bound when the mail arrived: at or after Since, before Until.
	Since time.Time `json:"since,omitzero"`
	Until time.Time `json:"until,omitzero"`

	HasAttachment *bool `json:"has_attachment,omitempty"`
	Unread        *bool `json:"unread,omitempty"`
	Flagged       *bool `json:"flagged,omitempty"`
	// ListOnly keeps only list and automated mail (newsletters, notifications); NotList leaves it out.
	ListOnly *bool `json:"list_only,omitempty"`
	NotList  *bool `json:"not_list,omitempty"`
}

func (f Filters) empty() bool {
	return f.Account == "" && f.From == "" && f.To == "" && f.Folder == "" && f.Label == "" &&
		f.Since.IsZero() && f.Until.IsZero() && f.HasAttachment == nil && f.Unread == nil && f.Flagged == nil &&
		(f.ListOnly == nil || !*f.ListOnly) && (f.NotList == nil || !*f.NotList)
}

// where turns the filters into conditions over messageFrom. Mail of accounts that are turned off, and
// mail that was put aside because it left its folder, is always left out.
func (f Filters) where() *where {
	w := &where{}
	w.add(visible)
	if v := strings.TrimSpace(f.Account); v != "" {
		w.add(`(ac.email = ? OR ac.provider = ?)`, strings.ToLower(v), strings.ToLower(v))
	}
	if strings.TrimSpace(f.From) != "" {
		cond, args := addressMatch("fa", f.From)
		w.add(cond, args...)
	}
	if strings.TrimSpace(f.To) != "" {
		cond, args := addressMatch("ra", f.To)
		w.add(schema.Lines(`EXISTS (SELECT 1 FROM message_recipient r JOIN address ra ON ra.id = r.address_id`,
			`WHERE r.message_id = m.id AND r.role IN ('to', 'cc', 'bcc') AND`, cond, `)`), args...)
	}
	if v := strings.TrimSpace(f.Folder); v != "" {
		if strings.Contains(v, "*") {
			w.add(`f.path LIKE ? ESCAPE '\'`, likeGlob(v))
		} else {
			w.add(`(f.path = ? COLLATE NOCASE OR f.role = ?)`, v, strings.ToLower(v))
		}
	}
	if v := strings.TrimSpace(f.Label); v != "" {
		w.add(`EXISTS (SELECT 1 FROM message_label ml JOIN label l ON l.id = ml.label_id
		  WHERE ml.message_id = m.id AND l.name = ? COLLATE NOCASE)`, v)
	}
	if !f.Since.IsZero() {
		w.add(`m.received_at >= ?`, f.Since.Unix())
	}
	if !f.Until.IsZero() {
		w.add(`m.received_at < ?`, f.Until.Unix())
	}
	if f.HasAttachment != nil {
		if *f.HasAttachment {
			w.add(realAttachment)
		} else {
			w.add(`NOT ` + realAttachment)
		}
	}
	if f.Unread != nil {
		w.add(`m.seen = ?`, schema.BoolInt(!*f.Unread))
	}
	if f.Flagged != nil {
		w.add(`m.flagged = ?`, schema.BoolInt(*f.Flagged))
	}
	if f.ListOnly != nil && *f.ListOnly {
		w.add(bulkExpr)
	}
	if f.NotList != nil && *f.NotList {
		w.add(`NOT ` + bulkExpr)
	}
	return w
}
