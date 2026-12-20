package brief

import (
	"bytes"
	"context"
	_ "embed" // the sample mailbox is part of the program
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/query"
	"github.com/agentic-incubator/sully/internal/store"
	"github.com/agentic-incubator/sully/internal/textcut"
)

// A preview is written from a made-up mailbox that ships inside the program, so that a person can see
// what their recipe and their engine make of a busy day before sully has read any mail of theirs, and
// so that trying a recipe never touches real mail. Every person, company, address, subject, amount and
// link in fixtures/mailbox.json is invented.

//go:embed fixtures/mailbox.json
var sampleJSON []byte

// sampleSpan is how much time the sample mailbox fills: a preview covers the day before it is written.
const sampleSpan = 24 * time.Hour

// previewNotice is the line a preview carries under its title.
const previewNotice = "*This is a preview. It was written from made-up sample mail, not from yours, to show what your brief will look like.*"

type sampleFile struct {
	About    string `json:"about"`
	Accounts []struct {
		Account  string `json:"account"`
		Provider string `json:"provider"`
	} `json:"accounts"`
	Messages  []sampleMessage `json:"messages"`
	NeedsYou  []sampleLoop    `json:"needs_you"`
	WaitingOn []sampleLoop    `json:"waiting_on"`
	Threads   []struct {
		Subject string `json:"subject"`
		New     int    `json:"new"`
		Count   int    `json:"count"`
		Latest  int64  `json:"latest"`
	} `json:"threads"`
	Renewals []struct {
		Name          string `json:"name"`
		Email         string `json:"email"`
		Cadence       string `json:"cadence"`
		DueInDays     int    `json:"due_in_days"`
		Unsubscribe   string `json:"unsubscribe"`
		LatestSubject string `json:"latest_subject"`
	} `json:"renewals"`
	RepliedTo []string `json:"replied_to"`
	Purchases []struct {
		Message     int64  `json:"message"`
		Kind        string `json:"kind"`
		Merchant    string `json:"merchant"`
		AmountMinor int64  `json:"amount_minor"`
		Currency    string `json:"currency"`
		Order       string `json:"order"`
		Description string `json:"description"`
	} `json:"purchases"`
}

type sampleMessage struct {
	ID         int64                  `json:"id"`
	MinutesAgo int                    `json:"minutes_ago"`
	Account    string                 `json:"account"`
	Kind       string                 `json:"kind"` // personal | bulk | sent
	Tags       []string               `json:"tags"` // receipt | travel | delivery | security
	Thread     int64                  `json:"thread"`
	From       query.Address          `json:"from"`
	To         []query.Address        `json:"to"`
	Cc         []query.Address        `json:"cc"`
	Subject    string                 `json:"subject"`
	Files      []query.AttachmentInfo `json:"files"`
	Seen       bool                   `json:"seen"`
	NewSender  bool                   `json:"new_sender"`
	Body       string                 `json:"body"`
	Links      []string               `json:"links"`
	// Unsubscribe is the made-up List-Unsubscribe link of a list's mail.
	Unsubscribe string `json:"unsubscribe"`
}

type sampleLoop struct {
	Message int64 `json:"message"`
	VIP     bool  `json:"vip"`
	Count   int   `json:"count"`
}

// sampleMail is the made-up mailbox, seen from one moment: it answers as the index and as the mail
// program would. Nothing in it comes from, or goes to, a real mailbox.
type sampleMail struct {
	now      time.Time
	inbox    config.Inbox // which made-up accounts keep bulk mail out of the Inbox
	file     sampleFile
	byID     map[int64]sampleMessage
	provider map[string]string
}

// newSample reads the mailbox that ships with the program. now is the moment the mail is seen from:
// each message is so many minutes older than that. inbox names the sample's accounts that keep bulk
// mail out of the Inbox: there, bulk mail skipped the Inbox; everything else is in it.
func newSample(now time.Time, inbox config.Inbox) (*sampleMail, error) {
	s := &sampleMail{now: now, inbox: inbox, byID: map[int64]sampleMessage{}, provider: map[string]string{}}
	dec := json.NewDecoder(bytes.NewReader(sampleJSON))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s.file); err != nil {
		return nil, fmt.Errorf("the sample mailbox that ships with sully could not be read: %w", err)
	}
	for _, a := range s.file.Accounts {
		s.provider[a.Account] = a.Provider
	}
	for _, m := range s.file.Messages {
		if _, twice := s.byID[m.ID]; twice || m.ID <= 0 {
			return nil, fmt.Errorf("the sample mailbox that ships with sully uses message number %d twice, or not at all", m.ID)
		}
		if _, known := s.provider[m.Account]; !known {
			return nil, fmt.Errorf("the sample mailbox that ships with sully has message %d in an account it does not list", m.ID)
		}
		s.byID[m.ID] = m
	}
	return s, nil
}

func (s *sampleMail) date(m sampleMessage) time.Time {
	return s.now.Add(-time.Duration(m.MinutesAgo) * time.Minute).UTC()
}

func (s *sampleMail) summary(m sampleMessage) query.MessageSummary {
	sum := query.MessageSummary{
		ID: m.ID, ThreadID: m.Thread, Account: m.Account, Provider: s.provider[m.Account], Date: s.date(m),
		From: m.From, To: m.To, Cc: m.Cc, Subject: m.Subject, Folder: "INBOX", Attachments: m.Files,
		Seen: m.Seen, Bulk: m.Kind == "bulk",
		// A sample message cannot be opened: its link leads to a page that says it is an example.
		WebLink: "https://example.com/sample-mail/" + strconv.FormatInt(m.ID, 10),
	}
	if sum.ThreadID == 0 {
		sum.ThreadID = m.ID
	}
	if m.Kind == "sent" {
		sum.Folder = "Sent"
	} else if len(sum.To) == 0 {
		sum.To = []query.Address{{Email: m.Account}}
	}
	return sum
}

func (s *sampleMail) lookup(id int64) (query.MessageSummary, bool) {
	m, ok := s.byID[id]
	if !ok {
		return query.MessageSummary{}, false
	}
	return s.summary(m), true
}

// inSpan lists the received mail from start up to end, newest first.
func (s *sampleMail) inSpan(start, end time.Time) []sampleMessage {
	var out []sampleMessage
	for _, m := range s.file.Messages {
		if when := s.date(m); m.Kind != "sent" && !when.Before(start) && when.Before(end) {
			out = append(out, m)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].MinutesAgo < out[j].MinutesAgo })
	return out
}

// ListSenders answers as query.Engine.ListSenders does, from the sample.
func (s *sampleMail) ListSenders(_ context.Context, start, end time.Time) ([]query.ListSender, error) {
	byEmail := map[string]*query.ListSender{}
	var order []string
	for _, m := range s.inSpan(start, end) {
		if m.Kind != "bulk" && m.Unsubscribe == "" {
			continue
		}
		key := strings.ToLower(m.From.Email)
		ls := byEmail[key]
		if ls == nil {
			ls = &query.ListSender{Name: m.From.Name, Email: m.From.Email, LatestID: m.ID, LatestSubject: m.Subject}
			byEmail[key] = ls
			order = append(order, key)
		}
		ls.Count++
		if ls.UnsubscribeLink == "" {
			ls.UnsubscribeLink = m.Unsubscribe
		}
	}
	out := make([]query.ListSender, 0, len(order))
	for _, key := range order {
		out = append(out, *byEmail[key])
	}
	query.SortAToZ(out)
	return out, nil
}

// MessagesFrom answers as query.Engine.MessagesFrom does, from the sample.
func (s *sampleMail) MessagesFrom(_ context.Context, start, end time.Time, domains []string) ([]query.MessageSummary, error) {
	var out []query.MessageSummary
	for _, m := range s.inSpan(start, end) {
		at := strings.LastIndex(m.From.Email, "@")
		for _, d := range domains {
			if domain := strings.ToLower(m.From.Email[at+1:]); at >= 0 && (domain == d || strings.HasSuffix(domain, "."+d)) {
				out = append(out, s.summary(m))
				break
			}
		}
	}
	return out, nil
}

// Message answers as query.Engine.Message does, from the sample.
func (s *sampleMail) Message(_ context.Context, id int64) (query.MessageSummary, error) {
	if sum, ok := s.lookup(id); ok {
		return sum, nil
	}
	return query.MessageSummary{}, query.ErrNotFound
}

func tagged(m sampleMessage, tag string) bool {
	for _, t := range m.Tags {
		if t == tag {
			return true
		}
	}
	return false
}

// Window gives the counts and lists for the span asked for, newest mail first.
func (s *sampleMail) Window(_ context.Context, start, end time.Time) (query.WindowData, error) {
	d := query.WindowData{Start: start, End: end}
	messages := append([]sampleMessage(nil), s.file.Messages...)
	sort.SliceStable(messages, func(i, j int) bool { return messages[i].MinutesAgo < messages[j].MinutesAgo })

	accounts := map[string]*query.AccountCount{}
	for _, a := range s.file.Accounts {
		d.Accounts = append(d.Accounts, query.AccountCount{Account: a.Account, Provider: a.Provider})
	}
	for i := range d.Accounts {
		accounts[d.Accounts[i].Account] = &d.Accounts[i]
	}
	add := func(list *query.MessageList, sum query.MessageSummary) {
		list.Count++
		list.Messages = append(list.Messages, sum)
	}
	newSenders := map[string]int{} // address -> its place in d.NewSenders
	kinds := map[string]*query.KindCount{}
	for _, m := range messages {
		when := s.date(m)
		if when.Before(start) || !when.Before(end) {
			continue
		}
		sum, acct := s.summary(m), accounts[m.Account]
		d.Total++
		if m.Kind == "sent" {
			acct.Sent++
			add(&d.Sent, sum)
			continue
		}
		acct.Received++
		if m.Kind == "bulk" && s.inbox.HidesBulk(m.Account) {
			acct.SkippedInbox++
		} else {
			acct.InInbox++
		}
		if !m.Seen {
			acct.Unread++
		}
		if m.Kind == "bulk" {
			acct.Bulk++
			add(&d.Bulk, sum)
		} else {
			add(&d.Personal, sum)
		}
		for tag, list := range map[string]*query.MessageList{"security": &d.Security, "receipt": &d.Receipts, "travel": &d.Travel, "delivery": &d.Deliveries} {
			if tagged(m, tag) {
				add(list, sum)
			}
		}
		if m.NewSender {
			at, seen := newSenders[m.From.Email]
			if !seen {
				at = len(d.NewSenders)
				newSenders[m.From.Email] = at
				d.NewSenders = append(d.NewSenders, query.NewSender{
					Name: m.From.Name, Email: m.From.Email, Domain: bridge.DomainOf(m.From.Email), Bulk: m.Kind == "bulk", LatestMessageID: m.ID,
				})
			}
			d.NewSenders[at].Count++
			d.NewSenders[at].FirstSeen = when // the list runs from new to old: the last one seen is the first that came
		}
		for _, f := range m.Files {
			kind := fileKind(f.Filename)
			if kinds[kind] == nil {
				kinds[kind] = &query.KindCount{Kind: kind}
			}
			kinds[kind].Count++
			kinds[kind].Size += f.Size
		}
	}
	d.NewSendersCount = len(d.NewSenders)
	for _, k := range kinds {
		d.AttachmentsReceived = append(d.AttachmentsReceived, *k)
	}
	sort.Slice(d.AttachmentsReceived, func(i, j int) bool {
		a, b := d.AttachmentsReceived[i], d.AttachmentsReceived[j]
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		return a.Kind < b.Kind
	})
	for _, t := range s.file.Threads {
		latest, ok := s.lookup(t.Latest)
		if !ok || latest.Date.Before(start) || !latest.Date.Before(end) {
			continue
		}
		d.ThreadsMoved = append(d.ThreadsMoved, query.ThreadMove{ThreadID: latest.ThreadID, Subject: t.Subject, NewMessages: t.New, MessageCount: t.Count, Latest: latest})
	}
	d.ThreadsMovedCount = len(d.ThreadsMoved)
	return d, nil
}

func (s *sampleMail) loops(list []sampleLoop, waiting bool) []query.Loop {
	var out []query.Loop
	for _, l := range list {
		m, ok := s.byID[l.Message]
		if !ok {
			continue
		}
		sum := s.summary(m)
		with := []query.Address{m.From}
		if waiting {
			with = m.To
		}
		out = append(out, query.Loop{
			ThreadID: sum.ThreadID, Subject: strings.TrimPrefix(m.Subject, "Re: "), Message: sum, With: with,
			Since: sum.Date, DaysWaiting: m.MinutesAgo / (24 * 60), VIP: l.VIP && !waiting, MessageCount: max(l.Count, 1),
		})
	}
	return out
}

// NeedsYou lists the sample conversations where somebody waits for the person.
func (s *sampleMail) NeedsYou(_ context.Context, opts query.LoopOptions) ([]query.Loop, error) {
	var loops []query.Loop
	for _, l := range s.loops(s.file.NeedsYou, false) {
		if !l.Since.Before(opts.Since) {
			loops = append(loops, l) // like the index: only conversations whose last mail came since then
		}
	}
	if opts.Limit > 0 {
		loops = first(loops, opts.Limit)
	}
	return loops, nil
}

// WaitingOnSince lists the sample mail the person wrote at or after since that has had no answer for
// at least after.
func (s *sampleMail) WaitingOnSince(_ context.Context, after time.Duration, since time.Time) ([]query.Loop, error) {
	var out []query.Loop
	for _, l := range s.loops(s.file.WaitingOn, true) {
		if s.now.Sub(l.Since) >= after && !l.Since.Before(since) {
			out = append(out, l)
		}
	}
	return out, nil
}

// Renewals lists the sample subscriptions that are due again within the time asked for.
func (s *sampleMail) Renewals(_ context.Context, within time.Duration) ([]query.Renewal, error) {
	var out []query.Renewal
	for _, r := range s.file.Renewals {
		in := time.Duration(r.DueInDays) * 24 * time.Hour
		if within > 0 && in > within {
			continue
		}
		out = append(out, query.Renewal{
			Subscription: query.Subscription{
				Name: r.Name, Email: r.Email, Domain: bridge.DomainOf(r.Email), Cadence: r.Cadence, LooksLikeReceipt: true,
				UnsubscribeLink: r.Unsubscribe, LatestSubject: r.LatestSubject,
			},
			DueAt: s.now.Add(in).UTC(), DaysUntil: r.DueInDays,
		})
	}
	return out, nil
}

// Senders lists the sample senders the person has answered before.
func (s *sampleMail) Senders(context.Context, query.SenderFilters) ([]query.Sender, error) {
	var out []query.Sender
	for _, email := range s.file.RepliedTo {
		out = append(out, query.Sender{Email: email, Domain: bridge.DomainOf(email), YouReplied: true})
	}
	return out, nil
}

// Ref names a sample message the way the mail program would.
func (s *sampleMail) Ref(_ context.Context, id int64) (bridge.MessageRef, error) {
	if _, ok := s.byID[id]; !ok {
		return bridge.MessageRef{}, fmt.Errorf("the sample mailbox has no message %d", id)
	}
	return bridge.MessageRef{AccountRef: "sample", FolderRef: "sample", Ref: strconv.FormatInt(id, 10)}, nil
}

// Body gives a sample message's text. Most of the bulk mail in the sample has none.
func (s *sampleMail) Body(_ context.Context, ref bridge.MessageRef, maxChars int) (bridge.Body, error) {
	id, err := strconv.ParseInt(ref.Ref, 10, 64)
	m, ok := s.byID[id]
	if err != nil || !ok {
		return bridge.Body{}, fmt.Errorf("the sample mailbox has no message %q", ref.Ref)
	}
	b := bridge.Body{Text: m.Body, Links: append([]string(nil), m.Links...)}
	b.Text, b.Truncated = textcut.Runes(b.Text, maxChars)
	return b, nil
}

// previewInbox gives the preview's made-up accounts the shape of the person's inbox.bulk, read from
// the settings alone (the preview never opens the index): no account has the rule, every account has
// it, or the first one does. "Every account" needs accounts.use to list them; with it empty sully
// works with every account it finds, which only the index knows, so a rule there counts as some.
func previewInbox(cfg config.Config) config.Inbox {
	var bulk []string
	for _, a := range cfg.Inbox.Bulk {
		if strings.TrimSpace(a) != "" {
			bulk = append(bulk, a)
		}
	}
	if len(bulk) == 0 {
		return config.Inbox{}
	}
	all := len(cfg.Accounts.Use) > 0
	for _, a := range cfg.Accounts.Use {
		all = all && cfg.Inbox.HidesBulk(a)
	}
	var sample sampleFile
	if err := json.Unmarshal(sampleJSON, &sample); err != nil || len(sample.Accounts) == 0 {
		return config.Inbox{}
	}
	out := config.Inbox{Bulk: []string{sample.Accounts[0].Account}}
	if all {
		out.Bulk = nil
		for _, a := range sample.Accounts {
			out.Bulk = append(out.Bulk, a.Account)
		}
	}
	return out
}

func (s *sampleMail) purchases(_ context.Context, start, end time.Time) ([]store.Purchase, error) {
	var out []store.Purchase
	for i, p := range s.file.Purchases {
		m, ok := s.byID[p.Message]
		if !ok {
			continue
		}
		when := s.date(m)
		if when.Before(start) || !when.Before(end) {
			continue
		}
		out = append(out, store.Purchase{
			ID: int64(i + 1), MessageID: p.Message, Kind: p.Kind, OccurredAt: when, Merchant: p.Merchant,
			AmountMinor: p.AmountMinor, Currency: p.Currency, OrderNumber: p.Order, Description: p.Description, Model: "sample",
		})
	}
	return out, nil
}

// fileKind sorts a file into the kinds the index counts attachments by.
func fileKind(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".pdf":
		return "pdf"
	case ".png", ".jpg", ".jpeg", ".gif", ".heic":
		return "image"
	case ".doc", ".docx", ".txt", ".rtf":
		return "document"
	case ".xls", ".xlsx", ".csv":
		return "spreadsheet"
	case ".ppt", ".pptx", ".key":
		return "presentation"
	case ".zip":
		return "archive"
	case ".ics":
		return "calendar"
	}
	return "other"
}

// withNotice puts a line under the title of a brief.
func withNotice(md, notice string) string {
	lines := strings.Split(md, "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, "# ") {
			rest := strings.TrimLeft(strings.Join(lines[i+1:], "\n"), "\n")
			return strings.Join(lines[:i+1], "\n") + "\n\n" + notice + "\n\n" + rest
		}
	}
	return notice + "\n\n" + md
}
