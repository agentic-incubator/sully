package review

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// deps wires the package to the made-up mailbox the way cmd/sully wires it to the real one.
func (w *world) deps(m Model) Deps {
	return Deps{Model: m, ModelName: "test-model", Source: w.mail, Store: w.db, RO: w.db.Reader(), Query: w.engine(), Currency: "USD", Now: fixedNow}
}

// The whole path: read a year of receipts, then write its review and its spreadsheet.
func TestExtractThenRun(t *testing.T) {
	y := buildYear(t)
	ctx := context.Background()
	var logs []string
	logf := func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) }

	// Reading the receipts, in two sittings: the first stops after forty mails.
	reader := y.deps(y.model)
	reader.Log = logf
	for _, yr := range []int{2024, 2025} {
		first, err := Extract(ctx, reader, ExtractOptions{Year: yr, Limit: 40})
		if err != nil {
			t.Fatal(err)
		}
		rest, err := Extract(ctx, reader, ExtractOptions{Year: yr})
		if err != nil {
			t.Fatal(err)
		}
		if first.Read > 40 || first.Read+rest.Read != first.Waiting || rest.Waiting != first.Waiting-first.Read || len(first.Rejected)+len(rest.Rejected) != 0 {
			t.Fatalf("%d: first sitting %+v, second %+v", yr, first, rest)
		}
		again, err := Extract(ctx, reader, ExtractOptions{Year: yr})
		if err != nil || again.Waiting != 0 || again.Read != 0 {
			t.Fatalf("%d: a third sitting found work: %+v, %v", yr, again, err)
		}
	}
	asked := y.model.calls()

	// Writing the review.
	writer := &writerModel{answer: carefulRemarks}
	d := y.deps(writer)
	d.Log = logf
	var sheet bytes.Buffer
	res, err := Run(ctx, d, Options{Year: 2025, CSV: &sheet})
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "review-2025.golden", res.Markdown)
	if res.Totals.Receipts != 145 || res.Totals.Repeats != 2 || !res.Report.ModelUsed || len(writer.inputs) != 1 {
		t.Errorf("receipts %d, repeats %d, report %+v", res.Totals.Receipts, res.Totals.Repeats, res.Report)
	}
	if y.model.calls() != asked {
		t.Error("writing a review read mail again")
	}
	records, err := csv.NewReader(&sheet).ReadAll()
	if err != nil || len(records) != 1+145+2 {
		t.Errorf("the spreadsheet has %d lines, %v", len(records), err)
	}

	t.Run("no model", func(t *testing.T) {
		writer := &writerModel{answer: carefulRemarks}
		res, err := Run(ctx, y.deps(writer), Options{Year: 2025, NoModel: true})
		if err != nil {
			t.Fatal(err)
		}
		golden(t, "review-2025-no-model.golden", res.Markdown)
		if len(writer.inputs) != 0 || res.Report.ModelUsed {
			t.Error("the model was asked although the review was to be written without it")
		}
		// And with no model set up at all.
		none, err := Run(ctx, y.deps(nil), Options{Year: 2025})
		if err != nil || none.Markdown != res.Markdown {
			t.Errorf("with no model: %v", err)
		}
	})

	t.Run("skip and pins", func(t *testing.T) {
		d := y.deps(nil)
		d.Merchants = map[string]string{"Tailspin Pizza": "Groceries"}
		var sheet bytes.Buffer
		res, err := Run(ctx, d, Options{Year: 2025, Skip: []string{"people", "work", "inbox"}, CSV: &sheet})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(res.Markdown, "## People") || strings.Contains(res.Markdown, "## Your inbox") || strings.Contains(res.Markdown, "Dining and takeout         |") {
			t.Errorf("skipped sections or an unpinned category are in the review:\n%s", res.Markdown)
		}
		if !strings.Contains(sheet.String(), ",Tailspin Pizza,") || strings.Contains(sheet.String(), "Tailspin Pizza,36.21,USD,Dining") ||
			!strings.Contains(sheet.String(), ",USD,Groceries,TP-501,") {
			t.Errorf("the spreadsheet does not carry the pinned category:\n%.600s", sheet.String())
		}
	})

	t.Run("money only, without the read API", func(t *testing.T) {
		d := y.deps(nil)
		d.Query = nil
		res, err := Run(ctx, d, Options{Year: 2025})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(res.Markdown, "# 2025 in mail\n145 receipts from 18 merchants.\n") || strings.Contains(res.Markdown, "## People") ||
			!strings.Contains(res.Markdown, "## Subscriptions") {
			t.Errorf("the money-only review:\n%.400s", res.Markdown)
		}
	})

	t.Run("what cannot be run", func(t *testing.T) {
		for name, tc := range map[string]struct {
			o    Options
			want string
		}{
			"no year":         {Options{}, "say which year"},
			"next year":       {Options{Year: 2027}, "2027 is not a year sully can review"},
			"long ago":        {Options{Year: 1066}, "choose one from 1990 to 2026"},
			"unknown section": {Options{Year: 2025, Skip: []string{"taxes"}}, `"taxes" is not a section of the review`},
		} {
			if _, err := Run(ctx, y.deps(nil), tc.o); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("%s: err = %v, want %q", name, err, tc.want)
			}
		}
		if _, err := Run(ctx, Deps{Now: fixedNow}, Options{Year: 2025}); err == nil {
			t.Error("a review without an index was written")
		}
		if _, err := Extract(ctx, y.deps(nil), ExtractOptions{Year: 2025}); err == nil || !strings.Contains(err.Error(), "needs a model") {
			t.Errorf("reading receipts without a model: %v", err)
		}
		if _, err := Extract(ctx, y.deps(y.model), ExtractOptions{}); err == nil || !strings.Contains(err.Error(), "say which year") {
			t.Errorf("reading receipts of no year: %v", err)
		}
	})

	// AGENTS.md: body text never goes on disk, and never into a log. The model read every receipt's
	// body, each with the same sentence in it; nothing sully kept may hold it.
	if !strings.Contains(strings.Join(y.model.inputs, "\n"), bodyOnly) {
		t.Fatal("the bodies never reached the model, so this test proves nothing")
	}
	kept := strings.Join(logs, "\n") + res.Markdown + sheet.String() + fmt.Sprintf("%+v", res.Totals)
	dir := filepath.Dir(y.db.Path())
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(dir, e.Name())) //nolint:gosec // a file of this test's own temporary folder
		if err != nil {
			t.Fatal(err)
		}
		kept += string(data)
	}
	for _, secret := range []string{bodyOnly, "heron", "frozen pond", "Hello Dana", "Visa ending", "Paid with"} {
		if strings.Contains(kept, secret) {
			t.Errorf("body text was kept: %q is in the index's files, the log, the review or the spreadsheet", secret)
		}
	}
	if len(logs) == 0 {
		t.Error("nothing was logged")
	}
}
