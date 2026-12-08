package review

import (
	"fmt"
	"strings"
)

// A review is built from a catalog of sections, like the daily brief. Every section is on unless the
// settings leave it out (`review.skip`), and the sections always come in the catalog's order, under
// the same headings, so that one year's review can be laid beside the next.

// Section is one part of a review.
type Section struct {
	ID    string // what `review.skip` calls it: "by-month"
	Title string // its heading
	About string // one plain line saying what it shows
}

// The sections of a review, by id.
const (
	SectionMoney         = "money"
	SectionByMonth       = "by-month"
	SectionByCategory    = "by-category"
	SectionMerchants     = "merchants"
	SectionBiggest       = "biggest"
	SectionRefunds       = "refunds"
	SectionSubscriptions = "subscriptions"
	SectionTravel        = "travel"
	SectionDeliveries    = "deliveries"
	SectionPeople        = "people"
	SectionWork          = "work"
	SectionInbox         = "inbox"
	SectionAccountant    = "for-your-accountant"
	SectionNextYear      = "next-year"
)

var catalog = []Section{
	{SectionMoney, "Money", "What you spent and what came back, in each currency"},
	{SectionByMonth, "By month", "A table of the months, with a bar for each and what drove it"},
	{SectionByCategory, "By category", "Spending by category, each one's share, and the change from the year before"},
	{SectionMerchants, "Where it went", "The merchants that got the most"},
	{SectionBiggest, "Biggest single purchases", "The largest purchases of the year, each with a link to its receipt"},
	{SectionRefunds, "Refunds and returns", "Money that came back, and returns still waiting for a refund"},
	{SectionSubscriptions, "Subscriptions", "What is active, what started, what was cancelled, and price rises"},
	{SectionTravel, "Travel", "Trips, flights and hotel nights"},
	{SectionDeliveries, "Deliveries", "Delivery notices and returns"},
	{SectionPeople, "People", "Who wrote most, who you answer fastest, who is new, who is still waiting"},
	{SectionWork, "Work", "Mail from the domains you work with, attachments and signature notices"},
	{SectionInbox, "Your inbox", "The busiest and quietest months, bulk mail, and newsletters never opened"},
	{SectionAccountant, "For your accountant", "Receipts that may matter at tax time. Not tax advice"},
	{SectionNextYear, "Looking ahead", "Renewals due early next year"},
}

// moneyGroup are the sections printed under the "Money" heading.
var moneyGroup = map[string]bool{
	SectionMoney: true, SectionByMonth: true, SectionByCategory: true, SectionMerchants: true, SectionBiggest: true, SectionRefunds: true,
}

// Catalog lists every section of a review, in the order a review prints them.
func Catalog() []Section {
	return append([]Section(nil), catalog...)
}

// Recipe says which sections a review has. The zero Recipe has them all.
type Recipe struct {
	skip map[string]bool
}

// NewRecipe makes a recipe that leaves the named sections out. A name that is not a section is an
// error that lists the names that are.
func NewRecipe(skip []string) (Recipe, error) {
	known := map[string]bool{}
	ids := make([]string, 0, len(catalog))
	for _, s := range catalog {
		known[s.ID] = true
		ids = append(ids, s.ID)
	}
	r := Recipe{skip: map[string]bool{}}
	for _, name := range skip {
		id := strings.NewReplacer("_", "-", " ", "-").Replace(strings.ToLower(strings.TrimSpace(name)))
		if id == "" {
			continue
		}
		if !known[id] {
			return Recipe{}, fmt.Errorf("%q is not a section of the review. The sections are: %s", name, strings.Join(ids, ", "))
		}
		r.skip[id] = true
	}
	return r, nil
}

// Has reports whether the review has the section.
func (r Recipe) Has(id string) bool {
	return !r.skip[id]
}

// Sections lists the sections the review has, in order.
func (r Recipe) Sections() []Section {
	out := make([]Section, 0, len(catalog))
	for _, s := range catalog {
		if r.Has(s.ID) {
			out = append(out, s)
		}
	}
	return out
}

// Hints says what each section holds, by its heading, for the page's contents list.
func Hints() map[string]string {
	out := make(map[string]string, len(catalog))
	for _, s := range catalog {
		out[s.Title] = s.About
	}
	out["Other currencies"] = "The money tables again, for each currency other than your main one"
	out["Amounts with no currency"] = "Receipts that named no currency, so sully could not tell which money they were in"
	return out
}
