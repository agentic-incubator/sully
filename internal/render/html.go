package render

import (
	"html"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// tocEntry is one line of the contents list at the side of the page.
type tocEntry struct {
	ID    string
	Name  string
	Count int
	Sub   bool   // a "###" heading inside a section
	Hint  string // what the section holds, shown when the pointer rests on its line
}

// Letter reports whether the entry is one letter of an A to Z index, such as the senders page's "B".
// The contents list sets these four to a row.
func (e tocEntry) Letter() bool {
	return utf8.RuneCountInString(e.Name) == 1 && e.Count == 0
}

// document is a Markdown text laid out as a page: what comes before the first "##" heading, then one
// folding section per "##" heading.
type document struct {
	body strings.Builder
	toc  []tocEntry
	ids  map[string]int
	open bool // a section is open
	turn int  // the next band colour for a section with none of its own
}

// HTMLBody renders Markdown as the HTML that goes inside the page (no page wrapper, no contents list).
func HTMLBody(md string) string {
	body, _ := layout(md)
	return body
}

func layout(md string) (string, []tocEntry) {
	d := &document{ids: map[string]int{}}
	blocks := Parse(md)
	for i := 0; i < len(blocks); i++ {
		bl := blocks[i]
		switch bl.Kind {
		case KindBullet, KindNumber:
			end := i
			for end < len(blocks) && (blocks[end].Kind == KindBullet || blocks[end].Kind == KindNumber) {
				end++
			}
			// A list that ends in "and 12 more" with a table right after it folds the table's rows.
			if last := blocks[end-1]; end < len(blocks) && blocks[end].Kind == KindTable && last.Level == 0 {
				if _, more := More(last.Text); more {
					d.list(blocks[i:end], &blocks[end])
					i = end
					continue
				}
			}
			d.list(blocks[i:end], nil)
			i = end - 1
		case KindTable:
			// A table, its "and 12 more", and a second table with the same columns are one table: the
			// later rows fold under the first ones, and the column headings are not written twice.
			if i+2 < len(blocks) && blocks[i+1].Kind == KindBullet && blocks[i+1].Level == 0 &&
				blocks[i+2].Kind == KindTable && slices.Equal(blocks[i+2].Header, bl.Header) {
				if _, more := More(blocks[i+1].Text); more {
					d.table(bl, blocks[i+1].Text, blocks[i+2].Rows)
					i += 2
					continue
				}
			}
			d.table(bl, "", nil)
		case KindH1:
			d.closeSection()
			if d.body.Len() > 0 {
				d.body.WriteString("<h1>" + Inline(bl.Text) + "</h1>\n")
				break
			}
			// The page's title and the line under it, with Sully waving beside them.
			d.body.WriteString("<div class=\"hero\"><div class=\"words\">\n<h1>" + Inline(bl.Text) + "</h1>\n")
			if i+1 < len(blocks) && blocks[i+1].Kind == KindPara {
				i++
				d.body.WriteString("<p>" + Inline(blocks[i].Text) + "</p>\n")
			}
			d.body.WriteString(`</div><svg class="sully-art wave" viewBox="0 0 240 330" role="img" aria-label="Sully waving"><use href="#sully"/></svg></div>` + "\n")
		case KindH2:
			d.section(bl.Text)
		case KindH3:
			name, _ := HeadingCount(bl.Text)
			id := d.id(bl.Text)
			d.toc = append(d.toc, tocEntry{ID: id, Name: name, Sub: true})
			d.body.WriteString(`<h3 id="` + id + `">` + Inline(bl.Text) + "</h3>\n")
		default:
			class := ""
			if d.open && i == len(blocks)-1 && isClosing(bl.Text) {
				// A last line in italics closes the page, outside the last section's fold.
				d.closeSection()
				class = ` class="closing"`
			}
			d.body.WriteString("<p" + class + ">" + Inline(bl.Text) + "</p>\n")
		}
	}
	d.closeSection()
	return d.body.String(), d.toc
}

func isClosing(text string) bool {
	t := strings.TrimSpace(text)
	return len(t) > 2 && strings.HasPrefix(t, "*") && strings.HasSuffix(t, "*") && !strings.HasPrefix(t, "**")
}

// id returns a page-wide unique id for a heading.
func (d *document) id(heading string) string {
	id := Anchor(heading)
	d.ids[id]++
	if n := d.ids[id]; n > 1 {
		id += "-" + strconv.Itoa(n)
	}
	return id
}

// section starts a folding section: its heading is the line that folds it.
func (d *document) section(heading string) {
	d.closeSection()
	name, count := HeadingCount(heading)
	id := d.id(heading)
	d.toc = append(d.toc, tocEntry{ID: id, Name: name, Count: count})
	d.body.WriteString(`<section id="` + id + `" style="--band: ` + d.band(id) + `">` + "\n<details open>\n<summary><h2>" + html.EscapeString(name))
	if count > 0 {
		d.body.WriteString(` <span class="count">` + strconv.Itoa(count) + `</span>`)
	}
	d.body.WriteString("</h2></summary>\n")
	d.open = true
}

// sectionBands colour each section's heading band by what the section is about; any other section takes
// the next colour of bandTurns.
var sectionBands = map[string]string{
	"needs-you": "crimson", "dates-and-deadlines": "gold", "calendar": "lilac", "waiting-on": "aqua", "money": "mint",
	"subscriptions": "teal-l", "new-people": "peach", "travel": "aqua", "deliveries": "gold-deep", "attachments": "lilac",
	"newsletters": "peach", "code": "lilac", "security": "crimson", "unsubscribe": "mint", "people": "peach", "work": "lilac",
	"your-inbox": "aqua", "for-your-accountant": "gold", "loudest-you-never-open": "crimson", "gone-quiet": "lilac",
	"cant-unsubscribe": "gold-deep",
}

var bandTurns = []string{"aqua", "mint", "lilac", "gold", "peach"}

func (d *document) band(id string) string {
	c, ok := sectionBands[id]
	if !ok {
		c = bandTurns[d.turn%len(bandTurns)]
		d.turn++
	}
	return "var(--" + c + ")"
}

func (d *document) closeSection() {
	if d.open {
		d.body.WriteString("</details>\n</section>\n")
		d.open = false
	}
}

// list renders a run of list items. An item "and 12 more" folds every item after it, up to the end of
// the list, under a line the reader can open. rest, when set, is a table whose rows the list's last
// item, "and 12 more", folds instead.
func (d *document) list(items []Block, rest *Block) {
	// Find the fold: the first top-level "and 12 more" with items after it.
	fold := -1
	for i, it := range items {
		if _, more := More(it.Text); more && it.Level == 0 && i < len(items)-1 {
			fold = i
			break
		}
	}
	if rest != nil {
		fold = len(items) - 1
	}
	if fold < 0 {
		writeList(&d.body, items, "")
		return
	}
	var hidden strings.Builder
	if rest != nil {
		table := &document{ids: d.ids}
		table.table(*rest, "", nil)
		hidden.WriteString(table.body.String())
	} else {
		writeList(&hidden, items[fold+1:], "")
	}
	more := `<li class="more"><details><summary>` + Inline(items[fold].Text) + "</summary>\n" + hidden.String() + "</details></li>\n"
	if fold == 0 {
		tag := listTag(items[0])
		d.body.WriteString("<" + tag + ">\n" + more + "</" + tag + ">\n")
		return
	}
	writeList(&d.body, items[:fold], more)
}

func listTag(it Block) string {
	if it.Kind == KindNumber {
		return "ol"
	}
	return "ul"
}

// writeList writes list items as nested lists. last, when set, is one more ready-made item that closes
// the outermost list.
func writeList(b *strings.Builder, items []Block, last string) {
	var open []string // stack of open list tags
	closeTo := func(depth int) {
		for len(open) > depth {
			b.WriteString("</li>\n")
			if len(open) == 1 {
				b.WriteString(last)
			}
			b.WriteString("</" + open[len(open)-1] + ">\n")
			open = open[:len(open)-1]
		}
	}
	for _, it := range items {
		tag := listTag(it)
		depth := it.Level + 1
		if len(open) > depth {
			closeTo(depth)
		}
		if len(open) == depth && open[depth-1] != tag && depth > 1 {
			closeTo(depth - 1)
		}
		class := ""
		if _, more := More(it.Text); more && it.Level == 0 {
			class = ` class="more"`
		}
		if len(open) == depth {
			b.WriteString("</li>\n<li" + class + ">")
		} else {
			for len(open) < depth {
				b.WriteString("<" + tag + ">\n<li" + class + ">")
				open = append(open, tag)
			}
		}
		b.WriteString(Inline(it.Text))
		for _, line := range it.Detail {
			b.WriteString(`<span class="detail">` + Inline(line) + "</span>")
		}
	}
	closeTo(0)
}

var numericRE = regexp.MustCompile(`^[-+−–(<>~≈]*\s?(?:[A-Z]{3}\s?|[A-Z]{0,2}[$€£¥₹₩₽₺₪₫฿₴₦]\s?)?[-−]?\d[\d.,'\x{00A0}\x{202F} ]*\s?(?:%|[A-Z]{3}|[$€£¥₹₩₽₺₪₫฿₴₦]|[kKmM]|bn)?\)?$`)

// numeric reports whether a table cell holds a number: an amount, a count, a share.
func numeric(cell string) bool {
	return numericRE.MatchString(strings.TrimSpace(Plain(cell)))
}

// barLength reports whether a cell is made only of block characters, and how many: "███████" is a bar
// of 7. The annual review writes its small charts this way, so that they read in plain Markdown too.
func barLength(cell string) (int, bool) {
	t := strings.TrimSpace(cell)
	if t == "" {
		return 0, false
	}
	for _, r := range t {
		if r < '█' || r > '▏' { // █ and the narrower blocks ▉▊▋▌▍▎▏
			return 0, false
		}
	}
	return utf8.RuneCountInString(t), true
}

// itemColumns are the columns of a brief's item tables, by heading, and the class each gets.
var itemColumns = map[string]string{"When": "c-when", "Who": "c-who", "What": "c-what", "Amount": "c-amount", "Count": "c-count", "Link": "c-link",
	// The senders page adds how often a sender writes and how much of it was opened.
	"A month": "c-month", "Opened": "c-opened"}

// itemTable reports whether a table is one of a brief's item tables: every heading is one of its
// columns, and Who or What is there. named is the class of each column.
func itemTable(header []string) (bool, []string) {
	named := make([]string, len(header))
	core := false
	for i, h := range header {
		c, ok := itemColumns[strings.TrimSpace(h)]
		if !ok {
			return false, nil
		}
		named[i] = c
		core = core || c == "c-who" || c == "c-what"
	}
	return core, named
}

// table renders a table. A column is right-aligned when its alignment marker says so, or when it has
// no marker and every cell in it is a number. A column of block-character cells is drawn as bars, each
// as wide as its cell is long compared with the longest cell of the column.
//
// fold and hidden are the "and 12 more" line and the rows it folds, written in the same table after a
// row that opens them; fold is "" for a table with nothing folded.
func (d *document) table(t Block, fold string, hidden [][]string) {
	width := len(t.Header)
	all := append(slices.Clone(t.Rows), hidden...)
	align := make([]string, width)
	longest := make([]int, width) // the longest bar of each column; 0 = not a column of bars
	for c := 0; c < width; c++ {
		align[c] = t.Align[c]
		numbers, filled, bars := 0, 0, 0
		for _, row := range all {
			if strings.TrimSpace(row[c]) == "" {
				continue
			}
			filled++
			if n, ok := barLength(row[c]); ok {
				bars++
				longest[c] = max(longest[c], n)
			} else if numeric(row[c]) {
				numbers++
			}
		}
		if bars == 0 || bars != filled {
			longest[c] = 0
		}
		if align[c] == AlignNone && filled > 0 && numbers == filled {
			align[c] = AlignRight
		}
	}
	// A table of a brief's items (When, Who, What, Amount, Count, Link) gets a class for each of its
	// columns, so the page can grey the dates, keep the link at the right, and turn each row into a
	// small card on a phone.
	items, named := itemTable(t.Header)
	class := func(c int) string {
		var cl []string
		switch {
		case longest[c] > 0:
			cl = append(cl, "bar")
		case align[c] == AlignRight:
			cl = append(cl, "num")
		case align[c] == AlignCenter:
			cl = append(cl, "mid")
		}
		if items {
			cl = append(cl, named[c])
		}
		if len(cl) == 0 {
			return ""
		}
		return ` class="` + strings.Join(cl, " ") + `"`
	}
	b := &d.body
	if items {
		b.WriteString("<div class=\"table\"><table class=\"items\">\n<thead><tr>")
	} else {
		b.WriteString("<div class=\"table\"><table>\n<thead><tr>")
	}
	for c, h := range t.Header {
		b.WriteString("<th" + class(c) + ">" + Inline(h) + "</th>")
	}
	b.WriteString("</tr></thead>\n<tbody>\n")
	writeRows := func(rows [][]string) {
		for _, row := range rows {
			b.WriteString("<tr>")
			for c := 0; c < width; c++ {
				b.WriteString("<td" + class(c) + ">")
				if n, ok := barLength(row[c]); ok && longest[c] > 0 {
					percent := max(n*100/longest[c], 1)
					b.WriteString(`<span class="bar" style="width:` + strconv.Itoa(percent) + `%"></span>`)
				} else {
					b.WriteString(Inline(row[c]))
				}
				b.WriteString("</td>")
			}
			b.WriteString("</tr>\n")
		}
	}
	writeRows(t.Rows)
	if fold != "" && len(hidden) > 0 {
		// The page's script folds these rows when it loads, so without it every row still shows.
		b.WriteString("</tbody>\n<tbody class=\"more\"><tr><td colspan=\"" + strconv.Itoa(width) + "\"><button type=\"button\" aria-expanded=\"true\">" +
			Inline(fold) + "</button></td></tr></tbody>\n<tbody class=\"folded\">\n")
		writeRows(hidden)
	}
	b.WriteString("</tbody>\n</table></div>\n")
}
