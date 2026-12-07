package query

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/store/schema"
)

// Open loops: conversations where somebody is waiting. The idea of working these out from who wrote
// last comes from msgvault (https://github.com/kenn-io/msgvault, MIT); the rules below are sully's own and
// use only what the index holds: who wrote, to whom, when, and in which folder.

// LoopOptions tune NeedsYou.
type LoopOptions struct {
	// Since leaves out conversations whose last mail is older. Zero means the engine's LoopHorizon (45 days).
	Since time.Time `json:"since,omitzero"`
	// VIP lists people whose mail comes first: an address ("sam@acme.example"), a pattern
	// ("*@acme.example") or a domain ("acme.example").
	VIP []string `json:"vip,omitempty"`
	// IncludeCC also lists mail the person was only copied on.
	IncludeCC bool `json:"include_cc,omitempty"`
	// Limit is the most conversations to return; zero means all of them (up to 1000).
	Limit int `json:"limit,omitempty"`
}

// Loop is one conversation where somebody is waiting.
type Loop struct {
	ThreadID int64  `json:"thread_id"` // 0 for a message that belongs to no conversation
	Subject  string `json:"subject"`   // without "Re:" and "Fwd:"
	// Message is the latest mail of the conversation: the one that needs an answer, or the person's own
	// mail that has had none.
	Message MessageSummary `json:"message"`
	// With is who is waiting for the person (NeedsYou), or who the person is waiting for (WaitingOn).
	With         []Address `json:"with"`
	Since        time.Time `json:"since"`         // when that latest mail arrived
	DaysWaiting  int       `json:"days_waiting"`  // whole days from then until now
	VIP          bool      `json:"vip"`           // the sender is on the VIP list (NeedsYou only)
	MessageCount int       `json:"message_count"` // messages in the conversation
}

// lastMessage is the latest mail of one conversation, with what the loop rules need.
type lastMessage struct {
	id, threadID int64
	at           int64
	subject      string
	fromEmail    string
	fromName     string
	fromMe       bool
	answered     bool
	bulk         bool
	replied      bool // one of the person's own mails answers or cites it
	count        int
}

// lastMessages returns the latest mail of every conversation that had mail at or after since, newest
// first. Mail in the trash, in junk and in drafts is not part of any conversation here: a thrown-away
// mail needs no answer and a draft was never sent. Nor is mail that left its folder and was put aside.
// (A reply of the person's own still counts as a reply after it was put aside: it was written.)
func (e *Engine) lastMessages(ctx context.Context, since time.Time) ([]lastMessage, error) {
	seen := map[int64]bool{}
	var out []lastMessage
	err := e.each(ctx, schema.Lines(`
		SELECT m.id, coalesce(m.thread_id, 0), m.received_at, m.subject, coalesce(fa.email, ''), coalesce(fa.display_name, ''),
		  coalesce(fa.is_me, 0), m.answered,`, bulkExpr, `,
		  EXISTS (SELECT 1 FROM message_reference r
		          JOIN message mine ON mine.id = r.message_id
		          JOIN address me ON me.id = mine.from_address_id
		          JOIN folder mf ON mf.id = mine.folder_id
		          WHERE r.ref_message_id_hdr = m.message_id_hdr AND mine.account_id = m.account_id
		            AND me.is_me = 1 AND mf.role <> 'drafts'),
		  coalesce(t.message_count, 1)`,
		messageFrom, `
		LEFT JOIN thread t ON t.id = m.thread_id
		WHERE`, visible, `AND f.role NOT IN ('trash', 'junk', 'drafts') AND m.received_at >= ?
		ORDER BY m.received_at DESC, m.id DESC`), []any{since.Unix()},
		func(scan func(...any) error) error {
			var l lastMessage
			if err := scan(&l.id, &l.threadID, &l.at, &l.subject, &l.fromEmail, &l.fromName, &l.fromMe, &l.answered, &l.bulk, &l.replied, &l.count); err != nil {
				return err
			}
			if l.threadID != 0 {
				if seen[l.threadID] {
					return nil // an earlier mail of a conversation already listed
				}
				seen[l.threadID] = true
			}
			out = append(out, l)
			return nil
		})
	return out, err
}

// recipient is one address a message was sent to.
type recipient struct {
	Address
	role string // to | cc
	me   bool
}

// recipients returns who each of the given messages was addressed to (To and Cc), To first.
func (e *Engine) recipients(ctx context.Context, ids []int64) (map[int64][]recipient, error) {
	out := map[int64][]recipient{}
	for start := 0; start < len(ids); start += chunk {
		part := ids[start:min(start+chunk, len(ids))]
		err := e.each(ctx, schema.Lines(`
			SELECT r.message_id, r.role, a.display_name, a.email, a.is_me
			FROM message_recipient r JOIN address a ON a.id = r.address_id
			WHERE r.role IN ('to', 'cc') AND r.message_id IN (`, schema.Marks(len(part)), `)
			ORDER BY r.message_id, r.role DESC, a.email`), anyIDs(part),
			func(scan func(...any) error) error {
				var id int64
				var r recipient
				if err := scan(&id, &r.role, &r.Name, &r.Email, &r.me); err != nil {
					return err
				}
				out[id] = append(out[id], r)
				return nil
			})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// NeedsYou lists conversations waiting for the person: the latest mail is from somebody else, a person
// and not a list or a machine, it was addressed to the person (or copied to them, with IncludeCC), and
// the person has not answered it. People on the VIP list come first, then the newest.
//
// "Not answered" means three things at once: no later mail from the person in the conversation, the
// mail client does not mark it answered, and none of the person's mail cites it. The index holds no
// body text, so whether the mail asks a question is for the caller to judge.
func (e *Engine) NeedsYou(ctx context.Context, opts LoopOptions) ([]Loop, error) {
	now := e.now()
	since := opts.Since
	if since.IsZero() {
		since = now.Add(-e.opts.LoopHorizon)
	}
	last, err := e.lastMessages(ctx, since)
	if err != nil {
		return nil, err
	}
	var open []lastMessage
	var ids []int64
	for _, l := range last {
		if l.fromMe || l.fromEmail == "" || l.answered || l.replied || IsBulk(l.bulk, l.fromEmail) {
			continue
		}
		open = append(open, l)
		ids = append(ids, l.id)
	}
	to, err := e.recipients(ctx, ids)
	if err != nil {
		return nil, err
	}
	vip := vipMatcher(opts.VIP)
	loops := make([]Loop, 0, len(open))
	for _, l := range open {
		direct, copied := false, false
		for _, r := range to[l.id] {
			if r.me && r.role == "to" {
				direct = true
			} else if r.me {
				copied = true
			}
		}
		if !direct && (!copied || !opts.IncludeCC) {
			continue
		}
		loops = append(loops, e.loop(l, now, []Address{{Name: l.fromName, Email: l.fromEmail}}, vip(l.fromEmail)))
	}
	// lastMessages returned them newest first; a stable sort keeps that order within each group.
	sort.SliceStable(loops, func(i, j int) bool { return loops[i].VIP && !loops[j].VIP })
	return e.finishLoops(ctx, loops, opts.Limit)
}

// WaitingOn lists conversations where the person wrote last, to at least one other person, at least
// `after` ago, and nobody has written back. The longest wait comes first. It looks back as far as the
// engine's LoopHorizon (45 days); older silence is taken as an answer.
func (e *Engine) WaitingOn(ctx context.Context, after time.Duration) ([]Loop, error) {
	return e.WaitingOnSince(ctx, after, e.now().Add(-e.opts.LoopHorizon))
}

// WaitingOnSince is WaitingOn for the person's mail sent at or after since, however long ago that is.
// The zero time means all of it: a conversation stays listed until somebody answers.
func (e *Engine) WaitingOnSince(ctx context.Context, after time.Duration, since time.Time) ([]Loop, error) {
	now := e.now()
	if after < 0 {
		after = 0
	}
	if since.IsZero() {
		since = time.Unix(0, 0)
	}
	last, err := e.lastMessages(ctx, since)
	if err != nil {
		return nil, err
	}
	latest := now.Add(-after).Unix()
	var mine []lastMessage
	var ids []int64
	for _, l := range last {
		if l.fromMe && l.at <= latest {
			mine = append(mine, l)
			ids = append(ids, l.id)
		}
	}
	to, err := e.recipients(ctx, ids)
	if err != nil {
		return nil, err
	}
	loops := make([]Loop, 0, len(mine))
	for _, l := range mine {
		var direct, copied []Address
		for _, r := range to[l.id] {
			if r.me || looksAutomated(r.Email) {
				continue // a note to self, or mail to a machine: nobody will answer
			}
			if r.role == "to" {
				direct = append(direct, r.Address)
			} else {
				copied = append(copied, r.Address)
			}
		}
		with := direct
		if len(with) == 0 {
			with = copied
		}
		if len(with) == 0 {
			continue
		}
		loops = append(loops, e.loop(l, now, with, false))
	}
	sort.SliceStable(loops, func(i, j int) bool { return loops[i].Since.Before(loops[j].Since) })
	return e.finishLoops(ctx, loops, 0)
}

func (e *Engine) loop(l lastMessage, now time.Time, with []Address, vip bool) Loop {
	at := fromUnix(l.at)
	return Loop{
		ThreadID: l.threadID, Subject: stripReply(l.subject), Message: MessageSummary{ID: l.id}, With: with,
		Since: at, DaysWaiting: max(0, int(now.Sub(at).Hours()/24)), VIP: vip, MessageCount: l.count,
	}
}

// finishLoops cuts the list to the limit and fills in each loop's message.
func (e *Engine) finishLoops(ctx context.Context, loops []Loop, limit int) ([]Loop, error) {
	if limit <= 0 || limit > maxLimit {
		limit = maxLimit
	}
	if len(loops) > limit {
		loops = loops[:limit]
	}
	ids := make([]int64, len(loops))
	for i, l := range loops {
		ids[i] = l.Message.ID
	}
	summaries, err := e.summaries(ctx, ids)
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]MessageSummary, len(summaries))
	for _, s := range summaries {
		byID[s.ID] = s
	}
	out := make([]Loop, 0, len(loops))
	for _, l := range loops {
		s, ok := byID[l.Message.ID]
		if !ok {
			continue // gone between the two reads
		}
		l.Message = s
		out = append(out, l)
	}
	return out, nil
}

// stripReply removes the reply and forward prefixes from the start of a subject, however many there
// are. The list of prefixes is the one threading goes by.
func stripReply(subject string) string { return schema.StripReplyPrefixes(subject) }

// vipMatcher turns a VIP list into a test on a sender's address. Each entry is an address, a pattern
// with "*", or a domain (which also covers its subdomains).
func vipMatcher(list []string) func(email string) bool {
	var exact, domains, patterns []string
	for _, v := range list {
		v = strings.ToLower(strings.TrimSpace(v))
		switch {
		case v == "":
		case strings.Contains(v, "*"):
			patterns = append(patterns, v)
		case strings.Contains(v, "@"):
			exact = append(exact, v)
		default:
			domains = append(domains, strings.TrimPrefix(v, "."))
		}
	}
	return func(email string) bool {
		email = strings.ToLower(strings.TrimSpace(email))
		if email == "" {
			return false
		}
		for _, v := range exact {
			if email == v {
				return true
			}
		}
		domain := email[strings.LastIndex(email, "@")+1:]
		for _, d := range domains {
			if domain == d || strings.HasSuffix(domain, "."+d) {
				return true
			}
		}
		for _, p := range patterns {
			if wildcardMatch(p, email) {
				return true
			}
		}
		return false
	}
}

// wildcardMatch reports whether s matches pattern, where "*" stands for any run of characters.
func wildcardMatch(pattern, s string) bool {
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == s
	}
	if !strings.HasPrefix(s, parts[0]) {
		return false
	}
	s = s[len(parts[0]):]
	last := parts[len(parts)-1]
	for _, part := range parts[1 : len(parts)-1] {
		i := strings.Index(s, part)
		if i < 0 {
			return false
		}
		s = s[i+len(part):]
	}
	return strings.HasSuffix(s, last)
}
