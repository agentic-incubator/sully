package main

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/query"
	"github.com/agentic-incubator/sully/internal/view"
)

// Everything here is made up, except the public domains on the lists sully ships, which the tests read
// from those lists rather than name.

var filtersNow = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)

func curatedSet(t *testing.T) *view.Set {
	t.Helper()
	curated, lists := view.Curated()
	s := view.Load(view.Source{Curated: curated, ShippedLists: lists})
	if len(s.Problems) > 0 {
		t.Fatal(s.Problems)
	}
	return s
}

func firstOf(t *testing.T, s *view.Set, list string) string {
	t.Helper()
	entries, _ := s.List(list)
	for _, e := range entries {
		if !strings.ContainsAny(e, "*@") {
			return e
		}
	}
	t.Fatalf("the %s list has no plain domain", list)
	return ""
}

var unsub = query.ListHeaders{ListUnsubscribe: "<mailto:u@example.com>"}

// familyOf returns the family whose terms include term, or "".
func familyOf(fams []filterFamily, term string) string {
	for _, f := range fams {
		if slices.Contains(f.Terms, term) {
			return f.Name
		}
	}
	return ""
}

func allTerms(fams []filterFamily) []string {
	var out []string
	for _, f := range fams {
		out = append(out, f.Terms...)
	}
	return out
}

// Step 5, part 3: sully groups the senders of hideable mail into the seven families and writes one
// Gmail search term per sender, never one for mail a person needs to see.
func TestGmailFilterFamilies(t *testing.T) {
	s := curatedSet(t)
	jobs := firstOf(t, s, "jobs")
	keep := firstOf(t, s, "keep")
	mail := []filterMail{
		// A newsletter, twice from one subdomain; one copy is still in the Inbox.
		{From: "letters@news.gardening.example", Subject: "This week in gardening", Headers: unsub, InInbox: true},
		{From: "letters@news.gardening.example", Subject: "This week in gardening, again", Headers: unsub},
		// A store that writes from two subdomains, both only offers: the parent domain is used.
		{From: "offers@mail.shop.example", Subject: "Up to 40% off ends tonight", Headers: unsub},
		{From: "offers@deals.shop.example", Subject: "Flash sale today only", Headers: unsub},
		// A store whose receipts come from another subdomain: only the offers subdomain is named.
		{From: "news@news.store.example", Subject: "New arrivals just dropped", Headers: unsub},
		{From: "receipts@orders.store.example", Subject: "Your receipt", Headers: unsub},
		// A sign-in code from a no-reply sender: never a filter.
		{From: "no-reply@accounts.example.net", Subject: "Your verification code is 123456", Headers: query.ListHeaders{AutoSubmitted: "auto-generated"}},
		// An app that once sent an invoice: left out, though its other mail is hideable.
		{From: "updates@app.example.io", Subject: "What's new this month", Headers: unsub},
		{From: "updates@app.example.io", Subject: "Your invoice for December", Headers: unsub},
		// A code host's notice.
		{From: "notifications@github.com", Subject: "Run failed: build on main", Headers: query.ListHeaders{ListID: "owner/repo <repo.owner.github.com>", Precedence: "list"}},
		// A person writing to a group: matched by the list's name, never by their address.
		{From: "sam@gmail.com", Subject: "Plant swap on Saturday", Headers: query.ListHeaders{ListID: "Garden club <garden-club.groups.example.org>", ListUnsubscribe: "<mailto:leave@groups.example.org>"}},
		// A writer the person has answered: never a from: filter.
		{From: "alex@writer.example", Subject: "My weekly letter", Headers: unsub, Answered: true},
		// A school's notices, and a sender on the keep list: always reach the Inbox.
		{From: "notices@district.k12.example.us", Subject: "Snow day schedule", Headers: unsub},
		{From: "hello@" + keep, Subject: "You have a new message", Headers: unsub},
		// An account notice whose subject does not say "security": on the keep list.
		{From: "no-reply@google.com", Subject: "Review your account settings", Headers: unsub},
		// A job board.
		{From: "alerts@" + jobs, Subject: "New jobs for you", Headers: unsub},
	}
	fams := planGmailFilters(mail, s)

	names := map[string]bool{}
	for _, f := range fams {
		names[f.Name] = true
		if f.Label != "sully/"+f.Name {
			t.Errorf("%s: label %q", f.Name, f.Label)
		}
	}
	for name := range names {
		if !slices.Contains(gmailFamilyNames, name) {
			t.Errorf("%q is not one of the seven families", name)
		}
	}
	if len(gmailFamilyNames) != 7 {
		t.Errorf("%d families, want 7: %v", len(gmailFamilyNames), gmailFamilyNames)
	}

	want := map[string]string{
		"from:news.gardening.example": "Newsletters",
		"from:shop.example":           "Promotions",
		"from:news.store.example":     "Promotions",
		"from:notifications@github.com -cc:review_requested@noreply.github.com -cc:mention@noreply.github.com " +
			"-cc:team_mention@noreply.github.com -cc:assign@noreply.github.com -cc:security_alert@noreply.github.com": "Developer",
		"list:garden-club.groups.example.org": "",
		"from:" + jobs:                        "Jobs",
	}
	for term, family := range want {
		got := familyOf(fams, term)
		if got == "" || (family != "" && got != family) {
			t.Errorf("term %q is in family %q, want %q", term, got, family)
		}
	}
	for _, term := range allTerms(fams) {
		for _, never := range []string{"google.com", "orders.store", "accounts.example.net", "app.example.io", "sam@", "gmail.com", "writer.example", "k12", keep} {
			if strings.Contains(term, never) || term == "from:store.example" {
				t.Errorf("term %q names mail a person needs to see", term)
			}
		}
	}
	for _, f := range fams {
		if f.Name == "Newsletters" && (f.Senders != 1 || f.InInbox != 1) {
			t.Errorf("Newsletters: %d senders, %d in the Inbox now; want 1 and 1", f.Senders, f.InInbox)
		}
	}
}

// The file is what Gmail's "Import filters" reads: an Atom feed with one entry per filter. Each filter
// skips the Inbox and applies its family's label, stays under the length cap, and the same mail and
// clock give the same bytes.
func TestGmailFiltersXML(t *testing.T) {
	var many []string
	for i := range 300 {
		many = append(many, fmt.Sprintf("from:letters%03d.example", i))
	}
	fams := []filterFamily{
		{Name: "Newsletters", Label: "sully/Newsletters", Terms: many},
		{Name: "Developer", Label: "sully/Developer", Terms: []string{"from:notifications@github.com -cc:mention@noreply.github.com"}},
	}
	out := gmailFiltersXML(fams, filtersNow)
	if again := gmailFiltersXML(fams, filtersNow); !bytes.Equal(out, again) {
		t.Error("the same families and clock gave different files")
	}

	var feed struct {
		Entries []struct {
			Props []struct {
				Name  string `xml:"name,attr"`
				Value string `xml:"value,attr"`
			} `xml:"property"`
		} `xml:"entry"`
	}
	if err := xml.Unmarshal(out, &feed); err != nil {
		t.Fatalf("the file does not read as XML: %v\n%s", err, out)
	}
	seen := map[string]int{}
	for _, e := range feed.Entries {
		p := map[string]string{}
		for _, prop := range e.Props {
			p[prop.Name] = prop.Value
		}
		if p["shouldArchive"] != "true" || !strings.HasPrefix(p["label"], "sully/") {
			t.Errorf("a filter does not skip the Inbox and label: %v", p)
		}
		if n := len(p["hasTheWord"]); n == 0 || n > gmailFilterCap {
			t.Errorf("a filter is %d characters, cap %d", n, gmailFilterCap)
		}
		// Terms are joined as (a) OR (b): Gmail reads braces as "any word", which would break a
		// term with exceptions in it.
		for _, term := range strings.Split(p["hasTheWord"], " OR ") {
			seen[strings.TrimSuffix(strings.TrimPrefix(term, "("), ")")]++
		}
	}
	if len(feed.Entries) < 3 {
		t.Errorf("300 senders should need more than one filter, got %d entries", len(feed.Entries))
	}
	for _, f := range fams {
		for _, term := range f.Terms {
			if seen[term] != 1 {
				t.Errorf("term %q appears %d times, want once", term, seen[term])
			}
		}
	}
	if !bytes.Contains(out, []byte("2026-12-18T09:00:00Z")) {
		t.Error("the file's time stamp should come from sully's clock")
	}
}

// The golden file pins the exact text Gmail is given.
func TestGmailFiltersGolden(t *testing.T) {
	fams := []filterFamily{
		{Name: "Newsletters", Label: "sully/Newsletters", Terms: []string{"from:news.gardening.example"}},
		{Name: "Community", Label: "sully/Community", Terms: []string{"list:garden-club.groups.example.org"}},
	}
	got := gmailFiltersXML(fams, filtersNow)
	path := filepath.Join("testdata", "gmail-filters.golden.xml")
	if os.Getenv("SULLY_UPDATE_GOLDEN") != "" {
		if err := os.MkdirAll("testdata", 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (set SULLY_UPDATE_GOLDEN=1 to write it)", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("the file differs from %s:\n%s", path, got)
	}
}

// One file per Gmail account: with one, the path as given; with more, the account's address goes in
// before the extension.
func TestGmailFilterPaths(t *testing.T) {
	one := gmailFilterPaths("/tmp/x/filters.xml", []string{"dana@example.com"})
	if one["dana@example.com"] != "/tmp/x/filters.xml" || len(one) != 1 {
		t.Errorf("one account: %v", one)
	}
	two := gmailFilterPaths("/tmp/x/filters.xml", []string{"dana@example.com", "dana.home@example.com"})
	if two["dana@example.com"] != "/tmp/x/filters-dana@example.com.xml" || two["dana.home@example.com"] != "/tmp/x/filters-dana.home@example.com.xml" {
		t.Errorf("two accounts: %v", two)
	}
	if bare := gmailFilterPaths("filters", []string{"a@example.com", "b@example.com"}); bare["a@example.com"] != "filters-a@example.com" {
		t.Errorf("no extension: %v", bare)
	}
}

// `sully subs --gmail-filters <file>` reads only the index, writes the file, and prints each family
// with its sender count so the setup skill can offer "use, show the senders, or skip". It changes
// nothing in the mail app.
func TestSubsGmailFilters(t *testing.T) {
	w := newWorld(t)
	list := map[string]string{"List-Unsubscribe": "<https://northwind.example/unsubscribe?u=made-up>"}
	for i := range 3 {
		w.deliver(mail{subject: fmt.Sprint("This week at Northwind ", i), from: "letters@news.northwind.example", fromName: "Northwind",
			received: lastNovember.Add(time.Duration(i) * 24 * time.Hour), headers: list})
	}
	w.deliver(mail{subject: "Your sign-in code", from: "no-reply@accounts.fabrikam.example",
		received: lastNovember, headers: map[string]string{"Auto-Submitted": "auto-generated"}})
	w.ok("sync")

	file := filepath.Join(t.TempDir(), "filters.xml")
	res := w.showing(exitOK, "subs", "--gmail-filters", file)
	if !strings.Contains(res.stdout, "Newsletters") || !strings.Contains(res.stdout, "1 sender") {
		t.Errorf("subs --gmail-filters should list each family with its senders:\n%s", res.stdout)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("the filter file was not written: %v", err)
	}
	if !strings.Contains(string(data), "from:news.northwind.example") || strings.Contains(string(data), "fabrikam") {
		t.Errorf("the filter file:\n%s", data)
	}
	if strings.Contains(string(data), subjectSentinel) || strings.Contains(string(data), bodySentinel) {
		t.Error("the filter file holds mail text")
	}
}

// A domain term also catches every subdomain (step 0), so a domain is named only when nothing seen
// under it needs seeing, no address on the keep list sits under it, and no person writes from it.
// Otherwise the usable senders are named one address at a time.
func TestGmailFiltersNeverCatchMoreThanTheyShould(t *testing.T) {
	s := curatedSet(t)
	keepAddr := ""
	entries, _ := s.List("keep")
	for _, e := range entries {
		if strings.Contains(e, "@") && !strings.HasPrefix(e, "*@") {
			keepAddr = e
			break
		}
	}
	if keepAddr == "" {
		t.Fatal("the keep list names no single address")
	}
	keepDomain := keepAddr[strings.Index(keepAddr, "@")+1:]
	var mail []filterMail
	// A store with ten offers, one of which mentions orders: still a store's promotions.
	for i := range 9 {
		mail = append(mail, filterMail{From: "deals@email.bigstore.example", Subject: fmt.Sprintf("Flash sale %d: 30%% off", i), Headers: unsub})
	}
	mail = append(mail, filterMail{From: "deals@email.bigstore.example", Subject: "Free shipping on orders over $50", Headers: unsub})
	mail = append(mail,
		// The bare domain sends offers; a subdomain sends receipts.
		filterMail{From: "news@acme.example", Subject: "New arrivals just dropped", Headers: unsub},
		filterMail{From: "receipts@orders.acme.example", Subject: "Your receipt", Headers: unsub},
		// A domain whose messages from people (on the keep list) have not been seen yet.
		filterMail{From: "news@" + keepDomain, Subject: "This week's top stories", Headers: unsub},
		// A colleague seen only through a group list, and the company's own newsletter.
		filterMail{From: "pat@contoso.example", Subject: "Team lunch on Friday", Headers: query.ListHeaders{ListID: "<team-social.groups.example.org>"}},
		filterMail{From: "news@contoso.example", Subject: "The Contoso newsletter", Headers: unsub},
	)
	fams := planGmailFilters(mail, s)
	terms := allTerms(fams)
	if familyOf(fams, "from:email.bigstore.example") != "Promotions" {
		t.Errorf("the store with one sale that mentions orders is missing from Promotions: %v", terms)
	}
	for _, bad := range []string{"from:acme.example", "from:" + keepDomain, "from:contoso.example"} {
		if slices.Contains(terms, bad) {
			t.Errorf("%q would hide mail a person needs: %v", bad, terms)
		}
	}
	for _, good := range []string{"from:news@acme.example", "from:news@" + keepDomain, "from:news@contoso.example", "list:team-social.groups.example.org"} {
		if !slices.Contains(terms, good) {
			t.Errorf("%q is missing: %v", good, terms)
		}
	}
}

// A keep entry written as a bare domain (id.apple.com) also stops a term for its parent: a
// from:apple.com filter would hide it.
func TestGmailFiltersRespectBareKeepDomains(t *testing.T) {
	s := curatedSet(t)
	mail := []filterMail{
		{From: "news@email.apple.com", Subject: "New this week", Headers: unsub},
		{From: "offers@store.apple.com", Subject: "Save 20% today", Headers: unsub},
	}
	terms := allTerms(planGmailFilters(mail, s))
	if slices.Contains(terms, "from:apple.com") {
		t.Errorf("from:apple.com would hide id.apple.com, which the keep list names: %v", terms)
	}
	if !slices.Contains(terms, "from:email.apple.com") || !slices.Contains(terms, "from:store.apple.com") {
		t.Errorf("the two usable subdomains should be named on their own: %v", terms)
	}
}

// A fare sale with no offer words still reads as a booking, so its sender stays out: the safe side.
func TestGmailFiltersFareSale(t *testing.T) {
	s := curatedSet(t)
	mail := []filterMail{
		{From: "deals@air.example", Subject: "Fall sale: 30% off flights", Headers: unsub},
		{From: "fares@jet.example", Subject: "Flights as low as $35", Headers: unsub},
	}
	terms := allTerms(planGmailFilters(mail, s))
	if !slices.Contains(terms, "from:air.example") {
		t.Errorf("a fare sale with offer words should be hidden as a promotion: %v", terms)
	}
	if slices.Contains(terms, "from:jet.example") {
		t.Errorf("a fare notice with no offer words reads as a booking and should stay out: %v", terms)
	}
}

// A From address or List-Id with odd characters never becomes a term: it could add search words.
func TestGmailFiltersRefuseOddValues(t *testing.T) {
	for _, term := range []string{`from:a b@x.example`, `from:"x"@x.example`, `from:(x)@x.example`, `from:-x.example`,
		`from:x@x.example OR in:inbox`, `list:a{b}.example`, `subject:x`} {
		if safeTerm(term) {
			t.Errorf("safeTerm(%q) = true", term)
		}
	}
	for _, term := range []string{"from:news@shop.example", "from:mail.shop.example", "list:posts.garden.example", gitHubTerm} {
		if !safeTerm(term) {
			t.Errorf("safeTerm(%q) = false", term)
		}
	}
	mail := []filterMail{{From: `news@odd(x).example`, Subject: "Hello", Headers: unsub},
		{From: `pat@odd2.example`, Subject: "Hello", Headers: query.ListHeaders{ListID: `<a"b OR in:inbox>`}}}
	for _, term := range allTerms(planGmailFilters(mail, curatedSet(t))) {
		if strings.ContainsAny(term, `()" `) || strings.Contains(term, "odd(") {
			t.Errorf("an odd address or list name became a term: %q", term)
		}
	}
}
