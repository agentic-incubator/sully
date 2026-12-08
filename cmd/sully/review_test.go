package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// Every merchant, order and amount in these tests is made up.

// reviewRemarks is what the scripted model writes for a review: one sentence, a few words for March,
// and one amount that sully never added up.
const reviewRemarks = `{"money": "A steady year, apart from $9,999.00 nobody spent.", "months": {"Mar": "groceries and a hotel"}}`

// receipt is one made-up receipt from last year. Its text names the amount, and holds the canary.
type receipt struct {
	from, name, subject string
	day                 time.Time
	amount              string
}

var lastYearsReceipts = []receipt{
	{"receipts@northwind.example", "Northwind Market", "Your receipt NW-1", time.Date(2025, 3, 3, 9, 0, 0, 0, time.UTC), "42.00"},
	{"receipts@northwind.example", "Northwind Market", "Your receipt NW-2", time.Date(2025, 3, 17, 9, 0, 0, 0, time.UTC), "18.40"},
	{"bookings@tailspin.example", "Tailspin Hotels", "Booking confirmation TS-9", time.Date(2025, 3, 20, 9, 0, 0, 0, time.UTC), "120.50"},
}

// reviewing is a made-up computer with last year's receipts in its mail, a scripted model on this
// computer as the engine, and a folder of the test's own for what sully writes.
func reviewing(t *testing.T) (w *world, m *models, out string) {
	t.Helper()
	w, m, out = briefing(t, "")
	for _, r := range lastYearsReceipts {
		w.deliver(mail{from: r.from, fromName: r.name, subject: r.subject, received: r.day,
			body: r.name + "\r\nTotal: USD " + r.amount + "\r\n" + canary})
	}
	w.fromRiley("lunch on Friday?", time.Date(2025, 3, 4, 9, 0, 0, 0, time.UTC))
	m.script = receiptReader(t)
	return w, m, out
}

// receiptReader is a model that fills in one row for the receipt it is shown, and writes the remarks
// of a review. It fails the test when it is offered a tool.
func receiptReader(t *testing.T) func(chatRequest) reply {
	return func(req chatRequest) reply {
		if len(req.offered()) != 0 {
			t.Errorf("the model was offered the tools %v", req.offered())
		}
		var said strings.Builder
		for _, msg := range req.Messages {
			said.WriteString(msg.Content + "\n")
		}
		text := said.String()
		if strings.Contains(text, "Write the remarks") {
			return say(reviewRemarks)
		}
		for _, r := range lastYearsReceipts {
			if strings.Contains(text, r.subject) {
				return say(fmt.Sprintf(`{"purchases": [{"kind": "purchase", "date": %q, "merchant": %q, "amount": %q, "currency": "USD"}]}`,
					r.day.Format("2006-01-02"), r.name, r.amount))
			}
		}
		return say(`{"purchases": []}`)
	}
}

func TestExtractAndReview(t *testing.T) {
	w, m, out := reviewing(t)
	var opened []string
	oldLaunch := launch
	launch = func(_ context.Context, _, link string) error { opened = append(opened, link); return nil }
	t.Cleanup(func() { launch = oldLaunch })

	for _, cmd := range []string{"extract", "review"} {
		if res := w.sully(cmd); res.code != exitUsage || !strings.Contains(res.stderr, "sully "+cmd+" --year 2025") {
			t.Errorf("%s without a year: exit %d, %q", cmd, res.code, res.stderr)
		}
		if res := w.sully(cmd, "--year", "2025"); res.code != exitFailure || !strings.Contains(res.stderr, "sully sync") {
			t.Errorf("%s before the first sync: exit %d, %q", cmd, res.code, res.stderr)
		}
	}
	w.ok("sync")

	// A dry run of the review says what there is, writes nothing and asks no model.
	v := w.object(exitOK, "review", "--year", "2025", "--dry-run", "--csv", filepath.Join(out, "rows.csv"), "--json")
	for key, want := range map[string]any{
		"year": float64(2025), "dry_run": true, "written": false, "receipts": float64(0), "receipts_unread": float64(3), "model_used": false,
		"markdown_file": filepath.Join(out, "review-2025.md"), "html_file": filepath.Join(out, "review-2025.html"), "months": float64(12),
	} {
		if got := path(t, v, key); got != want {
			t.Errorf("review --dry-run --json: %s = %v, want %v", key, got, want)
		}
	}
	if res := w.ok("review", "--year", "2025", "--dry-run"); !strings.Contains(res.stdout, "Nothing was written") || !strings.Contains(res.stdout, "3 mails look like a receipt") ||
		!strings.Contains(res.stdout, "sully extract --year 2025") {
		t.Errorf("review --dry-run:\n%s", res.stdout)
	}
	if _, chats := m.sent(); len(chats) != 0 || len(filesIn(t, out)) != 0 {
		t.Fatalf("a dry run asked the model %d times, wrote %d files, or read mail", len(chats), len(filesIn(t, out)))
	}

	// Reading the receipts: one first, then the rest, then nothing is left.
	v = w.object(exitOK, "extract", "--year", "2025", "--limit", "1", "--json")
	for key, want := range map[string]any{
		"year": float64(2025), "waiting": float64(3), "read": float64(1), "still_waiting": float64(2), "purchases": float64(1), "stopped": false,
		"duplicates": float64(0), "not_downloaded": float64(0), "unreadable": float64(0),
	} {
		if got := path(t, v, key); got != want {
			t.Errorf("extract --limit 1 --json: %s = %v, want %v", key, got, want)
		}
	}
	res := w.ok("extract", "--year", "2025")
	if !strings.Contains(res.stdout, "Read 2 of 2 receipt-like mails from 2025: 2 purchases kept.") || !strings.Contains(res.stdout, "sully review --year 2025") ||
		!strings.Contains(res.stderr, "looked at 2 of 2 receipt-like mails") {
		t.Errorf("extract:\n%s\n%s", res.stdout, res.stderr)
	}
	if res := w.ok("extract", "--year", "2025"); !strings.Contains(res.stdout, "Nothing to read") {
		t.Errorf("extract with nothing left:\n%s", res.stdout)
	}
	_, chats := m.sent()
	if len(chats) != 3 || !strings.Contains(m.everything(), canary) {
		t.Fatalf("the model was asked %d times for 3 receipts, or never shown their text", len(chats))
	}

	// The review: two files and a spreadsheet, every number sully's own, the engine's extra amount gone.
	sheet := filepath.Join(t.TempDir(), "rows.csv")
	v = w.object(exitOK, "review", "--year", "2025", "--csv", sheet, "--open", "--json")
	for key, want := range map[string]any{
		"written": true, "dry_run": false, "receipts": float64(3), "merchants": float64(2), "receipts_unread": float64(0), "model_used": true,
		"model_note": "", "amounts_removed": float64(1), "opened": true, "csv_file": sheet,
	} {
		if got := path(t, v, key); got != want {
			t.Errorf("review --json: %s = %v, want %v", key, got, want)
		}
	}
	money := path(t, v, "money").([]any)
	if len(money) != 1 || path(t, money[0], "currency") != "USD" || path(t, money[0], "spent_minor") != float64(18090) || path(t, money[0], "spent") != "180.90 USD" ||
		path(t, money[0], "purchases") != float64(3) {
		t.Errorf("the review's money: %v", money)
	}
	files := filesIn(t, out)
	md, page := files["review-2025.md"], files["review-2025.html"]
	if len(files) != 2 || !strings.Contains(md, "180.90 USD") || !strings.Contains(md, "Northwind Market") || !strings.Contains(md, "A steady year") ||
		strings.Contains(md, "9,999") || !strings.Contains(page, "<html") || !strings.Contains(page, "180.90 USD") {
		t.Errorf("the review's files: %v\n%s", len(files), md)
	}
	if len(opened) != 1 || opened[0] != filepath.Join(out, "review-2025.html") {
		t.Errorf("--open opened %v", opened)
	}
	rows, err := os.ReadFile(sheet) //nolint:gosec // G304: a file in this test's own temporary folder
	if info, statErr := os.Stat(sheet); err != nil || statErr != nil || info.Mode().Perm() != 0o600 || strings.Count(string(rows), "\n") != 4 ||
		!strings.Contains(string(rows), "Tailspin Hotels") {
		t.Errorf("the spreadsheet: %v %v\n%s", err, statErr, rows)
	}
	_, chats = m.sent()
	if len(chats) != 4 {
		t.Fatalf("the model was asked %d times, want once more for the review", len(chats))
	}
	asked := ""
	for _, msg := range chats[3].Messages {
		asked += msg.Content
	}
	if strings.Contains(asked, canary) || strings.Contains(asked, bodySentinel) || !strings.Contains(asked, "Northwind Market") {
		t.Errorf("the writer of the review was shown the text of a mail, or not the totals:\n%s", asked)
	}

	// Without the model the numbers are the same, in another folder.
	other := filepath.Join(t.TempDir(), "elsewhere")
	res = w.ok("review", "--year", "2025", "--no-model", "--out", other)
	if !strings.Contains(res.stdout, "Wrote the review of 2025: 3 receipts from 2 merchants.") || !strings.Contains(res.stdout, filepath.Join(other, "review-2025.html")) ||
		!strings.Contains(res.stdout, "180.90 USD spent") {
		t.Errorf("review --no-model:\n%s", res.stdout)
	}
	if plain := filesIn(t, other)["review-2025.md"]; !strings.Contains(plain, "180.90 USD") || strings.Contains(plain, "A steady year") {
		t.Errorf("the review without the model:\n%s", plain)
	}
	if _, chats = m.sent(); len(chats) != 4 {
		t.Errorf("--no-model asked the model")
	}

	// Nothing of a mail's text is anywhere but in what the model was sent to read.
	w.noTextInTheIndex()
	for name, text := range files {
		if strings.Contains(text, canary) || strings.Contains(text, bodySentinel) {
			t.Errorf("%s holds the text of a mail", name)
		}
	}
	// This year is still running: the review says so.
	if res := w.ok("review", "--year", "2026", "--no-model", "--dry-run"); !strings.Contains(res.stdout, "2026 is not over yet: this covers January to December") {
		t.Errorf("a review of the running year:\n%s", res.stdout)
	}
}

// An engine that is not on this computer is shown no mail, so it reads no receipts; and the review is
// written without it. With engine.tools on, both use it.
func TestExtractWithAnEngineElsewhere(t *testing.T) {
	w, m, out := reviewing(t)
	cloud := m.elsewhere(t)
	w.settings(briefSettings(out, "") + cloud)
	w.ok("sync")

	res := w.sully("extract", "--year", "2025")
	if res.code != exitFailure || !strings.Contains(res.stderr, "engine on this computer") || !strings.Contains(res.stderr, "sully config set engine.tools true") {
		t.Errorf("extract with an engine elsewhere: exit %d, %q", res.code, res.stderr)
	}
	v := w.object(exitOK, "review", "--year", "2025", "--json")
	if path(t, v, "written") != true || path(t, v, "model_used") != false || !strings.Contains(path(t, v, "model_note").(string), "not on this computer") {
		t.Errorf("review with an engine elsewhere: %v", v)
	}
	if _, chats := m.sent(); len(chats) != 0 {
		t.Fatalf("an engine elsewhere was asked %d times, or mail was read for it", len(chats))
	}

	w.settings(briefSettings(out, "") + cloud + "tools = true\n")
	v = w.object(exitOK, "extract", "--year", "2025", "--json")
	if path(t, v, "read") != float64(3) || path(t, v, "purchases") != float64(3) {
		t.Errorf("extract with engine.tools on: %v", v)
	}
	if v = w.object(exitOK, "review", "--year", "2025", "--json"); path(t, v, "model_used") != true {
		t.Errorf("review with engine.tools on: %v", v)
	}
}

// When the engine does not answer, extract stops after a few tries, keeps what it has, and says what
// to do. A server that fails by quoting what it was sent does not get its words printed.
func TestExtractWhenTheEngineFails(t *testing.T) {
	w, m, out := reviewing(t)
	w.ok("sync")
	quoting, _ := quotingServer(t)
	w.settings(briefSettings(out, "") + "\n[engine]\npreset = \"ollama\"\nbase_url = \"" + quoting + "\"\nmodel = \"tiny-model\"\n")

	res := w.sully("extract", "--year", "2025", "--json")
	v := w.parse("extract --json", res.stdout)
	if res.code != exitFailure || path(t, v, "stopped") != true || path(t, v, "purchases") != float64(0) || path(t, v, "unreadable") == float64(0) ||
		!strings.Contains(res.stderr, "`sully extract --year 2025` goes on") {
		t.Errorf("extract with a failing engine: exit %d, %v\n%s", res.code, v, res.stderr)
	}
	// Read again, it says the moment to pass back, so the next run goes on where this one stopped.
	again := w.sully("extract", "--year", "2025", "--again")
	if again.code != exitFailure || !regexp.MustCompile("`sully extract --year 2025 --again-before \\d{4}-\\d\\d-\\d\\dT\\d\\d:\\d\\d:\\d\\d` goes on").MatchString(again.stderr) {
		t.Errorf("extract --again with a failing engine: exit %d\n%s", again.code, again.stderr)
	}
	if bad := w.sully("extract", "--year", "2025", "--again-before", "yesterday"); bad.code == 0 {
		t.Errorf("--again-before yesterday was taken")
	}
	if said := res.stdout + res.stderr; strings.Contains(said, canary) || strings.Contains(said, bodySentinel) || strings.Contains(said, "Total: USD") {
		t.Errorf("extract printed what the engine's server quoted from a mail:\n%s", said)
	}
	// The review is written all the same, and says the engine's words are missing.
	if v = w.object(exitOK, "review", "--year", "2025", "--json"); path(t, v, "written") != true || path(t, v, "model_used") != false {
		t.Errorf("review with a failing engine: %v", v)
	}

	// The engine comes back: the same command goes on.
	w.settings(briefSettings(out, "") + "\n[engine]\npreset = \"ollama\"\nbase_url = \"" + m.url + "\"\nmodel = \"tiny-model\"\n")
	if v = w.object(exitOK, "extract", "--year", "2025", "--json"); path(t, v, "read") != float64(3) || path(t, v, "purchases") != float64(3) {
		t.Errorf("extract after the engine came back: %v", v)
	}
}
