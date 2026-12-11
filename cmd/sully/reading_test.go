package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
	"github.com/agentic-incubator/sully/internal/bridge/applemail/applemailtest"
	"github.com/agentic-incubator/sully/internal/store"
)

// Every name, address and subject in these tests is made up.

// launched is what the tests asked the computer to open: the program and the link. Nothing is ever
// opened: no test may start a mail app or a browser.
var launched [][2]string

func init() {
	launch = func(_ context.Context, program, link string) error {
		launched = append(launched, [2]string{program, link})
		return nil
	}
}

// found runs `sully find ... --json` and returns the subjects it lists, in order, without the word the
// harness plants in each.
func (w *world) found(args ...string) []string {
	w.t.Helper()
	v := w.showingObject(exitOK, append(append([]string{"find"}, args...), "--json")...)
	list := path(w.t, v, "messages").([]any)
	if int(path(w.t, v, "count").(float64)) != len(list) {
		w.t.Errorf("sully find %v: count %v for %d messages", args, path(w.t, v, "count"), len(list))
	}
	subjects := []string{}
	for _, m := range list {
		subjects = append(subjects, strings.TrimPrefix(path(w.t, m, "subject").(string), subjectSentinel+" "))
	}
	return subjects
}

// numberOf returns the number sully gave the message with this subject.
func (w *world) numberOf(subject string) string {
	w.t.Helper()
	v := w.showingObject(exitOK, "find", "--since", "2000-01-01", "--limit", "500", "--json")
	for _, m := range path(w.t, v, "messages").([]any) {
		if path(w.t, m, "subject") == subjectSentinel+" "+subject {
			return fmt.Sprint(int64(path(w.t, m, "id").(float64)))
		}
	}
	w.t.Fatalf("sully find lists no message with the subject %q", subject)
	return ""
}

// prepare makes all the mail in sully's index searchable by meaning, with the model in the settings.
func (w *world) prepare() {
	w.t.Helper()
	a := w.newApp()
	cfg, err := a.config()
	if err != nil {
		w.t.Fatal(err)
	}
	db, err := a.index()
	if err != nil {
		w.t.Fatal(err)
	}
	mailApp, err := a.bridge()
	if err != nil {
		w.t.Fatal(err)
	}
	if _, err := a.prepareForSearch(context.Background(), db, mailApp, cfg, 0, nil); err != nil {
		w.t.Fatal(err)
	}
	a.close()
}

func same(got []string, want ...string) bool {
	return strings.Join(got, "|") == strings.Join(want, "|")
}

func TestFind(t *testing.T) {
	w := newWorld(t)
	if res := w.sully("find", "venue"); res.code != exitFailure || !strings.Contains(res.stderr, "sully sync") {
		t.Errorf("find before the first sync: exit %d, %q", res.code, res.stderr)
	}
	if _, err := os.Stat(w.db); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("find created sully's index: %v", err)
	}

	w.deliver(mail{subject: "venue deposit", from: "dana@contoso.example", fromName: "Dana Reyes", received: lastNovember,
		files: []string{"contract.pdf"}, thread: 77, body: "The caterer wants 500 dollars."})
	w.deliver(mail{subject: "venue deposit, again", from: "dana@contoso.example", fromName: "Dana Reyes",
		received: lastNovember.Add(time.Hour), thread: 77})
	w.deliver(mail{account: outlook, subject: "lunch on friday", from: "pat@fabrikam.example", fromName: "Pat Lee", received: lastOctober})
	w.deliver(mail{sent: true, subject: "venue question", to: []string{"dana@contoso.example"}, received: lastNovember.Add(2 * time.Hour)})
	w.ok("sync")
	bodiesRead := w.requests()[scripts.Body]

	// What a person reads: two lines for each message, and the number `sully open` takes.
	res := w.showing(exitOK, "find", "venue", "deposit", "--from", "dana@contoso.example")
	lines := strings.Split(strings.TrimRight(res.stdout, "\n"), "\n")
	if len(lines) != 6 || !strings.HasPrefix(lines[0], "2026-11-15  Dana Reyes  "+subjectSentinel+" venue deposit") ||
		!strings.HasPrefix(lines[1], "            INBOX, id ") || !strings.Contains(lines[5], "2 messages") || !strings.Contains(lines[5], "sully open <id>") {
		t.Errorf("sully find printed:\n%s", res.stdout)
	}
	if res := w.showing(exitOK, "find", "zebra"); res.stdout != "No mail matches.\n" {
		t.Errorf("a search that finds nothing printed %q", res.stdout)
	}

	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"lunch"}, []string{"lunch on friday"}},
		{[]string{"--from", "*@contoso.example"}, []string{"venue deposit, again", "venue deposit"}},
		{[]string{"--from", "Pat"}, []string{"lunch on friday"}},
		{[]string{"--to", "dana@contoso.example"}, []string{"venue question"}},
		{[]string{"venue", "--has-attachment"}, []string{"venue deposit"}},
		{[]string{"--account", applemailtest.OutlookAddress}, []string{"lunch on friday"}},
		{[]string{"--since", "2026-11-01", "--limit", "2"}, []string{"venue question", "venue deposit, again"}},
		{[]string{"--until", "2026-10-15"}, []string{"lunch on friday"}}, // a date includes its whole day
		{[]string{"--until", "2026-10-14"}, []string{}},
		{[]string{"--since", "30d", "--folder", "inbox"}, []string{"venue deposit, again", "venue deposit"}},
		{[]string{"--thread", w.numberOf("venue deposit, again")}, []string{"venue deposit", "venue deposit, again"}},
		{[]string{"--thread", w.numberOf("lunch on friday")}, []string{"lunch on friday"}},
		// Periods (R-TIME-1): the same mail by --when as by the dates the period stands for.
		{[]string{"--when", "2026-11"}, []string{"venue question", "venue deposit, again", "venue deposit"}},
		{[]string{"--when", "2026-10"}, []string{"lunch on friday"}},
		{[]string{"--when", "last month", "--from", "*@contoso.example"}, []string{"venue deposit, again", "venue deposit"}},
		{[]string{"--when", "this year", "lunch"}, []string{"lunch on friday"}},
		{[]string{"--when", "last 7d"}, []string{}},
	} {
		if got := w.found(tc.args...); !same(got, tc.want...) {
			t.Errorf("sully find %v found %q, want %q", tc.args, got, tc.want)
		}
	}
	v := w.showingObject(exitOK, "find", "venue", "--json")
	checkKeys(t, "find --json", v)
	if path(t, v, "words_only") != true || path(t, v, "query") != "venue" {
		t.Errorf("find --json with search by meaning off = %v", v)
	}

	for _, args := range [][]string{
		{"find"}, {"find", "--similar", "soon"}, {"find", "--similar", "1", "--thread", "1"}, {"find", "venue", "--thread", "1"},
		{"find", "--since", "a while ago"}, {"find", "--until", "then"}, {"find", "venue", "--limit", "-1"},
		{"find", "--when", "lats week"}, {"find", "--when", "last week", "--since", "7d"},
	} {
		if res := w.sully(args...); res.code != exitUsage || !strings.Contains(res.stderr, "Usage:") {
			t.Errorf("sully %v: exit %d, want a usage error\n%s", args, res.code, res.stderr)
		}
	}
	if res := w.sully("find", "--thread", "99999"); res.code != exitFailure || !strings.Contains(res.stderr, "no message with that number") {
		t.Errorf("a number sully does not know: exit %d, %q", res.code, res.stderr)
	}
	if res := w.sully("find", "--similar", w.numberOf("lunch on friday")); res.code != exitFailure || !strings.Contains(res.stderr, "sully embed") {
		t.Errorf("--similar before the mail is prepared: exit %d, %q", res.code, res.stderr)
	}
	if n := w.requests()[scripts.Body] - bodiesRead; n != 0 {
		t.Errorf("find read the text of %d messages", n)
	}
}

func TestFindByMeaning(t *testing.T) {
	w := newWorld(t)
	m := newModels(t)
	w.settings(m.settings())
	w.deliver(mail{subject: "papers", received: lastNovember, body: "kitten adoption form"})
	w.deliver(mail{subject: "more papers", received: lastNovember.Add(time.Hour), body: "kitten adoption fee"})
	w.deliver(mail{subject: "lunch", received: lastNovember.Add(2 * time.Hour), body: "soup and bread"})
	w.ok("sync")
	w.prepare()

	// A word that is only in the text of the mail finds it, and the text itself is never shown.
	v := w.showingObject(exitOK, "find", "kitten", "--json")
	if path(t, v, "count") != float64(2) || path(t, v, "words_only") != false {
		t.Errorf("find by meaning = %v", v)
	}
	if embedded, _ := m.sent(); !strings.Contains(embedded[len(embedded)-1], "kitten") {
		t.Errorf("the question did not go to the search model: %q", embedded)
	}
	if got := w.found("--similar", w.numberOf("papers"), "--limit", "1"); !same(got, "more papers") {
		t.Errorf("--similar found %q, want the other mail about kittens", got)
	}

	// When the model does not answer, the search still works, by words, and says so in one line.
	w.settings("[embed]\nenabled = true\nbase_url = \"" + nowhereServer + "\"\nmodel = \"tiny-embed\"\n")
	res := w.showing(exitOK, "find", "papers", "--json")
	v = w.parse("find papers --json", res.stdout)
	if path(t, v, "count") != float64(2) || path(t, v, "words_only") != true {
		t.Errorf("find with the search model down = %v", v)
	}
	if strings.Count(res.stderr, "\n") != 1 || !strings.Contains(res.stderr, "Searching by words only") {
		t.Errorf("find with the search model down said %q", res.stderr)
	}
}

func TestSubs(t *testing.T) {
	w := newWorld(t)
	if res := w.sully("subs"); res.code != exitFailure || !strings.Contains(res.stderr, "sully sync") {
		t.Errorf("subs before the first sync: exit %d, %q", res.code, res.stderr)
	}
	// A weekly newsletter, mostly unopened, with an unsubscribe link; a monthly bill with no link; and a person.
	for i := range 4 {
		w.deliver(mail{subject: fmt.Sprint("news ", i), from: "news@northwind.example", fromName: "Northwind News",
			received: lastNovember.Add(time.Duration(i) * 7 * 24 * time.Hour).Add(-21 * 24 * time.Hour), unread: i > 0,
			headers: map[string]string{"List-Unsubscribe": "<https://northwind.example/unsubscribe?u=made-up>", "List-Id": "<news.northwind.example>"}})
	}
	for i, day := range []time.Time{
		time.Date(2026, 9, 10, 9, 0, 0, 0, time.UTC), time.Date(2026, 10, 10, 9, 0, 0, 0, time.UTC), time.Date(2026, 11, 10, 9, 0, 0, 0, time.UTC),
	} {
		w.deliver(mail{subject: fmt.Sprint("your receipt ", i), from: "billing@contoso.example", fromName: "Contoso Billing", received: day})
	}
	w.deliver(mail{subject: "lunch", from: "pat@fabrikam.example", fromName: "Pat Lee", received: lastNovember})
	w.ok("sync")

	v := w.showingObject(exitOK, "subs", "--json")
	checkKeys(t, "subs --json", v)
	subs := path(t, v, "subscriptions").([]any)
	if len(subs) != 1 {
		t.Fatalf("subs --json lists %d senders, want the newsletter only (the bill gave no link): %v", len(subs), v)
	}
	news := subs[0]
	if path(t, news, "email") != "news@northwind.example" || path(t, news, "cadence") != "weekly" || path(t, news, "count") != float64(4) ||
		path(t, news, "never_opened") != 0.75 || path(t, news, "unsubscribe_link") != "https://northwind.example/unsubscribe?u=made-up" {
		t.Errorf("the newsletter = %v", news)
	}
	renewals := path(t, v, "renewals").([]any)
	if len(renewals) != 1 || path(t, renewals[0], "email") != "billing@contoso.example" || path(t, renewals[0], "days_until") != float64(5) {
		t.Errorf("the renewals = %v", renewals)
	}

	res := w.showing(exitOK, "subs")
	for _, want := range []string{
		"Northwind News <news@northwind.example>\n    weekly, 4 mails, last on 2026-11-15, 75% never opened\n    unsubscribe: https://northwind.example/unsubscribe?u=made-up\n",
		"1 sender. sully shows the unsubscribe links and never opens them.",
		"1 looks about to charge again: sully subs --renewals",
	} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("sully subs does not print %q:\n%s", want, res.stdout)
		}
	}
	if strings.Contains(res.stdout, "Pat Lee") {
		t.Errorf("a person who wrote once is listed as a subscription:\n%s", res.stdout)
	}
	// The bill gave no way out: it is listed apart, after the ways out.
	apart := "\nCan't unsubscribe (1): these keep writing and never gave a way out\n\nContoso Billing <billing@contoso.example>\n"
	if i := strings.Index(res.stdout, apart); i < strings.Index(res.stdout, "Northwind News") {
		t.Errorf("sully subs does not list the bill apart, after the newsletter:\n%s", res.stdout)
	}
	if noLink := path(t, v, "no_link").([]any); len(noLink) != 1 || path(t, noLink[0], "email") != "billing@contoso.example" {
		t.Errorf("no_link = %v", noLink)
	}
	due := w.showing(exitOK, "subs", "--renewals")
	if !strings.Contains(due.stdout, "Contoso Billing") || !strings.Contains(due.stdout, "looks due again around 2026-12-10 (in 5 days)") || strings.Contains(due.stdout, "Northwind") {
		t.Errorf("sully subs --renewals printed:\n%s", due.stdout)
	}
	if one := w.showingObject(exitOK, "subs", "--limit", "1", "--json"); len(path(t, one, "subscriptions").([]any)) != 1 {
		t.Errorf("--limit 1 = %v", one)
	}
	if res := w.sully("subs", "--limit", "0"); res.code != exitUsage {
		t.Errorf("--limit 0: exit %d", res.code)
	}
	// Showing the link is all sully does with it.
	if len(launched) != 0 {
		t.Errorf("sully subs opened something: %v", launched)
	}
}

func TestSubsWithNothingToShow(t *testing.T) {
	w := newWorld(t)
	w.deliver(mail{subject: "lunch", from: "pat@fabrikam.example", received: lastNovember})
	w.ok("sync")
	if res := w.showing(exitOK, "subs"); !strings.Contains(res.stdout, "no sender that keeps writing") || strings.Contains(res.stdout, "sully sync") {
		t.Errorf("subs with no subscriptions printed:\n%s", res.stdout)
	}
	if res := w.showing(exitOK, "subs", "--renewals"); !strings.Contains(res.stdout, "Nothing looks about to charge again") {
		t.Errorf("subs --renewals with none printed:\n%s", res.stdout)
	}
	v := w.showingObject(exitOK, "subs", "--json")
	if len(path(t, v, "subscriptions").([]any)) != 0 || len(path(t, v, "renewals").([]any)) != 0 {
		t.Errorf("subs --json with nothing = %v, want two empty lists", v)
	}
}

func TestOpen(t *testing.T) {
	w := newWorld(t)
	w.deliver(mail{subject: "venue deposit", received: lastNovember})
	w.ok("sync")
	id := w.numberOf("venue deposit")
	launched = nil

	res := w.ok("open", id)
	if len(launched) != 1 || !strings.HasPrefix(launched[0][1], "message:") || !strings.Contains(res.stdout, "in your mail app") {
		t.Fatalf("sully open asked for %v and printed %q", launched, res.stdout)
	}
	if want, _ := opener(runtime.GOOS); launched[0][0] != want {
		t.Errorf("sully open ran %q, want %q on this computer", launched[0][0], want)
	}
	link := launched[0][1]
	launched = nil
	if res := w.ok("open", id, "--print"); res.stdout != link+"\n" || len(launched) != 0 {
		t.Errorf("--print printed %q and opened %v", res.stdout, launched)
	}
	v := w.object(exitOK, "open", id, "--web", "--json")
	checkKeys(t, "open --json", v)
	if len(launched) != 1 || !strings.HasPrefix(launched[0][1], "https://") || path(t, v, "opened") != true || path(t, v, "link") != launched[0][1] {
		t.Errorf("--web asked for %v and printed %v", launched, v)
	}
	launched = nil

	for _, args := range [][]string{{"open"}, {"open", id, id}, {"open", "the first one"}, {"open", "-3"}} {
		if res := w.sully(args...); res.code != exitUsage {
			t.Errorf("sully %v: exit %d, want a usage error", args, res.code)
		}
	}
	if res := w.sully("open", "99999"); res.code != exitFailure || !strings.Contains(res.stderr, "no message with that number") {
		t.Errorf("a number sully does not know: exit %d, %q", res.code, res.stderr)
	}

	// The message is looked up through the handle that cannot write.
	a := w.newApp()
	a.cmd = openCommand
	if err := runOpen(context.Background(), a, []string{id, "--print"}); err != nil {
		t.Fatal(err)
	}
	if !a.readOnly {
		t.Error("sully open opened the index for writing")
	}
	if err := a.db.SetMeta(context.Background(), "made-up", "1"); !errors.Is(err, store.ErrReadOnly) {
		t.Errorf("a write through the handle sully open used: %v, want ErrReadOnly", err)
	}
	a.close()

	// Even a spoiled index can't make sully open anything but a message or an https page.
	spoil, err := sql.Open("sqlite", w.db)
	if err != nil {
		t.Fatal(err)
	}
	defer spoil.Close()
	for _, bad := range []string{
		"file:///etc/hosts", "javascript:alert(1)", "http://plain.example.com/", "x-apple-reminderkit://made-up",
		"/Applications/Made-Up.app", "-a Calculator", "https://sam@example.com/", "https:///no-host", "message://abc def",
	} {
		if _, err := spoil.Exec(`UPDATE message SET client_link = ?, web_link = ?`, bad, bad); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{{"open", id}, {"open", id, "--web"}, {"open", id, "--print"}} {
			res := w.sully(args...)
			if res.code != exitFailure || !strings.Contains(res.stderr, "will not open this link") || res.stdout != "" {
				t.Errorf("sully %v with the link %q: exit %d, stdout %q, stderr %q", args, bad, res.code, res.stdout, res.stderr)
			}
		}
	}
	if len(launched) != 0 {
		t.Errorf("sully opened a link it must refuse: %v", launched)
	}
	if _, err := spoil.Exec(`UPDATE message SET client_link = '', web_link = ''`); err != nil {
		t.Fatal(err)
	}
	if res := w.sully("open", id); res.code != exitFailure || !strings.Contains(res.stderr, "--web") {
		t.Errorf("a message with no link: exit %d, %q", res.code, res.stderr)
	}
}

func TestSafeLinkAndPlainText(t *testing.T) {
	for link, ok := range map[string]bool{
		"message://%3cmade-up@mail.example.com%3e": true,
		"message:%3cmade-up@mail.example.com%3e":   true,
		"mid:made-up@mail.example.com":             true,
		"https://mail.example.com/mail/u/0/#all/1": true,
		"HTTPS://mail.example.com/":                true,
		"http://mail.example.com/":                 false,
		"file:///tmp/made-up":                      false,
		"mailto:dana@example.com":                  false,
		"":                                         false,
		"message://abc\x00def":                     false,
		"https://mail.example.com/\n--args":        false,
	} {
		if err := safeLink(link); (err == nil) != ok {
			t.Errorf("safeLink(%q) = %v, want allowed=%v", link, err, ok)
		}
	}
	if _, err := opener("windows"); err == nil || !strings.Contains(err.Error(), "--print") {
		t.Errorf("a computer sully does not run on: %v", err)
	}
	for goos, want := range map[string]string{"darwin": "open", "linux": "xdg-open"} {
		if got, err := opener(goos); got != want || err != nil {
			t.Errorf("opener(%q) = %q, %v", goos, got, err)
		}
	}

	// A subject is written by a stranger: what could repaint or rewrite a terminal is taken out.
	if got := plain("pay now\x1b[2J\x1b[31m\r\nSubject: other\u202e"); strings.ContainsAny(got, "\x1b\r\n\u202e") || !strings.HasPrefix(got, "pay now") {
		t.Errorf("plain left control codes in %q", got)
	}
	if got := clip("a very long sender name indeed", 10); got != "a very ..." {
		t.Errorf("clip = %q", got)
	}
	if inDays(0) != "today" || inDays(1) != "tomorrow" || inDays(5) != "in 5 days" || looks(2) != "2 look" {
		t.Error("the small words for days and counts are off")
	}
}

func TestSenderStatsAreWorkedOutOnceADay(t *testing.T) {
	w := newWorld(t)
	w.deliver(mail{subject: "one", received: lastNovember})
	w.ok("sync")
	ctx := context.Background()
	a := w.newApp()
	db, err := a.index()
	if err != nil {
		t.Fatal(err)
	}
	first, _ := db.Meta(ctx, metaSenderStats)
	if first != start.Format(time.RFC3339) {
		t.Fatalf("after a sync the list of senders is dated %q, want the time of the sync", first)
	}
	for _, tc := range []struct {
		after time.Duration
		force bool
		again bool
	}{
		{time.Hour, false, false},
		{23 * time.Hour, false, false},
		{25 * time.Hour, false, true},
		{26 * time.Hour, false, false},
		{26*time.Hour + time.Minute, true, true},
	} {
		before, _ := db.Meta(ctx, metaSenderStats)
		if err := refreshSenderStats(ctx, db, start.Add(tc.after), tc.force); err != nil {
			t.Fatal(err)
		}
		if now, _ := db.Meta(ctx, metaSenderStats); (now != before) != tc.again {
			t.Errorf("%v after the sync, force=%v: worked out again = %v, want %v", tc.after, tc.force, now != before, tc.again)
		}
	}
}
