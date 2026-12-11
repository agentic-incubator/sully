package view

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

// Set is every view a person can see: the curated ones sully ships, less the ones in views.skip, and
// the person's own. Views with problems are left out of it, and their problems are kept to be said.
type Set struct {
	views    map[string]*View // by lowercase name
	order    []string         // curated first, in the order shipped, then the person's own in file order
	lists    map[string][]string
	broken   map[string]bool // names of the person's views that could not be read
	Problems []string
}

// Source is what a Set is built from.
type Source struct {
	Curated      []map[string]any    // the curated views, as written in the file sully ships
	Own          []map[string]any    // the person's [[view]] blocks
	ShippedLists map[string][]string // lists sully ships, such as dev
	Lists        map[string][]string // the person's [lists]; a list named like a shipped one adds to it
	Skip         []string            // views.skip: curated views to hide
}

// Load reads every view and checks it. A broken view is reported in Problems and left out; it never
// stops the others from working.
func Load(src Source) *Set {
	s := &Set{views: map[string]*View{}, lists: map[string][]string{}, broken: map[string]bool{}}
	for name, entries := range src.ShippedLists {
		s.lists[strings.ToLower(name)] = slices.Clone(entries)
	}
	for name, entries := range src.Lists {
		key := strings.ToLower(strings.TrimSpace(name))
		s.lists[key] = append(s.lists[key], entries...)
	}

	skip := map[string]bool{}
	for _, name := range src.Skip {
		skip[strings.ToLower(strings.TrimSpace(name))] = true
	}
	curatedNames := map[string]bool{}
	for _, raw := range src.Curated {
		v, problems := Parse(raw)
		if len(problems) > 0 {
			// A curated view is tested before it ships, so this is sully's own mistake.
			for _, p := range problems {
				s.Problems = append(s.Problems, "sully's own "+p)
			}
			continue
		}
		key := strings.ToLower(v.Name)
		curatedNames[key] = true
		if skip[key] {
			continue
		}
		v.Curated = true
		s.add(&v)
	}
	for _, name := range src.Skip {
		if key := strings.ToLower(strings.TrimSpace(name)); !curatedNames[key] {
			s.Problems = append(s.Problems, fmt.Sprintf("views.skip names %q, which is not one of sully's curated views. `sully view list` shows them.", strings.TrimSpace(name)))
		}
	}

	seen := map[string]int{}
	for _, raw := range src.Own {
		if name, ok := raw["name"].(string); ok {
			seen[strings.ToLower(strings.TrimSpace(name))]++
		}
	}
	reported := map[string]bool{}
	for _, raw := range src.Own {
		v, problems := Parse(raw)
		key := strings.ToLower(v.Name)
		switch {
		case len(problems) > 0:
			s.Problems = append(s.Problems, problems...)
			s.broken[key] = true
			continue
		case seen[key] > 1:
			if !reported[key] {
				s.Problems = append(s.Problems, fmt.Sprintf("Two views are called %q. Rename one.", v.Name))
				reported[key] = true
			}
			continue
		case curatedNames[key] && !skip[key]:
			s.Problems = append(s.Problems, fmt.Sprintf("%q is a curated view. Pick another name, or add it to views.skip first.", v.Name))
			continue
		}
		s.add(&v)
	}

	// Views that cannot be resolved (a missing view or list, a circle, nothing to match) are left out,
	// and so is anything that uses them.
	said := map[string]bool{}
	var broken []string
	for _, key := range s.order {
		_, err := s.resolve(key, nil)
		if err == nil {
			continue
		}
		broken = append(broken, key)
		if text := err.Error(); !said[text] {
			said[text] = true
			s.Problems = append(s.Problems, text)
		}
	}
	for _, key := range broken {
		s.remove(key)
	}
	return s
}

func (s *Set) add(v *View) {
	key := strings.ToLower(v.Name)
	s.views[key] = v
	s.order = append(s.order, key)
}

func (s *Set) remove(key string) {
	delete(s.views, key)
	s.order = slices.DeleteFunc(s.order, func(k string) bool { return k == key })
}

// All lists the views, curated first.
func (s *Set) All() []View {
	out := make([]View, 0, len(s.order))
	for _, key := range s.order {
		out = append(out, *s.views[key])
	}
	return out
}

// Get finds a view by name, in any letter case.
func (s *Set) Get(name string) (View, bool) {
	v, ok := s.views[strings.ToLower(strings.TrimSpace(name))]
	if !ok {
		return View{}, false
	}
	return *v, true
}

// List returns a named list's entries, the shipped part and the person's together.
func (s *Set) List(name string) ([]string, bool) {
	l, ok := s.lists[strings.ToLower(strings.TrimPrefix(strings.TrimSpace(name), "@"))]
	return l, ok
}

// Resolved is a view made ready to run: its own settings filled in from the view it uses, and its
// conditions as one Matcher with every list written out.
type Resolved struct {
	View
	Match *Matcher
}

// Resolve readies the view called name.
func (s *Set) Resolve(name string) (Resolved, error) {
	key := strings.ToLower(strings.TrimSpace(name))
	if _, ok := s.views[key]; !ok {
		return Resolved{}, problemf("There is no view called %q. `sully view list` shows every view.", strings.TrimSpace(name))
	}
	return s.resolve(key, nil)
}

// ResolveOneOff readies a view that is not saved: conditions from the command line or a tool.
func (s *Set) ResolveOneOff(v View) (Resolved, error) {
	if v.Name == "" {
		v.Name = "this search"
	}
	// A one-off view is checked like a written one: it is read back from the keys it would be saved as.
	checked, problems := Parse(v.Raw())
	if len(problems) > 0 {
		return Resolved{}, problem(strings.Join(problems, " "))
	}
	v = checked
	key := "\x00" + strings.ToLower(v.Name)
	s.views[key] = &v
	defer delete(s.views, key)
	return s.resolve(key, nil)
}

// resolve builds a view's matcher. path is the chain of views that led here, to catch a circle.
func (s *Set) resolve(key string, path []string) (Resolved, error) {
	v := s.views[key]
	if i := slices.Index(path, key); i >= 0 {
		return Resolved{}, circle(append(path[i:], key), s.views)
	}
	path = append(path, key)

	m := &Matcher{}
	var err error
	if m.all, err = s.expand(v.Name, v.Conditions); err != nil {
		return Resolved{}, err
	}
	if v.Except != nil {
		except, err := s.expand(v.Name, *v.Except)
		if err != nil {
			return Resolved{}, err
		}
		m.except = &except
	}
	for _, a := range v.Any {
		c, err := s.expand(v.Name, a)
		if err != nil {
			return Resolved{}, err
		}
		m.any = append(m.any, c)
	}
	out := Resolved{View: *v}
	for _, used := range v.Use {
		ukey := strings.ToLower(used)
		if _, ok := s.views[ukey]; !ok {
			if s.broken[ukey] {
				return Resolved{}, problemf("view %q uses %q, which has a problem, so it is left out too.", v.Name, used)
			}
			return Resolved{}, problemf("view %q: there is no view called %q.", v.Name, used)
		}
		r, err := s.resolve(ukey, path)
		if err != nil {
			if isCircle(err) {
				return Resolved{}, err
			}
			return Resolved{}, problemf("view %q uses %q, which has a problem, so it is left out too.", v.Name, used)
		}
		m.uses = append(m.uses, r.Match)
		// With one view to start from, what this view leaves out comes from it.
		if len(v.Use) == 1 {
			if out.When == "" {
				out.When = r.When
			}
			if out.GroupBy == "" {
				out.GroupBy = r.GroupBy
			}
			if out.Sort == "" {
				out.Sort = r.Sort
			}
			if out.Limit == 0 {
				out.Limit = r.Limit
			}
			if out.About == "" {
				out.About = r.About
			}
		}
	}
	if m.all.empty() && len(m.any) == 0 && len(m.uses) == 0 && out.When == "" {
		return Resolved{}, problemf("view %q: this would show every message. Add a condition or a period.", v.Name)
	}
	out.Match = m
	return out, nil
}

// problem is a plain-words problem with a view. It is a sentence, ending with a full stop.
type problem string

func (p problem) Error() string { return string(p) }

func problemf(format string, args ...any) error { return problem(fmt.Sprintf(format, args...)) }

// circleError is the problem for views that use each other in a circle.
type circleError struct{ text string }

func (c circleError) Error() string { return c.text }

func isCircle(err error) bool {
	_, ok := err.(circleError)
	return ok
}

// circle says which views use each other: `view "a" uses "b", and "b" uses "a".` keys runs round the
// circle and ends where it began. It is told from the view whose name sorts first, so the same circle
// reads the same whichever view found it.
func circle(keys []string, views map[string]*View) error {
	ring := keys[:len(keys)-1]
	first := 0
	for i, k := range ring {
		if views[k].Name < views[ring[first]].Name {
			first = i
		}
	}
	names := make([]string, 0, len(keys))
	for i := range ring {
		names = append(names, views[ring[(first+i)%len(ring)]].Name)
	}
	names = append(names, names[0])
	var steps []string
	for i := 0; i+1 < len(names); i++ {
		steps = append(steps, fmt.Sprintf("%q uses %q", names[i], names[i+1]))
	}
	text := "view " + steps[0]
	if len(steps) > 1 {
		text = "view " + strings.Join(steps[:len(steps)-1], ", ") + ", and " + steps[len(steps)-1]
	}
	return circleError{text + "."}
}

// expand writes out every @list in from, to and company.
func (s *Set) expand(view string, c Conditions) (cond, error) {
	out := cond{Conditions: c}
	var err error
	for _, field := range []*[]string{&out.From, &out.To, &out.Company} {
		if *field, err = s.expandList(view, *field); err != nil {
			return cond{}, err
		}
	}
	return out, nil
}

func (s *Set) expandList(view string, patterns []string) ([]string, error) {
	var out []string
	for _, p := range patterns {
		name, isList := strings.CutPrefix(p, "@")
		if !isList {
			out = append(out, p)
			continue
		}
		entries, ok := s.List(name)
		if !ok {
			return nil, problemf("view %q: there is no list called %q in [lists].", view, name)
		}
		out = append(out, entries...)
	}
	if len(patterns) > 0 && len(out) == 0 {
		// Every list named is empty: the condition matches no one, rather than falling away.
		out = []string{matchesNothing}
	}
	return out, nil
}

// matchesNothing is a pattern no address or domain can match.
const matchesNothing = "\x00"

// Names lists the views' names, sorted, for messages.
func (s *Set) Names() []string {
	out := make([]string, 0, len(s.order))
	for _, key := range s.order {
		out = append(out, s.views[key].Name)
	}
	sort.Strings(out)
	return out
}
