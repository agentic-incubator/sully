package brief

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/guard"
	"github.com/agentic-incubator/sully/internal/query"
	"github.com/agentic-incubator/sully/internal/recipe"
	"github.com/agentic-incubator/sully/internal/store"
)

// The sections sully writes itself, line by line: Money, Attachments, Newsletters, Code and
// Unsubscribe. The model writes none of their words, so an amount, a file, a count or a link in them
// is exactly what the index holds. Each line is one item, with a link to the mail it came from, and a
// long list folds after the recipe's Show like every other section.

// ListIndex is the part of the read API the sections sully writes use beside Index. *query.Engine
// implements it. An Index without it still gets a brief: Code and Newsletters are then worked out from
// the window's lists, and Unsubscribe is left out.
type ListIndex interface {
	ListSenders(ctx context.Context, start, end time.Time) ([]query.ListSender, error)
	MessagesFrom(ctx context.Context, start, end time.Time, domains []string) ([]query.MessageSummary, error)
	Message(ctx context.Context, id int64) (query.MessageSummary, error)
}

// ownSection is a section sully wrote: an optional line on top, the items, and closing lines.
type ownSection struct {
	lead  string
	rows  []row
	tail  []string
	count int // the number in the heading
}

// CodeHosts are the domains whose mail the Code section groups by repository.
var CodeHosts = []string{"github.com", "gitlab.com", "bitbucket.org"}

// mine returns a section of the recipe that sully writes itself.
func (c *collector) mine(name string) (recipe.Section, bool) {
	s, ok := c.src.Recipe.Section(name)
	return s, ok && s.WrittenBy == recipe.BySully
}

// number gives a message a number for a line sully writes. Its text is not read and it is not shown
// to the model, unless a section the model writes lists it too.
func (c *collector) number(sum query.MessageSummary) *message {
	if m, ok := c.byID[sum.ID]; ok {
		return m
	}
	m := c.add(sum)
	m.own = true
	return m
}

func (c *collector) put2(name string, sec *ownSection) {
	if sec == nil || (len(sec.rows) == 0 && sec.lead == "" && len(sec.tail) == 0) {
		return
	}
	if c.b.own == nil {
		c.b.own = map[string]*ownSection{}
	}
	c.b.own[name] = sec
}

func (c *collector) lists() ListIndex {
	l, _ := c.src.Index.(ListIndex)
	return l
}

// summary finds a message by id: in the window, or in the index.
func (c *collector) summary(id int64) (query.MessageSummary, bool) {
	if sum, ok := c.known[id]; ok {
		return sum, true
	}
	if l := c.lists(); l != nil {
		if sum, err := l.Message(c.ctx, id); err == nil {
			c.known[id] = sum
			return sum, true
		}
	}
	return query.MessageSummary{}, false
}

// words makes a stranger's words fit a line sully writes: one line, no link or emphasis marks of
// their own, not too long. "" when they look like instructions to an AI.
func words(s string, limit int) string {
	if guard.LooksLikeInstructions(s) {
		return ""
	}
	s = oneLine(s, limit)
	return strings.NewReplacer("[", "(", "]", ")", "*", "", "`", "'", "<", "‹", ">", "›").Replace(s)
}

// sender is a sender's name, or their address when they gave none, fit for a line sully writes.
func sender(a query.Address) string {
	if n := words(a.Name, 60); n != "" {
		return n
	}
	if e := words(a.Email, 100); e != "" {
		return e
	}
	return "someone"
}

// open is the link at the end of a line: words pointing at message m.
func open(label string, m *message) string {
	return "[" + label + "](" + recipe.MessageRef(m.n) + ")"
}

// --- Money ---

// moneyOwn lists every amount sully worked out for the window's receipts, a line each with a link to
// the mail it was read from, then the receipts it has no amount for. The totals add up exactly the
// amounts listed.
func (c *collector) moneyOwn() error {
	s, ok := c.mine(recipe.Money)
	if !ok {
		return nil
	}
	sec := &ownSection{}
	least := s.Number("min_amount")
	var listed []store.Purchase
	priced := map[int64]bool{}
	rows := append([]store.Purchase(nil), c.b.Purchases...)
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].OccurredAt.After(rows[j].OccurredAt) })
	for _, p := range rows {
		if p.DupOf != 0 {
			continue
		}
		priced[p.MessageID] = true
		if least > 0 && math.Abs(float64(p.AmountMinor))/math.Pow10(places(p.Currency)) < least {
			continue
		}
		sum, found := c.summary(p.MessageID)
		if !found {
			continue // an amount is shown only with the mail it came from
		}
		m := c.number(sum)
		listed = append(listed, p)
		sec.rows = append(sec.rows, c.purchaseRow(p, m))
	}
	for _, sum := range c.b.Data.Receipts.Messages {
		if priced[sum.ID] {
			continue
		}
		m := c.number(sum)
		subject := words(sum.Subject, 100)
		if m.withheld {
			subject = ""
		}
		what := "no amount read"
		if subject != "" {
			what = subject + " (no amount read)"
		}
		sec.rows = append(sec.rows, row{colWhen: c.day(sum.Date), colWho: cell(sender(sum.From)), colWhat: cell(what), colLink: open("open", m)})
	}
	sec.count = len(sec.rows)
	if s.Bool("totals") {
		if t := totals(listed); t != "" {
			sec.tail = append(sec.tail, "*Totals of the amounts above: "+strings.TrimSuffix(t, ".")+".*")
		}
	}
	if n := c.src.ReceiptsLeft; n > 0 {
		sec.tail = append(sec.tail, fmt.Sprintf("*%s not read for amounts yet; `sully extract` reads them.*", countOf(n, "receipt was", "receipts were")))
	}
	c.put2(s.Name, sec)
	return nil
}

func (c *collector) purchaseRow(p store.Purchase, m *message) row {
	who := words(p.Merchant, 60)
	if who == "" {
		who = sender(m.sum.From)
	}
	var what []string
	if k := strings.ToLower(oneLine(p.Kind, 20)); k != "" && k != "purchase" {
		what = append(what, k)
	}
	if d := words(p.Description, 80); d != "" {
		what = append(what, d)
	}
	if o := words(p.OrderNumber, 40); o != "" {
		what = append(what, "order "+o)
	}
	when := p.OccurredAt
	if when.IsZero() {
		when = m.sum.Date
	}
	return row{colWhen: c.day(when), colWho: cell(who), colWhat: cell(strings.Join(what, " · ")),
		colAmount: amount(p.AmountMinor, p.Currency), colLink: open("receipt", m)}
}

func places(currency string) int {
	if n, ok := decimals[strings.ToUpper(strings.TrimSpace(currency))]; ok {
		return n
	}
	return 2
}

// --- Attachments ---

// machineNameRE matches file names that a mailing program makes up: "image001.png", "mailer-61148.jpg",
// "content-3.gif", long runs of letters and digits with no words in them.
var (
	machineNameRE = regexp.MustCompile(`(?i)^(image|mailer|content|logo|banner|header|footer|spacer|pixel|attachment|icon|unnamed|noname|cid|part)[-_ .]?\d*$`)
	tokenNameRE   = regexp.MustCompile(`^[A-Za-z0-9_-]{16,}$`)
	digitsNameRE  = regexp.MustCompile(`^[\d_ -]+$`)
)

// machineImage reports whether an image is one a person did not mean to send: a logo, a tracking
// picture, a scan a service attaches to every mail. Pictures people send are larger and named.
func machineImage(a query.AttachmentInfo, bulk bool) bool {
	base := a.Filename
	if i := strings.LastIndex(base, "."); i > 0 {
		base = base[:i]
	}
	base = strings.TrimSpace(base)
	switch {
	case bulk, a.Size > 0 && a.Size < 40<<10, base == "":
		return true
	case machineNameRE.MatchString(base), digitsNameRE.MatchString(base):
		return true
	case tokenNameRE.MatchString(base) && strings.ContainsAny(base, "0123456789") && !strings.ContainsAny(base, " "):
		return true
	}
	return false
}

// attachmentsOwn lists the files received in the window, one a line: its name, size and kind, who
// sent it, when, and a link to the mail.
func (c *collector) attachmentsOwn() error {
	s, ok := c.mine(recipe.Attachments)
	if !ok {
		return nil
	}
	only := s.List("types")
	_, calendarOn := c.mine(recipe.Calendar)
	sec := &ownSection{}
	for _, list := range []query.MessageList{c.b.Data.Personal, c.b.Data.Bulk} {
		for _, sum := range list.Messages {
			for _, a := range sum.Attachments {
				kind := query.FileKind(a.Filename, a.MIMEType)
				if len(only) > 0 && !contains(only, kind) {
					continue
				}
				if kind == "image" && machineImage(a, sum.Bulk) {
					continue
				}
				if kind == "calendar" && calendarOn {
					continue // listed under Calendar
				}
				file := words(a.Filename, 80)
				if file == "" {
					continue
				}
				m := c.number(sum)
				about := kind
				if a.Size > 0 { // a mail app that has not downloaded a file knows no size: say none
					about += ", " + size(a.Size)
				}
				sec.rows = append(sec.rows, row{colWhen: c.day(sum.Date), colWho: cell(sender(sum.From)),
					colWhat: cell(file + " (" + about + ")"), colLink: open("open", m)})
			}
		}
	}
	sec.count = len(sec.rows)
	c.put2(s.Name, sec)
	return nil
}

// --- Calendar ---

// calendarKinds name what a calendar mail is, from the start of its subject. The first that matches
// wins, so "Updated invitation" comes before "Invitation".
var calendarKinds = []struct{ prefix, kind string }{
	{"updated invitation with note:", "updated"}, {"updated invitation:", "updated"}, {"updated event:", "updated"},
	{"invitation from google calendar:", "invitation"}, {"invitation:", "invitation"}, {"invite:", "invitation"},
	{"canceled event:", "cancelled"}, {"cancelled event:", "cancelled"}, {"canceled:", "cancelled"}, {"cancelled:", "cancelled"},
	{"event canceled:", "cancelled"}, {"event cancelled:", "cancelled"},
	{"accepted:", "accepted"}, {"declined:", "declined"}, {"tentatively accepted:", "maybe"}, {"tentative:", "maybe"},
	{"new event:", "invitation"}, {"meeting forward notification:", "forwarded"},
}

// calendarKind says what a mail is about a meeting, and its subject without the prefix that said so.
// ok is false for mail that is not about a meeting: no prefix and no calendar file.
func calendarKind(sum query.MessageSummary) (kind, rest string, ok bool) {
	subject := strings.TrimSpace(sum.Subject)
	lower := strings.ToLower(subject)
	for _, k := range calendarKinds {
		if strings.HasPrefix(lower, k.prefix) {
			return k.kind, strings.TrimSpace(subject[len(k.prefix):]), true
		}
	}
	for _, a := range sum.Attachments {
		if query.FileKind(a.Filename, a.MIMEType) == "calendar" {
			return "invitation", subject, true
		}
	}
	return "", subject, false
}

// calendarOwn lists the window's meeting mail, newest first, one a line: the meeting as its subject
// names it, what the mail is (an invitation, an update, a cancellation, a reply), who sent it, when,
// and a link. The times of the meeting are in the mail and its file; the model's Dates and deadlines
// section reads them.
func (c *collector) calendarOwn() error {
	s, ok := c.mine(recipe.Calendar)
	if !ok {
		return nil
	}
	var mail []query.MessageSummary
	seen := map[int64]bool{}
	for _, list := range []query.MessageList{c.b.Data.Personal, c.b.Data.Bulk} {
		for _, sum := range list.Messages {
			if _, _, ok := calendarKind(sum); ok && !seen[sum.ID] {
				seen[sum.ID] = true
				mail = append(mail, sum)
			}
		}
	}
	sort.SliceStable(mail, func(i, j int) bool { return mail[i].Date.After(mail[j].Date) })
	sec := &ownSection{}
	for _, sum := range mail {
		kind, rest, _ := calendarKind(sum)
		title := words(rest, 120)
		if title == "" {
			title = "a meeting"
		}
		m := c.number(sum)
		if m == nil {
			continue
		}
		sec.rows = append(sec.rows, row{colWhen: c.day(sum.Date), colWho: cell(sender(sum.From)),
			colWhat: cell(title + " (" + kind + ")"), colLink: open("open", m)})
	}
	sec.count = len(sec.rows)
	c.put2(s.Name, sec)
	return nil
}

// --- Code ---

var (
	githubRepoRE = regexp.MustCompile(`\[([A-Za-z0-9][\w.-]{0,38}/[\w.-]{1,100})\]`)
	gitlabRepoRE = regexp.MustCompile(`^(?i:re:\s*)?([\w.-]+(?:\s?/\s?[\w.-]+)+)\s\|`)
	anyRepoRE    = regexp.MustCompile(`\b([A-Za-z0-9][\w.-]{0,38}/[\w.-]{1,100})\b`)
)

// repoOf names the repository a code host's mail is about, from its subject: "[owner/repo] ..." on
// GitHub, "group / project | ..." on GitLab, the first "owner/repo" anywhere else. "" when none.
func repoOf(subject string) string {
	for _, re := range []*regexp.Regexp{githubRepoRE, gitlabRepoRE, anyRepoRE} {
		if m := re.FindStringSubmatch(subject); m != nil {
			return strings.Join(strings.Fields(strings.ReplaceAll(m[1], " / ", "/")), "")
		}
	}
	return ""
}

// The kinds of code-host mail, in the order a line names them.
const (
	codePR       = "pull request"
	codeMerged   = "merged"
	codeIssue    = "issue"
	codeFailed   = "failed run"
	codeRelease  = "release"
	codeDepBot   = "from Dependabot"
	codeSecurity = "security alert"
	codeOther    = "other"
)

var codeKinds = []string{codePR, codeMerged, codeIssue, codeFailed, codeRelease, codeDepBot, codeSecurity, codeOther}

// codeKind sorts a code host's mail by its sender and subject.
func codeKind(sum query.MessageSummary) string {
	s := strings.ToLower(sum.Subject)
	from := strings.ToLower(sum.From.Name + " " + sum.From.Email)
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(s, w) {
				return true
			}
		}
		return false
	}
	switch {
	case has("run failed", "failed:", "build failed", "pipeline failed", "workflow run", "failing", "run cancelled"):
		return codeFailed
	case strings.Contains(from, "dependabot") || strings.HasPrefix(strings.TrimPrefix(s, "re: "), "bump ") || has("] bump ", "dependabot"):
		if has("security", "vulnerab", "alert") {
			return codeSecurity
		}
		return codeDepBot
	case has("security alert", "vulnerab", "secret scanning", "code scanning"):
		return codeSecurity
	case has("merged", "merge request was merged"):
		return codeMerged
	case has("(pr #", "pull request", "merge request", "(!"):
		return codePR
	case has("(issue #", "issue #", " issue"):
		return codeIssue
	case has("release", "released", "published"):
		return codeRelease
	}
	return codeOther
}

// codeMail is the window's mail from the code hosts, newest first.
func (c *collector) codeMail() []query.MessageSummary {
	if l := c.lists(); l != nil {
		list, err := l.MessagesFrom(c.ctx, c.w.Start, c.w.End, CodeHosts)
		if err == nil {
			return list
		}
		c.logf("brief: could not list the mail from code hosts: %v", err)
	}
	var out []query.MessageSummary
	for _, list := range []query.MessageList{c.b.Data.Bulk, c.b.Data.Personal} {
		for _, sum := range list.Messages {
			if fromCodeHost(sum.From.Email) {
				out = append(out, sum)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Date.After(out[j].Date) })
	return out
}

// fromCodeHost reports whether an address is at one of CodeHosts or a subdomain of one.
func fromCodeHost(email string) bool {
	e := strings.ToLower(strings.TrimSpace(email))
	at := strings.LastIndex(e, "@")
	if at < 0 {
		return false
	}
	domain := e[at+1:]
	for _, h := range CodeHosts {
		if domain == h || strings.HasSuffix(domain, "."+h) {
			return true
		}
	}
	return false
}

// codeOwn lists the mail from GitHub, GitLab and Bitbucket, a line for each repository, the busiest
// first: how many pull requests, issues, failed runs, releases and Dependabot mails, and a link to the
// newest.
func (c *collector) codeOwn() error {
	s, ok := c.mine(recipe.Code)
	if !ok {
		return nil
	}
	type repo struct {
		name   string
		total  int
		kinds  map[string]int
		newest query.MessageSummary
	}
	byName := map[string]*repo{}
	mail := c.codeMail()
	for _, sum := range mail {
		name := repoOf(sum.Subject)
		if name == "" || guard.LooksLikeInstructions(name) {
			name = "Other"
		}
		r := byName[strings.ToLower(name)]
		if r == nil {
			r = &repo{name: name, kinds: map[string]int{}, newest: sum}
			byName[strings.ToLower(name)] = r
		}
		r.total++
		r.kinds[codeKind(sum)]++
	}
	repos := make([]*repo, 0, len(byName))
	for _, r := range byName {
		repos = append(repos, r)
	}
	sort.Slice(repos, func(i, j int) bool {
		if (repos[i].name == "Other") != (repos[j].name == "Other") {
			return repos[j].name == "Other"
		}
		if repos[i].total != repos[j].total {
			return repos[i].total > repos[j].total
		}
		return strings.ToLower(repos[i].name) < strings.ToLower(repos[j].name)
	})
	sec := &ownSection{count: len(mail)}
	if len(mail) > 0 {
		sec.lead = fmt.Sprintf("%s about %s.", countOf(len(mail), "mail", "mails"), countOf(len(repos), "repository", "repositories"))
	}
	for _, r := range repos {
		var parts []string
		for _, k := range codeKinds {
			if n := r.kinds[k]; n > 0 {
				parts = append(parts, codeCount(n, k))
			}
		}
		m := c.number(r.newest)
		sec.rows = append(sec.rows, row{colWhen: c.day(r.newest.Date), colWho: cell(words(r.name, 80)),
			colWhat: cell(strings.Join(parts, ", ")), colCount: fmt.Sprint(r.total), colLink: open("newest", m)})
	}
	c.put2(s.Name, sec)
	return nil
}

func codeCount(n int, kind string) string {
	switch kind {
	case codeDepBot:
		return fmt.Sprintf("%d from Dependabot", n)
	case codeMerged:
		return fmt.Sprintf("%d merged", n)
	case codeOther:
		return fmt.Sprintf("%d other", n)
	}
	return countOf(n, kind, kind+"s")
}

// --- Newsletters ---

// newslettersOwn lists bulk mail, a line for each sender, the most frequent first: how many came, the
// newest headline and a link to it. Mail from the code hosts is left to the Code section.
func (c *collector) newslettersOwn() error {
	s, ok := c.mine(recipe.Newsletters)
	if !ok {
		return nil
	}
	total := c.b.Data.Bulk.Count
	sec := &ownSection{count: total}
	if s.Text("mode") == recipe.ModeCount || total == 0 {
		if total > 0 {
			sec.lead = countOf(total, "newsletter or other bulk mail", "newsletters and other bulk mails") + " arrived."
		}
		c.put2(s.Name, sec)
		return nil
	}
	_, code := c.mine(recipe.Code)
	type from struct {
		addr   query.Address
		n      int
		newest query.MessageSummary
	}
	byEmail := map[string]*from{}
	var order []*from
	for _, sum := range c.b.Data.Bulk.Messages {
		if code && fromCodeHost(sum.From.Email) {
			continue
		}
		if _, listed := c.byID[sum.ID]; listed {
			continue // listed where it matters more: a booking, a parcel, a receipt
		}
		if guard.LooksLikeInstructions(sum.Subject) || guard.LooksLikeInstructions(sum.From.Name) {
			c.number(sum) // numbering it lists it under Heads-up, once
			continue
		}
		key := strings.ToLower(sum.From.Email)
		f := byEmail[key]
		if f == nil {
			f = &from{addr: sum.From, newest: sum}
			byEmail[key] = f
			order = append(order, f)
		}
		f.n++
	}
	sort.SliceStable(order, func(i, j int) bool { return order[i].n > order[j].n })
	sec.lead = countOf(total, "newsletter or other bulk mail", "newsletters and other bulk mails") + " arrived."
	if len(order) > 0 {
		sec.lead += " Those not listed in another section, by sender"
		if c.b.Data.Truncated {
			sec.lead += fmt.Sprintf(" (of the newest %d)", len(c.b.Data.Bulk.Messages))
		}
		sec.lead += ":"
	}
	for _, f := range order {
		m := c.number(f.newest)
		r := row{colWhen: c.day(f.newest.Date), colWho: cell(sender(f.addr)), colCount: fmt.Sprint(f.n), colLink: open("newest", m)}
		if subject := words(f.newest.Subject, 100); subject != "" && !m.withheld {
			c.linksIn(f.newest.Subject)
			r[colWhat] = cell(subject)
		}
		sec.rows = append(sec.rows, r)
	}
	c.put2(s.Name, sec)
	return nil
}

// --- Unsubscribe and Can't unsubscribe ---

// unsubscribeOwn lists the senders of the window's list mail, A to Z: under Unsubscribe those that
// offered a way out, each with the unsubscribe link of their newest mail in the window, and under No
// unsubscribe link those that never did, each with a link to their newest mail. sully shows the links
// and never opens them.
func (c *collector) unsubscribeOwn() error {
	with, okWith := c.mine(recipe.Unsubscribe)
	without, okWithout := c.mine(recipe.NoUnsubscribe)
	if !okWith && !okWithout {
		return nil
	}
	l := c.lists()
	if l == nil {
		return nil
	}
	senders, err := l.ListSenders(c.ctx, c.w.Start, c.w.End)
	if err != nil {
		c.logf("brief: could not list who offered a way to unsubscribe: %v", err)
		return nil
	}
	linked, unlinked := &ownSection{}, &ownSection{}
	for _, ls := range senders {
		name := sender(query.Address{Name: ls.Name, Email: ls.Email})
		if name == "someone" {
			continue
		}
		who := "**" + cell(name) + "**"
		if e := words(ls.Email, 100); e != "" && !strings.EqualFold(e, name) {
			who += " (" + cell(e) + ")"
		}
		var what []string
		if to := c.accountNames(ls.Accounts); to != "" {
			what = append(what, "to "+to)
		}
		r := row{colWho: who, colCount: fmt.Sprint(ls.Count)}
		if !ls.LastSeen.IsZero() {
			r[colWhen] = c.day(ls.LastSeen)
		}
		if ls.UnsubscribeLink == "" {
			if !okWithout {
				continue
			}
			if g := query.GuessLabel(ls.Guess); g != "" {
				what = append(what, g)
			}
			r[colWhat] = cell(strings.Join(what, " · "))
			if sum, ok := c.summary(ls.LatestID); ok {
				if m := c.number(sum); m != nil {
					r[colLink] = open("newest", m)
				}
			}
			unlinked.rows = append(unlinked.rows, r)
			continue
		}
		if !okWith {
			continue
		}
		n := c.unsub(ls.UnsubscribeLink)
		if n == 0 {
			continue
		}
		if ls.UnsubscribeOneClick {
			what = append(what, "one click")
		}
		r[colWhat] = cell(strings.Join(what, " · "))
		r[colLink] = "[unsubscribe](" + recipe.UnsubscribeRef(n) + ")"
		linked.rows = append(linked.rows, r)
	}
	if okWith {
		linked.count = len(linked.rows)
		c.put2(with.Name, linked)
	}
	if okWithout && len(unlinked.rows) > 0 {
		unlinked.lead = "These sent list, automated or vendor mail and gave no way to unsubscribe. Your mail app's block or filter rules can stop them."
		unlinked.count = len(unlinked.rows)
		c.put2(without.Name, unlinked)
	}
	return nil
}

// accountNames says which of the person's accounts a sender wrote to, or "" when the brief covers one
// account only. An account is named by its provider ("Gmail") when no other account in the brief has
// the same one, and by its address otherwise.
func (c *collector) accountNames(accounts []string) string {
	all := c.b.Data.Accounts
	if len(all) < 2 || len(accounts) == 0 {
		return ""
	}
	providers := map[string]int{}
	providerOf := map[string]string{}
	for _, a := range all {
		providers[strings.ToLower(a.Provider)]++
		providerOf[strings.ToLower(a.Account)] = a.Provider
	}
	names := make([]string, 0, len(accounts))
	for _, a := range accounts {
		p, ok := providerOf[strings.ToLower(a)]
		if ok && p != "" && providers[strings.ToLower(p)] == 1 {
			names = append(names, provider(p))
		} else {
			names = append(names, words(a, 100))
		}
	}
	return strings.Join(names, " and ")
}
