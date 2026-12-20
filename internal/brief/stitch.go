package brief

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/recipe"
	"github.com/agentic-incubator/sully/internal/render"
	"github.com/agentic-incubator/sully/internal/store"
)

// The model writes sections; Go makes the brief out of them. Everything that must be right is done
// here, where no mail can talk its way in: the title, the summary line, which sections there are and in
// which order, how many items each has, where a long list folds, where a link leads, the line about
// filing. A heading the recipe does not have is dropped with everything under it.
//
// Adapted from willy's split.go (MIT, same owner), which joined the parts of a brief written in several
// calls. Here the parts are joined item by item, so that counts and folds are worked out once.

// item is one bullet the model wrote: its line, and the indented lines under it.
type item struct {
	text   string
	detail []string
}

// sectionText is what the model wrote under one heading, across every call: table rows, and the
// bullets of a model that wrote bullets in place of a table.
type sectionText struct {
	rows  []row
	items []item
	more  int // the sum of the model's own "and 12 more" lines
	refs  map[string]bool
}

type stitcher struct {
	b        Bundle
	r        recipe.Recipe
	now      time.Time
	glance   string
	sections map[string]*sectionText
}

var (
	headingRE = regexp.MustCompile(`^\s{0,3}#{1,6}\s+(.+?)\s*#*\s*$`)
	boldRE    = regexp.MustCompile(`^\*\*([^*]+)\*\*:?$`)
	bulletRE  = regexp.MustCompile(`^(\s*)(?:[-*•+]|\d+[.)])\s+(.*)$`)
	rowRuleRE = regexp.MustCompile(`^\|?\s*:?-{2,}:?\s*(\|\s*:?-{2,}:?\s*)*\|?$`)
	msgRefRE  = regexp.MustCompile(`#m\d+`)
)

// stitch joins what the model wrote, call by call, into the finished Markdown.
func stitch(b Bundle, r recipe.Recipe, texts []string, now time.Time) string {
	st := &stitcher{b: b, r: r, now: now, sections: map[string]*sectionText{}}
	for i, text := range texts {
		st.read(text, i)
	}
	return st.write()
}

// read takes one answer of the model apart. part is 0 for the first call.
func (st *stitcher) read(text string, part int) {
	const dropped = "-"
	current := ""                        // "" before the first heading, a section's name, or dropped
	cols := map[string][]int{}           // each section's table heading in this call: the column of each cell
	seen := map[string]map[string]bool{} // the references earlier calls used, per section
	for name, sec := range st.sections {
		seen[name] = map[string]bool{}
		for ref := range sec.refs {
			seen[name][ref] = true
		}
	}
	for _, raw := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line := strings.TrimRight(strings.ReplaceAll(raw, "\t", "    "), " ")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		heading := ""
		if m := headingRE.FindStringSubmatch(line); m != nil {
			heading = m[1]
		} else if m := boldRE.FindStringSubmatch(trimmed); m != nil {
			if _, ok := st.r.ByHeading(m[1]); ok {
				heading = m[1]
			}
		}
		if heading != "" {
			current = dropped
			if s, ok := st.r.ByHeading(heading); ok && s.WrittenBy == recipe.ByModel {
				current = s.Name
			}
			continue
		}
		switch current {
		case dropped:
			continue
		case "", recipe.AtAGlance:
			// The line on top: the first thing written before any section, or under its own heading.
			if st.glance == "" && part == 0 && st.r.Has(recipe.AtAGlance) && !placeholder(trimmed) && (current != "" || !chatter(trimmed)) {
				if m := bulletRE.FindStringSubmatch(line); m != nil {
					trimmed = strings.TrimSpace(m[2])
				}
				st.glance = strings.TrimSpace(strings.TrimPrefix(trimmed, "At a glance:"))
			}
			continue
		}
		sec := st.sections[current]
		if sec == nil {
			sec = &sectionText{refs: map[string]bool{}}
			st.sections[current] = sec
		}
		if strings.HasPrefix(trimmed, "|") {
			switch {
			case rowRuleRE.MatchString(trimmed):
			case cols[current] == nil:
				cols[current] = headingColumns(trimmed) // each call writes its own heading
			default:
				r := rowFrom(trimmed, cols[current])
				if r.empty() || placeholder(strings.Join(r[:], " ")) {
					continue
				}
				if st.seenBefore(seen[current], sec, strings.Join(r[:], " ")) {
					continue
				}
				sec.rows = append(sec.rows, r)
			}
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		m := bulletRE.FindStringSubmatch(line)
		if indent >= 2 && len(sec.rows) > 0 {
			// A second line under a bullet: it goes with the bullet's What.
			detail := trimmed
			if m != nil {
				detail = strings.TrimSpace(m[2])
			}
			last := &sec.rows[len(sec.rows)-1]
			d := rowFromBullet(detail)
			last[colWhat] = strings.Trim(last[colWhat]+" · "+strings.TrimSpace(d[colWho]+" "+d[colWhat]), " ·")
			if d[colLink] != "" {
				last[colLink] = strings.TrimSpace(last[colLink] + " " + d[colLink])
			}
			continue
		}
		body := trimmed
		if m != nil {
			body = strings.TrimSpace(m[2])
		}
		if body == "" || placeholder(body) {
			continue
		}
		if n, ok := render.More(body); ok {
			sec.more += n
			continue
		}
		if st.seenBefore(seen[current], sec, body) {
			continue
		}
		// A bullet the model wrote in place of a row becomes a row, so every section is a table.
		sec.rows = append(sec.rows, rowFromBullet(body))
	}
}

// seenBefore reports whether an earlier call already listed a message this item links to: a message
// that two calls both saw is listed by the first one only. It notes the item's messages for the calls
// after this one.
func (st *stitcher) seenBefore(earlier map[string]bool, sec *sectionText, text string) bool {
	refs := msgRefRE.FindAllString(text, -1)
	for _, ref := range refs {
		if earlier[ref] {
			return true
		}
	}
	for _, ref := range refs {
		sec.refs[ref] = true
	}
	return false
}

var placeholders = map[string]bool{
	"none": true, "nothing": true, "n/a": true, "na": true, "no items": true, "nothing to report": true, "nothing new": true,
	"no new items": true, "none found": true, "nothing found": true, "no mail": true, "nothing to show": true,
}

// placeholder reports whether a line only says that there is nothing to say.
func placeholder(text string) bool {
	t := strings.ToLower(strings.Trim(render.Plain(text), " .!-–—*_()"))
	return placeholders[t]
}

// chatter reports whether a line before the first heading is a model talking about its answer ("Here
// is the brief:") and not the answer.
func chatter(text string) bool {
	t := strings.ToLower(render.Plain(text))
	if strings.HasSuffix(t, ":") {
		return true
	}
	for _, start := range []string{"here is", "here's", "here are", "sure", "certainly", "okay", "ok,", "below is", "i have", "i've", "i will", "i'll", "the brief"} {
		if strings.HasPrefix(t, start) {
			return true
		}
	}
	return false
}

// write lays the brief out. When it is longer than the recipe's length, the reference lists
// (attachments, newsletters, code, unsubscribe) show fewer items, down to none, with every item still
// under their folds. The sections about what needs the reader always show their first Show items.
func (st *stitcher) write() string {
	text := st.layout(0, 0)
	if st.r.Lines <= 0 {
		return text
	}
	highest := 0
	for _, s := range st.r.Sections {
		highest = max(highest, s.Show)
	}
	// The reference lists go down to one item each, then to none: only their lead and "and N more",
	// with every item still under the fold.
	ref := highest
	for ref > foldAll && visibleLines(text) > st.r.Lines {
		if ref--; ref == 0 {
			ref = foldAll
		}
		text = st.layout(ref, 0)
	}
	// The other sections keep showing Show items: what does not fit is behind the folds already.
	return text
}

// foldAll, as a reference list's limit, shows none of its items: all of them go under the fold.
const foldAll = -1

// referenceList reports whether a section is a list to look things up in, which gives up its lines
// before the sections about what needs the reader.
func referenceList(name string) bool {
	switch name {
	case recipe.Attachments, recipe.Newsletters, recipe.Code, recipe.Unsubscribe, recipe.NoUnsubscribe:
		return true
	}
	return false
}

// visibleLines counts the lines a reader sees before opening any fold.
func visibleLines(md string) int {
	n := 0
	lines := strings.Split(render.Short(md), "\n")
	for i, line := range lines {
		t := strings.TrimSpace(line)
		switch {
		case t == "", rowRuleRE.MatchString(t):
		case strings.HasPrefix(t, "|") && i+1 < len(lines) && rowRuleRE.MatchString(strings.TrimSpace(lines[i+1])):
			// A table's head, like a heading, is not an item to read.
		default:
			n++
		}
	}
	return n
}

// layout writes the whole brief. ref and limit, when above zero, lower how many items a reference list
// and any other section show.
func (st *stitcher) layout(ref, limit int) string {
	var out strings.Builder
	out.WriteString("# " + Title(st.now) + "\n")
	out.WriteString(st.summary() + "\n")
	if st.b.Empty() {
		return out.String()
	}
	if st.glance != "" {
		out.WriteString("\n" + st.expand(st.glance) + "\n")
	}
	last := "" // the section written just before
	for _, s := range st.r.Sections {
		l := limit
		if referenceList(s.Name) && ref != 0 {
			l = ref
		}
		if body, n := st.section(s, l); body != "" {
			// Can't unsubscribe is a part of Unsubscribe when that list is shown right above it.
			level := "## "
			if s.Name == recipe.NoUnsubscribe && last == recipe.Unsubscribe {
				level = "### "
			}
			out.WriteString("\n" + level + recipe.Heading(s.Heading, n) + "\n\n" + body)
			if command := st.b.pointers[s.Name]; command != "" {
				out.WriteString("\n" + pointerLine(command) + "\n")
			}
			last = s.Name
		}
	}
	// The person's views close the brief, just before Heads-up, which the guard adds after them.
	for _, v := range st.b.views {
		s := recipe.Section{Name: v.key, Heading: v.heading, WrittenBy: recipe.BySully, Show: st.r.ViewShow}
		if body, n := st.own(s, limit); body != "" {
			out.WriteString("\n## " + recipe.Heading(v.heading, n) + "\n\n" + body)
			if v.command != "" {
				out.WriteString("\n" + pointerLine(v.command) + "\n")
			}
		}
	}
	return out.String()
}

// Title is the brief's title for the day it is written: "Mail brief, Saturday 5 December".
func Title(now time.Time) string { return "Mail brief, " + now.Format("Monday 2 January") }

// summary is the line under the title: how much mail, in how many accounts, from when to when, and
// how much of it is in the Inbox (inboxLine).
func (st *stitcher) summary() string {
	loc := st.now.Location()
	start, end := st.b.Start.In(loc), st.b.End.In(loc)
	layout := "Mon 15:04"
	if end.Sub(start) > 6*24*time.Hour {
		layout = "Mon 2 Jan 15:04"
	}
	span := fmt.Sprintf("%s to %s (%s)", start.Format(layout), end.Format(layout), end.Format("MST"))
	if st.b.Empty() {
		return "No new mail from " + span + "."
	}
	line := fmt.Sprintf("%s in %s, %s.", count(st.b.Data.Total, "message"), count(len(st.b.Data.Accounts), "account"), span)
	if inbox := st.inboxLine(); inbox != "" {
		line += " " + inbox
	}
	return line
}

// inboxLine says how much of the mail is in the Inbox, in words that follow the person's choice for
// each account (inbox.bulk, R-BRIEF-2): sully never assumes the mail is in the Inbox.
//
//   - no account keeps bulk mail out: "12 still in the Inbox."
//   - every account does: "12 in the Inbox, 23 skipped it."
//   - some do: "12 in the Inbox; 20 skipped it on dana@example.com."
//
// When part of the span came before the index noted which mail reached the Inbox, how much skipped it
// is not known, and the line gives the Inbox count alone rather than a short one.
func (st *stitcher) inboxLine() string {
	in, skipped, unknown := 0, 0, 0
	var ruled []string
	for _, a := range st.b.Data.Accounts {
		in += a.InInbox
		if !st.b.Inbox.HidesBulk(a.Account) {
			continue
		}
		ruled = append(ruled, a.Account)
		skipped += a.SkippedInbox
		unknown += a.InboxUnknown
	}
	switch {
	case len(ruled) == 0:
		return fmt.Sprintf("%d still in the Inbox.", in)
	case unknown > 0 || skipped == 0:
		return fmt.Sprintf("%d in the Inbox.", in)
	case len(ruled) == len(st.b.Data.Accounts):
		return fmt.Sprintf("%d in the Inbox, %d skipped it.", in, skipped)
	default:
		return fmt.Sprintf("%d in the Inbox; %d skipped it on %s.", in, skipped, joinAnd(ruled))
	}
}

// joinAnd lists names as people say them: "a", "a and b", "a, b and c".
func joinAnd(names []string) string {
	if len(names) <= 1 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// section writes one section's body and returns the count that goes in its heading. An empty body
// means the section is left out.
func (st *stitcher) section(s recipe.Section, limit int) (string, int) {
	if s.Name == recipe.AtAGlance || s.Name == recipe.HeadsUp {
		return "", 0 // written elsewhere: on top, and by the guard
	}
	if s.WrittenBy != recipe.ByModel {
		return st.own(s, limit)
	}
	sec := st.sections[s.Name]
	if sec == nil {
		sec = &sectionText{}
	}
	var out strings.Builder
	n := len(sec.items) + len(sec.rows) // the fold counts only items that are there

	show := s.Show
	if limit > 0 && show > limit {
		show = limit
	}
	// A table shows its first rows; the rest fold under "and 12 more", where the page keeps them.
	rows := sec.rows
	if s.Name == recipe.NeedsYou {
		rows = st.markEarlierRows(rows)
	}
	rows = st.cells(rows)
	writeTable(&out, rows, show)
	if len(rows) > 0 && len(sec.items) > 0 {
		out.WriteString("\n")
	}

	items := sec.items
	var hidden []item
	if show > 0 && len(items) > show {
		items, hidden = items[:show], items[show:]
	}
	if s.Name == recipe.NeedsYou {
		items, hidden = st.markEarlier(items), st.markEarlier(hidden)
	}
	for _, it := range items {
		st.item(&out, it)
	}
	if len(hidden) > 0 {
		out.WriteString("- " + render.MoreLine(len(hidden)) + "\n")
		for _, it := range hidden {
			st.item(&out, it)
		}
	}
	if sec.more > 0 && out.Len() > 0 {
		// The model said there were more and did not write them: say so, and count only what is here.
		out.WriteString("\nThe model left " + count(sec.more, "more item") + " out of this section.\n")
	}
	return out.String(), n
}

// own writes a section sully wrote itself: its line on top, its items folded after Show, and its
// closing lines.
func (st *stitcher) own(s recipe.Section, limit int) (string, int) {
	sec := st.b.own[s.Name]
	if sec == nil {
		return "", 0
	}
	var out strings.Builder
	if sec.lead != "" {
		out.WriteString(st.expand(sec.lead) + "\n")
		if len(sec.rows) > 0 || len(sec.tail) > 0 {
			out.WriteString("\n")
		}
	}
	show := s.Show
	if limit > 0 && show > limit {
		show = limit
	}
	if limit == foldAll {
		show = foldAll
	}
	writeTable(&out, st.cells(sec.rows), show)
	if len(sec.tail) > 0 {
		if len(sec.rows) > 0 {
			out.WriteString("\n")
		}
		out.WriteString(strings.Join(sec.tail, "\n\n") + "\n")
	}
	return out.String(), sec.count
}

// earlierMark follows an item of a weekly or monthly brief's Needs you that the last main brief
// already listed.
const earlierMark = "*(came in before your last brief)*"

// markEarlier adds earlierMark to the items whose messages came in before the last main brief ended.
func (st *stitcher) markEarlier(items []item) []item {
	out := make([]item, len(items))
	for i, it := range items {
		out[i] = it
		for _, ref := range msgRefRE.FindAllString(it.text, -1) {
			n, _ := strconv.Atoi(ref[2:])
			if n >= 1 && n <= len(st.b.messages) && st.b.messages[n-1].earlier {
				out[i].text = it.text + " " + earlierMark
				break
			}
		}
	}
	return out
}

// markEarlierRows is markEarlier for table rows: the mark goes after What.
func (st *stitcher) markEarlierRows(rows []row) []row {
	out := make([]row, len(rows))
	for i, r := range rows {
		out[i] = r
		if marked := st.markEarlier([]item{{text: strings.Join(r[:], " ")}}); strings.HasSuffix(marked[0].text, earlierMark) {
			out[i][colWhat] = strings.TrimSpace(r[colWhat] + " " + earlierMark)
		}
	}
	return out
}

// cells turns the short references in every cell into real links. A row left with nothing in it is
// dropped.
func (st *stitcher) cells(rows []row) []row {
	var out []row
	for _, r := range rows {
		for c := range r {
			r[c] = st.expand(r[c])
		}
		if !r.empty() {
			out = append(out, r)
		}
	}
	return out
}

func (st *stitcher) item(out *strings.Builder, it item) {
	text := st.expand(it.text)
	if text == "" {
		return
	}
	out.WriteString("- " + text + "\n")
	for _, d := range it.detail {
		if d = st.expand(d); d != "" {
			out.WriteString("  " + d + "\n")
		}
	}
}

var (
	// [open](#m12) and [unsubscribe](#u3): the short references the model writes in place of links.
	refLinkRE = regexp.MustCompile(`\[([^\]]*)\]\(\s*#([mu])(\d+)\s*\)`)
	// A reference left over outside a link: "(#m12)", "#m12".
	strayRefRE = regexp.MustCompile(`\s*\(?#[mu]\d+\)?`)
	spacesRE   = regexp.MustCompile(` {2,}`)
)

// expand turns the model's short references into the real links. A reference to a number that is not
// in the input, or to a message that has no link, leaves its words, or nothing when the words were
// only the link's label.
func (st *stitcher) expand(line string) string {
	// The real links are set aside while leftovers are cleaned up, so that a link's own address is
	// never mistaken for a reference.
	var links []string
	line = strings.ReplaceAll(line, "\x00", "")
	line = refLinkRE.ReplaceAllStringFunc(line, func(m string) string {
		p := refLinkRE.FindStringSubmatch(m)
		n, _ := strconv.Atoi(p[3])
		link := ""
		switch {
		case p[2] == "m" && n >= 1 && n <= len(st.b.messages):
			link = st.b.messages[n-1].link
		case p[2] == "u" && n >= 1 && n <= len(st.b.unsubs):
			link = st.b.unsubs[n-1]
		}
		words := strings.TrimSpace(p[1])
		if link != "" && words != "" && !strings.ContainsAny(link, " )") {
			links = append(links, "["+words+"]("+link+")")
			return "\x00" + strconv.Itoa(len(links)-1) + "\x00"
		}
		switch strings.ToLower(words) {
		case "open", "unsubscribe", "link", "receipt", "":
			return ""
		}
		return words
	})
	line = strayRefRE.ReplaceAllString(line, "")
	line = strings.TrimSpace(spacesRE.ReplaceAllString(line, " "))
	for i, l := range links {
		line = strings.Replace(line, "\x00"+strconv.Itoa(i)+"\x00", l, 1)
	}
	return line
}

// totals adds up the amounts sully worked out for the window's receipts, one total for each currency:
// "3 receipts, $82.40 spent, $212.00 back." The model never adds up; this line is the only sum in a brief.
func totals(rows []store.Purchase) string {
	spent, back := map[string]int64{}, map[string]int64{}
	n := 0
	for _, p := range rows {
		if p.DupOf != 0 {
			continue
		}
		n++
		v := p.AmountMinor
		if v < 0 {
			v = -v
		}
		if strings.EqualFold(p.Kind, "refund") {
			back[strings.ToUpper(p.Currency)] += v
		} else {
			spent[strings.ToUpper(p.Currency)] += v
		}
	}
	if n == 0 {
		return ""
	}
	sum := func(by map[string]int64) string {
		var codes []string
		for c := range by {
			codes = append(codes, c)
		}
		sort.Strings(codes)
		var parts []string
		for _, c := range codes {
			parts = append(parts, amount(by[c], c))
		}
		return strings.Join(parts, " and ")
	}
	parts := []string{countOf(n, "receipt", "receipts")}
	if len(spent) > 0 {
		parts = append(parts, sum(spent)+" spent")
	}
	if len(back) > 0 {
		parts = append(parts, sum(back)+" back")
	}
	return strings.Join(parts, ", ") + "."
}

func countOf(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}
