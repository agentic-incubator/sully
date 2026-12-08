package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/schedule"
)

// rhythmSettings turns on the weekly brief (Saturdays) and the monthly brief.
const rhythmSettings = "\n[rhythms.weekly]\nenabled = true\nday = \"sat\"\n\n[rhythms.monthly]\nenabled = true\n"

// A scheduled run writes the main brief and every rhythm that is due, each on its own clock, each into
// its own file and noted under its own rhythm.
func TestScheduledRhythms(t *testing.T) {
	w, m, out := briefing(t, "every = \"24h\"\nat = \"06:00\"\n")
	w.settings(briefSettings(out, "every = \"24h\"\nat = \"06:00\"\n") + "\n[engine]\npreset = \"ollama\"\nbase_url = \"" + m.url + "\"\nmodel = \"tiny-model\"\n" + rhythmSettings)
	w.fromRiley("in November", time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC))
	w.ok("sync")
	w.fromRiley("this week", start.Add(-time.Hour))
	w.now = start // Saturday 5 December 2026, 10:00

	v := w.object(exitOK, "brief", "--scheduled", "--json")
	if path(t, v, "written") != true {
		t.Fatalf("the main brief was not written: %v", v)
	}
	also, _ := v["also"].([]any)
	if len(also) != 2 {
		t.Fatalf("also = %v, want the weekly and the monthly brief", v["also"])
	}
	weekly, monthly := also[0].(map[string]any), also[1].(map[string]any)
	if weekly["rhythm"] != "weekly" || weekly["written"] != true || weekly["recorded"] != true || weekly["window_start"] != "2026-11-28T10:00:00Z" {
		t.Errorf("weekly: %v", weekly)
	}
	if monthly["rhythm"] != "monthly" || monthly["label"] != "2026-11" || monthly["written"] != true ||
		monthly["window_start"] != "2026-11-01T00:00:00Z" || monthly["window_end"] != "2026-12-01T00:00:00Z" {
		t.Errorf("monthly: %v", monthly)
	}
	files := filesIn(t, out)
	for _, name := range []string{"2026-12-05-weekly.md", "2026-11-monthly.md"} {
		if _, ok := files[name]; !ok {
			t.Errorf("%s was not written: %v", name, keys(files))
		}
	}
	db := w.index()
	if rec, err := db.LastBrief(context.Background()); err != nil || rec.Rhythm != "" || rec.Path != path(t, v, "path") {
		t.Errorf("the main brief's last brief is %+v, %v: a weekly or monthly one must not stand for it", rec, err)
	}

	// An hour later nothing is due, and the one line says why for each.
	w.now = start.Add(time.Hour)
	res := w.ok("brief", "--scheduled")
	if !strings.HasPrefix(res.stdout, "No brief this time: ") || !strings.Contains(res.stdout, "next one is due on Sat 12 Dec") ||
		!strings.Contains(res.stdout, "next one is due on Fri 1 Jan") {
		t.Errorf("nothing due:\n%s", res.stdout)
	}

	// --next says the same from the same rules, and writes nothing.
	next := w.object(exitOK, "brief", "--next", "--json")
	rows, _ := next["briefs"].([]any)
	want := map[string]string{"weekly": "2026-12-12T06:00:00Z", "monthly": "2027-01-01T06:00:00Z", "yearly": "2027-01-01T06:00:00Z"}
	for _, r := range rows {
		row := r.(map[string]any)
		if n, ok := want[row["rhythm"].(string)]; ok && row["next"] != n {
			t.Errorf("--next %s: %v, want %s", row["rhythm"], row, n)
		}
	}
	if len(rows) != 4 {
		t.Errorf("--next lists %d briefs, want the main one and three rhythms", len(rows))
	}
	if plain := w.ok("brief", "--next"); !strings.Contains(plain.stdout, "every Saturday at 06:00") || !strings.Contains(plain.stdout, "off") {
		t.Errorf("brief --next:\n%s", plain.stdout)
	}
	if n := len(filesIn(t, out)); n != len(files) {
		t.Errorf("--next or a run with nothing due wrote files: %d, then %d", len(files), n)
	}
}

// A weekly or monthly brief by hand covers what the scheduled one would, and moves no schedule.
func TestRhythmByHand(t *testing.T) {
	w, _, out := briefing(t, "")
	w.fromRiley("in October", time.Date(2026, 10, 9, 9, 0, 0, 0, time.UTC))
	w.ok("sync")
	w.now = start

	v := w.object(exitOK, "brief", "--month", "2026-10", "--json")
	if v["rhythm"] != "monthly" || v["label"] != "2026-10" || path(t, v, "window_start") != "2026-10-01T00:00:00Z" ||
		path(t, v, "window_end") != "2026-11-01T00:00:00Z" || path(t, v, "recorded") != true {
		t.Errorf("brief --month 2026-10: %v", v)
	}
	if _, ok := filesIn(t, out)["2026-10-monthly.md"]; !ok {
		t.Errorf("files: %v", keys(filesIn(t, out)))
	}
	if _, err := w.index().LastRhythmBrief(context.Background(), "monthly"); err == nil {
		t.Error("a monthly brief by hand was noted as the schedule's")
	}
	weekly := w.object(exitOK, "brief", "--rhythm", "weekly", "--dry-run", "--json")
	if weekly["rhythm"] != "weekly" || path(t, weekly, "window_start") != "2026-11-28T10:00:00Z" || path(t, weekly, "recorded") != false {
		t.Errorf("brief --rhythm weekly --dry-run: %v", weekly)
	}

	for _, args := range [][]string{
		{"brief", "--rhythm", "yearly"}, {"brief", "--rhythm", "daily"}, {"brief", "--month", "2026-12"}, {"brief", "--month", "Nov"},
		{"brief", "--rhythm", "weekly", "--month", "2026-10"}, {"brief", "--rhythm", "weekly", "--scheduled"},
		{"brief", "--rhythm", "weekly", "--since", "1d"}, {"brief", "--next", "--dry-run"},
	} {
		if res := w.sully(args...); res.code != exitUsage {
			t.Errorf("sully %v: exit %d, want a usage error\n%s", args, res.code, res.stderr)
		}
	}
}

// The yearly review on the schedule reads the year's receipts first, writes the review, and is written
// once.
func TestScheduledYearlyReview(t *testing.T) {
	w, m, out := reviewing(t)
	w.settings(briefSettings(out, "every = \"24h\"\nat = \"06:00\"\n") + "\n[engine]\npreset = \"ollama\"\nbase_url = \"" + m.url +
		"\"\nmodel = \"tiny-model\"\n\n[rhythms.yearly]\nenabled = true\n")
	w.ok("sync")
	w.now = start

	v := w.object(exitOK, "brief", "--scheduled", "--json")
	also, _ := v["also"].([]any)
	if len(also) != 1 {
		t.Fatalf("also = %v, want the review of 2025", v["also"])
	}
	review := also[0].(map[string]any)
	if review["rhythm"] != "yearly" || review["label"] != "2025" || review["written"] != true || review["recorded"] != true ||
		!strings.Contains(review["reason"].(string), "3 purchases kept") {
		t.Errorf("the review: %v", review)
	}
	if text, ok := filesIn(t, out)["review-2025.md"]; !ok || !strings.Contains(text, "Northwind Market") {
		t.Errorf("review-2025.md: %v", keys(filesIn(t, out)))
	}
	again := w.object(exitOK, "brief", "--scheduled", "--json")
	if also, _ := again["also"].([]any); len(also) != 0 {
		t.Errorf("the review was written a second time: %v", again["also"])
	}
}

func keys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

// doctor names the rhythms that are on, says when each is next due, notes one due and not yet written,
// and says when the brief job that writes them is not set up. schedule show lists them too.
func TestDoctorAndScheduleShowRhythms(t *testing.T) {
	w, m, out := briefing(t, "every = \"24h\"\nat = \"06:00\"\n")
	w.settings(briefSettings(out, "every = \"24h\"\nat = \"06:00\"\n") + "\n[engine]\npreset = \"ollama\"\nbase_url = \"" + m.url + "\"\nmodel = \"tiny-model\"\n" + rhythmSettings)
	w.fromRiley("in November", time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC))
	w.fromRiley("this week", start.Add(-time.Hour))
	w.ok("sync")
	w.now = start // Saturday 5 December 2026, 10:00
	rhythmCheck := func() map[string]any {
		t.Helper()
		v := w.parse("doctor --json", w.sully("doctor", "--json").stdout)
		for _, c := range path(t, v, "checks").([]any) {
			if c.(map[string]any)["name"] == "Weekly, monthly and yearly briefs" {
				return c.(map[string]any)
			}
		}
		t.Fatalf("doctor has no rhythm check: %v", v)
		return nil
	}

	oldStatus := scheduleStatus
	t.Cleanup(func() { scheduleStatus = oldStatus })
	scheduleStatus = func(context.Context) ([]schedule.JobStatus, error) { return nil, nil }
	if c := rhythmCheck(); c["ok"] != true || c["warning"] != true || !strings.Contains(c["detail"].(string), "brief job is not set up") {
		t.Errorf("without the brief job: %v", c)
	}

	scheduleStatus = func(context.Context) ([]schedule.JobStatus, error) {
		return []schedule.JobStatus{{Job: "brief", Installed: true, Loaded: true}}, nil
	}
	if c := rhythmCheck(); c["warning"] != true || !strings.Contains(c["detail"].(string), "the monthly brief is due now (2026-11)") {
		t.Errorf("with November not written: %v", c)
	}

	w.ok("brief", "--scheduled")
	w.now = start.Add(time.Hour)
	c := rhythmCheck()
	if c["ok"] != true || c["warning"] == true || !strings.Contains(c["detail"].(string), "The weekly brief runs every Saturday at 06:00, for the week before; next on 2026-12-12 06:00 UTC.") ||
		!strings.Contains(c["detail"].(string), "next on 2027-01-01 06:00 UTC") || strings.Contains(c["detail"].(string), "yearly") {
		t.Errorf("all written: %v", c)
	}

	show := w.ok("schedule", "show")
	if !strings.Contains(show.stdout, "The weekly brief: every Saturday at 06:00, for the week before (rhythms.weekly). Next: ") ||
		!strings.Contains(show.stdout, "The monthly brief: on the 1st of each month") || strings.Contains(show.stdout, "yearly review") {
		t.Errorf("schedule show:\n%s", show.stdout)
	}
	v := w.object(exitOK, "schedule", "show", "--json")
	if rows, _ := v["rhythms"].([]any); len(rows) != 3 {
		t.Errorf("schedule show --json rhythms = %v", v["rhythms"])
	}
}

// With no rhythm on, doctor has no rhythm line at all.
func TestDoctorWithoutRhythms(t *testing.T) {
	w := newWorld(t)
	v := w.parse("doctor --json", w.sully("doctor", "--json").stdout)
	for _, c := range path(t, v, "checks").([]any) {
		if c.(map[string]any)["name"] == "Weekly, monthly and yearly briefs" {
			t.Errorf("doctor has a rhythm line with every rhythm off: %v", c)
		}
	}
}

// A calendar month with no mail gets a short page, written without the model, and is noted as done: it
// is not checked again at every start, and doctor does not keep calling it due.
func TestEmptyMonthGetsItsPage(t *testing.T) {
	w, m, out := briefing(t, "every = \"24h\"\nat = \"06:00\"\n")
	w.settings(briefSettings(out, "every = \"24h\"\nat = \"06:00\"\n") + "\n[engine]\npreset = \"ollama\"\nbase_url = \"" + m.url +
		"\"\nmodel = \"tiny-model\"\n\n[rhythms.monthly]\nenabled = true\nmonth = \"2025-02\"\n")
	w.fromRiley("this week", start.Add(-time.Hour)) // mail in December only
	w.ok("sync")
	w.now = start

	v := w.object(exitOK, "brief", "--scheduled", "--json")
	also, _ := v["also"].([]any)
	if len(also) != 2 {
		t.Fatalf("also = %v, want February 2025 and November 2026", v["also"])
	}
	for i, label := range []string{"2025-02", "2026-11"} {
		b := also[i].(map[string]any)
		if b["label"] != label || b["written"] != true || b["recorded"] != true {
			t.Errorf("%s: %v", label, b)
		}
	}
	files := filesIn(t, out)
	if text := files["2026-11-monthly.md"]; !strings.Contains(text, "No mail came in or went out in November 2026") {
		t.Errorf("2026-11-monthly.md = %q (files %v)", text, keys(files))
	}
	if _, ok := files["2025-02-monthly.md"]; !ok {
		t.Errorf("the month asked for once was not written: %v", keys(files))
	}
	// The main brief had mail, so the model was asked once, for it alone.
	if _, chats := m.sent(); len(chats) != 1 {
		t.Errorf("the model got %d requests; the empty months need none", len(chats))
	}

	w.now = start.Add(time.Hour)
	if res := w.ok("brief", "--scheduled"); !strings.HasPrefix(res.stdout, "No brief this time: ") {
		t.Errorf("an hour later something was due again:\n%s", res.stdout)
	}
}
