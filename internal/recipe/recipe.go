package recipe

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/config"
)

// Recipe is one person's brief: the sections that are on, in order, each with its options and its
// share of the length budget.
type Recipe struct {
	Length string `json:"length"` // short, standard or detailed
	// Lines is how long the whole brief should be, in lines. A screen is about 40 lines, so the standard
	// 60 is "about one and a half screens".
	Lines    int       `json:"lines"`
	Sections []Section `json:"sections"` // in order; at-a-glance opens, heads-up closes
	// ViewShow is how many messages a view the person put in the brief (brief = true) lists before the
	// rest folds, and ViewWrite how many it keeps under the fold, like the lists sully writes.
	ViewShow  int `json:"view_show"`
	ViewWrite int `json:"view_write"`
}

// Section is one section of a recipe.
type Section struct {
	Name      string `json:"name"`
	Heading   string `json:"heading"`
	WrittenBy string `json:"written_by"` // "model" or "sully"
	// Show is how many items the Markdown brief lists before the rest folds into "and 12 more". Write is
	// how many the model may write: the HTML page keeps those under the fold. Both are 0 for a section
	// that is not a list.
	Show    int            `json:"show,omitempty"`
	Write   int            `json:"write,omitempty"`
	Options map[string]any `json:"options,omitempty"` // every option of the section, defaults filled in
}

// budget is what a length means.
type budget struct{ lines, show, write int }

var budgets = map[string]budget{
	config.LengthShort:    {lines: 30, show: 3, write: 6},
	config.LengthStandard: {lines: 60, show: 5, write: 10}, // about one and a half screens
	config.LengthDetailed: {lines: 120, show: 10, write: 20},
}

const seeSections = "run `sully brief sections` to see every section and its options"

// FromConfig turns the [brief] settings into a recipe, or says in plain words what is wrong with them.
//
//   - skip leaves sections out. heads-up can't be skipped.
//   - order is "default" or a list. Listed sections come first, in that order; the others follow in
//     their built-in order. A name sully does not know, or one listed twice, is an error. Two places
//     are fixed whatever the order says: at-a-glance opens the brief and heads-up is the last section.
//     The person's views with brief = true sit just before heads-up (package brief places them).
//   - length sets the line budgets.
//   - [brief.<section>] tables set options, which are checked against the catalog.
//
// suggested-replies is in the catalog but has not shipped: it is never part of a recipe, and settings
// that try to turn it on are refused.
func FromConfig(b config.Brief) (Recipe, error) {
	bud, ok := budgets[b.Length]
	if !ok {
		return Recipe{}, fmt.Errorf("brief.length must be one of %s, got %q", strings.Join(config.AllLengths, ", "), b.Length)
	}
	options, err := checkOptions(b.Sections)
	if err != nil {
		return Recipe{}, err
	}
	skip, err := checkSkip(b.Skip)
	if err != nil {
		return Recipe{}, err
	}
	names, err := ordered(b.Order)
	if err != nil {
		return Recipe{}, err
	}

	r := Recipe{Length: b.Length, Lines: bud.lines, ViewShow: bud.show, ViewWrite: bud.write}
	for _, name := range names {
		e, _ := find(name)
		if skip[name] || !e.Available {
			continue
		}
		s := Section{Name: e.Name, Heading: e.Heading, WrittenBy: e.WrittenBy, Options: options[name]}
		switch name {
		case AtAGlance:
			// one line from the model; sully writes the counts around it
		case Newsletters:
			switch s.Text("mode") {
			case ModeOff:
				continue
			case ModeCount:
				// one line with the count
			default:
				s.Show, s.Write = bud.show, bud.write // a line for each sender; the rest fold
			}
		case Money, Attachments, Calendar, Code, Unsubscribe, NoUnsubscribe:
			s.Show, s.Write = bud.show, bud.write // sully writes every line; past Show they fold
		case Threads:
			s.Show, s.Write = bud.show, bud.write
			if limit := s.Int("max"); limit > 0 {
				s.Show, s.Write = limit, limit // the person's own limit holds everywhere, the HTML page included
			}
		default:
			if e.WrittenBy == ByModel {
				s.Show, s.Write = bud.show, bud.write
			}
		}
		r.Sections = append(r.Sections, s)
	}
	return r, nil
}

// rhythmWrite is how many times the daily share a weekly or monthly brief's model may write in a
// section: a longer span has more worth listing, and what is past Show folds on the page.
var rhythmWrite = map[string]int{config.RhythmWeekly: 2, config.RhythmMonthly: 3}

// ForRhythm is the recipe for a weekly or monthly brief: the same sections, each showing as many
// items before its fold, with room for the model to write more under each fold. It has no length in
// lines: a long span is read with the folds, and no list gives up its first items to save space. The
// person's own max for Threads holds.
func (r Recipe) ForRhythm(rhythm string) Recipe {
	times := rhythmWrite[rhythm]
	if times <= 1 {
		return r
	}
	out := r
	out.Lines = 0
	out.Sections = slices.Clone(r.Sections)
	for i, s := range out.Sections {
		if s.WrittenBy != ByModel || s.Write == 0 || (s.Name == Threads && s.Int("max") > 0) {
			continue
		}
		out.Sections[i].Write = s.Write * times
	}
	return out
}

// checkSkip checks brief.skip.
func checkSkip(list []string) (map[string]bool, error) {
	skip := map[string]bool{}
	for _, name := range list {
		e, ok := find(name)
		switch {
		case name == retiredFiled:
			return nil, errFiledLeft("brief.skip")
		case !ok:
			return nil, fmt.Errorf("brief.skip has %q, which is not a section of the brief: %s", name, seeSections)
		case !e.CanSkip:
			return nil, fmt.Errorf("brief.skip can't include %s: it is the section that warns about mail that tried to instruct the AI", name)
		case skip[name]:
			return nil, fmt.Errorf("brief.skip lists %q twice", name)
		}
		skip[name] = true
	}
	return skip, nil
}

// ordered returns every section name in the order the brief uses them.
func ordered(order config.Order) ([]string, error) {
	listed := map[string]bool{}
	var first []string
	for i, name := range order {
		e, ok := find(name)
		switch {
		case name == retiredFiled:
			return nil, errFiledLeft("brief.order")
		case !ok:
			return nil, fmt.Errorf("brief.order has %q, which is not a section of the brief: %s", name, seeSections)
		case listed[name]:
			return nil, fmt.Errorf("brief.order lists %q twice", name)
		case !e.Available:
			return nil, fmt.Errorf("brief.order has %s, which is coming later and can't be turned on yet: leave it out", name)
		case name == HeadsUp && i != len(order)-1:
			return nil, fmt.Errorf("brief.order has %s in the middle, but it always comes last: leave it out of the list", HeadsUp)
		}
		listed[name] = true
		first = append(first, name)
	}
	var out, rest []string
	for _, name := range first {
		if !pinned(name) {
			out = append(out, name)
		}
	}
	for _, e := range catalog {
		if !listed[e.Name] && !pinned(e.Name) {
			rest = append(rest, e.Name)
		}
	}
	// at-a-glance opens the brief; heads-up closes it.
	return append(append(append([]string{AtAGlance}, out...), rest...), HeadsUp), nil
}

func pinned(name string) bool { return name == AtAGlance || name == HeadsUp }

// retiredFiled is the Filed section, which said what sully filed. It left the brief in 0.2.0, when
// sully stopped moving mail. A settings file that still names it loads without it (package config).
const retiredFiled = "filed"

func errFiledLeft(setting string) error {
	return fmt.Errorf("%s has \"filed\": Filed left the brief in 0.2.0, when sully stopped moving mail. "+
		"Leave it out; the line on top now says how much is in the Inbox", setting)
}

// checkOptions checks every [brief.<section>] table and returns each section's options with the
// defaults filled in.
func checkOptions(set config.Sections) (map[string]map[string]any, error) {
	names := make([]string, 0, len(set))
	for name := range set {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		e, ok := find(name)
		if !ok {
			return nil, fmt.Errorf("the settings have a table [brief.%s], but %q is not a section of the brief: %s", name, name, seeSections)
		}
		if !e.Available && len(set[name]) > 0 {
			return nil, fmt.Errorf("[brief.%s] can't be used yet: %s is coming later and can't be turned on. Remove that table from the settings", name, name)
		}
		keys := make([]string, 0, len(set[name]))
		for key := range set[name] {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			if _, ok := e.option(key); !ok {
				return nil, fmt.Errorf("brief.%s has no option %q: %s", name, key, e.optionHelp())
			}
		}
	}

	out := map[string]map[string]any{}
	for _, e := range catalog {
		if len(e.options) == 0 {
			continue
		}
		values := map[string]any{}
		for _, o := range e.options {
			values[o.Name] = o.def
			raw, isSet := set[e.Name][o.Name]
			if !isSet {
				continue
			}
			v, err := o.check(raw)
			if err != nil {
				return nil, fmt.Errorf("brief.%s.%s %w", e.Name, o.Name, err)
			}
			values[o.Name] = v
		}
		out[e.Name] = values
	}
	return out, nil
}

func (e entry) option(name string) (option, bool) {
	for _, o := range e.options {
		if o.Name == name {
			return o, true
		}
	}
	return option{}, false
}

func (e entry) optionHelp() string {
	if len(e.options) == 0 {
		return "this section has no options"
	}
	names := make([]string, len(e.options))
	for i, o := range e.options {
		names[i] = o.Name
	}
	return "its options are " + strings.Join(names, ", ")
}

// checkDuration reads a length of time: text like "14d", or the number 0.
func checkDuration(v any, wrong string) (any, error) {
	if n, ok := asInt(v); ok && n == 0 {
		return "0", nil
	}
	s, ok := v.(string)
	if !ok {
		return nil, errors.New(wrong)
	}
	d, err := config.ParseDuration(s)
	if err != nil {
		return nil, err
	}
	return d.String(), nil
}

// check reads one option's value as the settings file gave it, and returns it in the one shape the
// recipe keeps: []string, bool, string, float64 or int64. A length of time is kept as text ("14d").
func (o option) check(v any) (any, error) {
	switch o.Type {
	case TypeList:
		list, ok := asList(v)
		if !ok {
			return nil, fmt.Errorf("must be a list of text in quotes, like [\"a\", \"b\"]")
		}
		for i, item := range list {
			item = strings.TrimSpace(item)
			if item == "" {
				return nil, fmt.Errorf("has an empty entry")
			}
			if len(o.Allowed) > 0 {
				item = strings.ToLower(item)
				if !slices.Contains(o.Allowed, item) {
					return nil, fmt.Errorf("has %q, which is not one of %s", item, strings.Join(o.Allowed, ", "))
				}
			}
			list[i] = item
		}
		return list, nil
	case TypeBool:
		b, ok := v.(bool)
		if !ok {
			return nil, fmt.Errorf("must be true or false")
		}
		return b, nil
	case TypeDuration:
		return checkDuration(v, `must be a length of time in quotes, like "14d"`)
	case TypeWait:
		if s, ok := v.(string); ok && strings.EqualFold(strings.Join(strings.Fields(s), " "), UntilAnswered) {
			return UntilAnswered, nil
		}
		return checkDuration(v, `must be a length of time in quotes, like "3d", or "`+UntilAnswered+`"`)
	case TypeNumber:
		n, ok := asNumber(v)
		if !ok || n < 0 {
			return nil, fmt.Errorf("must be a number, 0 or more")
		}
		return n, nil
	case TypeInt:
		n, ok := asInt(v)
		if !ok || n < 0 {
			return nil, fmt.Errorf("must be a whole number, 0 or more")
		}
		return n, nil
	case TypeChoice:
		s, ok := v.(string)
		if !ok || !slices.Contains(o.Allowed, strings.ToLower(strings.TrimSpace(s))) {
			return nil, fmt.Errorf("must be one of %s, got %v", strings.Join(o.Allowed, ", "), quoted(v))
		}
		return strings.ToLower(strings.TrimSpace(s)), nil
	default:
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("must be text in quotes")
		}
		return s, nil
	}
}

func quoted(v any) string {
	if s, ok := v.(string); ok {
		return fmt.Sprintf("%q", s)
	}
	return fmt.Sprint(v)
}

func asList(v any) ([]string, bool) {
	switch x := v.(type) {
	case string:
		return []string{x}, true
	case []string:
		return append([]string{}, x...), true
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			s, ok := item.(string)
			if !ok {
				return nil, false
			}
			out = append(out, s)
		}
		return out, true
	}
	return nil, false
}

func asInt(v any) (int64, bool) {
	switch x := v.(type) {
	case int64:
		return x, true
	case int:
		return int64(x), true
	case float64:
		if x == float64(int64(x)) {
			return int64(x), true
		}
	}
	return 0, false
}

func asNumber(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int64:
		return float64(x), true
	case int:
		return float64(x), true
	}
	return 0, false
}

// JSON writes the recipe as one line of JSON, for the brief's row in the index (store.RecordBrief).
// It holds section names, options and budgets: settings, never mail.
func (r Recipe) JSON() string {
	b, err := json.Marshal(r)
	if err != nil {
		return "{}" // cannot happen: the recipe holds only text, numbers, booleans and lists of text
	}
	return string(b)
}

// Has reports whether a section is part of the recipe.
func (r Recipe) Has(name string) bool {
	_, ok := r.Section(name)
	return ok
}

// Section returns one section of the recipe.
func (r Recipe) Section(name string) (Section, bool) {
	for _, s := range r.Sections {
		if s.Name == name {
			return s, true
		}
	}
	return Section{}, false
}

// ByHeading finds the section a heading in a written brief belongs to, whatever count, colon or bold
// marks the model put around it.
func (r Recipe) ByHeading(heading string) (Section, bool) {
	bare := BareHeading(heading)
	for _, s := range r.Sections {
		if strings.EqualFold(s.Heading, bare) {
			return s, true
		}
	}
	return Section{}, false
}

// Only returns the recipe cut down to the named sections, in the recipe's own order. The brief writer
// uses it to write a big window in parts: each part's instructions name only that part's sections.
func (r Recipe) Only(names ...string) Recipe {
	out := Recipe{Length: r.Length, Lines: r.Lines}
	for _, s := range r.Sections {
		if slices.Contains(names, s.Name) {
			out.Sections = append(out.Sections, s)
		}
	}
	return out
}

// ModelSections lists the sections the model writes, in order.
func (r Recipe) ModelSections() []Section {
	var out []Section
	for _, s := range r.Sections {
		if s.WrittenBy == ByModel {
			out = append(out, s)
		}
	}
	return out
}

// List returns a list option.
func (s Section) List(key string) []string {
	list, _ := s.Options[key].([]string)
	return list
}

// Bool returns a yes/no option.
func (s Section) Bool(key string) bool {
	b, _ := s.Options[key].(bool)
	return b
}

// Text returns a text or choice option.
func (s Section) Text(key string) string {
	t, _ := s.Options[key].(string)
	return t
}

// Number returns a number option.
func (s Section) Number(key string) float64 {
	n, _ := asNumber(s.Options[key])
	return n
}

// Int returns a whole-number option.
func (s Section) Int(key string) int {
	n, _ := asInt(s.Options[key])
	return int(n)
}

// UntilAnswered reports whether a wait option says "until answered": no length of time, every time.
func (s Section) UntilAnswered(key string) bool { return s.Text(key) == UntilAnswered }

// Duration returns a length-of-time option. A wait that is "until answered" is 0.
func (s Section) Duration(key string) time.Duration {
	d, err := config.ParseDuration(s.Text(key))
	if err != nil {
		return 0
	}
	return d.Std()
}
