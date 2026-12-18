package main

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/atomicfile"
	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/query"
	"github.com/agentic-incubator/sully/internal/store"
	"github.com/agentic-incubator/sully/internal/view"
)

// The Gmail filter file (step 5, part 3). `sully subs --gmail-filters <file>` writes, for each Gmail
// account, a file the person can load with Gmail's "Import filters". Each filter skips the Inbox and
// applies a label named for its family, so the person sees what was kept out and can find sully's
// filters again. sully never imports it and never changes a filter: the person does, in Gmail.
//
// Gmail filters cannot see headers, so the file names senders: one search term per sender domain, or
// per mailing list for mail a person writes to a group. A sender is left out when any of its mail ever
// looked like mail a person needs to see (a code, a receipt, a delivery, a booking), when it is on the
// keep list, or when it is a school or a public office.

// gmailFamilyNames are the seven families, in the order the file and the command list them (decided
// 18 December 2026).
var gmailFamilyNames = []string{"Newsletters", "Promotions", "Developer", "Community", "Jobs", "Product news", "Other lists"}

// gmailFilterCap is the longest search text one filter is given. Gmail is reported to stop near 1,500
// characters; this keeps a margin until a live import confirms it.
const gmailFilterCap = 1400

// gitHubTerm keeps GitHub's notices out of the Inbox except those that ask something of the person.
// GitHub copies each notice to an address naming its reason ("Email notification headers" in GitHub's
// docs); decided 18 December 2026.
const gitHubTerm = "from:notifications@github.com -cc:review_requested@noreply.github.com -cc:mention@noreply.github.com " +
	"-cc:team_mention@noreply.github.com -cc:assign@noreply.github.com -cc:security_alert@noreply.github.com"

// filterMail is one received message, as planGmailFilters reads it.
type filterMail struct {
	From     string
	Subject  string
	Headers  query.ListHeaders
	Answered bool // the person has written to this sender
	InInbox  bool // in the Inbox now
}

// filterFamily is one family's filters: its search terms, and how many senders and how many messages
// now in the Inbox they cover.
type filterFamily struct {
	Name    string
	Label   string
	Terms   []string
	Senders int
	InInbox int
}

// sender gathers one address's mail.
type sender struct {
	email, domain string
	mail          []filterMail
	listIDs       map[string]bool
	inInbox       int
}

// usable reports whether every message from s may be hidden by a filter on its address or domain.
func (s *sender) usable(keep []string) bool {
	if s.domain == "" || query.CompanyDomain(s.domain) == "" || query.SchoolDomain(s.domain) || onList(keep, s.email) {
		return false
	}
	hideable := false
	for _, m := range s.mail {
		if m.Answered || query.NeedsSeeing(m.Subject, m.From) {
			return false
		}
		hideable = hideable || query.IsHideable(m.Headers, m.Subject, m.From)
	}
	return hideable
}

// personal reports whether s looks like a person: an address anyone can have, or one the person wrote to.
func (s *sender) personal() bool {
	if query.CompanyDomain(s.domain) == "" {
		return true
	}
	return slices.ContainsFunc(s.mail, func(m filterMail) bool { return m.Answered })
}

// planGmailFilters groups the senders of hideable mail into families and writes their search terms.
func planGmailFilters(mail []filterMail, s *view.Set) []filterFamily {
	list := func(name string) []string { l, _ := s.List(name); return l }
	keep := list("keep")
	familyLists := []struct{ family, list string }{
		{"Developer", "dev"}, {"Jobs", "jobs"}, {"Community", "community"}, {"Product news", "product"},
	}

	senders := map[string]*sender{}
	var order []string
	for _, m := range mail {
		email := strings.ToLower(strings.TrimSpace(m.From))
		if email == "" {
			continue
		}
		sd, ok := senders[email]
		if !ok {
			sd = &sender{email: email, domain: strings.ToLower(bridge.DomainOf(email)), listIDs: map[string]bool{}}
			senders[email] = sd
			order = append(order, email)
		}
		sd.mail = append(sd.mail, m)
		if m.InInbox {
			sd.inInbox++
		}
		if id := bareListID(m.Headers.ListID); id != "" {
			sd.listIDs[id] = true
		}
	}

	familyOf := func(domain string, mails []filterMail) string {
		for _, fl := range familyLists {
			if onList(list(fl.list), "x@"+domain) {
				return fl.family
			}
		}
		promo, news := 0, 0
		for _, m := range mails {
			bulk := query.IsBulk(m.Headers.Bulk(), m.From)
			if query.IsPromotion(bulk, m.Subject, m.From) {
				promo++
			} else if query.IsNewsletter(bulk, m.Headers.FromList(), len(mails), m.Subject, m.From) {
				news++
			}
		}
		switch {
		case promo > 0 && promo >= news:
			return "Promotions"
		case news > 0:
			return "Newsletters"
		}
		return "Other lists"
	}

	type covered struct {
		family  string
		senders map[string]bool
		inInbox int
	}
	terms := map[string]*covered{}
	add := func(term, family string, sds ...*sender) {
		if !safeTerm(term) {
			return // an address or list name with odd characters could add search words: leave it out
		}
		c, ok := terms[term]
		if !ok {
			c = &covered{family: family, senders: map[string]bool{}}
			terms[term] = c
		}
		for _, sd := range sds {
			if !c.senders[sd.email] {
				c.senders[sd.email] = true
				c.inInbox += sd.inInbox
			}
		}
	}

	// GitHub: one term with its exceptions, whatever its notices' subjects say.
	if gh, ok := senders["notifications@github.com"]; ok && slices.ContainsFunc(gh.mail, func(m filterMail) bool { return m.Headers.FromList() }) {
		add(gitHubTerm, "Developer", gh)
	}

	// Who goes by the list's name: a person (an address anyone can have, or one the person wrote to),
	// or a sender whose list sits on another company's domain, or a list several companies write to.
	listCompanies := map[string]map[string]bool{}
	for _, email := range order {
		sd := senders[email]
		for id := range sd.listIDs {
			if listCompanies[id] == nil {
				listCompanies[id] = map[string]bool{}
			}
			listCompanies[id][query.CompanyDomain(sd.domain)] = true
		}
	}
	byList := func(sd *sender) bool {
		if sd.personal() {
			return true
		}
		own := query.CompanyDomain(sd.domain)
		for id := range sd.listIDs {
			if query.CompanyDomain(bridge.DomainOf("x@"+id)) != own || len(listCompanies[id]) > 1 {
				return true
			}
		}
		return false
	}

	var everyone []*sender // every sender but GitHub, which has its own term
	fromOK := map[string]bool{}
	for _, email := range order {
		sd := senders[email]
		if query.CompanyDomain(sd.domain) == "github.com" {
			continue
		}
		everyone = append(everyone, sd)
		if byList(sd) {
			if listUsable(sd, keep) {
				ids := make([]string, 0, len(sd.listIDs))
				for id := range sd.listIDs {
					ids = append(ids, id)
				}
				sort.Strings(ids)
				family := familyOf(sd.domain, sd.mail)
				if family == "Other lists" && sd.personal() {
					family = "Community"
				}
				for _, id := range ids {
					add("list:"+id, family, sd)
				}
			}
			continue // never by address: their own mail must reach the Inbox
		}
		fromOK[email] = sd.usable(keep)
	}

	// under reports whether domain d is d itself or one of its subdomains of root.
	under := func(d, root string) bool { return d == root || strings.HasSuffix(d, "."+root) }
	// domainOK: a from:d term catches every subdomain of d, so every sender seen under d must be one a
	// filter may hide, no keep address may sit under d, and d is no school.
	domainOK := func(d string) bool {
		if query.SchoolDomain(d) || onList(keep, "x@"+d) {
			return false
		}
		for _, e := range keep {
			// "boss@id.example", "*@id.example" and a bare "id.example" all name the domain after any @.
			kd := strings.TrimPrefix(strings.ToLower(e[strings.LastIndex(e, "@")+1:]), "*.")
			if kd != "" && under(kd, d) {
				return false
			}
		}
		any := false
		for _, sd := range everyone {
			if under(sd.domain, d) {
				if !fromOK[sd.email] {
					return false
				}
				any = true
			}
		}
		return any
	}
	mailUnder := func(d string) ([]*sender, []filterMail) {
		var sds []*sender
		var mails []filterMail
		for _, sd := range everyone {
			if under(sd.domain, d) && fromOK[sd.email] {
				sds = append(sds, sd)
				mails = append(mails, sd.mail...)
			}
		}
		return sds, mails
	}

	byParent := map[string][]string{}
	for _, sd := range everyone {
		if !fromOK[sd.email] {
			continue
		}
		parent := query.CompanyDomain(sd.domain)
		if !slices.Contains(byParent[parent], sd.domain) {
			byParent[parent] = append(byParent[parent], sd.domain)
		}
	}
	parents := make([]string, 0, len(byParent))
	for p := range byParent {
		parents = append(parents, p)
	}
	sort.Strings(parents)
	for _, parent := range parents {
		domains := byParent[parent]
		sort.Strings(domains)
		if len(domains) >= 2 && domainOK(parent) {
			sds, mails := mailUnder(parent)
			add("from:"+parent, familyOf(parent, mails), sds...)
			continue
		}
		for _, d := range domains {
			if domainOK(d) {
				sds, mails := mailUnder(d)
				add("from:"+d, familyOf(d, mails), sds...)
				continue
			}
			// The domain catches too much: name its usable senders one by one.
			for _, sd := range everyone {
				if sd.domain == d && fromOK[sd.email] {
					add("from:"+sd.email, familyOf(d, sd.mail), sd)
				}
			}
		}
	}

	var out []filterFamily
	for _, name := range gmailFamilyNames {
		f := filterFamily{Name: name, Label: "sully/" + name}
		seen := map[string]bool{}
		for term, c := range terms {
			if c.family != name {
				continue
			}
			f.Terms = append(f.Terms, term)
			f.InInbox += c.inInbox
			for e := range c.senders {
				seen[e] = true
			}
		}
		if len(f.Terms) == 0 {
			continue
		}
		sort.Strings(f.Terms)
		f.Senders = len(seen)
		out = append(out, f)
	}
	return out
}

// listUsable reports whether a person's mail to a group may be hidden by the list's name: it is list
// mail and none of it looks like mail a person needs to see.
func listUsable(sd *sender, keep []string) bool {
	if onList(keep, sd.email) || query.SchoolDomain(sd.domain) {
		return false
	}
	for _, m := range sd.mail {
		if m.Headers.ListID != "" && query.NeedsSeeing(m.Subject, m.From) {
			return false
		}
	}
	return true
}

// bareListID is the list's own id from a List-Id header: "Garden club <garden-club.groups.example.org>"
// gives "garden-club.groups.example.org".
func bareListID(h string) string {
	h = strings.TrimSpace(h)
	if i := strings.LastIndex(h, "<"); i >= 0 {
		if j := strings.Index(h[i:], ">"); j > 0 {
			h = h[i+1 : i+j]
		}
	}
	h = strings.ToLower(strings.TrimSpace(h))
	if strings.ContainsAny(h, " \t()\"") {
		return ""
	}
	return h
}

// onList reports whether an address is on a list of addresses ("a@b.example"), address patterns
// ("*@b.example") and domains ("b.example", which also covers its subdomains).
func onList(list []string, email string) bool {
	email = strings.ToLower(strings.TrimSpace(email))
	domain := strings.ToLower(bridge.DomainOf(email))
	for _, e := range list {
		e = strings.ToLower(strings.TrimSpace(e))
		switch {
		case strings.HasPrefix(e, "*@"):
			if domain == e[2:] {
				return true
			}
		case strings.Contains(e, "@"):
			if email == e {
				return true
			}
		case e != "":
			if domain == e || strings.HasSuffix(domain, "."+e) {
				return true
			}
		}
	}
	return false
}

// gmailFiltersXML writes the families as the file Gmail's "Import filters" reads: an Atom feed with one
// entry per filter. A family's terms are joined as (a) OR (b), several filters to a family when they
// would pass gmailFilterCap. The time stamp comes from now, so the same families give the same bytes.
func gmailFiltersXML(fams []filterFamily, now time.Time) []byte {
	stamp := now.UTC().Format(time.RFC3339)
	var b bytes.Buffer
	b.WriteString("<?xml version='1.0' encoding='UTF-8'?>\n")
	b.WriteString("<feed xmlns='http://www.w3.org/2005/Atom' xmlns:apps='http://schemas.google.com/apps/2006'>\n")
	b.WriteString("  <title>Mail Filters</title>\n")
	fmt.Fprintf(&b, "  <id>tag:mail.google.com,2008:filters:sully</id>\n  <updated>%s</updated>\n", stamp)
	b.WriteString("  <author><name>sully</name></author>\n")
	n := 0
	for _, f := range fams {
		for _, chunk := range chunkTerms(f.Terms) {
			n++
			b.WriteString("  <entry>\n    <category term='filter'></category>\n    <title>Mail Filter</title>\n")
			fmt.Fprintf(&b, "    <id>tag:mail.google.com,2008:filter:sully%d</id>\n    <updated>%s</updated>\n    <content></content>\n", n, stamp)
			prop(&b, "hasTheWord", chunk)
			prop(&b, "label", f.Label)
			prop(&b, "shouldArchive", "true")
			prop(&b, "sizeOperator", "s_sl")
			prop(&b, "sizeUnit", "s_smb")
			b.WriteString("  </entry>\n")
		}
	}
	b.WriteString("</feed>\n")
	return b.Bytes()
}

func prop(b *bytes.Buffer, name, value string) {
	var v bytes.Buffer
	_ = xml.EscapeText(&v, []byte(value))
	fmt.Fprintf(b, "    <apps:property name='%s' value='%s'/>\n", name, strings.ReplaceAll(v.String(), "'", "&#39;"))
}

// chunkTerms joins terms as (a) OR (b), starting a new filter before one would pass gmailFilterCap.
func chunkTerms(terms []string) []string {
	var out []string
	cur := ""
	for _, t := range terms {
		part := "(" + t + ")"
		switch {
		case cur == "":
			cur = part
		case len(cur)+len(" OR ")+len(part) <= gmailFilterCap:
			cur += " OR " + part
		default:
			out = append(out, cur)
			cur = part
		}
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}

// gmailFilterPaths gives each Gmail account its file: the path as given when there is one account, and
// otherwise the account's address put in before the extension ("filters.xml" becomes
// "filters-dana@example.com.xml").
func gmailFilterPaths(path string, accounts []string) map[string]string {
	out := map[string]string{}
	if len(accounts) == 1 {
		out[accounts[0]] = path
		return out
	}
	ext := filepath.Ext(path)
	base := strings.TrimSuffix(path, ext)
	for _, a := range accounts {
		out[a] = base + "-" + a + ext
	}
	return out
}

// runGmailFilters is `sully subs --gmail-filters FILE`: it reads the index on its read-only handle,
// writes one filter file per Gmail account, and lists each family with how many senders it covers.
func runGmailFilters(ctx context.Context, a *app, l *lookup, path string) error {
	accounts, err := l.db.Accounts(ctx)
	if err != nil {
		return err
	}
	var gmail []store.Account
	var emails []string
	for _, acct := range accounts {
		if acct.Enabled && acct.Provider == bridge.ProviderGmail {
			gmail = append(gmail, acct)
			emails = append(emails, acct.Email)
		}
	}
	if len(gmail) == 0 {
		return errors.New("sully works with no Gmail account, so there are no Gmail filters to write. Outlook needs one rule instead: see docs/inbox.md")
	}
	paths := gmailFilterPaths(path, emails)
	views := viewSet(l.cfg)
	for i, acct := range gmail {
		rows, err := l.db.SenderMails(ctx, acct.ID)
		if err != nil {
			return err
		}
		mail := make([]filterMail, 0, len(rows))
		for _, r := range rows {
			mail = append(mail, filterMail{
				From: r.From, Subject: r.Subject, Answered: r.Answered, InInbox: r.InInbox,
				Headers: query.ListHeaders{ListID: r.ListID, ListUnsubscribe: r.ListUnsubscribe, Precedence: r.Precedence, AutoSubmitted: r.AutoSubmitted},
			})
		}
		fams := planGmailFilters(mail, views)
		file := paths[acct.Email]
		if err := atomicfile.Write(file, gmailFiltersXML(fams, a.now()), 0o600); err != nil {
			return fmt.Errorf("could not write %s: %w", file, err)
		}
		if i > 0 {
			a.out("\n")
		}
		a.out("%s: wrote %s\n", acct.Email, file)
		if len(fams) == 0 {
			a.out("  No sender is safe to filter yet. Run `sully sync` after more mail arrives, then try again.\n")
			continue
		}
		for _, f := range fams {
			a.out("  %-13s %s, %s in the Inbox now (label %s)\n", f.Name, count(f.Senders, "sender"), count(f.InInbox, "message"), f.Label)
			for _, term := range f.Terms {
				a.out("      %s\n", term)
			}
		}
	}
	a.out("\nTo use a file: in Gmail on the web, open Settings > See all settings > Filters and Blocked Addresses >\n" +
		"Import filters, choose the file, untick any family you want to keep in the Inbox, and create the filters.\n" +
		"Phone alerts stop for mail a filter keeps out of the Inbox. sully imports nothing itself.\n" +
		"sully knows banks, meeting apps and people's messages only by a short list: check each sender above.\n")
	return nil
}

// termValue is what may follow from: or list: in a filter: a plain address, domain or list name.
// Anything else (spaces, quotes, brackets, a leading dash) could change what Gmail searches for.
var termValue = regexp.MustCompile(`^[a-z0-9][a-z0-9._%+-]*(@[a-z0-9][a-z0-9.-]*)?$`)

// safeTerm reports whether a term is sully's fixed GitHub term or one plain from: or list: value.
func safeTerm(term string) bool {
	if term == gitHubTerm {
		return true
	}
	for _, op := range []string{"from:", "list:"} {
		if v, ok := strings.CutPrefix(term, op); ok {
			return termValue.MatchString(v)
		}
	}
	return false
}
