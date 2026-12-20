package query

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/period"
	"github.com/agentic-incubator/sully/internal/store/schema"
	"github.com/agentic-incubator/sully/internal/view"
)

// ViewOptions change how a view is shown, just this once. Empty fields keep the view's own setting.
type ViewOptions struct {
	// Span, when set, is exactly the time the view covers, from Since (included) up to Until (not
	// included), in place of the view's own when and of When. The brief uses it for its own span.
	Span    Range
	When    string
	GroupBy string
	Sort    string
	Limit   int // the most messages in each group
}

// ViewResult is a view's mail, grouped. It is what `sully view --json` prints and what the run_view
// tool returns.
type ViewResult struct {
	View    string         `json:"view"`
	About   string         `json:"about,omitempty"`
	Period  *period.Period `json:"period,omitempty"` // nil = all time
	GroupBy string         `json:"group_by"`
	Sort    string         `json:"sort"`
	Count   int            `json:"count"` // every message that fits, shown or not
	Groups  []ViewGroup    `json:"groups"`
}

// ViewGroup is one group of a view's mail: a year, month, week or day, a sender, a company or a list.
type ViewGroup struct {
	Key      string           `json:"key"`   // sorts in order: "2026-12-07", an address, a domain
	Label    string           `json:"label"` // for people: "week of 7 December 2026"
	Count    int              `json:"count"`
	Messages []MessageSummary `json:"messages"`
	More     int              `json:"more,omitempty"` // messages in the group that the limit left out
}

// viewRow is one message's facts, as a view reads them.
type viewRow struct {
	id, addressID int64
	at            int64
	headerBulk    bool
	fromList      bool // the mail names a list or offers a way to unsubscribe
	fromName      string
	facts         view.Facts
}

// hiddenRoles are folders no view looks in: thrown away, junk, or never sent.
const hiddenRoles = `f.role NOT IN ('trash', 'junk', 'drafts')`

// RunView shows a view's mail. It reads only the facts the index holds and asks no model: every view
// is one lookup over arrival time, then fixed rules in Go (package view, and the kinds of mail this
// package recognises). Trash, junk and drafts are never in a view.
func (e *Engine) RunView(ctx context.Context, r view.Resolved, o ViewOptions) (ViewResult, error) {
	when, groupBy, sortBy, limit := r.When, r.GroupBy, r.Sort, r.Limit
	if o.When != "" {
		when = o.When
	}
	if o.GroupBy != "" {
		groupBy = o.GroupBy
	}
	if o.Sort != "" {
		sortBy = o.Sort
	}
	if o.Limit > 0 {
		limit = o.Limit
	}
	if groupBy == "" {
		groupBy = view.GroupNone
	}
	if sortBy == "" {
		sortBy = "newest"
	}
	if limit <= 0 {
		limit = view.DefaultLimit
	}
	limit = min(limit, maxLimit)
	if err := checkChoice("group_by", groupBy, view.GroupBys); err != nil {
		return ViewResult{}, err
	}
	if err := checkChoice("sort", sortBy, view.Sorts); err != nil {
		return ViewResult{}, err
	}
	out := ViewResult{View: r.Name, About: r.About, GroupBy: groupBy, Sort: sortBy, Groups: []ViewGroup{}}
	var span Range
	if !o.Span.Since.IsZero() && !o.Span.Until.IsZero() {
		if !o.Span.Until.After(o.Span.Since) {
			return ViewResult{}, errors.New("a view's span needs a start and a later end")
		}
		span = o.Span
		out.Period = &period.Period{Start: span.Since, End: span.Until, Label: "the brief's span"}
	} else if when != "" {
		p, err := period.Parse(when, e.now(), e.opts.Calendar)
		if err != nil {
			return ViewResult{}, err
		}
		out.Period = &p
		span = Range{Since: p.Start, Until: p.End}
	}

	rows, err := e.viewRows(ctx, span, r.Match.Needs())
	if err != nil {
		return ViewResult{}, err
	}
	var matched []*viewRow
	for i := range rows {
		if r.Match.Match(rows[i].facts) {
			matched = append(matched, &rows[i])
		}
	}
	out.Count = len(matched)
	sort.Slice(matched, func(i, j int) bool {
		a, b := matched[i], matched[j]
		if a.at != b.at {
			return (a.at > b.at) == (sortBy == "newest")
		}
		return (a.id > b.id) == (sortBy == "newest")
	})

	loc := e.now().Location()
	byKey := map[string]*ViewGroup{}
	var keys []string
	shown := map[string][]int64{}
	for _, m := range matched {
		key, label, err := e.groupOf(m, groupBy, loc)
		if err != nil {
			return ViewResult{}, err
		}
		g := byKey[key]
		if g == nil {
			g = &ViewGroup{Key: key, Label: label}
			byKey[key] = g
			keys = append(keys, key)
		}
		g.Count++
		if len(shown[key]) < limit {
			shown[key] = append(shown[key], m.id)
		} else {
			g.More++
		}
	}
	switch groupBy {
	case period.ByYear, period.ByMonth, period.ByWeek, period.ByDay, view.GroupNone:
		// Groups appear in the order their newest (or oldest) message came, which is already time order.
	default:
		sort.SliceStable(keys, func(i, j int) bool {
			a, b := byKey[keys[i]], byKey[keys[j]]
			if a.Count != b.Count {
				return a.Count > b.Count
			}
			return a.Label < b.Label
		})
	}
	for _, key := range keys {
		g := byKey[key]
		if g.Messages, err = e.summaries(ctx, shown[key]); err != nil {
			return ViewResult{}, err
		}
		out.Groups = append(out.Groups, *g)
	}
	return out, nil
}

func checkChoice(name, value string, choices []string) error {
	for _, c := range choices {
		if value == c {
			return nil
		}
	}
	return &choiceError{name, value, choices}
}

type choiceError struct {
	name, value string
	choices     []string
}

func (c *choiceError) Error() string {
	return c.name + " must be one of " + strings.Join(c.choices, ", ") + ", not \"" + c.value + "\""
}

// groupOf names the group a message falls in.
func (e *Engine) groupOf(m *viewRow, groupBy string, loc *time.Location) (key, label string, err error) {
	switch groupBy {
	case view.GroupNone:
		return "", "all", nil
	case view.GroupSender:
		if m.fromName != "" {
			return m.facts.From, m.fromName + " (" + m.facts.From + ")", nil
		}
		return m.facts.From, m.facts.From, nil
	case view.GroupCompany:
		company := CompanyDomain(m.facts.FromDomain)
		if company == "" {
			company = strings.ToLower(m.facts.FromDomain)
		}
		return company, company, nil
	case view.GroupList:
		forms := listForms(m.facts.ListID)
		if forms == "" {
			return "", "not from a mailing list", nil
		}
		return forms, forms, nil
	}
	return period.Group(time.Unix(m.at, 0).In(loc), groupBy, e.opts.Calendar)
}

// listForms is a List-ID header's own id: "Fabrikam News <news.fabrikam.example>" gives
// "news.fabrikam.example".
func listForms(header string) string {
	header = strings.TrimSpace(header)
	if open := strings.LastIndex(header, "<"); open >= 0 {
		if end := strings.Index(header[open:], ">"); end > 0 {
			return header[open+1 : open+end]
		}
	}
	return header
}

// viewRows loads the facts of every message in the span (all of time when it is zero) that a view can
// show, with the costlier facts only when needs asks for them. Each kind of fact is one query over the
// span, never one query per message.
func (e *Engine) viewRows(ctx context.Context, span Range, needs view.Needs) ([]viewRow, error) {
	w := &where{}
	w.add(visible)
	w.add(hiddenRoles)
	if !span.Since.IsZero() {
		w.add(`m.received_at >= ?`, span.Since.Unix())
	}
	if !span.Until.IsZero() {
		w.add(`m.received_at < ?`, span.Until.Unix())
	}
	var rows []viewRow
	index := map[int64]int{}
	err := e.each(ctx, schema.Lines(`
		SELECT m.id, m.received_at, coalesce(m.from_address_id, 0), ac.email, ac.provider, f.path, f.role,
		  coalesce(fa.email, ''), coalesce(fa.display_name, ''), coalesce(fa.domain, ''), coalesce(fa.is_me, 0),
		  m.subject, m.list_id, m.list_id <> '' OR m.list_unsubscribe <> '', m.seen, m.flagged, m.answered,`, bulkExpr,
		messageFrom, `WHERE`, w.sql()), w.bind(),
		func(scan func(...any) error) error {
			var r viewRow
			var me, seen bool
			f := &r.facts
			if err := scan(&r.id, &r.at, &r.addressID, &f.Account, &f.Provider, &f.FolderPath, &f.FolderRole,
				&f.From, &r.fromName, &f.FromDomain, &me, &f.Subject, &f.ListID, &r.fromList, &seen, &f.Flagged, &f.Answered, &r.headerBulk); err != nil {
				return err
			}
			f.Unread = !seen
			f.Sent = me || f.FolderRole == "sent"
			index[r.id] = len(rows)
			rows = append(rows, r)
			return nil
		})
	if err != nil || len(rows) == 0 {
		return rows, err
	}
	at := func(id int64) *view.Facts {
		if i, ok := index[id]; ok {
			return &rows[i].facts
		}
		return nil
	}
	inSpan := func(table, alias, cond string) string {
		s := schema.Lines(`SELECT`, alias+`.message_id,`, cond, `FROM`, table, alias, `JOIN message m ON m.id = `+alias+`.message_id`)
		return s
	}
	spanWhere := func() (string, []any) {
		sw := &where{}
		sw.add(`1 = 1`)
		if !span.Since.IsZero() {
			sw.add(`m.received_at >= ?`, span.Since.Unix())
		}
		if !span.Until.IsZero() {
			sw.add(`m.received_at < ?`, span.Until.Unix())
		}
		return sw.sql(), sw.bind()
	}
	if needs.To {
		cond, args := spanWhere()
		err := e.each(ctx, schema.Lines(inSpan("message_recipient", "r", "a.email"),
			`JOIN address a ON a.id = r.address_id WHERE r.role IN ('to', 'cc', 'bcc') AND`, cond), args,
			func(scan func(...any) error) error {
				var id int64
				var email string
				if err := scan(&id, &email); err != nil {
					return err
				}
				if f := at(id); f != nil {
					f.To = append(f.To, email)
				}
				return nil
			})
		if err != nil {
			return nil, err
		}
	}
	if needs.Labels {
		cond, args := spanWhere()
		err := e.each(ctx, schema.Lines(inSpan("message_label", "ml", "l.name"),
			`JOIN label l ON l.id = ml.label_id WHERE`, cond), args,
			func(scan func(...any) error) error {
				var id int64
				var name string
				if err := scan(&id, &name); err != nil {
					return err
				}
				if f := at(id); f != nil {
					f.Labels = append(f.Labels, name)
				}
				return nil
			})
		if err != nil {
			return nil, err
		}
	}
	if needs.Files {
		cond, args := spanWhere()
		err := e.each(ctx, schema.Lines(`SELECT at.message_id, at.filename, at.mime_type FROM attachment at`,
			`JOIN message m ON m.id = at.message_id WHERE at.is_inline = 0 AND`, cond), args,
			func(scan func(...any) error) error {
				var id int64
				var name, mime string
				if err := scan(&id, &name, &mime); err != nil {
					return err
				}
				if f := at(id); f != nil {
					f.Files = append(f.Files, view.File{Name: name, Kind: fileKindOf(name, mime)})
				}
				return nil
			})
		if err != nil {
			return nil, err
		}
	}
	var senders map[int64]senderFacts
	if needs.Sender {
		if senders, err = e.senderFacts(ctx); err != nil {
			return nil, err
		}
		for i := range rows {
			rows[i].facts.Sender = senders[rows[i].addressID].is
		}
	}
	if needs.Open {
		if err := e.markOpen(ctx, at); err != nil {
			return nil, err
		}
	}
	if needs.Kinds {
		for i := range rows {
			r := &rows[i]
			r.facts.Kinds = kindsOf(r, senders[r.addressID])
		}
	}
	return rows, nil
}

// senderFacts is what sully knows about one sender, from the per-sender counts rebuilt each night.
type senderFacts struct {
	is           []string // answered, new, unopened
	subscription bool
	count        int // mails from the sender in the index
}

// unopenedShare is the most of a sender's mail a person may open for the sender to count as rarely
// opened, once they have sent at least unopenedAfter messages.
const (
	unopenedShare = 0.2
	unopenedAfter = 3
	newSenderDays = 30
)

func (e *Engine) senderFacts(ctx context.Context) (map[int64]senderFacts, error) {
	newSince := e.now().AddDate(0, 0, -newSenderDays).Unix()
	out := map[int64]senderFacts{}
	err := e.each(ctx, `SELECT s.address_id, a.email, s.first_seen, s.count, s.seen_count, s.bulk, s.you_replied
		FROM sender_stats s JOIN address a ON a.id = s.address_id`, nil,
		func(scan func(...any) error) error {
			var id, first int64
			var email string
			var count, seen int
			var bulk, replied bool
			if err := scan(&id, &email, &first, &count, &seen, &bulk, &replied); err != nil {
				return err
			}
			f := senderFacts{count: count}
			if replied {
				f.is = append(f.is, "answered")
			}
			if first >= newSince {
				f.is = append(f.is, "new")
			}
			if count >= unopenedAfter && float64(seen) <= unopenedShare*float64(count) {
				f.is = append(f.is, "unopened")
			}
			// A sender that keeps writing: two mails or more, from a list or a machine. It is the test the
			// subscriptions list starts from.
			f.subscription = count >= 2 && IsBulk(bulk, email)
			out[id] = f
			return nil
		})
	return out, err
}

// markOpen marks the latest mail of each open conversation: one the person must answer (needs-you), or
// one where the person wrote last and nobody answered (waiting). Both look back the engine's
// LoopHorizon, as the brief does.
func (e *Engine) markOpen(ctx context.Context, at func(int64) *view.Facts) error {
	needs, err := e.NeedsYou(ctx, LoopOptions{})
	if err != nil {
		return err
	}
	for _, l := range needs {
		if f := at(l.Message.ID); f != nil {
			f.Open = "needs-you"
		}
	}
	waiting, err := e.WaitingOn(ctx, 0)
	if err != nil {
		return err
	}
	for _, l := range waiting {
		if f := at(l.Message.ID); f != nil {
			f.Open = "waiting"
		}
	}
	return nil
}

// kindsOf names the kinds of mail one message is, with the same rules the brief and the senders page
// use. The signals that read a subject (receipt, security, travel, delivery) are only asked of mail
// someone else sent.
func kindsOf(r *viewRow, sender senderFacts) []string {
	f := &r.facts
	var kinds []string
	bulk := IsBulk(r.headerBulk, f.From)
	if bulk {
		kinds = append(kinds, view.KindBulk)
	} else if !f.Sent {
		kinds = append(kinds, view.KindPersonal)
	}
	if !f.Sent {
		for _, k := range []struct {
			name string
			s    signal
		}{{view.KindReceipt, receiptSignal}, {view.KindSecurity, securitySignal}, {view.KindTravel, travelSignal}, {view.KindDelivery, deliverySignal}} {
			if k.s.match(f.Subject, f.From) {
				kinds = append(kinds, k.name)
			}
		}
	}
	if sender.subscription {
		kinds = append(kinds, view.KindSubscription)
	}
	if !f.Sent && IsPromotion(bulk, f.Subject, f.From) {
		kinds = append(kinds, view.KindPromotion)
	} else if !f.Sent && IsNewsletter(bulk, r.fromList, sender.count, f.Subject, f.From) {
		kinds = append(kinds, view.KindNewsletter)
	}
	for _, file := range f.Files {
		if file.Kind == "calendar" {
			kinds = append(kinds, view.KindInvitation)
			break
		}
	}
	return kinds
}
