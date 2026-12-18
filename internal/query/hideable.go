package query

import "strings"

// ListHeaders are the headers that say a list or a machine sent a message, as the index keeps them.
type ListHeaders struct {
	ListID          string
	ListUnsubscribe string
	Precedence      string
	AutoSubmitted   string
}

// Bulk is the Go twin of schema.HeaderBulk: a list name, a way to unsubscribe, Precedence bulk, list or
// junk, or Auto-Submitted with any value but "no".
func (h ListHeaders) Bulk() bool {
	if h.FromList() || strings.EqualFold(strings.TrimSpace(h.Precedence), "junk") {
		return true
	}
	a := strings.TrimSpace(h.AutoSubmitted)
	return a != "" && !strings.EqualFold(a, "no")
}

// FromList reports whether a list header says a mailing list sent the message: List-Unsubscribe,
// List-Id, or Precedence bulk or list. Auto-Submitted alone does not count, since alerts and sign-in
// codes carry it.
func (h ListHeaders) FromList() bool {
	if strings.TrimSpace(h.ListID) != "" || strings.TrimSpace(h.ListUnsubscribe) != "" {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(h.Precedence)) {
	case "bulk", "list":
		return true
	}
	return false
}

// NeedsSeeing reports whether a message looks like mail a person needs to see: a sign-in code or
// security notice, a receipt, a delivery or a booking, by its subject or its sender's address. A
// subject that reads as an offer does not count ("free shipping on orders over $50" is a sale, not a
// receipt; decided 18 December 2026). Only the subject is read for that, and never for a security notice.
func NeedsSeeing(subject, fromEmail string) bool {
	// The subject alone decides: a receipt from an address like store@ must still count.
	if !securitySignal.match(subject, fromEmail) && (promotionSignal.matchSubject(subject) || percentOff.MatchString(words(subject))) {
		return false
	}
	for _, s := range []signal{securitySignal, receiptSignal, deliverySignal, travelSignal} {
		if s.match(subject, fromEmail) {
			return true
		}
	}
	return false
}

// IsHideable reports whether a person's own filter or rule may keep this message out of the Inbox
// (step 5, R-CUR-6): a list header says a list sent it, and nothing about it looks like mail a person
// needs to see. Hideable mail is always bulk; bulk mail is not always hideable, and neither are the
// newsletter and promotion kinds, which are guesses that need no list header.
func IsHideable(h ListHeaders, subject, fromEmail string) bool {
	return h.FromList() && !NeedsSeeing(subject, fromEmail)
}

// SchoolDomain reports whether a domain belongs to a school or a public office (.edu, .k12, .ac, .gov,
// .mil, .school, .sch). Their notices always reach the Inbox (decided 18 December 2026). A non-profit's
// .org is not one: many ordinary mailing lists write from .org.
func SchoolDomain(domain string) bool {
	labels := strings.Split(strings.ToLower(strings.TrimSuffix(strings.TrimSpace(domain), ".")), ".")
	for i, l := range labels {
		if i == 0 {
			continue
		}
		switch l {
		case "edu", "k12", "ac", "gov", "govt", "mil", "school", "sch":
			return true
		}
	}
	return false
}
