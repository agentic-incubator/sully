package brief

import (
	"regexp"
	"strings"

	"github.com/agentic-incubator/sully/internal/render"
)

// Every section of a brief is a table with the same columns in the same order, so the eye learns where
// to look: when, who, what, how much, how many, and the link at the far right. A column that is empty
// in every row of a section is left out of that section's table.

// The columns, in their order.
const (
	colWhen = iota
	colWho
	colWhat
	colAmount
	colCount
	colLink
	columnCount
)

// columnNames are the headings of the columns.
var columnNames = [columnCount]string{"When", "Who", "What", "Amount", "Count", "Link"}

// row is one item of a section: a cell for each column.
type row [columnCount]string

// columnWords maps the words a model may use for a column's heading to the column.
var columnWords = map[string]int{
	"when": colWhen, "date": colWhen, "day": colWhen, "due": colWhen, "time": colWhen, "sent": colWhen,
	"who": colWho, "from": colWho, "sender": colWho, "service": colWho, "merchant": colWho, "shop": colWho,
	"carrier": colWho, "name": colWho, "person": colWho, "subject": colWho,
	"what": colWhat, "about": colWhat, "point": colWhat, "description": colWhat, "details": colWhat,
	"amount": colAmount, "price": colAmount, "total": colAmount, "cost": colAmount,
	"count": colCount, "new": colCount, "messages": colCount, "mails": colCount, "number": colCount,
	"link": colLink, "open": colLink, "": colLink,
}

// columnOf says which column a heading the model wrote is, or -1 for one that is not a column (its
// cells are added to What).
func columnOf(heading string) int {
	h := strings.ToLower(strings.Trim(render.Plain(heading), " *_:"))
	if c, ok := columnWords[h]; ok {
		return c
	}
	return -1
}

// headingColumns reads a table's heading line into the column of each of its cells.
func headingColumns(line string) []int {
	var out []int
	for _, h := range splitCells(line) {
		out = append(out, columnOf(h))
	}
	return out
}

// rowFrom puts a table line's cells into their columns. A cell past the heading's columns, or under a
// heading that is not a column, is added to What, so that nothing the model wrote is lost.
func rowFrom(line string, cols []int) row {
	var r row
	for i, cell := range splitCells(line) {
		cell = strings.TrimSpace(cell)
		if cell == "" {
			continue
		}
		c := colWhat
		if i < len(cols) && cols[i] >= 0 && cols[i] < columnCount && r[cols[i]] == "" {
			c = cols[i]
		}
		r.add(c, cell)
	}
	return r
}

// add puts text in column c, after what is there already.
func (r *row) add(c int, text string) {
	if c < 0 || c >= columnCount {
		c = colWhat
	}
	if r[c] != "" {
		r[c] += " · " + text
		return
	}
	r[c] = text
}

// splitCells splits a table line into its cells, keeping "\|" inside a cell.
func splitCells(line string) []string {
	t := strings.TrimSpace(line)
	t = strings.TrimPrefix(t, "|")
	if strings.HasSuffix(t, "|") && !strings.HasSuffix(t, `\|`) {
		t = strings.TrimSuffix(t, "|")
	}
	const bar = "\x00bar\x00"
	parts := strings.Split(strings.ReplaceAll(t, `\|`, bar), "|")
	for i, p := range parts {
		parts[i] = strings.ReplaceAll(p, bar, `\|`)
	}
	return parts
}

// cell makes text safe for a table cell: one line, and a bar that does not end the cell.
func cell(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	text = strings.ReplaceAll(text, `\|`, "|")
	return strings.ReplaceAll(text, "|", `\|`)
}

// empty reports whether a row has nothing in it.
func (r row) empty() bool {
	for _, c := range r {
		if strings.TrimSpace(c) != "" {
			return false
		}
	}
	return true
}

// used says which columns have a value in at least one of the rows.
func used(rows ...[]row) [columnCount]bool {
	var on [columnCount]bool
	for _, list := range rows {
		for _, r := range list {
			for c, v := range r {
				if strings.TrimSpace(v) != "" {
					on[c] = true
				}
			}
		}
	}
	return on
}

// tableHead writes the heading and rule lines for the columns that are on.
func tableHead(on [columnCount]bool) string {
	var head, rule strings.Builder
	head.WriteString("|")
	rule.WriteString("|")
	for c := range columnCount {
		if !on[c] {
			continue
		}
		head.WriteString(" " + columnNames[c] + " |")
		switch c {
		case colAmount, colCount:
			rule.WriteString(" ---: |")
		default:
			rule.WriteString(" --- |")
		}
	}
	return head.String() + "\n" + rule.String() + "\n"
}

// tableLine writes one row's cells for the columns that are on. Who is in bold.
func tableLine(r row, on [columnCount]bool) string {
	var b strings.Builder
	b.WriteString("|")
	for c := range columnCount {
		if !on[c] {
			continue
		}
		v := strings.TrimSpace(r[c])
		if c == colWho && v != "" && !strings.HasPrefix(v, "**") {
			v = "**" + v + "**"
		}
		b.WriteString(" " + v + " |")
	}
	return b.String() + "\n"
}

// writeTable writes rows as a table, the first show of them in view and the rest under "and N more",
// in a second table with the same columns. show <= 0 shows them all; foldAll shows none.
func writeTable(out *strings.Builder, rows []row, show int) {
	if len(rows) == 0 {
		return
	}
	on := used(rows)
	shown, hidden := rows, []row(nil)
	switch {
	case show == foldAll:
		shown, hidden = nil, rows
	case show > 0 && len(rows) > show:
		shown, hidden = rows[:show], rows[show:]
	}
	write := func(list []row) {
		out.WriteString(tableHead(on))
		for _, r := range list {
			out.WriteString(tableLine(r, on))
		}
	}
	if len(shown) > 0 {
		write(shown)
	}
	if len(hidden) > 0 {
		if len(shown) > 0 {
			out.WriteString("\n")
		}
		out.WriteString("- " + render.MoreLine(len(hidden)) + "\n\n")
		write(hidden)
	}
}

var (
	// leadRE is a bullet that starts with who or what in bold: "**Dana Reyes** (work): ...".
	leadRE = regexp.MustCompile(`^\*\*([^*]+)\*\*\s*(\([^)]*\))?\s*[:–—-]?\s*`)
	// refCellRE is a short reference link the model writes: [open](#m12), [unsubscribe](#u3).
	refCellRE = regexp.MustCompile(`\[[^\]]*\]\(\s*#[mu]\d+\s*\)`)
	// dayRE is a bold lead that is a date: "Mon 7 Dec", "Thu 10 Dec, 14:00".
	dayRE = regexp.MustCompile(`^(?:Mon|Tue|Wed|Thu|Fri|Sat|Sun)[a-z]*,? \d{1,2} [A-Z][a-z]+`)
)

// rowFromBullet makes a row of a bullet the model wrote in place of a table row: the bold lead is Who,
// its links go to Link, and the rest is What.
func rowFromBullet(text string) row {
	var r row
	if m := leadRE.FindStringSubmatch(text); m != nil {
		if dayRE.MatchString(m[1]) {
			r[colWhen] = cell(strings.TrimSpace(m[1])) // "**Mon 7 Dec**: what is due"
		} else {
			r[colWho] = strings.TrimSpace("**" + cell(strings.TrimSpace(m[1])) + "** " + cell(m[2]))
		}
		text = text[len(m[0]):]
	}
	r[colLink] = strings.Join(refCellRE.FindAllString(text, -1), " ")
	text = refCellRE.ReplaceAllString(text, "")
	r[colWhat] = cell(strings.Trim(strings.TrimSpace(text), " ,;·–—-"))
	return r
}
