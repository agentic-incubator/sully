package view

import (
	"slices"
	"strings"
)

// Facts are what a view may know about one message: the facts sully's index holds, never its text.
type Facts struct {
	From       string   // the sender's address
	FromDomain string   // the sender's domain
	To         []string // every address it was sent to, copies included
	Subject    string
	ListID     string // the mailing list's own name, as the List-ID header gives it
	Labels     []string
	Account    string // the account's address
	Provider   string // gmail, outlook or other
	FolderPath string
	FolderRole string // inbox, sent, archive, all, other ...
	Sent       bool   // the person sent it
	Unread     bool
	Flagged    bool
	Answered   bool
	Files      []File   // attachments, inline images left out
	Kinds      []string // the kinds of mail it is (Kinds)
	Open       string   // "waiting", "needs-you" or ""
	Sender     []string // what sully knows about the sender: answered, new, unopened
}

// File is one attached file: its name and its kind (AttachmentKinds, or "other").
type File struct {
	Name string
	Kind string
}

// Needs says which of the costlier facts a view reads, so that only those are loaded.
type Needs struct {
	To, Labels, Files, Open, Sender bool
	// Kinds is set when the view asks for a kind of mail. Files and Sender are set with it when a kind it
	// asks for is read from them: invitation from the attached files, subscription from the sender.
	Kinds bool
}

func (n *Needs) add(o Needs) {
	n.Kinds = n.Kinds || o.Kinds
	n.To = n.To || o.To
	n.Labels = n.Labels || o.Labels
	n.Files = n.Files || o.Files
	n.Open = n.Open || o.Open
	n.Sender = n.Sender || o.Sender
}

// Matcher decides whether a message's facts fit a view: every top-level condition holds, at least one
// [[view.any]] block holds (when there are any), the message is in at least one view it uses (when it
// uses any), and [view.except] does not hold.
type Matcher struct {
	all    cond
	any    []cond
	except *cond
	uses   []*Matcher
}

// Match reports whether a message fits. Mail is received only unless the view or a view it uses says
// otherwise with direction.
func (m *Matcher) Match(f Facts) bool {
	if !m.setsDirection() && f.Sent {
		return false
	}
	return m.match(f)
}

func (m *Matcher) match(f Facts) bool {
	if !m.all.match(f) {
		return false
	}
	if len(m.any) > 0 && !slices.ContainsFunc(m.any, func(c cond) bool { return c.match(f) }) {
		return false
	}
	if len(m.uses) > 0 && !slices.ContainsFunc(m.uses, func(u *Matcher) bool { return u.Match(f) }) {
		return false
	}
	return m.except == nil || !m.except.match(f)
}

// setsDirection reports whether the view says anything about sent mail, so the "received only" default
// does not apply. Only the view's own keys and the views it uses count: [[view.any]] and
// [view.except] narrow mail, they do not widen it. open = "waiting" counts: the message that waits for
// an answer is the person's own.
func (m *Matcher) setsDirection() bool {
	return m.all.Direction != "" || m.all.Open == OpenWaiting || slices.ContainsFunc(m.uses, (*Matcher).setsDirection)
}

// Needs lists the costlier facts the view reads.
func (m *Matcher) Needs() Needs {
	n := m.all.needs()
	for _, c := range m.any {
		n.add(c.needs())
	}
	if m.except != nil {
		n.add(m.except.needs())
	}
	for _, u := range m.uses {
		n.add(u.Needs())
	}
	return n
}

// empty reports whether the conditions say nothing about which mail.
func (c cond) empty() bool { return c.Empty() }

// cond is Conditions with every @list written out.
type cond struct{ Conditions }

func (c cond) needs() Needs {
	return Needs{
		Kinds:  len(c.Kind) > 0,
		To:     len(c.To) > 0,
		Labels: len(c.Label) > 0,
		Files:  c.HasAttachment != nil || len(c.AttachmentKind) > 0 || len(c.AttachmentName) > 0 || slices.Contains(c.Kind, KindInvitation),
		Open:   c.Open != "",
		Sender: c.Sender != "" || slices.Contains(c.Kind, KindSubscription) || slices.Contains(c.Kind, KindNewsletter),
	}
}

func (c cond) match(f Facts) bool {
	switch {
	case len(c.From) > 0 && !matchAddress(c.From, f.From):
		return false
	case len(c.To) > 0 && !slices.ContainsFunc(f.To, func(a string) bool { return matchAddress(c.To, a) }):
		return false
	case len(c.Company) > 0 && !matchCompany(c.Company, f.FromDomain):
		return false
	case len(c.Subject) > 0 && !MatchAny(c.Subject, f.Subject):
		return false
	case len(c.ListID) > 0 && !MatchAny(c.ListID, listIDForms(f.ListID)...):
		return false
	case len(c.Label) > 0 && !MatchAny(c.Label, f.Labels...):
		return false
	case len(c.Account) > 0 && !matchAccount(c.Account, f):
		return false
	case len(c.Folder) > 0 && !matchFolder(c.Folder, f):
		return false
	case c.Direction == "received" && f.Sent, c.Direction == "sent" && !f.Sent:
		return false
	case len(c.Kind) > 0 && !slices.ContainsFunc(c.Kind, func(k string) bool { return slices.Contains(f.Kinds, k) }):
		return false
	case c.Unread != nil && *c.Unread != f.Unread,
		c.Flagged != nil && *c.Flagged != f.Flagged,
		c.Answered != nil && *c.Answered != f.Answered,
		c.HasAttachment != nil && *c.HasAttachment != (len(f.Files) > 0):
		return false
	case len(c.AttachmentKind) > 0 && !slices.ContainsFunc(f.Files, func(x File) bool { return slices.Contains(c.AttachmentKind, x.Kind) }):
		return false
	case len(c.AttachmentName) > 0 && !slices.ContainsFunc(f.Files, func(x File) bool { return MatchAny(c.AttachmentName, x.Name) }):
		return false
	case c.Open != "" && c.Open != f.Open:
		return false
	case c.Sender != "" && !slices.Contains(f.Sender, c.Sender):
		return false
	}
	return true
}

// matchAddress matches an address against patterns. An entry with no @ and no * names a company, so
// "fabrikam.example" in a list is anyone at fabrikam.example or below it.
func matchAddress(patterns []string, address string) bool {
	address = strings.ToLower(strings.TrimSpace(address))
	if address == "" {
		return false
	}
	_, domain, _ := strings.Cut(address, "@")
	for _, p := range patterns {
		if !strings.ContainsAny(p, "@*") {
			if underDomain(p, domain) {
				return true
			}
			continue
		}
		if Match(p, address) {
			return true
		}
	}
	return false
}

// matchCompany matches the sender's domain. A plain domain covers the domains below it:
// "fabrikam.example" is also "news.fabrikam.example". An address in a list stands for its domain.
func matchCompany(patterns []string, domain string) bool {
	if strings.TrimSpace(domain) == "" {
		return false
	}
	for _, p := range patterns {
		if i := strings.LastIndex(p, "@"); i >= 0 {
			p = p[i+1:]
		}
		if strings.Contains(p, "*") {
			if Match(p, domain) {
				return true
			}
			continue
		}
		if underDomain(p, domain) {
			return true
		}
	}
	return false
}

// underDomain reports whether domain is parent or a domain below it.
func underDomain(parent, domain string) bool {
	parent = strings.ToLower(strings.Trim(strings.TrimSpace(parent), "."))
	domain = strings.ToLower(strings.Trim(strings.TrimSpace(domain), "."))
	return parent != "" && (domain == parent || strings.HasSuffix(domain, "."+parent))
}

func matchAccount(patterns []string, f Facts) bool {
	for _, p := range patterns {
		if strings.EqualFold(strings.TrimSpace(p), f.Provider) || Match(p, f.Account) {
			return true
		}
	}
	return false
}

// folderKinds are the words folder takes besides a folder's name, and the folder roles each covers.
// Gmail's All Mail is where Gmail keeps archived mail, so "archive" covers it.
var folderKinds = map[string][]string{
	"inbox":   {"inbox"},
	"sent":    {"sent"},
	"archive": {"archive", "all"},
}

func matchFolder(patterns []string, f Facts) bool {
	for _, p := range patterns {
		if roles, ok := folderKinds[strings.ToLower(strings.TrimSpace(p))]; ok {
			if slices.Contains(roles, f.FolderRole) {
				return true
			}
			continue
		}
		if Match(p, f.FolderPath) {
			return true
		}
	}
	return false
}

// listIDForms returns a List-ID header as written and, when it has the usual "Name <id>" shape, the
// bare id as well, so a view can name either.
func listIDForms(header string) []string {
	if strings.TrimSpace(header) == "" {
		return nil
	}
	forms := []string{header}
	if open := strings.LastIndex(header, "<"); open >= 0 {
		if end := strings.Index(header[open:], ">"); end > 0 {
			forms = append(forms, header[open+1:open+end])
		}
	}
	return forms
}
