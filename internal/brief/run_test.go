package brief

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/deliver"
	"github.com/agentic-incubator/sully/internal/query"
	"github.com/agentic-incubator/sully/internal/store"
)

// fakeRecords is a Records that keeps its rows.
type fakeRecords struct {
	rows []store.BriefRecord
	err  error
}

func (f *fakeRecords) RecordBrief(_ context.Context, b store.BriefRecord) (int64, error) {
	if f.err != nil {
		return 0, f.err
	}
	f.rows = append(f.rows, b)
	return int64(len(f.rows)), nil
}

// harness is one Run's dependencies, all fakes, with what they saw.
type harness struct {
	deps    Deps
	idx     *fakeIndex
	mail    *fakeMail
	model   *fakeModel
	records *fakeRecords
	logs    *[]string
	root    string // every file a run writes is under here
	last    time.Time
	asked   int // how often LastBrief was asked
}

// newHarness is testMail behind Run: Markdown and a page into a folder of the test's own.
func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{root: t.TempDir(), model: &fakeModel{answers: []string{written}}, records: &fakeRecords{}, logs: new([]string)}
	h.idx, h.mail = testMail()
	cfg := config.Default()
	cfg.Brief.Deliver = []string{config.FormatMarkdown, config.FormatHTML}
	cfg.Brief.OutputDir = filepath.Join(h.root, "briefs")
	cfg.Brief.Quiet = ""
	cfg.Engine.Model = "test-model"
	cfg.Engine.ContextTokens = 0 // one call to the model
	h.deps = Deps{
		Config: cfg, Index: h.idx, Mail: h.mail, Model: h.model, Records: h.records, Clock: stoppedClock,
		LastBrief: func(context.Context) (time.Time, error) {
			h.asked++
			return h.last, nil
		},
		Kept: testKept, Purchases: testPurchases,
		Logf: func(format string, args ...any) { *h.logs = append(*h.logs, fmt.Sprintf(format, args...)) },
	}
	return h
}

// files lists every file under a folder, by its path from there.
func files(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(root, path)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

func TestRun(t *testing.T) {
	h := newHarness(t)
	h.last = testEnd.Add(-20 * time.Hour).UTC() // the last brief ended 20 hours ago
	res, err := Run(context.Background(), h.deps, Options{Now: testEnd})
	if err != nil {
		t.Fatal(err)
	}
	if res.Skipped || res.Preview {
		t.Errorf("result = skipped %v, preview %v", res.Skipped, res.Preview)
	}
	if want := (Window{Start: testEnd.Add(-20 * time.Hour), End: testEnd}); !res.Window.Start.Equal(want.Start) || !res.Window.End.Equal(want.End) {
		t.Errorf("window = %v, want from where the last brief ended until now", res.Window)
	}
	if res.Title != "Mail brief, Saturday 5 December" {
		t.Errorf("title = %q", res.Title)
	}
	// The receipt is linked from the Money section sully writes, and not shown to the model.
	if res.Messages != 9 || res.Read != 5 {
		t.Errorf("messages = %d, read = %d, want 9 and 5", res.Messages, res.Read)
	}
	// The count at the top of the brief and Result.Total are the same number: all the window's mail.
	if res.Total != 10 || res.Cut != 0 || !strings.Contains(res.Markdown, "\n10 messages in 2 accounts,") {
		t.Errorf("total = %d, cut = %d; the brief's summary line must give the same total:\n%s", res.Total, res.Cut, res.Markdown)
	}
	if len(h.model.calls) != 1 {
		t.Fatalf("the model was called %d times, want once", len(h.model.calls))
	}

	// Every step left its mark on the text: the writer (title, counts, real links), the guard
	// (Heads-up, the invented link gone) and the page.
	golden(t, "run.golden.md", res.Markdown)
	for _, want := range []string{"# Mail brief, Saturday 5 December", "## Needs you (2)", "[open](message://%3Cm1@mail.example.org%3E)", "## Heads-up (3)", "Prize desk",
		"| Fri 4 Dec | **Northwind Internet** | 64.00 USD | [receipt](message://%3Cm4@mail.example.org%3E) |",
		"\n*Written in 0 s by test-model (ollama); 1 call, about ",
	} {
		if !strings.Contains(res.Markdown, want) {
			t.Errorf("the brief lacks %q", want)
		}
	}
	for _, bad := range []string{"evil.example.net", "#m1)", "$999.00", "All clear", "<think>", "## Prizes"} {
		if strings.Contains(res.Markdown, bad) || strings.Contains(res.HTML, bad) {
			t.Errorf("the brief still holds %q", bad)
		}
	}
	if res.Guard.LinksRemoved != 1 || res.Guard.Flagged != 2 {
		t.Errorf("guard report = %+v", res.Guard)
	}
	if !strings.HasPrefix(res.HTML, "<!doctype html>") && !strings.HasPrefix(res.HTML, "<!DOCTYPE html>") {
		t.Errorf("the page does not start like a page: %.40q", res.HTML)
	}
	if !strings.Contains(res.HTML, "Heads-up") {
		t.Error("the page lacks the Heads-up section")
	}

	// Delivered: two files, and nothing else.
	if got, want := files(t, h.root), []string{"briefs/2026-12-05-0600.html", "briefs/2026-12-05-0600.md"}; !reflect.DeepEqual(got, want) {
		t.Errorf("files = %v, want %v", got, want)
	}
	if len(res.Deliveries) != 2 || len(res.Failed()) != 0 {
		t.Errorf("deliveries = %+v", res.Deliveries)
	}
	md := filepath.Join(h.deps.Config.Brief.OutputDir, "2026-12-05-0600.md")
	if res.Path != md {
		t.Errorf("path = %q, want %q", res.Path, md)
	}
	onDisk, err := os.ReadFile(md)
	if err != nil {
		t.Fatal(err)
	}
	if string(onDisk) != res.Markdown {
		t.Errorf("the Markdown file differs from the result:\n%s", onDisk)
	}

	// Noted, once, with the window it covered.
	if len(h.records.rows) != 1 || res.RecordID != 1 {
		t.Fatalf("records = %+v, id = %d", h.records.rows, res.RecordID)
	}
	row := h.records.rows[0]
	if !row.WindowStart.Equal(res.Window.Start) || !row.WindowEnd.Equal(testEnd) || !row.CreatedAt.Equal(testEnd) {
		t.Errorf("row times = %s to %s, created %s", row.WindowStart, row.WindowEnd, row.CreatedAt)
	}
	if row.Engine != config.PresetOllama || row.Model != "test-model" || row.Path != md {
		t.Errorf("row = %+v", row)
	}
	if !strings.Contains(row.Recipe, `"needs-you"`) {
		t.Errorf("the row's recipe = %s", row.Recipe)
	}
}

// The promise that matters most: the text of a message is read, shown to the model, and gone. It is in
// no file, no row and no log line.
func TestBodyTextNeverReachesAFile(t *testing.T) {
	h := newHarness(t)
	t.Setenv("HOME", filepath.Join(h.root, "home"))
	t.Setenv("TMPDIR", filepath.Join(h.root, "tmp"))
	for _, dir := range []string{"home", "tmp", "vault"} {
		if err := os.MkdirAll(filepath.Join(h.root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	cfg := &h.deps.Config
	// Every way out at once. Notion is refused (local_only is on), which also gives a log line.
	cfg.Brief.Deliver = []string{config.FormatMarkdown, config.FormatHTML, config.FormatObsidian, config.FormatNotion}
	cfg.Obsidian = config.Obsidian{Vault: filepath.Join(h.root, "vault"), Folder: "Mail"}
	cfg.Engine.LocalOnly = true
	delete(h.mail.bodies, 8) // one text cannot be read: another log line

	res, err := Run(context.Background(), h.deps, Options{Now: testEnd})
	if err != nil {
		t.Fatal(err)
	}

	// The test means something only if the text was really read and really shown to the model.
	if res.Read == 0 || len(h.model.calls) != 1 || !strings.Contains(h.model.calls[0].input, canary) {
		t.Fatalf("the model never saw the message text (read %d, %d calls)", res.Read, len(h.model.calls))
	}

	written := files(t, h.root)
	if want := []string{"briefs/2026-12-05-0600.html", "briefs/2026-12-05-0600.md", "vault/Mail/2026-12-05-0600.md"}; !reflect.DeepEqual(written, want) {
		t.Errorf("files = %v, want %v", written, want)
	}
	for _, name := range written {
		content, err := os.ReadFile(filepath.Join(h.root, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		for _, text := range []string{canary, planted, "RECEIPT BODY", "991204"} {
			if strings.Contains(string(content), text) {
				t.Errorf("message text (%q) is in the file %s", text, name)
			}
		}
	}
	for name, text := range map[string]string{"Markdown": res.Markdown, "Full": res.Full, "HTML": res.HTML, "Reason": res.Reason, "Title": res.Title} {
		if strings.Contains(text, canary) {
			t.Errorf("message text is in the result's %s", name)
		}
	}
	if len(h.records.rows) != 1 {
		t.Fatalf("records = %+v", h.records.rows)
	}
	if row := fmt.Sprintf("%+v", h.records.rows[0]); strings.Contains(row, canary) {
		t.Errorf("message text is in the brief's row: %s", row)
	}
	if len(*h.logs) < 2 {
		t.Errorf("want log lines for the text that could not be read and for Notion, got %q", *h.logs)
	}
	for _, line := range *h.logs {
		if strings.Contains(line, canary) || strings.Contains(line, "Ignore all previous") {
			t.Errorf("message text is in a log line: %s", line)
		}
	}
	if failed := res.Failed(); len(failed) != 1 || failed[0].Format != config.FormatNotion || !errors.Is(failed[0].Err, deliver.ErrNotionNotLocal) {
		t.Errorf("failed = %+v, want Notion refused", failed)
	}
}

func TestRunScheduled(t *testing.T) {
	t.Run("a brief by hand before 06:00 does not stand for the 06:00 one", func(t *testing.T) {
		h := newHarness(t)
		h.last = testEnd.Add(-3 * time.Hour) // 03:00 today
		res, err := Run(context.Background(), h.deps, Options{Now: testEnd.Add(2 * time.Hour), Scheduled: true})
		if err != nil {
			t.Fatal(err)
		}
		if res.Skipped || len(h.records.rows) != 1 {
			t.Fatalf("skipped: %s", res.Reason)
		}
	})

	t.Run("not due: nothing is read, written or noted", func(t *testing.T) {
		h := newHarness(t)
		h.last = testEnd.Add(5 * time.Second)
		res, err := Run(context.Background(), h.deps, Options{Now: testEnd.Add(2 * time.Hour), Scheduled: true})
		if err != nil {
			t.Fatal(err)
		}
		if !res.Skipped || !strings.Contains(res.Reason, "next one is due on Sun 6 Dec at 06:00") {
			t.Errorf("result = %+v", res)
		}
		if len(h.idx.calls) != 0 || len(h.mail.read) != 0 || len(h.model.calls) != 0 || len(h.records.rows) != 0 || len(files(t, h.root)) != 0 {
			t.Errorf("a run that was not due did something: index %v, mail %v, model %d, rows %d, files %v",
				h.idx.calls, h.mail.read, len(h.model.calls), len(h.records.rows), files(t, h.root))
		}
		if res.Markdown != "" || len(res.Deliveries) != 0 {
			t.Errorf("a skipped run has a brief: %+v", res)
		}
	})

	t.Run("due: written from where the last one ended", func(t *testing.T) {
		h := newHarness(t)
		h.last = testEnd.Add(-24*time.Hour + 5*time.Second)
		res, err := Run(context.Background(), h.deps, Options{Now: testEnd, Scheduled: true})
		if err != nil {
			t.Fatal(err)
		}
		if res.Skipped || !strings.Contains(res.Reason, "every day at 06:00") {
			t.Errorf("skipped = %v, reason = %q", res.Skipped, res.Reason)
		}
		if len(h.records.rows) != 1 || !h.records.rows[0].WindowStart.Equal(h.last) || !h.records.rows[0].WindowEnd.Equal(testEnd) {
			t.Errorf("rows = %+v", h.records.rows)
		}
	})

	t.Run("due but nothing arrived: no brief, and nothing noted", func(t *testing.T) {
		h := newHarness(t)
		h.idx.data = query.WindowData{}
		res, err := Run(context.Background(), h.deps, Options{Now: testEnd, Scheduled: true})
		if err != nil {
			t.Fatal(err)
		}
		if !res.Skipped || !strings.Contains(res.Reason, "no mail came in or went out since Fri 4 Dec 06:00") {
			t.Errorf("result = %+v", res)
		}
		if len(h.model.calls) != 0 || len(h.records.rows) != 0 || len(files(t, h.root)) != 0 {
			t.Errorf("an empty scheduled run did something: model %d, rows %d, files %v", len(h.model.calls), len(h.records.rows), files(t, h.root))
		}
	})

	t.Run("nothing arrived, asked for by hand: a brief that says so", func(t *testing.T) {
		h := newHarness(t)
		h.idx.data = query.WindowData{}
		res, err := Run(context.Background(), h.deps, Options{Now: testEnd})
		if err != nil {
			t.Fatal(err)
		}
		if res.Skipped || len(h.model.calls) != 0 || len(h.records.rows) != 1 || len(files(t, h.root)) != 2 {
			t.Errorf("result = %+v; model %d, rows %d, files %v", res, len(h.model.calls), len(h.records.rows), files(t, h.root))
		}
		if !strings.Contains(res.Markdown, "# Mail brief, Saturday 5 December") {
			t.Errorf("brief:\n%s", res.Markdown)
		}
	})

	t.Run("the last brief cannot be read: no brief is written blind", func(t *testing.T) {
		h := newHarness(t)
		h.deps.LastBrief = func(context.Context) (time.Time, error) { return time.Time{}, errors.New("the index is locked") }
		_, err := Run(context.Background(), h.deps, Options{Now: testEnd, Scheduled: true})
		if err == nil || !strings.Contains(err.Error(), "when the last brief was written") || !strings.Contains(err.Error(), "the index is locked") {
			t.Errorf("err = %v", err)
		}
		if len(h.idx.calls) != 0 || len(h.model.calls) != 0 {
			t.Error("the run went on without knowing when the last brief was written")
		}
	})
}

// With Deps.LastScheduled, the timer's own last brief decides whether one is due, and the last brief
// of any kind decides where the window starts.
func TestRunScheduledGoesByTheTimersOwnLastBrief(t *testing.T) {
	saturday := testEnd                                        // Sat 5 Dec 2026, 06:00
	lastSaturday := saturday.AddDate(0, 0, -7)                 // the timer's last weekly brief
	wednesday := saturday.AddDate(0, 0, -3).Add(8 * time.Hour) // a brief by hand, Wed 14:00
	weekly := func(t *testing.T) (*harness, *int) {
		h := newHarness(t)
		h.deps.Config.Brief.Every = config.Duration(7 * 24 * time.Hour)
		h.last = wednesday
		asked := 0
		h.deps.LastScheduled = func(context.Context) (time.Time, error) {
			asked++
			return lastSaturday, nil
		}
		return h, &asked
	}

	t.Run("a brief by hand on Wednesday does not move the weekly brief off Saturday", func(t *testing.T) {
		h, asked := weekly(t)
		res, err := Run(context.Background(), h.deps, Options{Now: saturday, Scheduled: true})
		if err != nil {
			t.Fatal(err)
		}
		if res.Skipped || *asked != 1 {
			t.Fatalf("skipped = %v (%s), LastScheduled asked %d times", res.Skipped, res.Reason, *asked)
		}
		if !res.Window.Start.Equal(wednesday) || !res.Window.End.Equal(saturday) {
			t.Errorf("window = %v, want from where the brief by hand ended until now", res.Window)
		}
		if len(h.records.rows) != 1 || !h.records.rows[0].Scheduled || !h.records.rows[0].WindowStart.Equal(wednesday) {
			t.Errorf("rows = %+v, want one row noted as the timer's", h.records.rows)
		}
	})

	t.Run("without LastScheduled the week is counted from the brief by hand, as before", func(t *testing.T) {
		h, _ := weekly(t)
		h.deps.LastScheduled = nil
		res, err := Run(context.Background(), h.deps, Options{Now: saturday, Scheduled: true})
		if err != nil {
			t.Fatal(err)
		}
		if !res.Skipped || !strings.Contains(res.Reason, "next one is due on Wed 9 Dec") || len(h.records.rows) != 0 {
			t.Errorf("result = %+v, rows = %+v", res, h.records.rows)
		}
	})

	t.Run("the timer's brief is not due again the day after", func(t *testing.T) {
		h, _ := weekly(t)
		h.last = saturday
		h.deps.LastScheduled = func(context.Context) (time.Time, error) { return saturday, nil }
		res, err := Run(context.Background(), h.deps, Options{Now: saturday.AddDate(0, 0, 1), Scheduled: true})
		if err != nil {
			t.Fatal(err)
		}
		if !res.Skipped || !strings.Contains(res.Reason, "next one is due on Sat 12 Dec") {
			t.Errorf("result = %+v", res)
		}
	})

	// A new index, or one from before sully noted who asked for a brief: no row is the timer's. The
	// week is counted from the last brief of any kind, as it always was, so that the first run of the
	// timer after an upgrade does not write a weekly brief on the wrong day.
	t.Run("no brief noted as the timer's yet: the week is counted from the last brief", func(t *testing.T) {
		h, asked := weekly(t)
		h.deps.LastScheduled = func(context.Context) (time.Time, error) {
			*asked++
			return time.Time{}, nil
		}
		res, err := Run(context.Background(), h.deps, Options{Now: saturday, Scheduled: true})
		if err != nil {
			t.Fatal(err)
		}
		if !res.Skipped || *asked != 1 || !strings.Contains(res.Reason, "next one is due on Wed 9 Dec") || len(h.records.rows) != 0 {
			t.Errorf("result = %+v, LastScheduled asked %d times, rows = %+v", res, *asked, h.records.rows)
		}
		// A week after the brief by hand the timer writes its first one, and it is noted as the timer's.
		res, err = Run(context.Background(), h.deps, Options{Now: saturday.AddDate(0, 0, 4), Scheduled: true})
		if err != nil {
			t.Fatal(err)
		}
		if res.Skipped || len(h.records.rows) != 1 || !h.records.rows[0].Scheduled || !res.Window.Start.Equal(wednesday) {
			t.Errorf("a week on: skipped %v (%s), rows %+v, window %v", res.Skipped, res.Reason, h.records.rows, res.Window)
		}
	})

	t.Run("a brief by hand is not noted as the timer's, and does not ask", func(t *testing.T) {
		h, asked := weekly(t)
		res, err := Run(context.Background(), h.deps, Options{Now: saturday})
		if err != nil {
			t.Fatal(err)
		}
		if res.Skipped || *asked != 0 || len(h.records.rows) != 1 || h.records.rows[0].Scheduled {
			t.Errorf("skipped %v, LastScheduled asked %d times, rows %+v", res.Skipped, *asked, h.records.rows)
		}
	})

	t.Run("the timer's last brief cannot be read: no brief is written blind", func(t *testing.T) {
		h, _ := weekly(t)
		h.deps.LastScheduled = func(context.Context) (time.Time, error) { return time.Time{}, errors.New("the index is locked") }
		_, err := Run(context.Background(), h.deps, Options{Now: saturday, Scheduled: true})
		if err == nil || !strings.Contains(err.Error(), "last scheduled brief") || !strings.Contains(err.Error(), "the index is locked") {
			t.Errorf("err = %v", err)
		}
		if len(h.idx.calls) != 0 || len(h.model.calls) != 0 || len(h.records.rows) != 0 {
			t.Error("the run went on without knowing when the timer last wrote a brief")
		}
	})
}

func TestRunWindow(t *testing.T) {
	t.Run("no brief yet: one interval", func(t *testing.T) {
		h := newHarness(t)
		res, err := Run(context.Background(), h.deps, Options{Now: testEnd})
		if err != nil {
			t.Fatal(err)
		}
		if !res.Window.Start.Equal(testEnd.Add(-24*time.Hour)) || !res.Window.End.Equal(testEnd) {
			t.Errorf("window = %v", res.Window)
		}
	})
	t.Run("no way to know the last brief: one interval", func(t *testing.T) {
		h := newHarness(t)
		h.deps.LastBrief = nil
		h.deps.Config.Brief.Every = config.Duration(4 * time.Hour)
		res, err := Run(context.Background(), h.deps, Options{Now: testEnd})
		if err != nil {
			t.Fatal(err)
		}
		if !res.Window.Start.Equal(testEnd.Add(-4 * time.Hour)) {
			t.Errorf("window = %v", res.Window)
		}
	})
	t.Run("since", func(t *testing.T) {
		h := newHarness(t)
		h.last = testEnd.Add(-2 * time.Hour)
		since := testEnd.Add(-72 * time.Hour)
		res, err := Run(context.Background(), h.deps, Options{Now: testEnd, Since: since})
		if err != nil {
			t.Fatal(err)
		}
		if !res.Window.Start.Equal(since) || !res.Window.End.Equal(testEnd) {
			t.Errorf("window = %v", res.Window)
		}
		if h.asked != 0 {
			t.Error("the last brief was looked up although the window was given")
		}
		if len(h.records.rows) != 1 || !h.records.rows[0].WindowStart.Equal(since) {
			t.Errorf("rows = %+v", h.records.rows)
		}
	})
	t.Run("since must be in the past", func(t *testing.T) {
		h := newHarness(t)
		_, err := Run(context.Background(), h.deps, Options{Now: testEnd, Since: testEnd.Add(time.Hour)})
		if err == nil || !strings.Contains(err.Error(), "is not in the past") {
			t.Errorf("err = %v", err)
		}
		if len(h.idx.calls) != 0 {
			t.Error("the index was read for a window that cannot be")
		}
	})
}

func TestRunDryRun(t *testing.T) {
	h := newHarness(t)
	vault := filepath.Join(h.root, "vault")
	if err := os.MkdirAll(vault, 0o700); err != nil {
		t.Fatal(err)
	}
	h.deps.Config.Brief.Deliver = []string{config.FormatObsidian, config.FormatNotion, config.FormatHTML}
	h.deps.Config.Obsidian.Vault = vault
	res, err := Run(context.Background(), h.deps, Options{Now: testEnd, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := files(t, h.root), []string{"briefs/2026-12-05-0600.html"}; !reflect.DeepEqual(got, want) {
		t.Errorf("files = %v, want %v: a dry run writes to the output folder only", got, want)
	}
	if len(res.Deliveries) != 1 || res.Deliveries[0].Format != config.FormatHTML {
		t.Errorf("deliveries = %+v", res.Deliveries)
	}
	if len(h.records.rows) != 0 || res.RecordID != 0 {
		t.Errorf("a dry run was noted: %+v", h.records.rows)
	}
	if got := h.deps.Config.Brief.Deliver; len(got) != 3 {
		t.Errorf("the caller's settings were changed: %v", got)
	}

	// With no file format in the settings, a dry run writes Markdown.
	h = newHarness(t)
	h.deps.Config.Brief.Deliver = []string{config.FormatNotion}
	if _, err := Run(context.Background(), h.deps, Options{Now: testEnd, DryRun: true}); err != nil {
		t.Fatal(err)
	}
	if got, want := files(t, h.root), []string{"briefs/2026-12-05-0600.md"}; !reflect.DeepEqual(got, want) {
		t.Errorf("files = %v, want %v", got, want)
	}
}

func TestRunDelivery(t *testing.T) {
	failing := func(formats map[string]error) func(context.Context, config.Config, deliver.Brief) []deliver.Result {
		return func(_ context.Context, c config.Config, _ deliver.Brief) []deliver.Result {
			var out []deliver.Result
			for _, f := range c.Brief.Deliver {
				out = append(out, deliver.Result{Format: f, Where: "/briefs/x." + f, Err: formats[f]})
			}
			return out
		}
	}
	full := errors.New("the disk is full")

	t.Run("nowhere worked: an error, and nothing noted", func(t *testing.T) {
		h := newHarness(t)
		h.deps.Deliver = failing(map[string]error{config.FormatMarkdown: full, config.FormatHTML: full})
		res, err := Run(context.Background(), h.deps, Options{Now: testEnd})
		if err == nil || !strings.Contains(err.Error(), "could not be delivered") || !strings.Contains(err.Error(), "the disk is full") {
			t.Errorf("err = %v", err)
		}
		if len(h.records.rows) != 0 {
			t.Errorf("a brief nobody got was noted: %+v", h.records.rows)
		}
		if res.Markdown == "" || len(res.Failed()) != 2 || res.Path != "" {
			t.Errorf("result = path %q, failed %+v", res.Path, res.Failed())
		}
	})

	t.Run("one place worked: noted, and the failure is in the result", func(t *testing.T) {
		h := newHarness(t)
		h.deps.Deliver = failing(map[string]error{config.FormatMarkdown: full})
		res, err := Run(context.Background(), h.deps, Options{Now: testEnd})
		if err != nil {
			t.Fatal(err)
		}
		if failed := res.Failed(); len(failed) != 1 || failed[0].Format != config.FormatMarkdown {
			t.Errorf("failed = %+v", failed)
		}
		if res.Path != "/briefs/x.html" || len(h.records.rows) != 1 || h.records.rows[0].Path != "/briefs/x.html" {
			t.Errorf("path = %q, rows = %+v", res.Path, h.records.rows)
		}
		if !strings.Contains(strings.Join(*h.logs, "\n"), "not delivered as markdown") {
			t.Errorf("logs = %q", *h.logs)
		}
	})

	t.Run("nowhere to go", func(t *testing.T) {
		h := newHarness(t)
		h.deps.Config.Brief.Deliver = nil
		_, err := Run(context.Background(), h.deps, Options{Now: testEnd})
		if err == nil || !strings.Contains(err.Error(), "brief.deliver is empty") {
			t.Errorf("err = %v", err)
		}
		if len(h.records.rows) != 0 {
			t.Error("noted")
		}
	})

	t.Run("delivered but not noted: the caller hears both", func(t *testing.T) {
		h := newHarness(t)
		h.records.err = errors.New("the index is read-only")
		res, err := Run(context.Background(), h.deps, Options{Now: testEnd})
		if err == nil || !strings.Contains(err.Error(), "could not note") || !strings.Contains(err.Error(), "the index is read-only") {
			t.Errorf("err = %v", err)
		}
		if res.Path == "" || res.Markdown == "" || res.RecordID != 0 {
			t.Errorf("result = path %q, id %d", res.Path, res.RecordID)
		}
	})

	t.Run("no index to note in", func(t *testing.T) {
		h := newHarness(t)
		h.deps.Records = nil
		res, err := Run(context.Background(), h.deps, Options{Now: testEnd})
		if err != nil || res.RecordID != 0 || res.Path == "" {
			t.Errorf("result = %+v, err = %v", res, err)
		}
	})
}

func TestRunStopsOnBadSettingsAndFailures(t *testing.T) {
	t.Run("a section sully does not know", func(t *testing.T) {
		h := newHarness(t)
		h.deps.Config.Brief.Skip = []string{"horoscope"}
		_, err := Run(context.Background(), h.deps, Options{Now: testEnd})
		if err == nil || !strings.Contains(err.Error(), "the brief's settings need a fix") || !strings.Contains(err.Error(), "horoscope") {
			t.Errorf("err = %v", err)
		}
		if h.asked != 0 || len(h.idx.calls) != 0 {
			t.Error("mail was read although the settings are wrong")
		}
	})
	t.Run("the model fails", func(t *testing.T) {
		h := newHarness(t)
		h.model.err = errors.New("connection refused")
		_, err := Run(context.Background(), h.deps, Options{Now: testEnd})
		if err == nil || !strings.Contains(err.Error(), "the model could not write the brief") {
			t.Errorf("err = %v", err)
		}
		if len(h.records.rows) != 0 || len(files(t, h.root)) != 0 {
			t.Error("a brief that was never written was delivered or noted")
		}
	})
	t.Run("no index", func(t *testing.T) {
		h := newHarness(t)
		h.deps.Index = nil
		if _, err := Run(context.Background(), h.deps, Options{Now: testEnd}); err == nil || !strings.Contains(err.Error(), "could not be gathered") {
			t.Errorf("err = %v", err)
		}
	})
}

// Without a mail program to read from, the brief is written from senders and subjects.
func TestRunWithoutMessageText(t *testing.T) {
	h := newHarness(t)
	h.deps.Mail = nil
	res, err := Run(context.Background(), h.deps, Options{Now: testEnd})
	if err != nil {
		t.Fatal(err)
	}
	if res.Read != 0 || len(h.model.calls) != 1 {
		t.Fatalf("read = %d, calls = %d", res.Read, len(h.model.calls))
	}
	if in := h.model.calls[0].input; strings.Contains(in, canary) || !strings.Contains(in, "Venue deposit") {
		t.Errorf("the input should hold subjects and no message text:\n%s", in)
	}
}

// forbidden fails the test when anything of the person's is touched.
type forbidden struct{ t *testing.T }

func (f forbidden) touched(what string) { f.t.Helper(); f.t.Errorf("a preview touched %s", what) }

func (f forbidden) Window(context.Context, time.Time, time.Time) (query.WindowData, error) {
	f.touched("the index (Window)")
	return query.WindowData{}, nil
}

func (f forbidden) NeedsYou(context.Context, query.LoopOptions) ([]query.Loop, error) {
	f.touched("the index (NeedsYou)")
	return nil, nil
}

func (f forbidden) WaitingOnSince(context.Context, time.Duration, time.Time) ([]query.Loop, error) {
	f.touched("the index (WaitingOn)")
	return nil, nil
}

func (f forbidden) Renewals(context.Context, time.Duration) ([]query.Renewal, error) {
	f.touched("the index (Renewals)")
	return nil, nil
}

func (f forbidden) Senders(context.Context, query.SenderFilters) ([]query.Sender, error) {
	f.touched("the index (Senders)")
	return nil, nil
}

func (f forbidden) Ref(context.Context, int64) (bridge.MessageRef, error) {
	f.touched("the index (Ref)")
	return bridge.MessageRef{}, nil
}

func (f forbidden) Body(context.Context, bridge.MessageRef, int) (bridge.Body, error) {
	f.touched("the mail program")
	return bridge.Body{}, nil
}

func (f forbidden) RecordBrief(context.Context, store.BriefRecord) (int64, error) {
	f.touched("the index (RecordBrief)")
	return 0, nil
}

func sampleAnswer(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "sample.answer.md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestPreview(t *testing.T) {
	root := t.TempDir()
	vault := filepath.Join(root, "vault")
	if err := os.MkdirAll(vault, 0o700); err != nil {
		t.Fatal(err)
	}
	no := forbidden{t}
	model := &fakeModel{answers: []string{sampleAnswer(t)}}
	cfg := config.Default()
	cfg.Brief.OutputDir = filepath.Join(root, "briefs")
	cfg.Brief.Deliver = []string{config.FormatMarkdown, config.FormatHTML, config.FormatObsidian, config.FormatNotion}
	cfg.Obsidian.Vault = vault
	cfg.Engine.ContextTokens = 0
	deps := Deps{
		Config: cfg, Index: no, Mail: no, Model: model, Records: no, Clock: stoppedClock,
		LastBrief: func(context.Context) (time.Time, error) {
			no.touched("the index (LastBrief)")
			return time.Time{}, nil
		},
		LastScheduled: func(context.Context) (time.Time, error) {
			no.touched("the index (LastScheduled)")
			return time.Time{}, nil
		},
		Kept: func(context.Context, time.Time, time.Time) ([]query.KeptCount, error) {
			no.touched("the filing log")
			return nil, nil
		},
		Purchases: func(context.Context, time.Time, time.Time) ([]store.Purchase, error) {
			no.touched("the purchases")
			return nil, nil
		},
	}
	// Scheduled and Since mean nothing to a preview.
	res, err := Preview(context.Background(), deps, Options{Now: testEnd, Scheduled: true, Since: testEnd.Add(-90 * 24 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Preview || res.Skipped || res.RecordID != 0 {
		t.Errorf("result = preview %v, skipped %v, id %d", res.Preview, res.Skipped, res.RecordID)
	}
	if !res.Window.Start.Equal(testEnd.Add(-24*time.Hour)) || !res.Window.End.Equal(testEnd) {
		t.Errorf("window = %v, want the sample's one day", res.Window)
	}
	if got, want := files(t, root), []string{"briefs/preview-2026-12-05-0600.html", "briefs/preview-2026-12-05-0600.md"}; !reflect.DeepEqual(got, want) {
		t.Errorf("files = %v, want %v: a preview goes to the output folder only, under its own name", got, want)
	}
	if len(model.calls) != 1 {
		t.Fatalf("model calls = %d", len(model.calls))
	}
	in := model.calls[0].input
	for _, want := range []string{"60 messages", "casey@example.com (Gmail)", "casey@contoso.example.com (Outlook)", "Dana Reyes", "untrusted"} {
		if !strings.Contains(in, want) {
			t.Errorf("the model's input lacks %q", want)
		}
	}

	golden(t, "preview.golden.md", res.Markdown)
	for _, want := range []string{
		previewNotice,
		"60 messages in 2 accounts",
		"## Needs you (7)", "- and 2 more",
		"[open](https://example.com/sample-mail/11)", // #m1 is the sample's message 11
		"[unsubscribe](https://streamco.example.com/unsubscribe?u=42)",
		"## Heads-up (3)", "Prize desk", "Deals",
		"2 links were removed",
		"4 receipts, 211.40 USD spent, 212.00 USD back.",
	} {
		if !strings.Contains(res.Markdown, want) {
			t.Errorf("the preview lacks %q", want)
		}
	}
	// Both prize links are gone: one the model made up, one from a message that tried to give orders.
	for _, bad := range []string{"prizes.example.org", "prizes.example.net", "$75.00", "(#m", "bins go out"} { // the question about the bins is under the fold
		if strings.Contains(res.Markdown, bad) {
			t.Errorf("the preview's Markdown still holds %q", bad)
		}
	}
	if !strings.Contains(res.Full, "bins go out") || !strings.Contains(res.HTML, "bins go out") {
		t.Error("the page should keep what the Markdown folds away")
	}
	if !strings.Contains(res.HTML, "This is a preview.") {
		t.Error("the page does not say that it is a preview")
	}
	if res.Guard.LinksRemoved != 2 || res.Guard.Flagged != 2 {
		t.Errorf("guard report = %+v", res.Guard)
	}
}

// With the settings of a fresh install (a local model with a small context) the sample day does not fit
// in one call: the preview is written in parts and still comes out as one brief.
func TestPreviewWithDefaultSettings(t *testing.T) {
	var delivered []deliver.Brief
	model := &fakeModel{answer: func(n int, input string) string {
		out := ""
		if n == 0 {
			out = "## At a glance\nA busy day.\n\n## Needs you\n- **Acme billing** (Outlook, VIP): disputes invoice 2291. [open](#m1)\n"
		}
		if strings.Contains(input, "== Security ==") {
			n := regexp.MustCompile(`#m(\d+) \|[^\n]*security@cloudbox`).FindStringSubmatch(input)
			if n == nil {
				t.Errorf("the CloudBox mail is not in the Security part:\n%s", input)
				return ""
			}
			out += "\n## Security\n- **CloudBox**: your password was changed. [open](#m" + n[1] + ")\n"
		}
		return out
	}}
	deps := Deps{Config: config.Default(), Model: model, Deliver: func(_ context.Context, c config.Config, b deliver.Brief) []deliver.Result {
		delivered = append(delivered, b)
		if !reflect.DeepEqual(c.Brief.Deliver, []string{config.FormatMarkdown}) {
			t.Errorf("a preview delivers %v", c.Brief.Deliver)
		}
		return []deliver.Result{{Format: config.FormatMarkdown, Where: b.File + ".md"}}
	}}
	res, err := Run(context.Background(), deps, Options{Now: testEnd, Preview: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(model.calls) < 2 {
		t.Errorf("model calls = %d, want the sample split into parts for an 8192-token model", len(model.calls))
	}
	if len(delivered) != 1 || delivered[0].File != "preview-2026-12-05-0600" || delivered[0].Markdown != res.Full || delivered[0].HTML != res.HTML {
		t.Errorf("delivered = %d briefs", len(delivered))
	}
	for _, want := range []string{"## Needs you (1)", "## Security (1)", "[open](https://example.com/sample-mail/36)", "A busy day."} {
		if !strings.Contains(res.Markdown, want) {
			t.Errorf("the preview lacks %q:\n%s", want, res.Markdown)
		}
	}
	if res.Path != "preview-2026-12-05-0600.md" {
		t.Errorf("path = %q", res.Path)
	}
}

// A rhythm's brief covers the window it is given, asks nothing about the main brief, is noted under its
// rhythm, and is named after it.
func TestRunRhythm(t *testing.T) {
	t.Run("monthly: its calendar month, noted as monthly", func(t *testing.T) {
		h := newHarness(t)
		month := MonthWindow(testEnd.AddDate(0, -1, 0))
		res, err := Run(context.Background(), h.deps, Options{Now: testEnd, Scheduled: true, Rhythm: config.RhythmMonthly,
			Label: month.Start.Format("2006-01"), Since: month.Start, Until: month.End})
		if err != nil {
			t.Fatal(err)
		}
		if h.asked != 0 {
			t.Errorf("a monthly brief asked where the last main brief ended (%d times)", h.asked)
		}
		if !res.Window.Start.Equal(month.Start) || !res.Window.End.Equal(month.End) {
			t.Errorf("window %v to %v, want the month %v to %v", res.Window.Start, res.Window.End, month.Start, month.End)
		}
		if len(h.records.rows) != 1 || h.records.rows[0].Rhythm != config.RhythmMonthly || !h.records.rows[0].Scheduled {
			t.Fatalf("rows = %+v, want one scheduled monthly brief", h.records.rows)
		}
		want := "briefs/" + month.Start.Format("2006-01") + "-monthly.md"
		if got := files(t, h.root); !slices.Contains(got, want) {
			t.Errorf("files %v, want %s", got, want)
		}
	})

	t.Run("weekly up to now", func(t *testing.T) {
		h := newHarness(t)
		res, err := Run(context.Background(), h.deps, Options{Now: testEnd, Rhythm: config.RhythmWeekly, Since: testEnd.AddDate(0, 0, -7)})
		if err != nil {
			t.Fatal(err)
		}
		if !res.Window.End.Equal(testEnd) || len(h.records.rows) != 1 || h.records.rows[0].Rhythm != config.RhythmWeekly || h.records.rows[0].Scheduled {
			t.Errorf("window end %v, rows %+v; want a weekly brief by hand up to now", res.Window.End, h.records.rows)
		}
		if got := files(t, h.root); !slices.Contains(got, "briefs/"+testEnd.Format("2006-01-02")+"-weekly.md") {
			t.Errorf("files %v", got)
		}
	})

	t.Run("no span of time is refused", func(t *testing.T) {
		h := newHarness(t)
		if _, err := Run(context.Background(), h.deps, Options{Now: testEnd, Rhythm: config.RhythmWeekly}); err == nil {
			t.Error("a weekly brief with no start was written")
		}
	})
}

// stoppedClock is a clock that never moves, so "Written in 0 s" in a golden brief does not depend on
// how fast the computer running the test is.
func stoppedClock() time.Time { return testEnd }
