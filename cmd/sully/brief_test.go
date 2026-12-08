package main

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
)

// canary stands only in the text of one made-up message. Wherever else it shows up, text has leaked.
const canary = "QUOKKA-CANARY-4417"

// briefText is what the scripted model writes for a brief: two sections, one reference to the first
// message it was shown, and one link that is in no mail.
const briefText = "## At a glance\nOne thing needs you today.\n\n" +
	"## Needs you (1)\n- **Riley Chen**: please confirm the venue deposit. [open](#m1) Or [pay here](https://elsewhere.example.net/pay).\n"

// briefing is a made-up computer set up for briefs: a scripted model on this computer as the engine,
// and briefs as Markdown and as a page into a folder of the test's own. more goes into [brief].
func briefing(t *testing.T, more string) (w *world, m *models, out string) {
	t.Helper()
	w, m, out = newWorld(t), newModels(t), filepath.Join(t.TempDir(), "briefs")
	w.settings(briefSettings(out, more) + "\n[engine]\npreset = \"ollama\"\nbase_url = \"" + m.url + "\"\nmodel = \"tiny-model\"\n")
	m.script = func(chatRequest) reply { return say(briefText) }
	return w, m, out
}

func briefSettings(out, more string) string {
	return "[brief]\ndeliver = [\"markdown\", \"html\"]\noutput_dir = \"" + out + "\"\nquiet = \"\"\n" + more
}

// fromRiley delivers a personal message whose text holds the canary.
func (w *world) fromRiley(subject string, received time.Time) int64 {
	return w.deliver(mail{subject: subject, from: "riley@fabrikam.example", fromName: "Riley Chen", received: received,
		body: "Can you confirm the venue deposit? " + canary})
}

// filesIn lists the files in a folder, with their text.
func filesIn(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, e := range entries {
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if info, err := e.Info(); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s is not readable by its owner only: %v", e.Name(), err)
		}
		out[e.Name()] = string(raw)
	}
	return out
}

func TestBrief(t *testing.T) {
	w, m, out := briefing(t, "")
	w.deliver(mail{subject: "old", received: lastNovember})

	// Before sully ever looked at the mail there is nothing to write from.
	if res := w.sully("brief"); res.code != exitFailure || !strings.Contains(res.stderr, "sully sync") {
		t.Errorf("brief before the first sync: exit %d, %q", res.code, res.stderr)
	}
	w.ok("sync")
	w.fromRiley("venue deposit", start.Add(-2*time.Hour))
	w.now = start.Add(time.Minute)

	// The first brief reads what is new, covers one interval (a day), goes to both places, and is noted.
	v := w.object(exitOK, "brief", "--json")
	for key, want := range map[string]any{
		"written": true, "skipped": false, "scheduled": false, "dry_run": false, "preview": false, "synced": true, "new_messages": float64(1),
		"window_messages": float64(1), "messages": float64(1), "messages_read": float64(1), "messages_cut": float64(0), "reads_message_text": true, "links_removed": float64(1), "recorded": true,
		"window_start": "2026-12-04T10:01:00Z", "window_end": "2026-12-05T10:01:00Z", "title": "Mail brief, Saturday 5 December",
	} {
		if got := path(t, v, key); got != want {
			t.Errorf("brief --json: %s = %v, want %v", key, got, want)
		}
	}
	if _, has := v["markdown"]; has {
		t.Error("brief --json holds the brief itself without --print")
	}
	deliveries := path(t, v, "deliveries").([]any)
	if len(deliveries) != 2 || path(t, deliveries[0], "format") != "markdown" || path(t, deliveries[0], "ok") != true || path(t, deliveries[1], "format") != "html" ||
		path(t, v, "path") != path(t, deliveries[0], "where") {
		t.Fatalf("the brief's deliveries: %v", deliveries)
	}
	files := filesIn(t, out)
	md, page := files["2026-12-05-1001.md"], files["2026-12-05-1001.html"]
	if len(files) != 2 || !strings.Contains(md, "Riley Chen") || !strings.Contains(md, "Heads-up") || !strings.Contains(page, "<html") {
		t.Errorf("the brief's files: %v", files)
	}
	for name, text := range files {
		if strings.Contains(text, "elsewhere.example.net") || strings.Contains(text, canary) || strings.Contains(text, bodySentinel) {
			t.Errorf("%s holds a link that was in no mail, or the text of a message:\n%s", name, text)
		}
	}
	// The writer was shown the text of the message, and was offered no tools.
	_, chats := m.sent()
	if len(chats) != 1 || len(chats[0].offered()) != 0 || !strings.Contains(m.everything(), canary) {
		t.Fatalf("the model got %d requests, with the tools %v", len(chats), chats)
	}
	if rec, err := w.index().LastBrief(context.Background()); err != nil || rec.Scheduled || rec.Path != path(t, v, "path") || !rec.WindowEnd.Equal(start.Add(time.Minute)) {
		t.Errorf("the brief as noted in the index: %+v, %v", rec, err)
	}

	// The next one starts where the last one ended, and says in plain words where it went.
	w.fromRiley("second thoughts", start.Add(time.Hour))
	w.now = start.Add(2 * time.Hour)
	res := w.ok("brief")
	for _, want := range []string{
		"Wrote the brief: mail from Sat 5 Dec 10:01 to Sat 5 Dec 12:00 (1 message; the engine was shown 1, 1 with their text).",
		"  markdown  " + filepath.Join(out, "2026-12-05-1200.md"), "  html      " + filepath.Join(out, "2026-12-05-1200.html"),
		"Checked: sully took out 1 link the engine wrote (it was not in your mail).",
	} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("sully brief does not say %q:\n%s", want, res.stdout)
		}
	}

	// A dry run writes files and notes nothing, so the real one after it covers the same mail.
	w.fromRiley("third", start.Add(150*time.Minute))
	w.now = start.Add(3 * time.Hour)
	dry := w.object(exitOK, "brief", "--dry-run", "--json")
	real := w.object(exitOK, "brief", "--now", "--json")
	if path(t, dry, "recorded") != false || path(t, dry, "dry_run") != true || path(t, dry, "written") != true ||
		path(t, real, "recorded") != true || path(t, real, "window_start") != "2026-12-05T12:00:00Z" || path(t, dry, "window_start") != path(t, real, "window_start") {
		t.Errorf("a dry run and the brief after it:\n%v\n%v", dry, real)
	}
	// It says how many messages each section the engine writes was handed, as numbers and nothing else.
	cands, ok := path(t, dry, "candidates").([]any)
	if !ok || len(cands) == 0 {
		t.Errorf("a dry run's candidates: %v", path(t, dry, "candidates"))
	}
	for _, c := range cands {
		m, _ := c.(map[string]any)
		if name, _ := m["section"].(string); name == "" {
			t.Errorf("a candidate with no section: %v", c)
		}
		if v, isNum := m["count"].(float64); !isNum || v < 1 {
			t.Errorf("candidate %v, want a count of at least 1", c)
		}
	}

	// --since covers what it says; --print puts the brief itself on standard output.
	printed := w.showing(exitOK, "brief", "--since", "7d", "--no-sync", "--print")
	if !strings.HasPrefix(printed.stdout, "# Mail brief, Saturday 5 December") || !strings.Contains(printed.stdout, "Riley Chen") ||
		!strings.Contains(printed.stderr, "Wrote the brief: mail from Sat 28 Nov 13:00 to Sat 5 Dec 13:00 (3 messages") || strings.Contains(printed.stdout, "Wrote the brief") {
		t.Errorf("brief --since 7d --print:\nstdout:\n%s\nstderr:\n%s", printed.stdout, printed.stderr)
	}
	if v := w.showingObject(exitOK, "brief", "--since", "2026-12-05", "--no-sync", "--print", "--dry-run", "--json"); !strings.HasPrefix(path(t, v, "markdown").(string), "# Mail brief") ||
		path(t, v, "synced") != false || path(t, v, "window_start") != "2026-12-05T00:00:00Z" {
		t.Errorf("brief --since DATE --print --json: %v", v)
	}

	for _, args := range [][]string{{"brief", "--now", "--scheduled"}, {"brief", "--since", "1d", "--scheduled"}, {"brief", "--since", "yesterday"}, {"brief", "tomorrow"}, {"brief", "--open"}, {"brief", "preview", "--dry-run"}} {
		if res := w.sully(args...); res.code != exitUsage {
			t.Errorf("sully %v: exit %d, want a usage error\n%s", args, res.code, res.stderr)
		}
	}
	if n := w.requests()[scripts.Move] + w.requests()[scripts.EnsureMailbox] + w.requests()[scripts.NewMailbox]; n != 0 {
		t.Errorf("writing briefs asked the mail app for %d changes", n)
	}
}

// A brief that reaches no place is a failure, and is not noted: the next one covers the same mail.
func TestBriefThatGoesNowhere(t *testing.T) {
	w, m, out := briefing(t, "")
	w.ok("sync")
	w.fromRiley("venue deposit", start.Add(-2*time.Hour))
	settings := "\n[engine]\npreset = \"ollama\"\nbase_url = \"" + m.url + "\"\nmodel = \"tiny-model\"\n"

	// The folder for briefs can't be made: a file is in its way.
	w.settings(briefSettings(filepath.Join(w.config, "briefs"), "") + settings)
	res := w.sully("brief")
	if res.code != exitFailure || !strings.Contains(res.stderr, "could not be delivered") || !strings.Contains(res.stderr, "the next brief covers the same mail") {
		t.Errorf("a brief with nowhere to go: exit %d\n%s\n%s", res.code, res.stdout, res.stderr)
	}
	// The engine is not running: one plain line says what to start.
	w.settings(briefSettings(out, "") + "\n[engine]\npreset = \"ollama\"\nbase_url = \"" + nowhereServer + "\"\nmodel = \"tiny-model\"\n")
	down := w.sully("brief", "--no-sync")
	if down.code != exitFailure || !strings.Contains(down.stderr, "Open the Ollama app") || len(filesIn(t, out)) != 0 {
		t.Errorf("a brief with the engine down: exit %d\n%s", down.code, down.stderr)
	}
	// The mail app can't be read: no brief, because mail would go missing from it for good.
	w.settings(briefSettings(out, "") + settings)
	t.Setenv("FAKE_MAIL_ERROR", "")
	t.Setenv("SULLY_MAIL_DIR", filepath.Join(testRoot, "nowhere", "no-mail-here"))
	if res := w.sully("brief"); res.code != exitFailure || !strings.Contains(res.stderr, "no brief was written") || !strings.Contains(res.stderr, "--no-sync") {
		t.Errorf("a brief when the mail app can't be read: exit %d\n%s", res.code, res.stderr)
	}
	t.Setenv("SULLY_MAIL_DIR", w.md.Dir)

	// Nothing was noted along the way, so the brief that works covers the mail from the start.
	v := w.object(exitOK, "brief", "--json")
	if path(t, v, "window_start") != "2026-12-04T10:00:00Z" || path(t, v, "messages") != float64(1) || path(t, v, "recorded") != true {
		t.Errorf("the brief after three that failed: %v", v)
	}
}

// The background job runs `sully brief --scheduled`. It writes a brief only when one is due, counts
// the days from the last scheduled brief, and starts where the last brief of any kind ended.
func TestScheduledBrief(t *testing.T) {
	w, m, out := briefing(t, "every = \"7d\"\nat = \"06:00\"\n")
	w.ok("sync")
	saturday := start // Saturday 5 December 2026, 10:00
	at := func(clock string) time.Time {
		moment, err := time.Parse("2006-01-02 15:04", "2026-12-"+clock)
		if err != nil {
			t.Fatal(err)
		}
		return moment
	}
	scheduled := func(now time.Time, wantWritten bool) map[string]any {
		t.Helper()
		w.now = now
		mailBefore := w.requests()
		_, chatsBefore := m.sent()
		v := w.object(exitOK, "brief", "--scheduled", "--json")
		if path(t, v, "written") != wantWritten || path(t, v, "skipped") == wantWritten || path(t, v, "scheduled") != true || path(t, v, "reason") == "" {
			t.Fatalf("brief --scheduled at %s: %v", now.Format("Mon 2 Jan 15:04"), v)
		}
		if !wantWritten && path(t, v, "synced") == false {
			// A run that is not due asks nobody for anything.
			_, chats := m.sent()
			if len(chats) != len(chatsBefore) || len(w.requests()) != len(mailBefore) {
				t.Errorf("a brief that was not due asked the mail app or the model for something")
			}
		}
		return v
	}

	w.fromRiley("first", saturday.Add(-time.Hour))
	first := scheduled(saturday, true)
	if rec, err := w.index().LastScheduledBrief(context.Background()); err != nil || !rec.Scheduled || rec.Path != path(t, first, "path") {
		t.Errorf("the scheduled brief as noted: %+v, %v", rec, err)
	}
	quiet := scheduled(saturday.Add(time.Hour), false)
	if path(t, quiet, "synced") != false {
		t.Errorf("a brief that was not due read the mail app first: %v", quiet)
	}
	w.now = saturday.Add(90 * time.Minute)
	if res := w.ok("brief", "--scheduled"); !strings.HasPrefix(res.stdout, "No brief this time: ") || res.stderr != "" {
		t.Errorf("a brief that is not due should say so in one line and nothing else:\n%s\n%s", res.stdout, res.stderr)
	}

	// A brief asked for by hand on Wednesday does not make Wednesday the day of the weekly brief.
	w.fromRiley("midweek", at("09 12:00"))
	w.now = at("09 15:00")
	byHand := w.object(exitOK, "brief", "--json")
	if path(t, byHand, "window_start") != "2026-12-05T10:00:00Z" || path(t, byHand, "recorded") != true {
		t.Errorf("the brief by hand: %v", byHand)
	}
	// `sully schedule show` goes by the same rules: the next one is due on Saturday.
	show := w.object(exitOK, "schedule", "show", "--json")
	if path(t, show, "brief", "due_now") != false || path(t, show, "brief", "next_due") != "2026-12-12T06:00:00Z" || path(t, show, "brief", "last_scheduled") != "2026-12-05T10:00:00Z" {
		t.Errorf("schedule show after a brief by hand: %v", path(t, show, "brief"))
	}
	if plain := w.ok("schedule", "show"); !strings.Contains(plain.stdout, "The last scheduled brief covered mail up to Sat 5 Dec 2026 10:00.") ||
		!strings.Contains(plain.stdout, "The next one is due Sat 12 Dec 2026 06:00.") {
		t.Errorf("schedule show after a brief by hand:\n%s", plain.stdout)
	}
	scheduled(at("10 06:00"), false)
	w.fromRiley("friday", at("11 12:00"))
	second := scheduled(at("12 06:00"), true)
	if path(t, second, "window_start") != "2026-12-09T15:00:00Z" || path(t, second, "messages") != float64(1) {
		t.Errorf("the next weekly brief should start where the brief by hand ended: %v", second)
	}
	scheduled(at("16 06:00"), false) // the Wednesday after: still not the day

	// The day comes and no mail did: nothing is written, and that is not a failure.
	empty := scheduled(at("19 06:00"), false)
	if !strings.Contains(path(t, empty, "reason").(string), "nothing to write") || path(t, empty, "synced") != true {
		t.Errorf("a due brief with no mail: %v", empty)
	}
	if n := len(filesIn(t, out)); n != 6 {
		t.Errorf("%d files were written, want 6: three briefs as Markdown and as a page", n)
	}
}

// elsewhere makes the scripted model answer at an address that is not on this computer, the way a
// cloud engine does, and returns the [engine] settings for it. No request leaves the tests.
func (m *models) elsewhere(t *testing.T) string {
	t.Helper()
	old := modelHTTP
	modelHTTP = &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "models.example.com" {
			return guard.RoundTrip(req)
		}
		there := req.Clone(req.Context())
		there.URL.Scheme, there.URL.Host = "http", strings.TrimSuffix(strings.TrimPrefix(m.url, "http://"), "/v1")
		there.Host = there.URL.Host
		return http.DefaultTransport.RoundTrip(there)
	})}
	t.Cleanup(func() { modelHTTP = old })
	return "\n[engine]\npreset = \"custom\"\nbase_url = \"https://models.example.com/v1\"\nmodel = \"tiny-model\"\nlocal_only = false\n"
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// An engine that is not on this computer writes the brief from senders and subjects alone, until the
// person turns engine.tools on.
func TestBriefWithAnEngineElsewhere(t *testing.T) {
	w, m, out := briefing(t, "")
	cloud := m.elsewhere(t)
	w.settings(briefSettings(out, "") + cloud)
	w.ok("sync")
	w.fromRiley("venue deposit", start.Add(-2*time.Hour))

	res := w.ok("brief")
	if !strings.Contains(res.stdout, "(1 message; the engine was shown 1)") || !strings.Contains(res.stdout, "senders and subjects alone") {
		t.Errorf("a brief from an engine elsewhere:\n%s", res.stdout)
	}
	sent := m.everything()
	if _, chats := m.sent(); len(chats) != 1 || strings.Contains(sent, canary) || strings.Contains(sent, bodySentinel) || !strings.Contains(sent, "venue deposit") {
		t.Errorf("an engine elsewhere was sent the text of a message, or not asked at all (%d requests)", len(chats))
	}
	if n := w.requests()[scripts.Body]; n != 0 {
		t.Errorf("sully read the text of %d messages for an engine elsewhere", n)
	}

	w.settings(briefSettings(out, "") + cloud + "tools = true\n")
	w.fromRiley("more", start.Add(time.Hour))
	w.now = start.Add(2 * time.Hour)
	v := w.object(exitOK, "brief", "--json")
	if path(t, v, "reads_message_text") != true || path(t, v, "messages_read") != float64(1) || !strings.Contains(m.everything(), canary) {
		t.Errorf("with engine.tools on the engine should be shown the text: %v", v)
	}
}

// The brief's settings are read the way a brief reads them wherever settings are saved or checked: a
// section or an option that does not exist is found then, not on the morning the brief is due.
func TestTheBriefsSettingsAreCheckedWhenTheyAreSaved(t *testing.T) {
	w := newWorld(t)
	before, err := os.ReadFile(w.config)
	if err != nil {
		t.Fatal(err)
	}
	unchanged := func(when string) {
		t.Helper()
		if now, _ := os.ReadFile(w.config); string(now) != string(before) {
			t.Errorf("%s the settings file changed:\n%s", when, now)
		}
	}
	res := w.sully("config", "set", "brief.skip", "no-such-section")
	if res.code != exitFailure || !strings.Contains(res.stderr, "not a section of the brief") || !strings.Contains(res.stderr, "sully brief sections") {
		t.Errorf("config set brief.skip no-such-section: exit %d, %q", res.code, res.stderr)
	}
	unchanged("after a refused config set")

	t.Setenv("EDITOR", "made-up-editor")
	old := runEditor
	runEditor = func(_ context.Context, _ *app, _ []string, file string) error {
		return os.WriteFile(file, append(append([]byte{}, before...), []byte("\n[brief.needs-you]\nno_such_option = true\n")...), 0o600)
	}
	t.Cleanup(func() { runEditor = old })
	if edit := w.sully("config", "edit"); edit.code != exitFailure || !strings.Contains(edit.stderr, "nothing was saved") || !strings.Contains(edit.stderr, "no_such_option") {
		t.Errorf("config edit with an option that does not exist: exit %d, %q", edit.code, edit.stderr)
	}
	unchanged("after a refused config edit")

	// A file someone broke by hand does not stand in the way of changing something else, and every
	// place that checks says what is wrong.
	w.settings("[brief]\nskip = [\"no-such-section\"]\n")
	if set := w.ok("config", "set", "file.delay", "3d"); !strings.Contains(set.stderr, "The brief's settings still need a fix") || w.setting("file.delay") != "3d" {
		t.Errorf("config set with the brief's settings already wrong: %q, file.delay = %s", set.stderr, w.setting("file.delay"))
	}
	w.ok("config", "rule", "add", "--from", "*@northwind.example", "--keep")
	if doctor := w.sully("doctor"); !strings.Contains(doctor.stdout, "PROBLEM  Brief settings") || !strings.Contains(doctor.stdout, "no-such-section") || !strings.Contains(doctor.stdout, "`sully brief sections`") {
		t.Errorf("doctor with the brief's settings wrong:\n%s", doctor.stdout)
	}
	for _, args := range [][]string{{"brief", "preview"}, {"brief"}} {
		if res := w.sully(args...); res.code != exitFailure || !strings.Contains(res.stderr, "need a fix before a brief can be written") {
			t.Errorf("sully %v with the brief's settings wrong: exit %d, %q", args, res.code, res.stderr)
		}
	}
	if v := w.object(exitOK, "brief", "sections", "--json"); !strings.Contains(path(t, v, "problem").(string), "no-such-section") {
		t.Errorf("brief sections --json does not say what is wrong: %v", path(t, v, "problem"))
	}
	w.ok("config", "set", "brief.skip", "newsletters")
	if doctor := w.sully("doctor"); !strings.Contains(doctor.stdout, "ok       Brief settings") {
		t.Errorf("doctor after the fix:\n%s", doctor.stdout)
	}
}

func TestBriefSectionsAndPreview(t *testing.T) {
	w, m, out := briefing(t, "skip = [\"newsletters\"]\n")
	opened := []string{}
	oldLaunch := launch
	launch = func(_ context.Context, _, link string) error { opened = append(opened, link); return nil }
	t.Cleanup(func() { launch = oldLaunch })

	v := w.object(exitOK, "brief", "sections", "--json")
	names := map[string]bool{}
	for _, s := range path(t, v, "sections").([]any) {
		names[path(t, s, "name").(string)] = true
		if path(t, s, "shows") == "" || path(t, s, "heading") == "" {
			t.Errorf("a section says nothing about itself: %v", s)
		}
	}
	if !names["needs-you"] || !names["money"] || !names["heads-up"] || len(names) < 10 || path(t, v, "problem") != "" || path(t, v, "skipped", 0) != "newsletters" {
		t.Errorf("brief sections --json: %v", v)
	}
	plain := w.ok("brief", "sections")
	for _, want := range []string{"needs-you  (on)", "needs-you.vip  list", "newsletters  (left out (brief.skip))", "heads-up  (always on)", "sully config set brief.skip"} {
		if !strings.Contains(plain.stdout, want) {
			t.Errorf("brief sections does not say %q:\n%s", want, plain.stdout)
		}
	}

	// A preview needs the settings and the engine, and nothing else: no index, no mail app.
	pv := w.object(exitOK, "brief", "preview", "--json")
	where := path(t, pv, "path").(string)
	if path(t, pv, "preview") != true || path(t, pv, "written") != true || path(t, pv, "recorded") != false || !strings.HasPrefix(filepath.Base(where), "preview-") || filepath.Dir(where) != out {
		t.Errorf("brief preview --json: %v", pv)
	}
	res := w.ok("brief", "preview", "--open")
	if len(opened) != 1 || !strings.HasSuffix(opened[0], ".html") || !strings.Contains(res.stdout, "Wrote a preview from the made-up mailbox") ||
		!strings.Contains(res.stdout, "None of your mail was read") || !strings.Contains(res.stdout, "Opened the preview.") {
		t.Errorf("brief preview --open opened %v and said:\n%s", opened, res.stdout)
	}
	if _, err := os.Stat(w.db); !os.IsNotExist(err) {
		t.Errorf("a preview made sully's index: %v", err)
	}
	if n := len(w.mailApp().Calls); n != 0 {
		t.Errorf("a preview asked the mail app for %d things", n)
	}
	if _, chats := m.sent(); len(chats) == 0 || len(chats[0].offered()) != 0 {
		t.Errorf("the preview's writer got %d requests, or was offered tools", len(chats))
	}
	for name := range filesIn(t, out) {
		if !strings.HasPrefix(name, "preview-") {
			t.Errorf("a preview wrote %s", name)
		}
	}
}
