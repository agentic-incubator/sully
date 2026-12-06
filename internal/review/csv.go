package review

import (
	"encoding/csv"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
)

// The spreadsheet export: every purchase row of a year, one line each, for a spreadsheet or an
// accountant. Rows that repeat an earlier mail's purchase are in it too, marked in duplicate_of, so
// that nothing sully read is hidden; a sum should leave them out.

// csvHeader names the columns of the export.
var csvHeader = []string{
	"id", "date", "kind", "merchant", "amount", "currency", "category", "order_number", "description", "duplicate_of", "client_link", "web_link",
}

// WriteCSV writes the purchase rows dated in year as CSV, the oldest first. Amounts are plain numbers
// in the row's own currency ("1234.56"), never negative: the kind column says whether money went out
// or came back. duplicate_of holds the id of the row a repeat repeats.
//
// A cell that a spreadsheet would run as a formula, because it starts with "=", "+", "-" or "@", gets
// a single quote in front, which makes it plain text.
func WriteCSV(w io.Writer, year int, rows []Row) error {
	out := csv.NewWriter(w)
	if err := out.Write(csvHeader); err != nil {
		return fmt.Errorf("write the spreadsheet: %w", err)
	}
	sorted := make([]Row, 0, len(rows))
	for _, r := range rows {
		if r.Date.Year() == year {
			sorted = append(sorted, r)
		}
	}
	sort.SliceStable(sorted, func(i, j int) bool {
		a, b := sorted[i], sorted[j]
		if !a.Date.Equal(b.Date) {
			return a.Date.Before(b.Date)
		}
		return a.ID < b.ID
	})
	for _, r := range sorted {
		dup := ""
		if r.DupOf != 0 {
			dup = strconv.FormatInt(r.DupOf, 10)
		}
		amount := r.AmountMinor
		if amount < 0 {
			amount = -amount
		}
		record := []string{
			strconv.FormatInt(r.ID, 10),
			r.Date.Format("2006-01-02"),
			cell(r.Kind),
			cell(r.Merchant),
			plainAmount(amount, r.Currency),
			cell(r.Currency),
			cell(r.Category),
			cell(r.OrderNumber),
			cell(r.Description),
			dup,
			cell(r.ClientLink),
			cell(r.WebLink),
		}
		if err := out.Write(record); err != nil {
			return fmt.Errorf("write the spreadsheet: %w", err)
		}
	}
	out.Flush()
	if err := out.Error(); err != nil {
		return fmt.Errorf("write the spreadsheet: %w", err)
	}
	return nil
}

// cell makes a piece of text safe as a spreadsheet cell. Spreadsheets run a cell as a formula when it
// starts with "=", "+", "-" or "@" (also behind spaces, a tab or a line break), so such a cell gets a
// single quote in front. Quotes, commas and line breaks inside a cell are the CSV writer's job.
func cell(s string) string {
	trimmed := strings.TrimLeft(s, " \t\r\n")
	if trimmed == "" {
		return s
	}
	if strings.ContainsRune("=+-@", rune(trimmed[0])) || strings.ContainsAny(s[:1], "\t\r\n") {
		return "'" + s
	}
	return s
}
