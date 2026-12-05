package recipe

import (
	"embed"
	"strconv"
	"strings"
	"text/template"
	"time"
)

// The writing instructions live in templates/: system.md.tmpl holds the rules every brief follows
// ("How every brief reads" in the design, and the rule that mail is data), instruction.md.tmpl lists the
// sections to write, and sections/<name>.md.tmpl says what one section holds, with its options filled in.
//
//go:embed templates/*.tmpl templates/sections/*.tmpl
var templateFS embed.FS

var templates = template.Must(template.New("recipe").Funcs(template.FuncMap{
	"list":  wordList,
	"plain": plainDuration,
	"blk":   Block,
	"num":   func(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) },
}).ParseFS(templateFS, "templates/*.tmpl", "templates/sections/*.tmpl"))

// Block is the title line of a section's block in the model's input: "== Needs you ==". The section
// instructions point at it, and the brief writer prints it.
func Block(heading string) string { return "== " + heading + " ==" }

// MessageRef and UnsubscribeRef are how the model points at a message or an unsubscribe page without
// ever writing an address: "[open](#m12)", "[unsubscribe](#u3)". The brief writer swaps in the real link.
func MessageRef(n int) string     { return "#m" + strconv.Itoa(n) }
func UnsubscribeRef(n int) string { return "#u" + strconv.Itoa(n) }

// Prompt assembles the writing instructions for this recipe: the rules that hold for every brief
// (system), and the list of sections to write with what each holds (instruction). Sections that are
// skipped, and sections sully writes itself, are not mentioned at all.
//
// The rule about untrusted text is written here in general words. The brief writer adds the exact
// marker lines of its fence (agent.Fence.Rule), which change with every brief.
func (r Recipe) Prompt() (system, instruction string) {
	var sys strings.Builder
	must(templates.ExecuteTemplate(&sys, "system.md.tmpl", r))

	var parts []string
	for _, s := range r.ModelSections() {
		var b strings.Builder
		must(templates.ExecuteTemplate(&b, s.Name+".md.tmpl", s))
		parts = append(parts, strings.Join(strings.Fields(b.String()), " "))
	}
	var ins strings.Builder
	must(templates.ExecuteTemplate(&ins, "instruction.md.tmpl", parts))
	return strings.TrimSpace(sys.String()) + "\n", strings.TrimSpace(ins.String()) + "\n"
}

// must panics on a template error. The templates are embedded and every one is run by the tests, so
// an error here is a mistake in this package, never something a person's settings can cause.
func must(err error) {
	if err != nil {
		panic("recipe: " + err.Error())
	}
}

// Limited reports whether the section is a list with a limit on its items.
func (s Section) Limited() bool { return s.Show > 0 }

// wordList writes a list the way a sentence does: "a", "a and b", "a, b and c".
func wordList(items []string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

// plainDuration writes a length of time the way a person says it: "14 days", "36 hours".
func plainDuration(d time.Duration) string {
	unit := func(n time.Duration, name string) string {
		if n == 1 {
			return "1 " + name
		}
		return strconv.FormatInt(int64(n), 10) + " " + name + "s"
	}
	const day = 24 * time.Hour
	switch {
	case d == 0:
		return "no time"
	case d%day == 0:
		return unit(d/day, "day")
	case d%time.Hour == 0:
		return unit(d/time.Hour, "hour")
	case d%time.Minute == 0:
		return unit(d/time.Minute, "minute")
	default:
		return unit(d/time.Second, "second")
	}
}
