// Package render turns the Markdown of a brief or an annual review into one self-contained HTML page.
//
// It reads the small Markdown subset sully writes: headings, bullet and numbered lists (one level of
// nesting, with an indented second line of detail under an item), paragraphs, tables with alignment
// markers, bold, italics, inline code and links. Everything else is escaped, so nothing a mail said can
// become markup.
//
// The page asks for nothing from anywhere: no fonts, images, scripts or styles from outside, and links
// only to http, https, mailto, message and mid addresses.
//
// Adapted from willy's render package (MIT, same owner), which had no tables, folds or contents list.
package render

import (
	"html"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Block kinds.
const (
	KindH1     = "h1"
	KindH2     = "h2"
	KindH3     = "h3"
	KindBullet = "bullet"
	KindNumber = "number"
	KindPara   = "para"
	KindTable  = "table"
)

// Column alignments of a table.
const (
	AlignNone   = ""
	AlignLeft   = "left"
	AlignRight  = "right"
	AlignCenter = "center"
)

// Block is one parsed Markdown block. The Notion delivery reads the same blocks.
type Block struct {
	Kind   string     // one of the Kind constants
	Text   string     // raw inline Markdown; empty for a table
	Level  int        // list nesting, 0 or 1
	Detail []string   // for a list item: the indented lines of detail under it
	Header []string   // for a table: the header cells
	Align  []string   // for a table: one alignment per column
	Rows   [][]string // for a table: the body rows
}

var (
	numberRE    = regexp.MustCompile(`^\d+[.)]\s+`)
	separatorRE = regexp.MustCompile(`^\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?$`)
)

// Parse splits Markdown into blocks.
func Parse(md string) []Block {
	var blocks []Block
	var para []string
	flush := func() {
		if len(para) > 0 {
			blocks = append(blocks, Block{Kind: KindPara, Text: strings.Join(para, " ")})
			para = nil
		}
	}
	lines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	inList := false // the last block is a list item and no empty line has ended the list
	for i := 0; i < len(lines); i++ {
		raw := strings.ReplaceAll(lines[i], "\t", "    ")
		indent := len(raw) - len(strings.TrimLeft(raw, " "))
		line := strings.TrimSpace(raw)
		level := 0
		if indent >= 2 {
			level = 1
		}
		switch {
		case line == "":
			flush()
			inList = false
		case strings.HasPrefix(line, "### "):
			flush()
			blocks, inList = append(blocks, Block{Kind: KindH3, Text: strings.TrimSpace(line[4:])}), false
		case strings.HasPrefix(line, "## "):
			flush()
			blocks, inList = append(blocks, Block{Kind: KindH2, Text: strings.TrimSpace(line[3:])}), false
		case strings.HasPrefix(line, "# "):
			flush()
			blocks, inList = append(blocks, Block{Kind: KindH1, Text: strings.TrimSpace(line[2:])}), false
		case strings.Contains(line, "|") && i+1 < len(lines) && isSeparator(lines[i+1]):
			flush()
			table := Block{Kind: KindTable, Header: cells(line), Align: aligns(lines[i+1])}
			for i += 2; i < len(lines) && strings.Contains(lines[i], "|") && strings.TrimSpace(lines[i]) != ""; i++ {
				table.Rows = append(table.Rows, cells(lines[i]))
			}
			i--
			blocks, inList = append(blocks, squareUp(table)), false
		case strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* "):
			flush()
			blocks, inList = append(blocks, Block{Kind: KindBullet, Text: strings.TrimSpace(line[2:]), Level: level}), true
		case numberRE.MatchString(line):
			flush()
			blocks, inList = append(blocks, Block{Kind: KindNumber, Text: numberRE.ReplaceAllString(line, ""), Level: level}), true
		case inList && indent >= 2:
			// An indented line under a list item is that item's second line of detail.
			last := &blocks[len(blocks)-1]
			last.Detail = append(last.Detail, line)
		default:
			inList = false
			para = append(para, line)
		}
	}
	flush()
	return blocks
}

func isSeparator(line string) bool {
	t := strings.TrimSpace(line)
	return strings.Contains(t, "-") && separatorRE.MatchString(t)
}

// cells splits one table line into its cells. A "\|" is a bar inside a cell.
func cells(line string) []string {
	t := strings.TrimSpace(line)
	t = strings.TrimPrefix(t, "|")
	if strings.HasSuffix(t, "|") && !strings.HasSuffix(t, `\|`) {
		t = t[:len(t)-1]
	}
	const escaped = "\x00"
	parts := strings.Split(strings.ReplaceAll(t, `\|`, escaped), "|")
	for i, p := range parts {
		parts[i] = strings.TrimSpace(strings.ReplaceAll(p, escaped, "|"))
	}
	return parts
}

func aligns(separator string) []string {
	parts := cells(separator)
	out := make([]string, len(parts))
	for i, p := range parts {
		left, right := strings.HasPrefix(p, ":"), strings.HasSuffix(p, ":")
		switch {
		case left && right:
			out[i] = AlignCenter
		case right:
			out[i] = AlignRight
		case left:
			out[i] = AlignLeft
		}
	}
	return out
}

// squareUp gives every row of a table the same number of cells.
func squareUp(t Block) Block {
	width := len(t.Header)
	for _, r := range t.Rows {
		width = max(width, len(r))
	}
	pad := func(row []string) []string {
		for len(row) < width {
			row = append(row, "")
		}
		return row
	}
	t.Header, t.Align = pad(t.Header), pad(t.Align)[:width]
	for i := range t.Rows {
		t.Rows[i] = pad(t.Rows[i])
	}
	return t
}

var (
	// [words](address), and ![words](address): a picture is never fetched, only its words are shown.
	linkRE = regexp.MustCompile(`(!?)\[([^\]]+)\]\(([^)\s]+)\)`)
	boldRE = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	// *words* or _words_, with no space inside the marks, so that "5 * 3 * 2" stays as it is.
	italicRE = regexp.MustCompile(`(^|[^*\w])[*_]([^*_\s](?:[^*_]*[^*_\s])?)[*_]`)
	codeRE   = regexp.MustCompile("`([^`]+)`")
	bareRE   = regexp.MustCompile(`(^|[\s(])(https?://[^\s<>"]+[^\s<>".,;:!?)])`)
	// The only places a link may lead: the web, a mail to write, and a message in the mail client.
	safeLinkRE = regexp.MustCompile(`(?i)^(https?://|mailto:|message:|mid:)[^\s<>"]+$`)
)

// SafeLink reports whether an address is one the page may link to: http, https, mailto, message or mid.
func SafeLink(address string) bool { return safeLinkRE.MatchString(address) }

// addressRE finds a mail address in escaped text, with a bracket or comma right against it.
var addressRE = regexp.MustCompile(`\(?[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+[),]?`)

// addressPartRE splits an address into the pieces a line may break between: "store", "+12", "@t", ".com".
var addressPartRE = regexp.MustCompile(`[@.+]?[^@.+]+|[@.+]`)

// longPart is the length past which a piece of an address may itself break: a name of 35 letters would
// otherwise push a table wider than the page.
const longPart = 12

// address marks a mail address so a narrow cell breaks it only before its "@", a "+" or a dot:
// "store+123@" then "t.shopifyemail" then ".com", never in the middle of a name unless the name alone is
// too long for a line. A bracket or comma against it stays with it.
func address(a string) string {
	var b strings.Builder
	b.WriteString(`<span class="addr">`)
	for i, part := range addressPartRE.FindAllString(a, -1) {
		if i > 0 && strings.ContainsAny(part[:1], "@.+") {
			b.WriteString("<wbr>")
		}
		if utf8.RuneCountInString(part) > longPart {
			b.WriteString(`<span class="long">` + part + `</span>`)
		} else {
			b.WriteString(part)
		}
	}
	return b.String() + `</span>`
}

// Inline converts inline Markdown to safe HTML. A link to anything but an http, https, mailto, message
// or mid address is shown as its words only.
func Inline(s string) string {
	// Pull links and code out first so their contents aren't reformatted, then escape everything else.
	var stash []string
	keep := func(h string) string {
		stash = append(stash, h)
		return "\x00" + strconv.Itoa(len(stash)-1) + "\x00"
	}
	s = strings.ReplaceAll(s, "\x00", "")
	s = codeRE.ReplaceAllStringFunc(s, func(m string) string {
		return keep("<code>" + html.EscapeString(codeRE.FindStringSubmatch(m)[1]) + "</code>")
	})
	s = linkRE.ReplaceAllStringFunc(s, func(m string) string {
		p := linkRE.FindStringSubmatch(m)
		if p[1] == "!" || !SafeLink(p[3]) {
			return p[2]
		}
		return keep(`<a href="` + html.EscapeString(p[3]) + `">` + html.EscapeString(Plain(p[2])) + `</a>`)
	})
	s = bareRE.ReplaceAllStringFunc(s, func(m string) string {
		p := bareRE.FindStringSubmatch(m)
		return p[1] + keep(`<a href="`+html.EscapeString(p[2])+`">`+html.EscapeString(p[2])+`</a>`)
	})
	s = html.EscapeString(s)
	s = addressRE.ReplaceAllStringFunc(s, address)
	s = boldRE.ReplaceAllString(s, "<strong>$1</strong>")
	s = italicRE.ReplaceAllString(s, "$1<em>$2</em>")
	for i, h := range stash {
		s = strings.Replace(s, "\x00"+strconv.Itoa(i)+"\x00", h, 1)
	}
	return s
}

// Plain strips inline Markdown.
func Plain(s string) string {
	s = linkRE.ReplaceAllString(s, "$2")
	s = strings.NewReplacer("**", "", "`", "").Replace(s)
	s = italicRE.ReplaceAllString(s, "$1$2")
	return s
}

// Title returns the first heading's plain text.
func Title(md string) string {
	for _, bl := range Parse(md) {
		if bl.Kind == KindH1 {
			return Plain(bl.Text)
		}
	}
	return "Mail brief"
}

var (
	moreRE  = regexp.MustCompile(`(?i)^(?:\.\.\.|…)?\s*and (\d+) more\.?$`)
	countRE = regexp.MustCompile(`^(.*\S)\s*\((\d+)\)$`)
)

// More reports whether a list item is the line a long list folds into, "and 12 more", and how many
// items it stands for. In the HTML page the items after such a line are kept under a fold; Short cuts
// them from the Markdown.
func More(item string) (n int, ok bool) {
	m := moreRE.FindStringSubmatch(strings.TrimSpace(Plain(item)))
	if m == nil {
		return 0, false
	}
	n, err := strconv.Atoi(m[1])
	return n, err == nil && n > 0
}

// MoreLine writes the line a long list folds into.
func MoreLine(n int) string { return "and " + strconv.Itoa(n) + " more" }

// HeadingCount splits a heading into its name and its count: "Needs you (3)" gives "Needs you", 3.
// A heading without a count gives 0.
func HeadingCount(heading string) (name string, count int) {
	plain := strings.TrimSpace(Plain(heading))
	if m := countRE.FindStringSubmatch(plain); m != nil {
		if n, err := strconv.Atoi(m[2]); err == nil {
			return m[1], n
		}
	}
	return plain, 0
}

// Anchor is the id a heading gets in the page, so that other files can link to a section:
// "Needs you (3)" gives "needs-you".
func Anchor(heading string) string {
	name, _ := HeadingCount(heading)
	var b strings.Builder
	dash := true // no dash at the start
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || unicode.IsDigit(r) {
			b.WriteRune(r)
			dash = false
		} else if !dash {
			b.WriteByte('-')
			dash = true
		}
	}
	id := strings.TrimRight(b.String(), "-")
	if id == "" {
		return "section"
	}
	return id
}

var listLineRE = regexp.MustCompile(`^\s*(?:[-*]\s+|\d+[.)]\s+)(.*)$`)

// Short returns the Markdown without what the HTML page keeps under its folds: after an "and 12 more"
// line, the rest of its list and the rest of a table that follows it are left out. The brief's length
// budget is measured on this form, and `sully brief --print` writes it; the files keep the whole text.
func Short(md string) string {
	return Folds(md, func(more string, _ []string) []string { return []string{more} })
}

// Callouts turns every fold into an Obsidian callout that starts folded: "> [!note]- and 12 more" with
// the folded lines inside it, so the note in a vault opens and closes the way the HTML page does.
func Callouts(md string) string {
	text := Folds(md, func(more string, hidden []string) []string {
		m := listLineRE.FindStringSubmatch(more)
		out := []string{"", "> [!note]- " + strings.TrimSpace(m[1])}
		for _, line := range hidden {
			if strings.TrimSpace(line) == "" {
				out = append(out, ">")
				continue
			}
			out = append(out, "> "+line)
		}
		return append(out, "")
	})
	// The callout stands apart from what comes before and after it, by one empty line.
	for strings.Contains(text, "\n\n\n") {
		text = strings.ReplaceAll(text, "\n\n\n", "\n\n")
	}
	return text
}

// Folds finds each fold in the Markdown, a top-level "and 12 more" list item and what it folds away,
// and replaces both with what f returns for them. What a fold keeps: the list items after the line, as
// far as the list goes, or the rows of a table that comes straight after it.
func Folds(md string, f func(more string, hidden []string) []string) string {
	lines := strings.Split(md, "\n")
	var out []string
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		m := listLineRE.FindStringSubmatch(line)
		if m == nil || strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			out = append(out, line)
			continue
		}
		if _, ok := More(m[1]); !ok {
			out = append(out, line)
			continue
		}
		end := foldEnd(lines, i+1)
		out = append(out, f(line, lines[i+1:end])...)
		i = end - 1
	}
	return strings.Join(out, "\n")
}

// foldEnd is where the fold that starts at line i ends: the first line that is not part of it. A fold
// keeps either list items or the rows of one table, never both.
func foldEnd(lines []string, i int) int {
	items, table := false, false
	for ; i < len(lines); i++ {
		line := lines[i]
		switch {
		case strings.TrimSpace(line) == "":
			// An empty line ends the fold, unless more of what it keeps follows it.
			next := i + 1
			for next < len(lines) && strings.TrimSpace(lines[next]) == "" {
				next++
			}
			switch {
			case next >= len(lines) || table:
				return i
			case isListLine(lines[next]):
			case isTableLine(lines[next]) && !items:
			default:
				return i
			}
			i = next - 1
		case isTableLine(line):
			if items {
				return i
			}
			table = true
		case table:
			return i
		case isListLine(line) || strings.HasPrefix(line, "  ") || strings.HasPrefix(line, "\t"):
			items = true
		default:
			return i
		}
	}
	return i
}

func isTableLine(line string) bool { return strings.HasPrefix(strings.TrimSpace(line), "|") }

func isListLine(line string) bool { return listLineRE.MatchString(line) }
