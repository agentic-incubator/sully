package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
)

// Every name, address and subject in these tests is made up.

// viewed runs `sully view ... --json` and returns the subjects it lists, group by group, in order.
func (w *world) viewed(args ...string) []string {
	w.t.Helper()
	v := w.showingObject(exitOK, append(append([]string{"view"}, args...), "--json")...)
	subjects := []string{}
	total := 0
	for _, g := range path(w.t, v, "groups").([]any) {
		for _, m := range path(w.t, g, "messages").([]any) {
			subjects = append(subjects, strings.TrimPrefix(path(w.t, m, "subject").(string), subjectSentinel+" "))
			total++
		}
	}
	if int(path(w.t, v, "count").(float64)) != total {
		w.t.Errorf("sully view %v: count %v for %d messages", args, path(w.t, v, "count"), total)
	}
	return subjects
}

const someViews = `
[[view]]
name = "tailspin"
about = "Everything from Tailspin"
from = "*@tailspin.example"

[[view]]
name = "tailspin last month"
use = "tailspin"
when = "last month"

[[view]]
name = "school"
form = "*@school.example"

[[view]]
name = "clients"
from = ["@clients"]
group_by = "sender"

[lists]
clients = ["pat@fabrikam.example"]
`

func TestView(t *testing.T) {
	w := newWorld(t)
	out := filepath.Join(t.TempDir(), "briefs")
	w.settings(someViews + "\n[brief]\ndeliver = [\"markdown\", \"html\"]\noutput_dir = \"" + out + "\"\n")
	w.deliver(mail{subject: "venue deposit", from: "sam@tailspin.example", fromName: "Sam Ortiz", received: lastNovember,
		files: []string{"contract.pdf"}})
	w.deliver(mail{subject: "venue deposit, again", from: "sam@tailspin.example", fromName: "Sam Ortiz",
		received: lastNovember.Add(time.Hour)})
	w.deliver(mail{account: outlook, subject: "lunch on friday", from: "pat@fabrikam.example", fromName: "Pat Lee", received: lastOctober})
	w.deliver(mail{sent: true, subject: "venue question", to: []string{"sam@tailspin.example"}, received: lastNovember.Add(2 * time.Hour)})
	w.ok("sync")
	bodiesRead := w.requests()[scripts.Body]

	// A view shows the same mail as the same conditions through sully find (received mail only).
	for _, tc := range []struct {
		view []string
		find []string
	}{
		{[]string{"tailspin"}, []string{"--from", "*@tailspin.example"}},
		{[]string{"tailspin last month"}, []string{"--from", "*@tailspin.example", "--when", "last month"}},
		{[]string{"tailspin", "--when", "2026-10"}, []string{"--from", "*@tailspin.example", "--when", "2026-10"}},
		{[]string{"clients"}, []string{"--from", "pat@fabrikam.example"}},
		{[]string{"--from", "*@tailspin.example", "--when", "last month"}, []string{"--from", "*@tailspin.example", "--when", "last month"}},
		{[]string{"--from", "*@tailspin.example", "--has-attachment"}, []string{"--from", "*@tailspin.example", "--has-attachment"}},
		{[]string{"--account", "outlook"}, []string{"--account", "outlook"}},
	} {
		got, want := w.viewed(tc.view...), w.found(tc.find...)
		if !same(got, want...) {
			t.Errorf("sully view %v shows %q; sully find %v finds %q", tc.view, got, tc.find, want)
		}
	}
	if got := w.viewed("--to", "sam@tailspin.example", "--direction", "sent"); !same(got, "venue question") {
		t.Errorf("a view of sent mail shows %q", got)
	}

	// Showing a view reads no message text.
	if n := w.requests()[scripts.Body]; n != bodiesRead {
		t.Errorf("showing views read %d messages' text", n-bodiesRead)
	}

	// The terminal: a heading with the count, groups, and the number `sully open` takes.
	res := w.showing(exitOK, "view", "clients")
	if !strings.HasPrefix(res.stdout, "clients: 1 message\n\nPat Lee (pat@fabrikam.example) (1)\n") ||
		!strings.Contains(res.stdout, "lunch on friday") || !strings.Contains(res.stdout, "sully open <id>") {
		t.Errorf("sully view clients printed:\n%s", res.stdout)
	}
	// The broken view is said on standard error, once, and the others still work.
	if !strings.Contains(res.stderr, `view "school": "form" is not a setting. Did you mean "from"?`) {
		t.Errorf("the broken view was not reported:\n%s", res.stderr)
	}
	if res := w.sully("view", "school"); res.code != exitFailure || !strings.Contains(res.stderr, `There is no view called "school"`) {
		t.Errorf("showing the broken view: exit %d, %s", res.code, res.stderr)
	}

	// The list: every view, with the problem said apart.
	list := w.showingObject(exitOK, "view", "list", "--json")
	names := []string{}
	curated := 0
	for _, v := range path(t, list, "views").([]any) {
		if path(t, v, "curated").(bool) {
			curated++
			continue
		}
		names = append(names, path(t, v, "name").(string))
	}
	if curated != 20 || !same(names, "tailspin", "tailspin last month", "clients") {
		t.Errorf("view list = %v", names)
	}
	if problems := path(t, list, "problems").([]any); len(problems) != 1 {
		t.Errorf("view list problems = %v", problems)
	}
	if res := w.showing(exitOK, "view", "list"); !strings.Contains(res.stdout, "Everything from Tailspin") ||
		!strings.Contains(res.stdout, "Left out, because it has a problem") {
		t.Errorf("sully view list printed:\n%s", res.stdout)
	}

	// show prints the settings, ready to paste back.
	if res := w.showing(exitOK, "view", "show", "tailspin last month"); res.stdout != "[[view]]\nname = \"tailspin last month\"\nuse  = \"tailspin\"\nwhen = \"last month\"\n" {
		t.Errorf("sully view show printed:\n%q", res.stdout)
	}

	// A page beside the briefs, each message with a link that opens it.
	v := w.showingObject(exitOK, "view", "tailspin", "--page", "--json")
	files := path(t, v, "files").([]any)
	if len(files) != 2 {
		t.Fatalf("files = %v", files)
	}
	md, err := os.ReadFile(files[0].(string))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(md), "# tailspin\n\nEverything from Tailspin\n\n2 messages.\n") || !strings.Contains(string(md), "](message:") {
		t.Errorf("the page reads:\n%s", md)
	}
	if !strings.HasPrefix(filepath.Base(files[0].(string)), "view-tailspin-") {
		t.Errorf("the page is called %s", files[0])
	}
}

func TestViewUsage(t *testing.T) {
	w := newWorld(t)
	w.settings(someViews)
	w.ok("sync")
	for _, args := range [][]string{
		{"view"},
		{"view", "tailspin", "--from", "x@example.com"},
		{"view", "show"},
		{"view", "list", "--when", "today"},
		{"view", "tailspin", "--limit", "-1"},
		{"view", "tailspin", "school"},
		{"view", "tailspin", "--group-by", "colour"},
		{"view", "tailspin", "--when", "lats week"},
	} {
		if res := w.sully(args...); res.code != exitUsage {
			t.Errorf("sully %v: exit %d, want %d; %s", args, res.code, exitUsage, res.stderr)
		}
	}
	if res := w.sully("view", "tailspin", "--when", "lats week"); !strings.Contains(res.stderr, `"lats week" is not a period`) {
		t.Errorf("a period sully cannot read: %s", res.stderr)
	}
}

// Saving the settings says which views have a problem, and saves anyway.
func TestConfigEditSaysViewProblems(t *testing.T) {
	w := newWorld(t)
	old := runEditor
	t.Cleanup(func() { runEditor = old })
	runEditor = func(_ context.Context, _ *app, _ []string, file string) error {
		return os.WriteFile(file, []byte(someViews), 0o600)
	}
	t.Setenv("EDITOR", "true")
	res := w.sully("config", "edit")
	if res.code != exitOK || !strings.Contains(res.stdout, "Saved the settings") ||
		!strings.Contains(res.stdout, `view "school": "form" is not a setting`) {
		t.Errorf("config edit: exit %d\n%s\n%s", res.code, res.stdout, res.stderr)
	}
}

// The curated views work with no setup; views.skip hides one; the brief's vip option fills @vip; and
// what `sully view show` prints for a curated view works when pasted into the settings file.
func TestCuratedViews(t *testing.T) {
	w := newWorld(t)
	w.settings("[brief.needs-you]\nvip = [\"*@fabrikam.example\"]\n")
	w.deliver(mail{account: outlook, subject: "lunch on friday", from: "pat@fabrikam.example", fromName: "Pat Lee", received: w.now.Add(-time.Hour)})
	w.deliver(mail{subject: "Your order 1042 receipt", from: "orders@shop.example", received: w.now.Add(-2 * time.Hour),
		headers: map[string]string{"List-Unsubscribe": "<https://shop.example/unsub>"}})
	w.ok("sync")
	if got := w.viewed("from people"); !same(got, "lunch on friday") {
		t.Errorf("from people = %q", got)
	}
	if got := w.viewed("vips"); !same(got, "lunch on friday") {
		t.Errorf("vips, from the brief's vip option = %q", got)
	}
	if got := w.viewed("receipts"); !same(got, "Your order 1042 receipt") {
		t.Errorf("receipts = %q", got)
	}

	shown := w.showing(exitOK, "view", "show", "receipts").stdout
	if !strings.Contains(shown, "curated views") {
		t.Errorf("show of a curated view does not say how to copy it:\n%s", shown)
	}
	w.settings("[views]\nskip = [\"receipts\"]\n\n" + shown)
	if got := w.viewed("receipts"); !same(got, "Your order 1042 receipt") {
		t.Errorf("receipts pasted into the settings file = %q", got)
	}
	list := w.showingObject(exitOK, "view", "list", "--json")
	for _, v := range path(t, list, "views").([]any) {
		if path(t, v, "name") == "receipts" && path(t, v, "curated").(bool) {
			t.Error("the skipped curated receipts view is still listed")
		}
	}
	if problems := path(t, list, "problems").([]any); len(problems) != 0 {
		t.Errorf("problems = %v", problems)
	}
}
