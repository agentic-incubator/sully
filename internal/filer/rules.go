package filer

import (
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/store"
)

// mail is everything a filing rule may look at: headers and flags, never the text of the message.
type mail struct {
	From    string
	To      []string
	Subject string
	Labels  []string
	ListID  string
	Seen    bool
	Flagged bool
}

// mailOf picks the rule-relevant fields of a candidate. To is every address on the To and Cc lines; a
// rule with a `to` condition matches when any one of them fits.
func mailOf(c store.Candidate) mail {
	return mail{From: c.From, To: c.To, Subject: c.Subject, Labels: c.Labels, ListID: c.ListID, Seen: c.Seen, Flagged: c.Flagged}
}

// Match reports whether text fits a pattern. A * stands for any run of characters, upper and lower
// case are the same, and everything else is taken literally: "[Gmail]/Sent Mail" and "[list] *" mean
// just what they say.
func Match(pattern, text string) bool {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(pattern)), "*")
	text = strings.ToLower(strings.TrimSpace(text))
	if len(parts) == 1 {
		return text == parts[0]
	}
	first, last := parts[0], parts[len(parts)-1]
	if !strings.HasPrefix(text, first) {
		return false
	}
	text = text[len(first):]
	if len(text) < len(last) || !strings.HasSuffix(text, last) {
		return false
	}
	text = text[:len(text)-len(last)]
	for _, part := range parts[1 : len(parts)-1] {
		i := strings.Index(text, part)
		if i < 0 {
			return false
		}
		text = text[i+len(part):]
	}
	return true
}

func matchAny(patterns config.Patterns, values ...string) bool {
	for _, p := range patterns {
		for _, v := range values {
			if Match(p, v) {
				return true
			}
		}
	}
	return false
}

// listIDForms returns a List-ID header as written and, when it has the usual "Name <id>" shape, the
// bare id as well, so a rule can name either.
func listIDForms(header string) []string {
	forms := []string{header}
	if open := strings.LastIndex(header, "<"); open >= 0 {
		if end := strings.Index(header[open:], ">"); end > 0 {
			forms = append(forms, header[open+1:open+end])
		}
	}
	return forms
}

// ruleMatches reports whether every condition the rule sets holds for the mail.
func ruleMatches(r config.Rule, m mail) bool {
	if !r.HasCondition() {
		return false
	}
	if len(r.From) > 0 && !matchAny(r.From, m.From) {
		return false
	}
	if len(r.To) > 0 && !matchAny(r.To, m.To...) {
		return false
	}
	if len(r.Label) > 0 && !matchAny(r.Label, m.Labels...) {
		return false
	}
	if len(r.ListID) > 0 && (m.ListID == "" || !matchAny(r.ListID, listIDForms(m.ListID)...)) {
		return false
	}
	if len(r.Subject) > 0 && !matchAny(r.Subject, m.Subject) {
		return false
	}
	if r.Flagged != nil && *r.Flagged != m.Flagged {
		return false
	}
	if r.Unread != nil && *r.Unread == m.Seen {
		return false
	}
	return true
}

// firstRule returns the position of the first rule that matches, or -1. The first match wins.
func firstRule(rules []config.Rule, m mail) int {
	for i, r := range rules {
		if ruleMatches(r, m) {
			return i
		}
	}
	return -1
}

// verdict is what the rules say about one message right now.
type verdict int

const (
	verdictFile      verdict = iota // due: move it now
	verdictKept                     // a rule leaves it where it is
	verdictWaiting                  // its delay has not passed yet
	verdictUnread                   // file.keep_unread is on and it has not been read
	verdictUndated                  // it has no usable arrival date
	verdictRetrying                 // a move failed a moment ago; sully waits before asking again
	verdictDeferred                 // due, but over this run's limit
	verdictMovedBack                // the person moved it back with `sully unfile`; it stays put
	verdictBacklog                  // it was in the mailbox before sully started; only a backfill files it
	verdictCantMove                 // the mail app cannot move it (or copied it instead); sully does not ask again
)

// decision is the verdict for one message, with the rule that decided and the folder it goes to.
type decision struct {
	cand    store.Candidate
	verdict verdict
	rule    int // position in file.rule of the rule that matched, or -1
	// folder is the month folder it goes to: the month it arrived. Empty when the message stays where
	// it is for good as far as this run can tell (kept by a rule, moved back, backlog, undated).
	folder string
}

// judge applies the fixed rules to one message: keep, wait, or file, and into the folder of the month
// it arrived. It looks at headers, flags and the clock, and at nothing a model or a message could say.
//
// The order of the checks is fixed: a keep rule, then mail the person moved back, mail with no date,
// the backlog, mail the mail app cannot move, mail waiting to be read, the delay, and a move that just
// failed.
func (f *Filer) judge(c store.Candidate, now time.Time, o Options) decision {
	d := decision{cand: c, rule: firstRule(f.Config.Rules, mailOf(c))}
	delay := f.Config.Delay.Std()
	if d.rule >= 0 {
		rule := f.Config.Rules[d.rule]
		if rule.Keeps() {
			d.verdict = verdictKept
			return d
		}
		if rule.Delay != nil {
			delay = rule.Delay.Std()
		}
	}
	if !o.Refile && !c.UndoneAt.IsZero() {
		d.verdict = verdictMovedBack
		return d
	}
	folder, ok := f.folderFor(c.Received)
	if !ok {
		d.verdict = verdictUndated
		return d
	}
	if !o.Backfill && !f.Since.IsZero() && c.Received.Before(f.Since) {
		d.verdict = verdictBacklog
		return d
	}
	d.folder = folder
	switch {
	case f.givenUp(c.MessageID):
		d.verdict = verdictCantMove
	case f.Config.KeepUnread && c.FolderRole == bridge.RoleInbox && !c.Seen:
		d.verdict = verdictUnread
	case !f.due(c, delay, now, o.Backfill):
		d.verdict = verdictWaiting
	case f.retryingAt(c.MessageID, now):
		d.verdict = verdictRetrying
	default:
		d.verdict = verdictFile
	}
	return d
}

// due reports whether the delay has passed. Normally the delay counts from the moment sully first saw
// the message, so mail that arrived while sully was off still gets its moment in the Inbox. A backfill
// is about mail sully saw for the first time all at once, long after it came: there the delay counts
// from the moment the message arrived. Old mail is then due at once, and a rule's own delay ("starred
// mail waits 7 days") still protects what arrived lately.
func (f *Filer) due(c store.Candidate, delay time.Duration, now time.Time, backfill bool) bool {
	from := c.FirstSeenAt
	if backfill || from.IsZero() {
		from = c.Received
	}
	return !from.Add(delay).After(now)
}
