package brief

import (
	"context"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/agentic-incubator/sully/internal/query"
	"github.com/agentic-incubator/sully/internal/recipe"
	"github.com/agentic-incubator/sully/internal/view"
)

// Views in the brief.
//
// A view the person marked brief = true is a section of the brief (R-VIEW-8): sully runs it over the
// brief's own span and writes one line for each message, who sent it, its subject and a link, like the
// other lists it writes. No model is asked and no message text is read.
//
// A section of sully's own that has a view ends with the command that opens all of it (R-BRIEF-3):
// "All of it: `sully view receipts`". The brief keeps what fits on a screen; the view has the rest.

// ViewRunner runs a view. *query.Engine implements it. An Index without it gets a brief with no view
// sections.
type ViewRunner interface {
	RunView(ctx context.Context, r view.Resolved, o query.ViewOptions) (query.ViewResult, error)
}

// sectionViews names the curated view that holds all of a section's mail.
var sectionViews = map[string]string{
	recipe.NeedsYou:      "needs you",
	recipe.WaitingOn:     "waiting on a reply",
	recipe.Calendar:      "invitations",
	recipe.Money:         "receipts",
	recipe.Subscriptions: "subscriptions",
	recipe.Travel:        "travel",
	recipe.Deliveries:    "deliveries",
	recipe.Attachments:   "attachments",
	recipe.Newsletters:   "newsletters",
	recipe.Code:          "developer notifications",
	recipe.Security:      "security",
}

// viewStandIn is what a preview writes under a view's heading: the sample mailbox has no index to run
// the view on.
const viewStandIn = "In your brief this lists the mail of this view from the brief's span of time."

// viewKey keeps view sections apart from the catalog's: a view called "travel" never takes the place
// of the Travel section.
func viewKey(name string) string { return "view:" + strings.ToLower(strings.TrimSpace(name)) }

// viewSection is one view the person put in the brief.
type viewSection struct {
	key     string // where its lines are in Bundle.own
	heading string
	command string // "sully view school"; "" when the name can't be put in a command plainly
}

// views returns the person's views, or sully's curated ones when the caller gave none.
func (c *collector) views() *view.Set {
	if c.src.Views != nil {
		return c.src.Views
	}
	curated, shipped := view.Curated()
	return view.Load(view.Source{Curated: curated, ShippedLists: shipped})
}

// pointers works out which sections end with a command opening their view: those whose curated view
// is there. A view hidden by views.skip has none, and neither has one the person put in its place
// under the same name, which may hold other mail.
func (c *collector) pointers() {
	set := c.views()
	for section, name := range sectionViews {
		if v, ok := set.Get(name); !ok || !v.Curated {
			continue
		}
		if c.b.pointers == nil {
			c.b.pointers = map[string]string{}
		}
		c.b.pointers[section] = viewCommand(name)
	}
}

// viewsOwn writes a section for each view with brief = true, in the order of the settings.
func (c *collector) viewsOwn() error {
	set := c.views()
	runner, _ := c.src.Index.(ViewRunner)
	for _, v := range set.All() {
		if !v.Brief {
			continue
		}
		vs := viewSection{key: viewKey(v.Name), heading: viewHeading(v.Name), command: viewCommand(v.Name)}
		if vs.heading == "" {
			continue
		}
		sec := &ownSection{}
		switch {
		case c.src.ViewStandIns:
			sec.lead = viewStandIn
			if vs.command != "" {
				sec.lead += " See it now: `" + vs.command + "`"
			}
			vs.command = ""
		case runner == nil:
			continue
		default:
			r, err := set.Resolve(v.Name)
			if err != nil {
				c.logf("brief: the view %q could not be read: %v", v.Name, err)
				continue
			}
			res, err := runner.RunView(c.ctx, r, query.ViewOptions{
				Span: query.Range{Since: c.w.Start, Until: c.w.End}, GroupBy: view.GroupNone, Sort: "newest", Limit: c.src.Recipe.ViewWrite,
			})
			if err != nil {
				c.logf("brief: the view %q could not be run: %v", v.Name, err)
				continue
			}
			if res.Count == 0 {
				continue
			}
			for _, g := range res.Groups {
				for _, sum := range g.Messages {
					m := c.number(sum)
					if m == nil {
						continue
					}
					what := words(sum.Subject, 120)
					if what == "" {
						what = "(subject not shown)"
					}
					sec.rows = append(sec.rows, row{colWhen: c.day(sum.Date), colWho: cell(sender(sum.From)), colWhat: cell(what), colLink: open("open", m)})
				}
			}
			sec.count = res.Count
			// The brief keeps the newest ViewWrite; the heading counts them all, so say where the rest is.
			if left := res.Count - len(sec.rows); left == 1 {
				sec.tail = append(sec.tail, "1 more is only in the view.")
			} else if left > 1 {
				sec.tail = append(sec.tail, fmt.Sprintf("%d more are only in the view.", left))
			}
		}
		c.put2(vs.key, sec)
		if c.b.own[vs.key] != nil {
			c.b.views = append(c.b.views, vs)
		}
	}
	return nil
}

// viewHeading is a view's name fit for a heading: cleaned like any stranger's words, its first letter
// a capital, and "view" after it when one of sully's sections has the same heading.
func viewHeading(name string) string {
	h := words(strings.TrimSpace(name), 60)
	if h == "" {
		return ""
	}
	r, size := utf8.DecodeRuneInString(h)
	h = string(unicode.ToUpper(r)) + h[size:]
	for _, s := range recipe.Sections() {
		if strings.EqualFold(s.Heading, h) {
			return h + " view"
		}
	}
	return h
}

// viewCommand is the command that opens a view, "sully view school", or `sully view "needs you"` when
// the name has a space. A name with anything but letters, digits, spaces and -_.' gives "": the brief
// does not ask the reader to type what a shell could read differently.
func viewCommand(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	for _, r := range name {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune(" -_.'", r) {
			return ""
		}
	}
	if strings.ContainsAny(name, " '") {
		return `sully view "` + name + `"`
	}
	return "sully view " + name
}

// pointerLine is the line that ends a section with a view.
func pointerLine(command string) string { return "All of it: `" + command + "`" }
