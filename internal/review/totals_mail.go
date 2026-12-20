package review

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/query"
	"github.com/agentic-incubator/sully/internal/store/schema"
)

// The sections that count mail instead of money: people, work, inbox health and deliveries. Counts
// come from the query package where it has a method for a span of time. The rest is read here with
// SELECTs on the read-only handle: reply times, who was still waiting when the year ended, senders
// never opened in the year, signature notices, returns, and how large the Inbox was day by day.

// PersonCount is one person and a count of mail.
type PersonCount struct {
	Name  string
	Email string
	Count int
}

// ReplyTime is how quickly the person usually answers someone.
type ReplyTime struct {
	Name    string
	Email   string
	Median  time.Duration
	Replies int
}

// People is the people section.
type People struct {
	Most          []PersonCount // who wrote most, people only
	Fastest       *ReplyTime    // who got the quickest answers; nil when nobody got three
	NewRepliedTo  int           // people who wrote for the first time this year and got an answer
	NewRegulars   int           // of whom wrote ten times or more
	Waiting       int           // conversations still waiting for the person's reply when the year ended
	WaitingOldest time.Time
}

// DomainCount is one domain and its mail.
type DomainCount struct {
	Domain string
	Count  int
}

// KindCount is how many files of one kind were received.
type KindCount struct {
	Kind  string
	Count int
}

// Work is the work section.
type Work struct {
	Domains       []DomainCount // the domains of people the person answers most, free mail left out
	Messages      int           // mail from those domains
	BusiestMonth  time.Month    // 0 when there is none
	Attachments   int
	ByKind        []KindCount // the most common first
	Signed        int         // signature notices that say a document was completed
	Unsigned      int         // requests to sign with no completion after them
	UnsignedSince time.Time
}

// QuietSender is a sender of bulk mail none of which was opened.
type QuietSender struct {
	Name  string
	Email string
	Sent  int
}

// Inbox is the inbox section.
type Inbox struct {
	Months   [12]int // messages per month
	Busiest  time.Month
	Quietest time.Month
	Received int
	// Bulk is the mail from lists and machines, counted the way a brief counts it (query.IsBulk): the
	// headers say so, or the address is one nobody writes from by hand. It is the year's window's own
	// number, so the review and a brief of the same days cannot disagree.
	Bulk          int
	BulkSenders   int           // the addresses that sent it
	NeverOpened   []QuietSender // newsletters never opened all year, the busiest first
	NeverOpenedOf int           // how many mails they sent between them
	// SmallDays is on how many of Days the Inbox ended the day under SmallLimit messages, going by
	// sully's filing log. Days is 0 when sully filed nothing that year.
	SmallDays, Days, SmallLimit int
}

// OpenReturn is a return that was started with no refund seen after it.
type OpenReturn struct {
	Sender     string
	Started    time.Time
	ClientLink string
}

// Deliveries is the deliveries section.
type Deliveries struct {
	Notices  int // shipping and delivery notices
	Returns  int // returns started
	NoRefund []OpenReturn
}

// Limits for the mail sections.
const (
	topPeople       = 3
	topDomains      = 3
	regularMails    = 10 // mails in a year that make a new sender a regular
	minReplies      = 3  // replies needed before a reply time means something
	newsletterMails = 4  // mails in a year that make a bulk sender a newsletter
	smallInbox      = 20
	waitingHorizon  = 45 * 24 * time.Hour // how far before the year's end a conversation may have gone quiet
	refundWait      = 60 * 24 * time.Hour // how long after a return a refund is looked for
)

// freeMail are the first labels of domains that hand out personal addresses. Mail to or from them says
// nothing about work.
var freeMail = map[string]bool{
	"gmail": true, "googlemail": true, "outlook": true, "hotmail": true, "live": true, "msn": true, "yahoo": true,
	"ymail": true, "icloud": true, "me": true, "mac": true, "aol": true, "proton": true, "protonmail": true, "pm": true,
	"gmx": true, "fastmail": true, "hey": true, "zoho": true, "yandex": true, "mail": true,
}

// workAddress reports whether an address is at a domain of its own, not at a free mail service.
func workAddress(email string) bool {
	domain := bridge.DomainOf(email)
	if domain == "" {
		return false
	}
	label, _, _ := strings.Cut(domain, ".")
	return !freeMail[label]
}

// roleSenders are words in the part of an address before the "@" that name a desk, not a person. A
// shop's orders@ address carries no list header, yet nobody is waiting for an answer to a receipt.
var roleSenders = []string{
	"shipping", "delivery", "news", "newsletter", "digest", "sales", "marketing", "support", "help", "hello", "team",
	"admin", "accounts", "office", "dse", "stay", "shop", "store", "contact", "care", "customerservice",
}

// fromPerson reports whether an address looks like one a person writes from by hand.
func fromPerson(email string) bool {
	if fromMachine(email) {
		return false
	}
	if _, desk := receiptSender(email); desk {
		return false
	}
	_, desk := wholeWord(query.SenderWords(email), roleSenders)
	return !desk
}

// receivedSQL is the FROM and WHERE every count of received mail here shares: mail from other people,
// in accounts that are turned on, outside the trash, junk and drafts, in a span of time. Mail that left
// its folder and was put aside is not counted, as the year's window (query.Window) does not count it
// either, so the shares worked out from the two fit together.
var receivedSQL = `
FROM message m
JOIN account ac ON ac.id = m.account_id
JOIN folder f ON f.id = m.folder_id
JOIN address fa ON fa.id = m.from_address_id
WHERE ac.enabled = 1 AND fa.is_me = 0 AND f.role NOT IN ('trash', 'junk', 'drafts') AND ` + presentSQL + `
  AND m.received_at >= ? AND m.received_at < ?`

// mail fills in the sections that count mail. rows are the year's purchase rows that count. It also
// fills cadences: how often each receipt-like sender writes.
func (t *Totals) mail(ctx context.Context, ro *sql.DB, q MailReader, rows []Row, cadences map[string]string) error {
	start, end := t.Start, t.End
	w, err := q.Window(ctx, start, end)
	if err != nil {
		return fmt.Errorf("count the year's mail: %w", err)
	}
	own := map[string]bool{} // the person's own domains
	for _, a := range w.Accounts {
		t.Mail.Received += a.Received
		t.Mail.Sent += a.Sent
		if a.Received+a.Sent > 0 {
			t.Mail.Accounts++
		}
		own[bridge.DomainOf(a.Account)] = true
	}
	if t.Mail.Filed, t.Mail.MonthFolders, err = filedInYear(ctx, ro, start, end); err != nil {
		return err
	}
	t.Inbox.Received = t.Mail.Received
	for _, a := range w.Accounts {
		t.Inbox.Bulk += a.Bulk
	}
	for _, k := range w.AttachmentsReceived {
		t.Work.Attachments += k.Count
		t.Work.ByKind = append(t.Work.ByKind, KindCount{Kind: k.Kind, Count: k.Count})
	}
	t.Deliveries.Notices = w.Deliveries.Count

	subs, err := q.Subscriptions(ctx, query.SubFilters{ReceiptsOnly: true, Limit: 1000})
	if err != nil {
		return fmt.Errorf("list the senders that bill: %w", err)
	}
	for _, s := range subs {
		cadences[strings.ToLower(s.Email)] = s.Cadence
	}
	months, err := q.Stats(ctx, "month", query.Range{Since: start, Until: end})
	if err != nil {
		return fmt.Errorf("count the mail of each month: %w", err)
	}
	for _, m := range months {
		if at, err := time.Parse("2006-01", m.Key); err == nil && at.Year() == t.Year {
			t.Inbox.Months[at.Month()-1] = m.Count
		}
	}
	t.Inbox.Busiest, t.Inbox.Quietest = busiest(t.Inbox.Months, t.Months)

	if err := t.people(ctx, ro, q); err != nil {
		return err
	}
	if err := t.work(ctx, ro, q, own); err != nil {
		return err
	}
	if err := t.newsletters(ctx, ro); err != nil {
		return err
	}
	if err := t.inboxDays(ctx, ro); err != nil {
		return err
	}
	return t.returns(ctx, ro, rows)
}

// busiest returns the months with the most and the least mail, among the months that have begun.
func busiest(months [12]int, begun int) (most, least time.Month) {
	if begun < 2 {
		return 0, 0
	}
	hi, lo := 0, 0
	for i := 1; i < begun; i++ {
		if months[i] > months[hi] {
			hi = i
		}
		if months[i] < months[lo] {
			lo = i
		}
	}
	if months[hi] == months[lo] {
		return 0, 0
	}
	return time.Month(hi + 1), time.Month(lo + 1)
}

func (t *Totals) people(ctx context.Context, ro *sql.DB, q MailReader) error {
	start, end := t.Start, t.End
	most, err := q.Senders(ctx, query.SenderFilters{Kind: "personal", Since: start, Until: end, Limit: 200})
	if err != nil {
		return fmt.Errorf("list who wrote most: %w", err)
	}
	for _, s := range most {
		if fromPerson(s.Email) && len(t.People.Most) < topPeople {
			t.People.Most = append(t.People.Most, PersonCount{Name: nameOr(s.Name, s.Email), Email: s.Email, Count: s.Count})
		}
	}
	replied := true
	fresh, err := q.Senders(ctx, query.SenderFilters{Kind: "personal", RepliedTo: &replied, NewSince: start, Since: start, Until: end, Limit: 1000})
	if err != nil {
		return fmt.Errorf("list who is new: %w", err)
	}
	for _, s := range fresh {
		if s.FirstSeen.Before(end) && fromPerson(s.Email) {
			t.People.NewRepliedTo++
			if s.Count >= regularMails {
				t.People.NewRegulars++
			}
		}
	}

	// How long the person took to answer each mail they answered this year.
	type times struct {
		name  string
		waits []float64
	}
	byPerson := map[string]*times{}
	err = query.Each(ctx, ro, `
		SELECT oa.display_name, oa.email, s.received_at - o.received_at
		FROM message s
		JOIN account ac ON ac.id = s.account_id
		JOIN address sa ON sa.id = s.from_address_id
		JOIN message o ON o.account_id = s.account_id AND o.message_id_hdr = s.in_reply_to
		JOIN address oa ON oa.id = o.from_address_id
		WHERE ac.enabled = 1 AND sa.is_me = 1 AND oa.is_me = 0 AND s.in_reply_to <> ''
		  AND s.received_at >= ? AND s.received_at < ? AND s.received_at >= o.received_at`,
		[]any{start.Unix(), end.Unix()}, func(scan func(...any) error) error {
			var name, email string
			var wait float64
			if err := scan(&name, &email, &wait); err != nil {
				return err
			}
			if !fromPerson(email) {
				return nil
			}
			p := byPerson[email]
			if p == nil {
				p = &times{name: nameOr(name, email)}
				byPerson[email] = p
			}
			p.waits = append(p.waits, wait)
			return nil
		})
	if err != nil {
		return fmt.Errorf("work out reply times: %w", err)
	}
	for email, p := range byPerson {
		if len(p.waits) < minReplies {
			continue
		}
		r := ReplyTime{Name: p.name, Email: email, Median: time.Duration(median(p.waits)) * time.Second, Replies: len(p.waits)}
		best := t.People.Fastest
		if best == nil || r.Median < best.Median || (r.Median == best.Median && (r.Replies > best.Replies || (r.Replies == best.Replies && r.Email < best.Email))) {
			t.People.Fastest = &r
		}
	}

	// Conversations whose last mail, when the year ended, was from somebody else, written to the person,
	// and had no answer. The "answered" mark is today's: an answer sent since then also counts.
	return query.Each(ctx, ro, `
		SELECT m.received_at, fa.email`+receivedSQL+` AND m.answered = 0 AND NOT `+bulkSQL+`
		  AND m.received_at = (SELECT max(x.received_at) FROM message x WHERE x.thread_id = m.thread_id AND x.received_at < ?)
		  AND EXISTS (SELECT 1 FROM message_recipient r JOIN address ra ON ra.id = r.address_id
		    WHERE r.message_id = m.id AND r.role = 'to' AND ra.is_me = 1)
		  AND NOT EXISTS (SELECT 1 FROM message s JOIN address sa ON sa.id = s.from_address_id
		    WHERE sa.is_me = 1 AND s.account_id = m.account_id AND s.in_reply_to = m.message_id_hdr)
		ORDER BY m.received_at`,
		[]any{end.Add(-waitingHorizon).Unix(), end.Unix(), end.Unix()}, func(scan func(...any) error) error {
			var received int64
			var email string
			if err := scan(&received, &email); err != nil {
				return err
			}
			if !fromPerson(email) {
				return nil
			}
			if t.People.Waiting == 0 {
				t.People.WaitingOldest = time.Unix(received, 0).In(t.Start.Location())
			}
			t.People.Waiting++
			return nil
		})
}

func nameOr(name, email string) string {
	if strings.TrimSpace(name) != "" {
		return cleanText(name, maxMerchantChars)
	}
	return email
}

func (t *Totals) work(ctx context.Context, ro *sql.DB, q MailReader, own map[string]bool) error {
	start, end := t.Start, t.End
	replied := true
	answered, err := q.Senders(ctx, query.SenderFilters{Kind: "personal", RepliedTo: &replied, Since: start, Until: end, Limit: 1000})
	if err != nil {
		return fmt.Errorf("list who the person answers: %w", err)
	}
	counts := map[string]int{}
	for _, s := range answered {
		if s.Domain != "" && !own[s.Domain] && workAddress(s.Email) && fromPerson(s.Email) {
			counts[s.Domain] += s.Count
		}
	}
	for domain, n := range counts {
		t.Work.Domains = append(t.Work.Domains, DomainCount{Domain: domain, Count: n})
	}
	sort.Slice(t.Work.Domains, func(i, j int) bool {
		a, b := t.Work.Domains[i], t.Work.Domains[j]
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		return a.Domain < b.Domain
	})
	if len(t.Work.Domains) > topDomains {
		t.Work.Domains = t.Work.Domains[:topDomains]
	}
	if len(t.Work.Domains) > 0 {
		args := []any{start.Unix(), end.Unix()}
		for i, d := range t.Work.Domains {
			args = append(args, d.Domain)
			t.Work.Domains[i].Count = 0 // counted again below: everyone at the domain, not only those answered
		}
		var months [12]int
		err := query.Each(ctx, ro, `SELECT m.received_at, fa.domain`+receivedSQL+` AND fa.domain IN (`+schema.Marks(len(t.Work.Domains))+`)`, args,
			func(scan func(...any) error) error {
				var received int64
				var domain string
				if err := scan(&received, &domain); err != nil {
					return err
				}
				months[time.Unix(received, 0).In(start.Location()).Month()-1]++
				t.Work.Messages++
				for i := range t.Work.Domains {
					if t.Work.Domains[i].Domain == domain {
						t.Work.Domains[i].Count++
					}
				}
				return nil
			})
		if err != nil {
			return fmt.Errorf("count the mail from work: %w", err)
		}
		t.Work.BusiestMonth, _ = busiest(months, t.Months)
	}

	// Signature notices: a request to sign, and the notice that everyone has signed.
	open := map[string]time.Time{} // the document's name -> when signing was asked for
	err = query.Each(ctx, ro, `SELECT m.received_at, m.subject, fa.email`+receivedSQL+`
		  AND (m.subject LIKE '%sign%' OR fa.domain LIKE '%sign%') ORDER BY m.received_at`,
		[]any{start.Unix(), end.Unix()}, func(scan func(...any) error) error {
			var received int64
			var subject, email string
			if err := scan(&received, &subject, &email); err != nil {
				return err
			}
			state, document := signatureNotice(subject, email)
			switch state {
			case signatureDone:
				t.Work.Signed++
				delete(open, document)
			case signatureAsked:
				if _, waiting := open[document]; !waiting {
					open[document] = time.Unix(received, 0).In(start.Location())
				}
			}
			return nil
		})
	if err != nil {
		return fmt.Errorf("count the signature notices: %w", err)
	}
	for _, since := range open {
		t.Work.Unsigned++
		if t.Work.UnsignedSince.IsZero() || since.Before(t.Work.UnsignedSince) {
			t.Work.UnsignedSince = since
		}
	}
	return nil
}

// States of a signature notice.
const (
	signatureNone = iota
	signatureAsked
	signatureDone
)

var (
	// signingServices are words in the domain of a service that collects signatures.
	signingServices = []string{"docusign", "hellosign", "dropboxsign", "adobesign", "echosign", "pandadoc", "signnow", "signwell", "esign"}
	signedSubjects  = []string{"completed", "has been signed", "was signed", "fully signed", "everyone has signed", "all parties have signed", "signing complete", "signed and filed"}
	askedSubjects   = []string{"please sign", "please docusign", "signature requested", "signature request", "sign your", "ready for signature", "ready to sign", "needs your signature", "waiting for your signature", "awaiting your signature", "reminder to sign", "review and sign"}
	noticePrefixes  = []string{"reminder", "completed", "please docusign", "please sign", "signature requested", "signature request", "signed"}
)

// signatureNotice reads a subject line as a signature notice: a request to sign, a notice that a
// document is complete, or neither. document is the subject without the words of the notice, so that
// a request and its completion can be matched. English only, DocuSign-style wording.
func signatureNotice(subject, fromEmail string) (state int, document string) {
	w := plainWords(subject)
	_, service := startsWord(plainWords(bridge.DomainOf(fromEmail)), signingServices)
	_, done := startsWord(w, signedSubjects)
	_, asked := startsWord(w, askedSubjects)
	switch {
	case done && (service || strings.Contains(w, " sign")):
		state = signatureDone
	case asked:
		state = signatureAsked
	default:
		return signatureNone, ""
	}
	document = strings.TrimSpace(w)
	for trimmed := true; trimmed; {
		trimmed = false
		for _, p := range append(noticePrefixes, askedSubjects...) {
			if strings.HasPrefix(document, p+" ") {
				document, trimmed = strings.TrimSpace(strings.TrimPrefix(document, p)), true
			}
		}
	}
	for _, s := range signedSubjects {
		document = strings.TrimSpace(strings.TrimSuffix(document, " "+s))
	}
	return state, document
}

// newsletters counts who sends bulk mail, and which of them was never opened all year. A sender's mail
// is bulk by the same rule the year's window used for Inbox.Bulk (query.IsBulk): every mail of an
// address nobody writes from by hand, and otherwise the mails whose headers say so.
func (t *Totals) newsletters(ctx context.Context, ro *sql.DB) error {
	err := query.Each(ctx, ro, `SELECT fa.display_name, fa.email, count(*), sum(m.seen),
		  sum(CASE WHEN `+bulkSQL+` THEN 1 ELSE 0 END), sum(CASE WHEN `+bulkSQL+` THEN m.seen ELSE 0 END)`+receivedSQL+`
		GROUP BY fa.id ORDER BY fa.email`,
		[]any{t.Start.Unix(), t.End.Unix()}, func(scan func(...any) error) error {
			var name, email string
			var all, allOpened, sent, opened int
			if err := scan(&name, &email, &all, &allOpened, &sent, &opened); err != nil {
				return err
			}
			if query.IsBulk(false, email) {
				sent, opened = all, allOpened
			}
			if sent == 0 {
				return nil
			}
			t.Inbox.BulkSenders++
			if opened == 0 && sent >= newsletterMails {
				t.Inbox.NeverOpened = append(t.Inbox.NeverOpened, QuietSender{Name: nameOr(name, email), Email: email, Sent: sent})
				t.Inbox.NeverOpenedOf += sent
			}
			return nil
		})
	if err != nil {
		return fmt.Errorf("count the newsletters: %w", err)
	}
	// The rows came by address; a stable sort puts the busiest first and keeps that order among equals.
	sort.SliceStable(t.Inbox.NeverOpened, func(i, j int) bool { return t.Inbox.NeverOpened[i].Sent > t.Inbox.NeverOpened[j].Sent })
	return nil
}

// filedInYear counts, from the filing log an older sully kept, the moves it made in a span and the
// folders it moved mail into: moves it confirmed that were not undone. sully stopped filing in 0.2.0,
// so a year after that counts none, and the review says nothing about filing.
func filedInYear(ctx context.Context, ro *sql.DB, start, end time.Time) (moves, folders int, err error) {
	err = query.Each(ctx, ro, `
		SELECT count(*), count(DISTINCT l.to_folder) FROM filing_log l
		JOIN message m ON m.id = l.message_id
		JOIN account ac ON ac.id = m.account_id
		WHERE ac.enabled = 1 AND l.confirmed_at >= ? AND l.confirmed_at < ? AND l.undone_at = 0 AND l.error = ''`,
		[]any{start.Unix(), end.Unix()}, func(scan func(...any) error) error { return scan(&moves, &folders) })
	if err != nil {
		return 0, 0, fmt.Errorf("read the filing log: %w", err)
	}
	return moves, folders, nil
}

// inboxDays works out, from the filing log, how large the Inbox was at the end of each day: the mail
// that had arrived by then and that sully had not yet filed. Mail the person moved or deleted by hand
// is not in the log, so the count is of what sully knows.
func (t *Totals) inboxDays(ctx context.Context, ro *sql.DB) error {
	var arrived, left []int64
	firstFiling := int64(0)
	err := query.Each(ctx, ro, `
		SELECT m.received_at, 0 FROM message m
		JOIN account ac ON ac.id = m.account_id JOIN folder f ON f.id = m.folder_id
		WHERE ac.enabled = 1 AND f.role = 'inbox' AND m.received_at < ?
		UNION ALL
		SELECT m.received_at, l.confirmed_at FROM filing_log l
		JOIN message m ON m.id = l.message_id
		JOIN account ac ON ac.id = m.account_id
		JOIN folder ff ON ff.account_id = m.account_id AND ff.path = l.from_folder
		WHERE ac.enabled = 1 AND ff.role = 'inbox' AND l.confirmed_at > 0 AND l.undone_at = 0 AND m.received_at < ?`,
		[]any{t.End.Unix(), t.End.Unix()}, func(scan func(...any) error) error {
			var received, filed int64
			if err := scan(&received, &filed); err != nil {
				return err
			}
			arrived = append(arrived, received)
			if filed > 0 {
				left = append(left, filed)
				if filed < t.End.Unix() && (firstFiling == 0 || filed < firstFiling) {
					firstFiling = filed
				}
			}
			return nil
		})
	if err != nil {
		return fmt.Errorf("read the filing log: %w", err)
	}
	if firstFiling == 0 {
		return nil // sully filed nothing that year: there is no history to read
	}
	sort.Slice(arrived, func(i, j int) bool { return arrived[i] < arrived[j] })
	sort.Slice(left, func(i, j int) bool { return left[i] < left[j] })
	t.Inbox.SmallLimit = smallInbox
	loc := t.Start.Location()
	day := t.Start
	if first := time.Unix(firstFiling, 0).In(loc); first.After(day) {
		day = time.Date(first.Year(), first.Month(), first.Day(), 0, 0, 0, 0, loc)
	}
	in, out := 0, 0
	for ; day.Before(t.End); day = day.AddDate(0, 0, 1) {
		night := day.AddDate(0, 0, 1).Unix()
		for in < len(arrived) && arrived[in] < night {
			in++
		}
		for out < len(left) && left[out] < night {
			out++
		}
		t.Inbox.Days++
		if in-out < smallInbox {
			t.Inbox.SmallDays++
		}
	}
	return nil
}

// returnSubjects mark a mail about sending something back.
var (
	returnSubjects = []string{
		"your return", "return label", "return request", "return authorization", "return authorisation", "return confirmed",
		"return started", "return received", "return of your order", "we received your return", "return shipping label",
	}
	notReturns = []string{"flight", "tax", "ticket", "trip"}
)

// returns counts the returns started in the year and lists those with no refund from the same sender
// within sixty days.
//
// UNVERIFIED: the purchase table has no kind for a return, so a return is recognised from the mail's
// subject alone, and "no refund arrived" means no refund row from that sender's domain or merchant.
func (t *Totals) returns(ctx context.Context, ro *sql.DB, rows []Row) error {
	var refunds []Row
	for _, r := range rows {
		if r.Kind == KindRefund {
			refunds = append(refunds, r)
		}
	}
	seen := map[string]bool{}
	return query.Each(ctx, ro, `SELECT m.received_at, m.subject, fa.display_name, fa.email, m.client_link`+receivedSQL+`
		  AND m.subject LIKE '%return%' ORDER BY m.received_at`,
		[]any{t.Start.Unix(), t.End.Unix()}, func(scan func(...any) error) error {
			var received int64
			var subject, name, email, link string
			if err := scan(&received, &subject, &name, &email, &link); err != nil {
				return err
			}
			w := plainWords(subject)
			if _, ok := startsWord(w, returnSubjects); !ok {
				return nil
			}
			if _, no := wholeWord(w, notReturns); no {
				return nil
			}
			at := time.Unix(received, 0).In(t.Start.Location())
			// A label, a confirmation and a reminder for one return are one return.
			key := bridge.DomainOf(email) + at.Format("|2006-01")
			if seen[key] {
				return nil
			}
			seen[key] = true
			t.Deliveries.Returns++
			sender := nameOr(name, email)
			for _, r := range refunds {
				sameSender := bridge.DomainOf(r.FromEmail) == bridge.DomainOf(email) || merchantKey(r.Merchant) == merchantKey(sender)
				if sameSender && !r.MailAt.Before(at.Add(-48*time.Hour)) && r.MailAt.Before(at.Add(refundWait)) {
					return nil
				}
			}
			t.Deliveries.NoRefund = append(t.Deliveries.NoRefund, OpenReturn{Sender: sender, Started: at, ClientLink: link})
			return nil
		})
}
