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

// Short returns the Markdown without what the HTML page keeps under its folds: in a list, the items
// that come after an "and 12 more" line are left out. The Markdown file, Obsidian and Notion get this
// form; the HTML page gets the whole text.
func Short(md string) string {
	lines := strings.Split(md, "\n")
	var out []string
	cutting := false
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if cutting {
			switch {
			case strings.TrimSpace(line) == "":
				// An empty line ends the list unless more of the list follows it.
				next := i + 1
				for next < len(lines) && strings.TrimSpace(lines[next]) == "" {
					next++
				}
				if next < len(lines) && isListLine(lines[next]) {
					i = next - 1
					continue
				}
				cutting = false
			case isListLine(line) || strings.HasPrefix(line, "  ") || strings.HasPrefix(line, "\t"):
				continue
			default:
				cutting = false
			}
		}
		out = append(out, line)
		if m := listLineRE.FindStringSubmatch(line); m != nil && !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
			if _, ok := More(m[1]); ok {
				cutting = true
			}
		}
	}
	return strings.Join(out, "\n")
}

func isListLine(line string) bool { return listLineRE.MatchString(line) }
