// Package view reads, checks and matches views: named, saved ways of looking at mail. A view is
// conditions, a period, and how to group the result. It never moves or changes mail.
//
// The package is pure: it holds no index and reads no message. It turns the [[view]] blocks of the
// settings file (and the curated ones sully ships, written the same way) into Views, says in plain words
// what is wrong with a broken one, and decides whether one message's facts fit a view. internal/query
// loads those facts from the index and runs the lookup.
//
// A view cannot test the text inside a message and cannot ask a model anything. Every condition is on
// facts the index already holds: who sent it, to whom, the subject, the mailing list, labels, the
// folder, the marks the mail app keeps, attached file names, and the kinds of mail sully recognises
// with fixed rules.
package view

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/period"
)

// Kinds of mail a view may ask for, in the order the settings reference lists them.
const (
	KindPersonal     = "personal"
	KindBulk         = "bulk"
	KindReceipt      = "receipt"
	KindSecurity     = "security"
	KindTravel       = "travel"
	KindDelivery     = "delivery"
	KindSubscription = "subscription"
	KindInvitation   = "invitation"
	KindNewsletter   = "newsletter"
	KindPromotion    = "promotion"
)

// Kinds lists every kind of mail, in order.
var Kinds = []string{
	KindPersonal, KindBulk, KindReceipt, KindSecurity, KindTravel, KindDelivery,
	KindSubscription, KindInvitation, KindNewsletter, KindPromotion,
}

// AttachmentKinds are the kinds of attached file a view may ask for.
var AttachmentKinds = []string{"pdf", "image", "document", "spreadsheet", "presentation", "archive", "calendar", "audio", "video"}

// Ways to group a view's mail.
const (
	GroupNone    = "none"
	GroupSender  = "sender"
	GroupCompany = "company"
	GroupList    = "list"
)

// The two kinds of open conversation: you wrote last and wait for an answer, or someone waits on you.
const (
	OpenWaiting  = "waiting"
	OpenNeedsYou = "needs-you"
)

// GroupBys lists every grouping, in the order the settings reference lists them.
var GroupBys = []string{period.ByYear, period.ByMonth, period.ByWeek, period.ByDay, GroupSender, GroupCompany, GroupList, GroupNone}

// Directions, sorts, open loops and what sully knows about a sender.
var (
	Directions = []string{"received", "sent", "both"}
	Sorts      = []string{"newest", "oldest"}
	Opens      = []string{OpenWaiting, OpenNeedsYou}
	SenderIs   = []string{"answered", "new", "unopened"}
)

// DefaultLimit is how many messages a group shows when a view sets no limit.
const DefaultLimit = 100

// Conditions say which mail. Several values in one key mean any of them; several keys mean all of them.
// A zero Conditions matches every message.
type Conditions struct {
	From           []string `json:"from,omitempty"`
	To             []string `json:"to,omitempty"`
	Company        []string `json:"company,omitempty"`
	Subject        []string `json:"subject,omitempty"`
	ListID         []string `json:"list_id,omitempty"`
	Label          []string `json:"label,omitempty"`
	Account        []string `json:"account,omitempty"`
	Folder         []string `json:"folder,omitempty"`
	Direction      string   `json:"direction,omitempty"`
	Kind           []string `json:"kind,omitempty"`
	Unread         *bool    `json:"unread,omitempty"`
	Flagged        *bool    `json:"flagged,omitempty"`
	Answered       *bool    `json:"answered,omitempty"`
	HasAttachment  *bool    `json:"has_attachment,omitempty"`
	AttachmentKind []string `json:"attachment_kind,omitempty"`
	AttachmentName []string `json:"attachment_name,omitempty"`
	Open           string   `json:"open,omitempty"`
	Sender         string   `json:"sender,omitempty"`
}

// Empty reports whether the conditions say nothing about which mail.
func (c Conditions) Empty() bool {
	return len(c.From)+len(c.To)+len(c.Company)+len(c.Subject)+len(c.ListID)+len(c.Label)+len(c.Account)+
		len(c.Folder)+len(c.Kind)+len(c.AttachmentKind)+len(c.AttachmentName) == 0 &&
		c.Direction == "" && c.Unread == nil && c.Flagged == nil && c.Answered == nil && c.HasAttachment == nil &&
		c.Open == "" && c.Sender == ""
}

// View is one view, as written in the settings file or shipped with sully.
type View struct {
	Name  string   `json:"name"`
	About string   `json:"about,omitempty"`
	Use   []string `json:"use,omitempty"`
	Conditions
	Except  *Conditions  `json:"except,omitempty"`
	Any     []Conditions `json:"any,omitempty"`
	When    string       `json:"when,omitempty"`
	GroupBy string       `json:"group_by,omitempty"`
	Sort    string       `json:"sort,omitempty"`
	Limit   int          `json:"limit,omitempty"`
	Brief   bool         `json:"brief,omitempty"`
	Curated bool         `json:"curated"`
}

// The keys of a [[view]] block, by what they are.
var (
	nameKeys  = []string{"name", "about", "use"}
	whichKeys = []string{
		"from", "to", "company", "subject", "list_id", "label", "account", "folder", "direction", "kind",
		"unread", "flagged", "answered", "has_attachment", "attachment_kind", "attachment_name", "open", "sender",
	}
	howKeys   = []string{"when", "group_by", "sort", "limit", "brief"}
	shapeKeys = []string{"except", "any"}
)

// Keys lists every key a [[view]] block may hold.
func Keys() []string { return slices.Concat(nameKeys, whichKeys, howKeys, shapeKeys) }

// WhichKeys lists the keys that say which mail: the ones [view.except] and [[view.any]] take.
func WhichKeys() []string { return slices.Clone(whichKeys) }

// parser reads one raw block and collects what is wrong with it.
type parser struct {
	view     string
	problems []string
}

func (p *parser) problem(format string, args ...any) {
	p.problems = append(p.problems, fmt.Sprintf("view %q: ", p.view)+fmt.Sprintf(format, args...))
}

// Parse reads one [[view]] block as the TOML decoder gives it. A block with problems is still returned
// as far as it could be read; the caller skips it.
func Parse(raw map[string]any) (View, []string) {
	name, _ := raw["name"].(string)
	name = strings.TrimSpace(name)
	p := &parser{view: name}
	if name == "" {
		label := "A view"
		if _, ok := raw["name"]; ok {
			label = "A view's name"
		}
		p.problems = append(p.problems, label+" is missing: every [[view]] needs a name, like name = \"school\".")
		p.view = "(no name)"
	}
	v := View{Name: name}
	for _, key := range sortedKeys(raw) {
		value := raw[key]
		switch key {
		case "name":
			if _, ok := value.(string); !ok {
				p.problem("name must be text in quotes.")
			}
		case "about":
			v.About = p.text(key, value)
		case "use":
			v.Use = p.list(key, value)
		case "when":
			v.When = p.text(key, value)
			if v.When != "" {
				if _, err := period.Parse(v.When, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), period.Default()); err != nil {
					p.problem("%s", err)
				}
			}
		case "group_by":
			v.GroupBy = p.choice(key, value, GroupBys)
		case "sort":
			v.Sort = p.choice(key, value, Sorts)
		case "limit":
			n, ok := value.(int64)
			if !ok || n < 1 || n > 10000 {
				p.problem("limit must be a whole number of messages, like 20.")
			}
			v.Limit = int(n)
		case "brief":
			if b := p.boolean(key, value); b != nil {
				v.Brief = *b
			}
		case "except":
			table, ok := value.(map[string]any)
			if !ok {
				p.problem("except must be a table: write [view.except] on its own line, with the conditions under it.")
				continue
			}
			c := p.conditions(table, "[view.except]")
			v.Except = &c
		case "any":
			tables, ok := value.([]map[string]any)
			if !ok {
				p.problem("any must be one or more tables: write [[view.any]] on its own line, with the conditions under it.")
				continue
			}
			for _, table := range tables {
				v.Any = append(v.Any, p.conditions(table, "[[view.any]]"))
			}
		default:
			if slices.Contains(whichKeys, key) {
				p.condition(&v.Conditions, key, value)
				continue
			}
			p.unknown(key, Keys())
		}
	}
	return v, p.problems
}

// conditions reads the "which mail" keys of an except or any table.
func (p *parser) conditions(table map[string]any, where string) Conditions {
	var c Conditions
	for _, key := range sortedKeys(table) {
		if !slices.Contains(whichKeys, key) {
			p.unknownIn(key, where)
			continue
		}
		p.condition(&c, key, table[key])
	}
	return c
}

func (p *parser) condition(c *Conditions, key string, value any) {
	switch key {
	case "from":
		c.From = p.list(key, value)
	case "to":
		c.To = p.list(key, value)
	case "company":
		c.Company = p.list(key, value)
	case "subject":
		c.Subject = p.list(key, value)
	case "list_id":
		c.ListID = p.list(key, value)
	case "label":
		c.Label = p.list(key, value)
	case "account":
		c.Account = p.list(key, value)
	case "folder":
		c.Folder = p.list(key, value)
	case "direction":
		c.Direction = p.choice(key, value, Directions)
	case "kind":
		for _, k := range p.list(key, value) {
			k = strings.ToLower(k)
			if !slices.Contains(Kinds, k) {
				p.problem("%q is not a kind of mail. The kinds are: %s.", k, strings.Join(Kinds, ", "))
				continue
			}
			c.Kind = append(c.Kind, k)
		}
	case "unread":
		c.Unread = p.boolean(key, value)
	case "flagged":
		c.Flagged = p.boolean(key, value)
	case "answered":
		c.Answered = p.boolean(key, value)
	case "has_attachment":
		c.HasAttachment = p.boolean(key, value)
	case "attachment_kind":
		for _, k := range p.list(key, value) {
			k = strings.ToLower(k)
			if !slices.Contains(AttachmentKinds, k) {
				p.problem("%q is not a kind of file. The kinds are: %s.", k, strings.Join(AttachmentKinds, ", "))
				continue
			}
			c.AttachmentKind = append(c.AttachmentKind, k)
		}
	case "attachment_name":
		c.AttachmentName = p.list(key, value)
	case "open":
		c.Open = p.choice(key, value, Opens)
	case "sender":
		c.Sender = p.choice(key, value, SenderIs)
	}
}

func (p *parser) text(key string, value any) string {
	s, ok := value.(string)
	if !ok {
		p.problem("%s must be text in quotes.", key)
	}
	return strings.TrimSpace(s)
}

// list reads one string or a list of strings.
func (p *parser) list(key string, value any) []string {
	var out []string
	switch v := value.(type) {
	case string:
		out = []string{v}
	case []any:
		for _, item := range v {
			s, ok := item.(string)
			if !ok {
				p.problem("%s must be text in quotes, or a list of them like [\"a\", \"b\"].", key)
				return nil
			}
			out = append(out, s)
		}
	case []string:
		out = v
	default:
		p.problem("%s must be text in quotes, or a list of them like [\"a\", \"b\"].", key)
		return nil
	}
	for i, s := range out {
		out[i] = strings.TrimSpace(s)
		if out[i] == "" {
			p.problem("%s has an empty value.", key)
			return nil
		}
	}
	return out
}

func (p *parser) choice(key string, value any, choices []string) string {
	s, ok := value.(string)
	s = strings.ToLower(strings.TrimSpace(s))
	if !ok || !slices.Contains(choices, s) {
		p.problem("%s must be one of %s.", key, strings.Join(choices, ", "))
		return ""
	}
	return s
}

func (p *parser) boolean(key string, value any) *bool {
	b, ok := value.(bool)
	if !ok {
		p.problem("%s must be true or false, without quotes.", key)
		return nil
	}
	return &b
}

func (p *parser) unknown(key string, known []string) {
	if near := nearest(key, known); near != "" {
		p.problem("%q is not a setting. Did you mean %q?", key, near)
		return
	}
	p.problem("%q is not a setting. The settings of a view are: %s.", key, strings.Join(known, ", "))
}

func (p *parser) unknownIn(key, where string) {
	if slices.Contains(nameKeys, key) || slices.Contains(howKeys, key) || slices.Contains(shapeKeys, key) {
		p.problem("%q belongs to the view itself, not to %s. Move it above %s.", key, where, where)
		return
	}
	if near := nearest(key, whichKeys); near != "" {
		p.problem("%q is not a setting of %s. Did you mean %q?", key, where, near)
		return
	}
	p.problem("%q is not a setting of %s. It takes: %s.", key, where, strings.Join(whichKeys, ", "))
}

// nearest is the known key a typing mistake most likely meant: one or two letters off.
func nearest(key string, known []string) string {
	best, bestDist := "", 3
	for _, k := range known {
		if d := distance(strings.ToLower(key), k); d < bestDist {
			best, bestDist = k, d
		}
	}
	return best
}

// distance is the number of letters to add, remove, change or swap to turn a into b.
func distance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev2 := make([]int, len(rb)+1)
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
			if i > 1 && j > 1 && ra[i-1] == rb[j-2] && ra[i-2] == rb[j-1] {
				cur[j] = min(cur[j], prev2[j-2]+1)
			}
		}
		prev2, prev, cur = prev, cur, prev2
	}
	return prev[len(rb)]
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
