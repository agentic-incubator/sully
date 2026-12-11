package query

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/agentic-incubator/sully/internal/view"
)

// The two view tools: list_views says which views there are, run_view shows one, or a one-off view
// from conditions. Both read; neither can save a view. Saving changes the settings file, which only the
// person does, with `sully config edit` (and, from 0.5.0, `sully view save`).

// errPatterns is what a condition that is neither text nor a list of text says.
var errPatterns = errors.New("a condition takes one pattern in quotes, like \"*@acme.example\", or a list of them in [ ]")

// textList is a condition that takes one pattern or several: "*@acme.example" or ["a", "b"].
type textList []string

func (l *textList) UnmarshalJSON(raw []byte) error {
	var one string
	if err := json.Unmarshal(raw, &one); err == nil {
		*l = textList{one}
		return nil
	}
	var many []string
	if err := json.Unmarshal(raw, &many); err != nil {
		return errPatterns
	}
	*l = many
	return nil
}

type listViewsArgs struct{}

// ViewListEntry is one view in list_views.
type ViewListEntry struct {
	Name    string `json:"name"`
	About   string `json:"about"`
	Curated bool   `json:"curated"` // shipped with sully; false = the person wrote it
}

// ViewList is what list_views returns.
type ViewList struct {
	Views []ViewListEntry `json:"views"`
}

type runViewArgs struct {
	Name           string   `json:"name"`
	When           string   `json:"when"`
	GroupBy        string   `json:"group_by"`
	Sort           string   `json:"sort"`
	Limit          int      `json:"limit"`
	From           textList `json:"from"`
	To             textList `json:"to"`
	Company        textList `json:"company"`
	Subject        textList `json:"subject"`
	ListID         textList `json:"list_id"`
	Label          textList `json:"label"`
	Account        textList `json:"account"`
	Folder         textList `json:"folder"`
	Direction      string   `json:"direction"`
	Kind           textList `json:"kind"`
	Unread         *bool    `json:"unread"`
	Flagged        *bool    `json:"flagged"`
	Answered       *bool    `json:"answered"`
	HasAttachment  *bool    `json:"has_attachment"`
	AttachmentKind textList `json:"attachment_kind"`
	AttachmentName textList `json:"attachment_name"`
	Open           string   `json:"open"`
	Sender         string   `json:"sender"`
}

const schemaListViews = `{
  "type": "object",
  "additionalProperties": false,
  "properties": {}
}`

const schemaPatterns = `{"type": ["string", "array"], "items": {"type": "string"}, "description": `

var schemaRunView = `{
  "type": "object",
  "additionalProperties": false,
  "properties": {
    "name": {"type": "string", "description": "A view's name, from list_views. Leave out to give conditions for a one-off view instead."},
    "when": ` + schemaWhen + `,
    "group_by": {"type": "string", "enum": ["year", "month", "week", "day", "sender", "company", "list", "none"], "description": "How to group the mail. Leave out to keep the view's own."},
    "sort": {"type": "string", "enum": ["newest", "oldest"], "description": "newest first (the default) or oldest first."},
    "limit": {"type": "integer", "minimum": 1, "description": "The most messages in each group."},
    "from": ` + schemaPatterns + `"The sender: an address, a pattern like *@acme.example, or @name for a list."},
    "to": ` + schemaPatterns + `"Any address it was sent to, copies included."},
    "company": ` + schemaPatterns + `"The sender's company domain: acme.example also covers news.acme.example."},
    "subject": ` + schemaPatterns + `"The subject line, as a pattern: *invoice*."},
    "list_id": ` + schemaPatterns + `"A mailing list's name."},
    "label": ` + schemaPatterns + `"A Gmail label or an Outlook category."},
    "account": ` + schemaPatterns + `"One of the person's accounts, by address, or gmail or outlook."},
    "folder": ` + schemaPatterns + `"A folder name, or inbox, sent or archive."},
    "direction": {"type": "string", "enum": ["received", "sent", "both"], "description": "received (the default), sent, or both."},
    "kind": ` + schemaPatterns + `"Kinds of mail: personal, bulk, receipt, security, travel, delivery, subscription, invitation, newsletter, promotion."},
    "unread": {"type": "boolean", "description": "true = only unread mail; false = only read mail."},
    "flagged": {"type": "boolean", "description": "true = only flagged mail."},
    "answered": {"type": "boolean", "description": "true = only mail the person answered."},
    "has_attachment": {"type": "boolean", "description": "true = only mail with a file attached."},
    "attachment_kind": ` + schemaPatterns + `"Kinds of attached file: pdf, image, document, spreadsheet, presentation, archive, calendar, audio, video."},
    "attachment_name": ` + schemaPatterns + `"An attached file's name, as a pattern: *statement*.pdf."},
    "open": {"type": "string", "enum": ["waiting", "needs-you"], "description": "waiting = the person wrote last and got no answer; needs-you = someone waits on the person."},
    "sender": {"type": "string", "enum": ["answered", "new", "unopened"], "description": "answered = senders the person has answered; new = first wrote in the last 30 days; unopened = mail the person rarely opens."}
  }
}`

func runListViews(_ context.Context, e *Engine, _ listViewsArgs) (any, error) {
	out := ViewList{Views: []ViewListEntry{}}
	for _, v := range e.opts.Views.All() {
		out.Views = append(out.Views, ViewListEntry{Name: v.Name, About: v.About, Curated: v.Curated})
	}
	return out, nil
}

func runRunView(ctx context.Context, e *Engine, a runViewArgs) (any, error) {
	c := view.Conditions{
		From: a.From, To: a.To, Company: a.Company, Subject: a.Subject, ListID: a.ListID, Label: a.Label,
		Account: a.Account, Folder: a.Folder, Direction: a.Direction, Kind: a.Kind, Unread: a.Unread,
		Flagged: a.Flagged, Answered: a.Answered, HasAttachment: a.HasAttachment, AttachmentKind: a.AttachmentKind,
		AttachmentName: a.AttachmentName, Open: a.Open, Sender: a.Sender,
	}
	var r view.Resolved
	var err error
	switch name := strings.TrimSpace(a.Name); {
	case name != "" && !c.Empty():
		return nil, errors.New("give a view's name or conditions for a one-off view, not both")
	case name != "":
		r, err = e.opts.Views.Resolve(name)
	case c.Empty():
		return nil, errors.New("give a view's name (list_views lists them), or conditions such as from and when for a one-off view")
	default:
		r, err = e.opts.Views.ResolveOneOff(checkedOneOff(c))
	}
	if err != nil {
		return nil, err
	}
	return e.RunView(ctx, r, ViewOptions{When: a.When, GroupBy: a.GroupBy, Sort: a.Sort, Limit: e.toolLimit(a.Limit)})
}

// checkedOneOff is a one-off view from a tool's conditions.
func checkedOneOff(c view.Conditions) view.View { return view.View{Conditions: c} }
