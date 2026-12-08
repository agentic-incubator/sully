// Package recipe holds the brief's section catalog and everything worked out from it: which sections
// a person's settings turn on, in what order, with which options and how long, and the writing
// instructions the model gets for exactly that choice.
//
// Nobody edits a prompt by hand. The person picks sections in the settings file ([brief] and its
// tables), FromConfig checks the choice and turns it into a Recipe, and Recipe.Prompt assembles the
// instructions from the templates in templates/.
//
// The idea of one fixed prompt with fixed headings comes from willy (MIT, same owner); the catalog,
// the options and the assembly are sully's.
package recipe

import (
	"strconv"
	"strings"
)

// The sections, by the names used in the settings file.
const (
	AtAGlance        = "at-a-glance"
	NeedsYou         = "needs-you"
	Deadlines        = "deadlines"
	Calendar         = "calendar"
	WaitingOn        = "waiting-on"
	Money            = "money"
	Subscriptions    = "subscriptions"
	Threads          = "threads"
	People           = "people"
	Travel           = "travel"
	Deliveries       = "deliveries"
	Attachments      = "attachments"
	Newsletters      = "newsletters"
	Code             = "code"
	Security         = "security"
	Unsubscribe      = "unsubscribe"
	NoUnsubscribe    = "no-unsubscribe"
	Filed            = "filed"
	SuggestedReplies = "suggested-replies"
	HeadsUp          = "heads-up"
)

// Who writes a section. Sections sully writes are worked out in Go from counts and from the guard, so
// no mail text can change them.
const (
	ByModel = "model"
	BySully = "sully"
)

// Option types, as shown by `sully brief sections`.
const (
	TypeList     = "list"     // a list of text: ["*@acme.example", "partner@example.com"]
	TypeBool     = "bool"     // true or false
	TypeDuration = "duration" // a length of time in quotes: "14d"
	TypeWait     = "wait"     // a length of time in quotes, or "until answered"
	TypeNumber   = "number"   // a number: 12.5
	TypeInt      = "int"      // a whole number: 8
	TypeChoice   = "choice"   // one of the allowed values
	TypeText     = "text"     // any text
)

// UntilAnswered is the value of waiting-on.after that lists every unanswered thread in every brief,
// until someone answers it.
const UntilAnswered = "until answered"

// Newsletter modes.
const (
	ModeHeadlines = "headlines"
	ModeCount     = "count"
	ModeOff       = "off"
)

// OptionInfo describes one option of a section.
type OptionInfo struct {
	Name    string   `json:"name"`
	Type    string   `json:"type"`              // list, bool, duration, number, int, choice or text
	Default string   `json:"default"`           // as it would be written in the settings file; "" = none
	Allowed []string `json:"allowed,omitempty"` // for a choice, and for lists with fixed values
	About   string   `json:"about"`
}

// SectionInfo describes one section of the catalog, for `sully brief sections`.
type SectionInfo struct {
	Name      string       `json:"name"`       // the name used in brief.skip, brief.order and [brief.<name>]
	Heading   string       `json:"heading"`    // the heading in the brief, without its count
	Shows     string       `json:"shows"`      // what the section shows
	Options   []OptionInfo `json:"options"`    // empty when the section has none
	Default   string       `json:"default"`    // "on", "on, as headlines", "always on", "coming later"
	CanSkip   bool         `json:"can_skip"`   // false for heads-up
	Available bool         `json:"available"`  // false for a section that has not shipped yet
	WrittenBy string       `json:"written_by"` // "model", or "sully" for parts worked out in Go
}

// option is an OptionInfo with its default as a value.
type option struct {
	OptionInfo
	def any // []string, bool, string, float64 or int64
}

type entry struct {
	SectionInfo
	options []option
}

// AttachmentKinds are the values brief.attachments.types accepts: the kinds package query sorts files into.
var AttachmentKinds = []string{"pdf", "image", "document", "spreadsheet", "presentation", "archive", "calendar", "audio", "video", "other"}

// catalog is the design's table, in the built-in order. heads-up is last and always on.
var catalog = []entry{
	{SectionInfo: SectionInfo{Name: AtAGlance, Heading: "At a glance", Default: "on", CanSkip: true, Available: true, WrittenBy: ByModel,
		Shows: "Three lines on top: counts, the one thing that matters most, what was filed"}},
	{SectionInfo: SectionInfo{Name: NeedsYou, Heading: "Needs you", Default: "on", CanSkip: true, Available: true, WrittenBy: ByModel,
		Shows: "Direct mail with a question or request, threads waiting on your reply, mail from VIPs"},
		options: []option{
			{OptionInfo{Name: "vip", Type: TypeList, About: "People whose mail always comes first: an address, a pattern like *@acme.example, or a domain"}, []string{}},
			{OptionInfo{Name: "include_cc", Type: TypeBool, Default: "false", About: "Also list mail you were only copied on"}, false},
		}},
	{SectionInfo: SectionInfo{Name: Deadlines, Heading: "Dates and deadlines", Default: "on", CanSkip: true, Available: true, WrittenBy: ByModel,
		Shows: "Meetings, due dates and expiries found in the mail, as real dates"},
		options: []option{
			{OptionInfo{Name: "horizon", Type: TypeDuration, Default: "14d", About: "How far ahead a date may be and still be listed"}, "14d"},
		}},
	{SectionInfo: SectionInfo{Name: Calendar, Heading: "Calendar", Default: "on", CanSkip: true, Available: true, WrittenBy: BySully,
		Shows: "Meeting invitations, updates, cancellations and replies, one a line, with who sent them and a link; their .ics files leave Attachments"}},
	{SectionInfo: SectionInfo{Name: WaitingOn, Heading: "Waiting on", Default: "on", CanSkip: true, Available: true, WrittenBy: ByModel,
		Shows: "Threads where you wrote last and nobody has answered"},
		options: []option{
			{OptionInfo{Name: "after", Type: TypeWait, Default: "3d", About: "How long without an answer before a thread is listed, once, in the brief that covers that moment. \"until answered\" lists every unanswered thread in every brief until someone answers"}, "3d"},
		}},
	{SectionInfo: SectionInfo{Name: Money, Heading: "Money", Default: "on", CanSkip: true, Available: true, WrittenBy: BySully,
		Shows: "Receipts, invoices, charges and refunds, one a line, each amount with a link to the mail it came from"},
		options: []option{
			{OptionInfo{Name: "min_amount", Type: TypeNumber, Default: "0", About: "Leave out amounts smaller than this"}, float64(0)},
			{OptionInfo{Name: "totals", Type: TypeBool, Default: "true", About: "End the section with a line of totals"}, true},
		}},
	{SectionInfo: SectionInfo{Name: Subscriptions, Heading: "Subscriptions", Default: "on", CanSkip: true, Available: true, WrittenBy: ByModel,
		Shows: "New subscriptions, renewals coming up, price changes"},
		options: []option{
			{OptionInfo{Name: "renewals_within", Type: TypeDuration, Default: "14d", About: "How soon a renewal must be due to be listed"}, "14d"},
		}},
	{SectionInfo: SectionInfo{Name: Threads, Heading: "Threads that moved", Default: "on", CanSkip: true, Available: true, WrittenBy: ByModel,
		Shows: "Conversations that moved, a line each"},
		options: []option{
			{OptionInfo{Name: "max", Type: TypeInt, Default: "0", About: "The most conversations to list; 0 = as many as the brief's length allows"}, int64(0)},
		}},
	{SectionInfo: SectionInfo{Name: People, Heading: "New people", Default: "on", CanSkip: true, Available: true, WrittenBy: ByModel,
		Shows: "New senders who look personal or are customers, not bulk"},
		options: []option{
			{OptionInfo{Name: "domains", Type: TypeList, About: "Domains of customers: a new sender from one of them is always listed"}, []string{}},
		}},
	{SectionInfo: SectionInfo{Name: Travel, Heading: "Travel", Default: "on", CanSkip: true, Available: true, WrittenBy: ByModel,
		Shows: "Bookings, check-ins, itinerary changes"}},
	{SectionInfo: SectionInfo{Name: Deliveries, Heading: "Deliveries", Default: "on", CanSkip: true, Available: true, WrittenBy: ByModel,
		Shows: "Shipped, out for delivery, return-by dates"}},
	{SectionInfo: SectionInfo{Name: Attachments, Heading: "Attachments", Default: "on", CanSkip: true, Available: true, WrittenBy: BySully,
		Shows: "Files received, one a line, with who sent them and a link; logos, tracking pictures and other images made by machines are left out"},
		options: []option{
			{OptionInfo{Name: "types", Type: TypeList, Allowed: AttachmentKinds, About: "Only these kinds of file; empty = every kind"}, []string{}},
		}},
	{SectionInfo: SectionInfo{Name: Newsletters, Heading: "Newsletters", Default: "on, as headlines", CanSkip: true, Available: true, WrittenBy: BySully,
		Shows: "Bulk mail, one line for each sender with how many came and the latest headline; or a count; or left out"},
		options: []option{
			{OptionInfo{Name: "mode", Type: TypeChoice, Default: ModeHeadlines, Allowed: []string{ModeHeadlines, ModeCount, ModeOff}, About: "Headlines, only a count, or nothing"}, ModeHeadlines},
		}},
	{SectionInfo: SectionInfo{Name: Code, Heading: "Code", Default: "on", CanSkip: true, Available: true, WrittenBy: BySully,
		Shows: "Mail from GitHub, GitLab and Bitbucket, one line for each repository: pull requests, issues, failed runs, releases and Dependabot"}},
	{SectionInfo: SectionInfo{Name: Security, Heading: "Security", Default: "on", CanSkip: true, Available: true, WrittenBy: ByModel,
		Shows: "Sign-ins, password resets, new devices"}},
	{SectionInfo: SectionInfo{Name: Unsubscribe, Heading: "Unsubscribe", Default: "on", CanSkip: true, Available: true, WrittenBy: BySully,
		Shows: "The lists and services that mailed you in the brief's span of time, A to Z, each with the unsubscribe link from its newest mail"}},
	{SectionInfo: SectionInfo{Name: NoUnsubscribe, Heading: "Can't unsubscribe", Default: "on", CanSkip: true, Available: true, WrittenBy: BySully,
		Shows: "The lists and services that mailed you in the brief's span of time and gave no way to unsubscribe, A to Z, each with a link to its newest mail. It sits under Unsubscribe when both are shown"}},
	{SectionInfo: SectionInfo{Name: Filed, Heading: "Filed", Default: "on", CanSkip: true, Available: true, WrittenBy: BySully,
		Shows: "How much went into which month folder, Inbox and Sent, and what a rule kept back"}},
	{SectionInfo: SectionInfo{Name: SuggestedReplies, Heading: "Suggested replies", Default: "coming later", CanSkip: true, Available: false, WrittenBy: ByModel,
		Shows: "A short suggested answer under each Needs you item"},
		options: []option{
			{OptionInfo{Name: "tone", Type: TypeText, About: "How the suggested answers should sound"}, ""},
		}},
	{SectionInfo: SectionInfo{Name: HeadsUp, Heading: "Heads-up", Default: "always on", CanSkip: false, Available: true, WrittenBy: BySully,
		Shows: "Mail that looked like instructions to an AI, and links that were removed. Always included, last"}},
}

// Sections lists the catalog in its built-in order, for `sully brief sections`.
func Sections() []SectionInfo {
	out := make([]SectionInfo, len(catalog))
	for i, e := range catalog {
		info := e.SectionInfo
		info.Options = make([]OptionInfo, len(e.options))
		for j, o := range e.options {
			info.Options[j] = o.OptionInfo
			info.Options[j].Allowed = append([]string(nil), o.Allowed...)
		}
		out[i] = info
	}
	return out
}

// Names lists the section names in the built-in order.
func Names() []string {
	out := make([]string, len(catalog))
	for i, e := range catalog {
		out[i] = e.Name
	}
	return out
}

func find(name string) (entry, bool) {
	for _, e := range catalog {
		if e.Name == name {
			return e, true
		}
	}
	return entry{}, false
}

// Heading writes a section heading with its count, the way every brief shows it: "Needs you (3)".
// A count of zero or less leaves the heading bare.
func Heading(heading string, count int) string {
	if count <= 0 {
		return heading
	}
	return heading + " (" + strconv.Itoa(count) + ")"
}

// BareHeading strips what a model may add to a heading: a count in brackets, a colon, bold marks.
// "**Needs you (3):**" becomes "Needs you".
func BareHeading(heading string) string {
	h := strings.TrimSpace(strings.NewReplacer("*", "", "_", " ", "`", "").Replace(heading))
	h = strings.TrimRight(h, ": ")
	if i := strings.LastIndex(h, "("); i > 0 && strings.HasSuffix(h, ")") {
		if _, err := strconv.Atoi(strings.TrimSpace(h[i+1 : len(h)-1])); err == nil {
			h = h[:i]
		}
	}
	return strings.Join(strings.Fields(strings.TrimRight(h, ": ")), " ")
}

// Hints says what each section holds, by its heading, for the page's contents list.
func Hints() map[string]string {
	out := make(map[string]string, len(catalog))
	for _, e := range catalog {
		out[e.Heading] = e.Shows
	}
	return out
}
