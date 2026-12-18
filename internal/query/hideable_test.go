package query

import "testing"

// R-CUR-6 and step 5, part 2: "hideable" is the narrow set a person's own filter or rule may keep out of
// the Inbox. Mail is hideable when a list header says it came from a list (List-Unsubscribe, List-Id,
// or Precedence bulk or list; decided 18 December 2026) and nothing about it looks like mail a person
// needs to see: a sign-in code, a receipt, a delivery or a booking. Auto-Submitted alone does not
// count, since alerts carry it.
func TestIsHideable(t *testing.T) {
	unsub := ListHeaders{ListUnsubscribe: "<https://news.example.com/u?x=1>"}
	cases := []struct {
		name     string
		h        ListHeaders
		subject  string
		from     string
		hideable bool
	}{
		{"a newsletter with a way out", unsub, "This week in gardening", "letters@news.example.com", true},
		{"a store's sale", unsub, "Up to 40% off ends tonight", "offers@shop.example.com", true},
		{"a build notice with a list name only", ListHeaders{ListID: "owner/repo <repo.owner.github.com>", Precedence: "list"},
			"Run failed: build on main", "notifications@github.com", true},
		{"mail marked bulk", ListHeaders{Precedence: "bulk"}, "Your monthly update", "update@club.example.org", true},
		{"a sign-in code from a no-reply sender", ListHeaders{AutoSubmitted: "auto-generated"},
			"Your verification code is 123456", "no-reply@accounts.example.com", false},
		{"a sign-in code that also offers a way out", unsub, "Your verification code", "no-reply@app.example.com", false},
		{"a receipt with an unsubscribe link", unsub, "Your receipt from Example Coffee", "receipts@coffee.example.com", false},
		{"an order notice from an orders@ address", unsub, "Thanks for shopping with us", "orders@shop.example.com", false},
		{"a sale that mentions orders", unsub, "Free shipping on orders over $50", "offers@shop.example.com", true},
		{"a sign-in code that also says sale", unsub, "Your sale login code", "no-reply@shop.example.com", false},
		{"a receipt from a store@ address", unsub, "Your receipt", "store@shop.example.com", false},
		{"a shipping notice", unsub, "Your package has shipped", "updates@shop.example.com", false},
		{"a booking", unsub, "Your hotel reservation is confirmed", "stay@hotel.example.com", false},
		{"Precedence junk is not a list", ListHeaders{Precedence: "junk"}, "Hello", "someone@example.net", false},
		{"no list header at all", ListHeaders{}, "Weekly digest", "digest@news.example.com", false},
		{"a person's mail", ListHeaders{}, "Lunch on Friday?", "sam@example.net", false},
	}
	for _, c := range cases {
		if got := IsHideable(c.h, c.subject, c.from); got != c.hideable {
			t.Errorf("%s: IsHideable = %v, want %v", c.name, got, c.hideable)
		}
	}
}

// Hideable mail is always bulk, and bulk mail is not always hideable. The newsletter and promotion kinds
// are not inside hideable either: a newsletter with no list header, or a sale whose subject also looks
// like a receipt, is in the view and not hideable. docs/inbox.md says so ("the rule hides less than the
// newsletters view shows").
func TestHideableAndTheOtherSets(t *testing.T) {
	type mail struct {
		h             ListHeaders
		subject, from string
	}
	unsub := ListHeaders{ListUnsubscribe: "<mailto:u@news.example.com>"}
	all := []mail{
		{unsub, "This week in gardening", "letters@news.example.com"},
		{ListHeaders{ListID: "club <club.example.org>"}, "Meeting notes", "board@club.example.org"},
		{ListHeaders{AutoSubmitted: "auto-generated"}, "Your verification code", "no-reply@accounts.example.com"},
		{ListHeaders{}, "Your sign-in code", "noreply@app.example.com"},
		{ListHeaders{}, "The Friday newsletter", "noreply@letters.example.com"},
		{ListHeaders{}, "Sale: 20% off everything", "noreply@shop.example.com"},
		{ListHeaders{}, "Lunch?", "sam@example.net"},
	}
	var newsletterNotHideable, promotionNotHideable, bulkNotHideable bool
	for _, m := range all {
		bulk := IsBulk(m.h.Bulk(), m.from)
		hide := IsHideable(m.h, m.subject, m.from)
		if hide && !bulk {
			t.Errorf("%q is hideable but not bulk", m.subject)
		}
		bulkNotHideable = bulkNotHideable || (bulk && !hide)
		newsletterNotHideable = newsletterNotHideable || (IsNewsletter(bulk, m.h.FromList(), 2, m.subject, m.from) && !hide)
		promotionNotHideable = promotionNotHideable || (IsPromotion(bulk, m.subject, m.from) && !hide)
	}
	if !bulkNotHideable || !newsletterNotHideable || !promotionNotHideable {
		t.Errorf("the fixtures should show bulk (%v), newsletter (%v) and promotion (%v) mail that is not hideable",
			bulkNotHideable, newsletterNotHideable, promotionNotHideable)
	}
}

// ListHeaders.Bulk is the Go twin of schema.HeaderBulk; FromList is the narrower "a list sent it".
func TestListHeaders(t *testing.T) {
	cases := []struct {
		h              ListHeaders
		bulk, fromList bool
	}{
		{ListHeaders{}, false, false},
		{ListHeaders{ListID: "x <x.example.com>"}, true, true},
		{ListHeaders{ListUnsubscribe: "<mailto:u@example.com>"}, true, true},
		{ListHeaders{Precedence: "Bulk"}, true, true},
		{ListHeaders{Precedence: "list"}, true, true},
		{ListHeaders{Precedence: "junk"}, true, false},
		{ListHeaders{AutoSubmitted: "auto-generated"}, true, false},
		{ListHeaders{AutoSubmitted: "no"}, false, false},
	}
	for _, c := range cases {
		if c.h.Bulk() != c.bulk || c.h.FromList() != c.fromList {
			t.Errorf("%+v: Bulk %v FromList %v, want %v %v", c.h, c.h.Bulk(), c.h.FromList(), c.bulk, c.fromList)
		}
	}
}

// Schools and public offices never become a filter: their notices are among the four groups that
// always reach the Inbox (decided 18 December 2026). A non-profit's .org list is not a school.
func TestSchoolDomain(t *testing.T) {
	for domain, want := range map[string]bool{
		"district.k12.example.us": true,
		"mail.university.edu":     true,
		"city.gov":                true,
		"oxford.ac.uk":            true,
		"lincoln.school.example":  true,
		"news.example.org":        false,
		"shop.example.com":        false,
	} {
		if got := SchoolDomain(domain); got != want {
			t.Errorf("SchoolDomain(%q) = %v, want %v", domain, got, want)
		}
	}
}
