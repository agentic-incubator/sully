package review

import (
	"strconv"
	"strings"
)

// The review's lists are tables in the same order as a brief's: When, Who, What, Amount, Count, Link.
// A column shows only when a row has something in it, and a long table folds after foldAt under
// "and 12 more", the rest in a second table with the same columns.

const (
	colWhen = iota
	colWho
	colWhat
	colAmount
	colCount
	colLink
	columnCount
)

var columnNames = [columnCount]string{"When", "Who", "What", "Amount", "Count", "Link"}

// item is one row of a list.
type item [columnCount]string

// cellText makes text safe for a table cell: no bar that would end the cell.
func cellText(s string) string { return strings.ReplaceAll(s, "|", "/") }

// foldTable writes items as a table, folded past foldAt.
func foldTable(items []item) string {
	if len(items) == 0 {
		return ""
	}
	var on [columnCount]bool
	for _, it := range items {
		for c, v := range it {
			on[c] = on[c] || strings.TrimSpace(v) != ""
		}
	}
	var head strings.Builder
	head.WriteString("|")
	rule := "|"
	for c := range columnCount {
		if !on[c] {
			continue
		}
		head.WriteString(" " + columnNames[c] + " |")
		if c == colAmount || c == colCount {
			rule += " ---: |"
		} else {
			rule += " --- |"
		}
	}
	table := func(list []item) string {
		var b strings.Builder
		b.WriteString(head.String() + "\n" + rule + "\n|")
		for i, it := range list {
			if i > 0 {
				b.WriteString("\n|")
			}
			for c := range columnCount {
				if !on[c] {
					continue
				}
				v := strings.TrimSpace(it[c])
				if c == colWho && v != "" {
					v = "**" + v + "**"
				}
				b.WriteString(" " + v + " |")
			}
		}
		return b.String() + "\n"
	}
	if len(items) <= foldAt {
		return table(items)
	}
	return table(items[:foldAt]) + "\n- and " + strconv.Itoa(len(items)-foldAt) + " more\n\n" + table(items[foldAt:])
}
