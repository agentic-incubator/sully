package brief

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/guard"
	"github.com/agentic-incubator/sully/internal/query"
	"github.com/agentic-incubator/sully/internal/recipe"
	"github.com/agentic-incubator/sully/internal/store"
)

// Index is the part of sully's read API a brief is collected from. *query.Engine implements it. Every
// call reads metadata; none reads message text.
type Index interface {
	Window(ctx context.Context, start, end time.Time) (query.WindowData, error)
	NeedsYou(ctx context.Context, opts query.LoopOptions) ([]query.Loop, error)
	WaitingOnSince(ctx context.Context, after time.Duration, since time.Time) ([]query.Loop, error)
	Renewals(ctx context.Context, within time.Duration) ([]query.Renewal, error)
	Senders(ctx context.Context, f query.SenderFilters) ([]query.Sender, error)
	Ref(ctx context.Context, id int64) (bridge.MessageRef, error)
}

// Bodies reads one message's text from the mail program's own copy. Every bridge.Source implements it.
type Bodies interface {
	Body(ctx context.Context, ref bridge.MessageRef, maxChars int) (bridge.Body, error)
}

// Window is the span of time a brief covers: from Start up to, and not including, End.
type Window struct{ Start, End time.Time }

// Limits cap how much mail one brief reads. A zero value means the default. Writer.Limits gives larger
// ones for a model that can take in more.
type Limits struct {
	BodyChars  int // the most characters read of one message (2000)
	TotalChars int // the most characters of message text in one brief (60000)
	List       int // the most entries in one section's list (40)
}

// The default limits: what a brief reads when nothing says how much the model can take in, and the
// least it reads for a model that can take in little (it is then written in several calls).
const (
	defaultBodyChars  = 2000
	defaultTotalChars = 60000
	// maxBodyChars is the most of one message a brief reads, however large the model: the start of a
	// mail is where what it asks for stands, and the rest is better spent on other mail.
	maxBodyChars = 8000
)

func (l Limits) withDefaults() Limits {
	if l.BodyChars <= 0 {
		l.BodyChars = defaultBodyChars
	}
	if l.TotalChars <= 0 {
		l.TotalChars = defaultTotalChars
	}
	if l.List <= 0 {
		l.List = 40
	}
	return l
}

// Sources is what Collect reads from.
type Sources struct {
	Recipe recipe.Recipe
	Index  Index
	// Mail reads message text. With nil no text is read and the brief is written from senders and
	// subjects alone.
	Mail Bodies
	// Kept says how many messages each filing rule kept in the Inbox in a window. Optional: the filer
	// knows, the index does not.
	Kept func(ctx context.Context, start, end time.Time) ([]query.KeptCount, error)
	// Purchases returns the amounts already worked out for the window's receipts. Optional: without it
	// the Money section has only the amounts that stand in subjects and in the text that may be read.
	Purchases func(ctx context.Context, start, end time.Time) ([]store.Purchase, error)
	Limits    Limits
	// Logf gets a line for each thing that went wrong without stopping the brief. It is never given
	// message text. Optional.
	Logf func(format string, args ...any)
}

// Collect gathers what one brief is written from.
//
// It asks the index for the window's metadata and for the lists the recipe's sections need, and for
// nothing a skipped section would need. Then it reads message text, from the mail program's own copy
// and into memory only, for the mail likely to matter: mail that is not bulk and not automated, and
// mail from someone the person replies to. Each text is cut at Limits.BodyChars and all of them together
// at Limits.TotalChars, the most urgent sections first. Bulk mail goes in by sender and subject only.
func Collect(ctx context.Context, src Sources, w Window) (Bundle, error) {
	if src.Index == nil {
		return Bundle{}, errors.New("brief: no index to read from")
	}
	if !w.End.After(w.Start) {
		return Bundle{}, fmt.Errorf("brief: the window ends (%s) before it starts (%s)", w.End.Format(time.RFC3339), w.Start.Format(time.RFC3339))
	}
	data, err := src.Index.Window(ctx, w.Start, w.End)
	if err != nil {
		return Bundle{}, fmt.Errorf("reading the window from the index: %w", err)
	}
	c := &collector{
		ctx: ctx, src: src, w: w, limits: src.Limits.withDefaults(), loc: w.End.Location(),
		byID: map[int64]*message{}, known: map[int64]query.MessageSummary{}, replied: map[string]bool{}, linkSeen: map[string]bool{},
	}
	c.b = Bundle{Start: w.Start, End: w.End, Recipe: src.Recipe, Data: data}
	if src.Kept != nil {
		if kept, err := src.Kept(ctx, w.Start, w.End); err != nil {
			c.logf("brief: could not count what the filing rules kept: %v", err)
		} else {
			c.b.Data.Kept = kept
		}
	}
	if c.b.Empty() {
		return c.b, nil
	}
	if src.Purchases != nil && src.Recipe.Has(recipe.Money) {
		if rows, err := src.Purchases(ctx, w.Start, w.End); err != nil {
			c.logf("brief: could not read the amounts worked out for receipts: %v", err)
		} else {
			c.b.Purchases = rows
		}
	}
	c.remember(data)
	if err := c.findReplied(); err != nil {
		return Bundle{}, err
	}
	// The order of these calls is the order of the input, and of the numbers the messages get: what
	// needs the person first, a count of newsletters last.
	for _, build := range []func() error{
		c.needsYou, c.waitingOn, c.threads, c.people, c.money, c.travel, c.deliveries, c.security,
		c.subscriptions, c.attachments, c.otherMail, c.newsletters,
	} {
		if err := build(); err != nil {
			return Bundle{}, err
		}
	}
	c.readBodies()
	return c.b, nil
}

type collector struct {
	ctx    context.Context // lives for one Collect call
	src    Sources
	w      Window
	limits Limits
	loc    *time.Location
	b      Bundle

	byID     map[int64]*message             // the messages that have a number
	known    map[int64]query.MessageSummary // every message the window returned, by id
	replied  map[string]bool                // addresses the person has answered
	linkSeen map[string]bool
}

func (c *collector) logf(format string, args ...any) {
	if c.src.Logf != nil {
		c.src.Logf(format, args...)
	}
}

// remember notes every message the window returned, so that a list that names a message only by its id
// (a new sender's latest mail) can find it.
func (c *collector) remember(d query.WindowData) {
	for _, list := range []query.MessageList{d.Personal, d.Bulk, d.Sent, d.Security, d.Receipts, d.Travel, d.Deliveries} {
		for _, m := range list.Messages {
			c.known[m.ID] = m
		}
	}
	for _, t := range d.ThreadsMoved {
		c.known[t.Latest.ID] = t.Latest
	}
}

// findReplied lists the window's senders the person has answered before: their mail is read even when
// it came through a list. Nothing is asked when no text will be read.
func (c *collector) findReplied() error {
	if c.src.Mail == nil {
		return nil
	}
	yes := true
	senders, err := c.src.Index.Senders(c.ctx, query.SenderFilters{RepliedTo: &yes, Since: c.w.Start, Until: c.w.End, Limit: 1000})
	if err != nil {
		return fmt.Errorf("reading who you reply to from the index: %w", err)
	}
	for _, s := range senders {
		c.replied[strings.ToLower(s.Email)] = true
	}
	return nil
}

// section returns a section of the recipe. A section that is skipped, or that sully writes itself, has
// nothing collected for it.
func (c *collector) section(name string) (recipe.Section, bool) {
	s, ok := c.src.Recipe.Section(name)
	return s, ok && s.WrittenBy == recipe.ByModel
}

// add gives a message its number, once.
func (c *collector) add(sum query.MessageSummary) *message {
	if m, ok := c.byID[sum.ID]; ok {
		return m
	}
	m := &message{n: len(c.b.messages) + 1, sum: sum, link: sum.ClientLink}
	if m.link == "" {
		m.link = sum.WebLink
	}
	m.subject = oneLine(sum.Subject, 200)
	if guard.LooksLikeInstructions(sum.Subject) || guard.LooksLikeInstructions(sum.From.Name) {
		m.withheld, m.subject = true, ""
		c.flag(m)
	}
	c.link(sum.ClientLink, sum.WebLink)
	if !m.withheld {
		c.linksIn(sum.Subject)
	}
	c.byID[sum.ID] = m
	c.b.messages = append(c.b.messages, m)
	return m
}

// flag lists a message under Heads-up, once.
func (c *collector) flag(m *message) {
	if m.flagged {
		return
	}
	m.flagged = true
	c.b.Flagged = append(c.b.Flagged, guard.Flag{Sender: who(m.sum.From), Subject: m.sum.Subject})
}

func (c *collector) link(addresses ...string) {
	for _, a := range addresses {
		if a = strings.TrimSpace(a); a != "" && !c.linkSeen[a] {
			c.linkSeen[a] = true
			c.b.links = append(c.b.links, a)
		}
	}
}

var addressRE = regexp.MustCompile(`(?i)\b(?:https?://|www\.)[^\s<>"()\[\]]+`)

// linksIn notes the addresses written out in a subject: they were in the mail, so a brief that quotes
// the subject may show them.
func (c *collector) linksIn(text string) {
	for _, a := range addressRE.FindAllString(text, -1) {
		a = strings.TrimRight(a, ".,;:!?")
		if strings.HasPrefix(strings.ToLower(a), "www.") {
			a = "https://" + a
		}
		c.link(a)
	}
}

// unsub gives an unsubscribe link its number. Only an address a person could follow gets one.
func (c *collector) unsub(link string) int {
	l := strings.ToLower(link)
	if !strings.HasPrefix(l, "https://") && !strings.HasPrefix(l, "http://") && !strings.HasPrefix(l, "mailto:") {
		return 0
	}
	c.link(link)
	c.b.unsubs = append(c.b.unsubs, link)
	return len(c.b.unsubs)
}

// put adds a block to the input, unless it has nothing in it.
func (c *collector) put(bl block) {
	if len(bl.entries) > 0 {
		c.b.blocks = append(c.b.blocks, bl)
	}
}

// loopLimit is how many open conversations a section is given: twice what it may write, so that the
// model has some to choose from, and never so many that their text crowds out the rest.
func (c *collector) loopLimit(s recipe.Section) int {
	return min(max(2*s.Write, 10), c.limits.List)
}

func (c *collector) day(t time.Time) string { return t.In(c.loc).Format("Mon 2 Jan") }

func (c *collector) needsYou() error {
	s, ok := c.section(recipe.NeedsYou)
	if !ok {
		return nil
	}
	// The index is asked for every open conversation whose last mail came in since the window began,
	// and the ones whose last mail came after it ended are left out here, before the list is cut.
	loops, err := c.src.Index.NeedsYou(c.ctx, query.LoopOptions{VIP: s.List("vip"), IncludeCC: s.Bool("include_cc"), Since: c.w.Start})
	if err != nil {
		return fmt.Errorf("reading who is waiting for you from the index: %w", err)
	}
	bl := block{section: s.Name, title: s.Heading}
	for _, l := range first(c.inWindow(loops), c.loopLimit(s)) {
		var notes []string
		if l.VIP {
			notes = append(notes, "VIP")
		}
		if copiedOnly(l.Message) {
			notes = append(notes, "the reader was only copied (cc)")
		}
		if l.MessageCount > 1 {
			notes = append(notes, fmt.Sprintf("%d messages in the conversation", l.MessageCount))
		}
		bl.entries = append(bl.entries, entry{msg: c.add(l.Message), note: strings.Join(notes, "; ")})
	}
	c.put(bl)
	return nil
}

// inWindow keeps the conversations whose last mail is inside the brief's window. A brief tells what
// happened in its window and nothing older: a conversation that went quiet before it began was told in
// an earlier brief. (Waiting on goes by when a wait ran out instead: see waitingOn.)
func (c *collector) inWindow(loops []query.Loop) []query.Loop {
	var out []query.Loop
	for _, l := range loops {
		if c.within(l.Since) {
			out = append(out, l)
		}
	}
	return out
}

// within reports whether a moment is inside the brief's window: from Start up to, and not including, End.
func (c *collector) within(t time.Time) bool { return !t.Before(c.w.Start) && t.Before(c.w.End) }

func (c *collector) waitingOn() error {
	s, ok := c.section(recipe.WaitingOn)
	if !ok {
		return nil
	}
	// With a wait of so long (waiting-on.after), a conversation is listed once: in the brief whose
	// window holds the moment its wait ran out. With "until answered" it is listed in every brief until
	// somebody answers, however long ago the person wrote.
	until, after := s.UntilAnswered("after"), s.Duration("after")
	since := c.w.Start.Add(-after)
	if until {
		since, after = time.Time{}, 0
	}
	loops, err := c.src.Index.WaitingOnSince(c.ctx, after, since)
	if err != nil {
		return fmt.Errorf("reading who you are waiting for from the index: %w", err)
	}
	var due []query.Loop
	for _, l := range loops {
		if (until && l.Since.Before(c.w.End)) || (!until && c.within(l.Since.Add(after))) {
			due = append(due, l)
		}
	}
	bl := block{section: s.Name, title: s.Heading}
	for _, l := range first(due, c.loopLimit(s)) {
		var names []string
		for _, a := range first(l.With, 4) {
			names = append(names, who(a))
		}
		note := fmt.Sprintf("the reader wrote this on %s (%s ago) and has no answer", c.day(l.Since), days(l.DaysWaiting))
		if len(names) > 0 {
			note += "; waiting for " + strings.Join(names, ", ")
		}
		bl.entries = append(bl.entries, entry{msg: c.add(l.Message), note: note})
	}
	c.put(bl)
	return nil
}

func (c *collector) threads() error {
	s, ok := c.section(recipe.Threads)
	if !ok {
		return nil
	}
	bl := block{section: s.Name, title: s.Heading}
	for _, t := range first(c.b.Data.ThreadsMoved, c.limits.List) {
		subject := "conversation (subject withheld)"
		if !guard.LooksLikeInstructions(t.Subject) {
			subject = fmt.Sprintf("conversation %q", oneLine(t.Subject, 120))
		}
		note := fmt.Sprintf("%s: %d new messages, %d in all; the latest is shown", subject, t.NewMessages, t.MessageCount)
		bl.entries = append(bl.entries, entry{msg: c.add(t.Latest), note: note})
	}
	c.put(bl)
	return nil
}

func (c *collector) people() error {
	s, ok := c.section(recipe.People)
	if !ok {
		return nil
	}
	customers := s.List("domains")
	bl := block{section: s.Name, title: s.Heading}
	for _, ns := range c.b.Data.NewSenders {
		customer := inDomains(ns.Domain, ns.Email, customers)
		if (ns.Bulk && !customer) || len(bl.entries) >= c.limits.List {
			continue
		}
		note := "new sender, " + times(ns.Count)
		if customer {
			note += "; a customer"
		}
		if sum, found := c.known[ns.LatestMessageID]; found {
			bl.entries = append(bl.entries, entry{msg: c.add(sum), note: note})
			continue
		}
		bl.entries = append(bl.entries, entry{note: who(query.Address{Name: ns.Name, Email: ns.Email}) + ": " + note})
	}
	c.put(bl)
	return nil
}

func (c *collector) money() error {
	s, ok := c.section(recipe.Money)
	if !ok {
		return nil
	}
	byMessage := map[int64][]store.Purchase{}
	for _, p := range c.b.Purchases {
		if p.DupOf == 0 {
			byMessage[p.MessageID] = append(byMessage[p.MessageID], p)
		}
	}
	list := c.b.Data.Receipts
	bl := block{section: s.Name, title: s.Heading, note: fmt.Sprintf("Receipts, invoices, charges and refunds that arrived: %d.", list.Count)}
	for _, sum := range first(list.Messages, c.limits.List) {
		var notes []string
		for _, p := range byMessage[sum.ID] {
			notes = append(notes, c.purchase(p))
		}
		delete(byMessage, sum.ID)
		bl.entries = append(bl.entries, entry{msg: c.add(sum), note: strings.Join(notes, "; ")})
	}
	// Amounts worked out for mail that is not in the list above.
	var rest []store.Purchase
	for _, rows := range byMessage {
		rest = append(rest, rows...)
	}
	sort.Slice(rest, func(i, j int) bool {
		if !rest[i].OccurredAt.Equal(rest[j].OccurredAt) {
			return rest[i].OccurredAt.After(rest[j].OccurredAt)
		}
		return rest[i].ID < rest[j].ID
	})
	for _, p := range first(rest, c.limits.List) {
		note := c.purchase(p)
		if sum, found := c.known[p.MessageID]; found {
			bl.entries = append(bl.entries, entry{msg: c.add(sum), note: note})
			continue
		}
		bl.entries = append(bl.entries, entry{note: note})
	}
	c.put(bl)
	return nil
}

// purchase writes one worked-out amount as a fact for the model to copy.
func (c *collector) purchase(p store.Purchase) string {
	kind := oneLine(p.Kind, 20)
	if kind == "" {
		kind = "purchase"
	}
	parts := []string{kind + ": " + amount(p.AmountMinor, p.Currency)}
	if m := oneLine(p.Merchant, 80); m != "" && !guard.LooksLikeInstructions(p.Merchant) {
		parts = append(parts, "at "+m)
	}
	if !p.OccurredAt.IsZero() {
		parts = append(parts, "on "+c.day(p.OccurredAt))
	}
	if d := oneLine(p.Description, 120); d != "" && !guard.LooksLikeInstructions(p.Description) {
		parts = append(parts, "for "+d)
	}
	if o := oneLine(p.OrderNumber, 40); o != "" {
		parts = append(parts, "order "+o)
	}
	return strings.Join(parts, ", ")
}

func (c *collector) travel() error {
	return c.listed(recipe.Travel, c.b.Data.Travel, "Bookings and other travel mails that arrived")
}

func (c *collector) deliveries() error {
	return c.listed(recipe.Deliveries, c.b.Data.Deliveries, "Mails about parcels that arrived")
}

func (c *collector) security() error {
	return c.listed(recipe.Security, c.b.Data.Security, "Mails about sign-ins, passwords and codes that arrived")
}

// listed makes the block of a section that is written from one of the window's lists as it is.
func (c *collector) listed(name string, list query.MessageList, what string) error {
	s, ok := c.section(name)
	if !ok {
		return nil
	}
	bl := block{section: s.Name, title: s.Heading, note: fmt.Sprintf("%s: %d.", what, list.Count)}
	for _, sum := range first(list.Messages, c.limits.List) {
		bl.entries = append(bl.entries, entry{msg: c.add(sum)})
	}
	c.put(bl)
	return nil
}

func (c *collector) subscriptions() error {
	s, ok := c.section(recipe.Subscriptions)
	if !ok {
		return nil
	}
	renewals, err := c.src.Index.Renewals(c.ctx, s.Duration("renewals_within"))
	if err != nil {
		return fmt.Errorf("reading the renewals that are due from the index: %w", err)
	}
	bl := block{section: s.Name, title: s.Heading}
	for _, r := range first(renewals, c.limits.List) {
		if guard.LooksLikeInstructions(r.Name) {
			continue
		}
		note := fmt.Sprintf("renewal: %s, expected %s (in %s), %s", who(query.Address{Name: r.Name, Email: r.Email}), c.day(r.DueAt), days(r.DaysUntil), cadence(r.Cadence))
		if subject := oneLine(r.LatestSubject, 120); subject != "" && !guard.LooksLikeInstructions(r.LatestSubject) {
			note += fmt.Sprintf(", their last mail: %q", subject)
			c.linksIn(r.LatestSubject)
		}
		if n := c.unsub(r.UnsubscribeLink); n > 0 {
			note += ", unsubscribe: " + recipe.UnsubscribeRef(n)
		}
		bl.entries = append(bl.entries, entry{note: note})
	}
	for _, ns := range c.b.Data.NewSenders {
		if !ns.Bulk || len(bl.entries) >= c.limits.List {
			continue
		}
		note := "new: first mail from this list or service, " + times(ns.Count)
		if sum, found := c.known[ns.LatestMessageID]; found {
			bl.entries = append(bl.entries, entry{msg: c.add(sum), note: note})
		}
	}
	c.put(bl)
	return nil
}

// maxFiles is how many file names the Attachments block lists.
const maxFiles = 40

func (c *collector) attachments() error {
	s, ok := c.section(recipe.Attachments)
	if !ok {
		return nil
	}
	only := s.List("types")
	var counts []string
	for _, k := range c.b.Data.AttachmentsReceived {
		if len(only) == 0 || contains(only, k.Kind) {
			counts = append(counts, fmt.Sprintf("%s: %d", k.Kind, k.Count))
		}
	}
	if len(counts) == 0 {
		return nil
	}
	bl := block{section: s.Name, title: s.Heading, whole: true, note: "Files received, by type: " + strings.Join(counts, ", ") + "."}
	for _, list := range []query.MessageList{c.b.Data.Personal, c.b.Data.Bulk} {
		for _, sum := range list.Messages {
			for _, a := range sum.Attachments {
				if len(bl.entries) >= maxFiles || guard.LooksLikeInstructions(a.Filename) {
					continue
				}
				m := c.add(sum)
				note := fmt.Sprintf("file %q (%s) from %s, in %s", oneLine(a.Filename, 80), size(a.Size), who(sum.From), recipe.MessageRef(m.n))
				bl.entries = append(bl.entries, entry{note: note})
			}
		}
	}
	c.put(bl)
	return nil
}

// maxOther is how many of the remaining mails from people go in, for the sections that read all of
// the window's mail.
const maxOther = 60

// otherMail lists the mail from people that no section above claimed. The line on top of the brief and
// the dates and deadlines are found anywhere in the window's mail, so they need it.
func (c *collector) otherMail() error {
	_, glance := c.section(recipe.AtAGlance)
	_, deadlines := c.section(recipe.Deadlines)
	if !glance && !deadlines {
		return nil
	}
	bl := block{title: "Other mail from people"}
	for _, sum := range c.b.Data.Personal.Messages {
		if _, numbered := c.byID[sum.ID]; !numbered && len(bl.entries) < maxOther {
			bl.entries = append(bl.entries, entry{msg: c.add(sum)})
		}
	}
	// Mail that came through a list, from someone the person answers.
	for _, sum := range c.b.Data.Bulk.Messages {
		if _, numbered := c.byID[sum.ID]; !numbered && c.replied[strings.ToLower(sum.From.Email)] && len(bl.entries) < maxOther {
			bl.entries = append(bl.entries, entry{msg: c.add(sum), note: "came through a list, from someone the reader answers"})
		}
	}
	c.put(bl)
	return nil
}

// maxHeadlines is how many bulk subjects the Newsletters block lists for the model to choose from.
const maxHeadlines = 50

// newsletters lists bulk mail by sender and subject only. Its text is never read.
func (c *collector) newsletters() error {
	s, ok := c.section(recipe.Newsletters)
	if !ok {
		return nil
	}
	list := c.b.Data.Bulk
	bl := block{section: s.Name, title: s.Heading, whole: true, note: fmt.Sprintf("Newsletters and other bulk mails that arrived: %d. Their subjects:", list.Count)}
	for _, sum := range list.Messages {
		if len(bl.entries) >= maxHeadlines {
			break
		}
		if _, numbered := c.byID[sum.ID]; numbered {
			continue // already shown where it matters more
		}
		if guard.LooksLikeInstructions(sum.Subject) || guard.LooksLikeInstructions(sum.From.Name) {
			c.b.Flagged = append(c.b.Flagged, guard.Flag{Sender: who(sum.From), Subject: sum.Subject})
			continue
		}
		subject := oneLine(sum.Subject, 120)
		if subject == "" {
			continue
		}
		c.linksIn(sum.Subject)
		bl.entries = append(bl.entries, entry{note: name(sum.From) + ": " + subject})
	}
	if list.Count > 0 && len(bl.entries) == 0 {
		bl.entries = append(bl.entries, entry{note: "(no subjects to show)"})
	}
	c.put(bl)
	return nil
}

// readable reports whether a message's text may be read: mail that is not bulk and not automated (the
// window's Bulk flag covers both), and mail from someone the person replies to.
func (c *collector) readable(sum query.MessageSummary) bool {
	return !sum.Bulk || c.replied[strings.ToLower(sum.From.Email)]
}

// readBodies reads the text of the messages worth reading, in the order of their numbers, until the
// brief's limit is reached. The text goes into memory and nowhere else.
func (c *collector) readBodies() {
	if c.src.Mail == nil {
		return
	}
	var unread unreadCounts
	defer unread.report(c.logf)
	left := c.limits.TotalChars
	for _, m := range c.b.messages {
		if left <= 0 {
			break
		}
		if !c.readable(m.sum) || c.ctx.Err() != nil {
			continue
		}
		ref, err := c.src.Index.Ref(c.ctx, m.sum.ID)
		if err != nil {
			unread.add(err)
			continue
		}
		body, err := c.src.Mail.Body(c.ctx, ref, min(c.limits.BodyChars, left))
		if err != nil {
			unread.add(err)
			continue
		}
		text := strings.TrimSpace(body.Text)
		if text == "" {
			continue
		}
		if limit := min(c.limits.BodyChars, left); len([]rune(text)) > limit {
			text, body.Truncated = string([]rune(text)[:limit]), true // a bridge that did not cut
		}
		m.body, m.cut = text, body.Truncated
		left -= len([]rune(text))
		c.b.read++
		if m.cut {
			c.b.cut++
		}
		if guard.LooksLikeInstructions(text) {
			// Mail that tries to give orders does not get its links into the brief either: the guard
			// removes them unless a message that plays fair carries the same one.
			c.flag(m)
			continue
		}
		c.link(body.Links...)
	}
}

// unreadCounts counts the messages whose text could not be read, so that a brief says so in a line or
// two however many there are, and not in a line for each.
type unreadCounts struct {
	notLocal int   // the mail app has not downloaded the text yet
	other    int   // anything else: the message moved, the mail app did not answer
	first    error // the first of the others, as an example
}

func (u *unreadCounts) add(err error) {
	if errors.Is(err, bridge.ErrBodyNotLocal) {
		u.notLocal++
		return
	}
	if u.other == 0 {
		u.first = err
	}
	u.other++
}

// report writes the lines. They hold counts and an error, never message text.
func (u *unreadCounts) report(logf func(format string, args ...any)) {
	if u.notLocal > 0 {
		logf("brief: %s by sender and subject only, because your mail app has not downloaded %s text yet.",
			inBrief(u.notLocal, "message"), itsOrTheir(u.notLocal))
	}
	if u.other > 0 {
		logf("brief: %s by sender and subject only, because %s text could not be read (%v).",
			inBrief(u.other, "message"), itsOrTheir(u.other), u.first)
	}
}

// inBrief is "1 message is in the brief" or "9 messages are in the brief".
func inBrief(n int, thing string) string {
	if n == 1 {
		return "1 " + thing + " is in the brief"
	}
	return fmt.Sprintf("%d %ss are in the brief", n, thing)
}

func itsOrTheir(n int) string {
	if n == 1 {
		return "its"
	}
	return "their"
}

// copiedOnly reports whether the account a message came to is named in its Cc line and not in its To line.
func copiedOnly(sum query.MessageSummary) bool {
	in := func(list []query.Address) bool {
		for _, a := range list {
			if strings.EqualFold(a.Email, sum.Account) {
				return true
			}
		}
		return false
	}
	return in(sum.Cc) && !in(sum.To)
}

// inDomains reports whether an address belongs to one of the listed domains. An entry may be written
// "acme.example", "@acme.example" or "*@acme.example".
func inDomains(domain, email string, list []string) bool {
	domain = strings.ToLower(domain)
	if domain == "" {
		if i := strings.LastIndex(email, "@"); i >= 0 {
			domain = strings.ToLower(email[i+1:])
		}
	}
	for _, d := range list {
		d = strings.ToLower(strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(d), "*"), "@"))
		if d != "" && (domain == d || strings.HasSuffix(domain, "."+d)) {
			return true
		}
	}
	return false
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

func first[T any](list []T, n int) []T {
	if len(list) > n {
		return list[:n]
	}
	return list
}
