package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
	"github.com/agentic-incubator/sully/internal/bridge/applemail/applemailtest"
)

// Made-up moments around the start of sully's first sync (2026-12-05 10:00 UTC). The old ones sit in
// the middle of a month, so the month folder is the same in every time zone.
var (
	lastOctober  = time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC)
	lastNovember = time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
)

const (
	gmail   = applemailtest.GmailAccount
	outlook = applemailtest.OutlookAccount
)

// where returns the folder a message shows in, in the made-up Mail.
func (w *world) where(id int64) string {
	w.t.Helper()
	return w.mailApp().Where(id)
}

// mailSyncs catches the world up with the made-up Mail after a run. The made-up Mail writes a folder
// it creates and a move it makes into its own index straight away, as Mail's sync does, because sully
// checks there that a move really happened; this only notes where each message now shows.
func (w *world) mailSyncs() {
	w.t.Helper()
	state := w.mailApp()
	for _, box := range state.Mailboxes {
		w.md.AddMailbox(box.Account, box.Path)
	}
	for _, m := range state.Messages {
		if _, known := w.shown[m.ID]; known {
			w.shown[m.ID] = m.Mailbox
		}
	}
}

// places fails the test unless each message shows in the folder named, in the made-up Mail.
func (w *world) places(when string, want map[int64]string) {
	w.t.Helper()
	for id, folder := range want {
		if got := w.where(id); got != folder {
			w.t.Errorf("%s: message %d is in %q, want %q", when, id, got, folder)
		}
	}
}

func TestCommandsBeforeTheFirstSync(t *testing.T) {
	w := newWorld(t)
	for _, args := range [][]string{{"file"}, {"file", "--dry-run"}, {"file", "--backfill", "--yes"}, {"unfile", "--all", "--yes"}} {
		res := w.sully(args...)
		if res.code != exitFailure || !strings.Contains(res.stderr, "Run `sully sync` first") {
			t.Errorf("sully %v before any sync: exit %d, stderr %q", args, res.code, res.stderr)
		}
	}
	if _, err := os.Stat(w.db); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a command that needs a sync first created sully's index: %v", err)
	}

	// An index without the line (accounts were listed, nothing was synced) files nothing either.
	w.ok("accounts")
	for _, args := range [][]string{{"file"}, {"file", "--dry-run"}, {"unfile", "--all", "--yes"}} {
		res := w.sully(args...)
		if res.code != exitFailure || !strings.Contains(res.stderr, "Run `sully sync` first") {
			t.Errorf("sully %v with no line drawn: exit %d, stderr %q", args, res.code, res.stderr)
		}
	}
	if n := w.requests()["move"]; n != 0 {
		t.Errorf("%d moves were asked for before any sync", n)
	}
}

func TestFileDryRun(t *testing.T) {
	w := newWorld(t)
	w.settings("[file]\ndelay = \"0\"\nkeep_unread = true\n\n[[file.rule]]\nfrom = \"*@northwind.example\"\naction = \"keep\"\n")
	w.deliver(mail{subject: "old one", received: lastNovember})
	w.deliver(mail{subject: "old two", received: lastNovember.Add(time.Hour)})
	w.deliver(mail{account: outlook, subject: "old three", received: lastOctober})
	w.ok("sync")
	ids := []int64{
		w.deliver(mail{subject: "read", received: start.Add(time.Minute)}),
		w.deliver(mail{subject: "not read yet", received: start.Add(2 * time.Minute), unread: true}),
		w.deliver(mail{subject: "from the boss", from: senderSentinel + "@northwind.example", received: start.Add(3 * time.Minute)}),
		w.deliver(mail{account: outlook, subject: "read too", received: start.Add(4 * time.Minute)}),
	}
	w.now = start.Add(10 * time.Minute)
	w.ok("sync")
	before, _ := os.ReadFile(w.state)

	v := w.object(exitOK, "file", "--dry-run", "--json")
	for key, want := range map[string]any{
		"dry_run": true, "backfill": false, "refile": false, "ran": false, "needs_yes": false,
		"filing_since": "2026-12-05T10:00:00Z",
	} {
		if path(t, v, key) != want {
			t.Errorf("%s = %v, want %v", key, path(t, v, key), want)
		}
	}
	if _, has := v["report"]; has {
		t.Errorf("a dry run has a report: %v", v["report"])
	}
	for key, want := range map[string]float64{
		"due": 2, "folder_count": 2, "kept": 1, "not_due": 0, "unread": 1, "moved_back": 0, "backlog": 3, "undated": 0, "retrying": 0,
	} {
		if path(t, v, "plan", key) != want {
			t.Errorf("plan.%s = %v, want %v", key, path(t, v, "plan", key), want)
		}
	}
	accounts := path(t, v, "plan", "accounts").([]any)
	if len(accounts) != 2 {
		t.Fatalf("plan.accounts = %v", accounts)
	}
	g, o := accounts[0], accounts[1]
	if path(t, g, "email") != applemailtest.GmailAddress || path(t, g, "provider") != "gmail" || path(t, g, "due") != float64(1) || path(t, g, "backlog") != float64(2) {
		t.Errorf("the Gmail account's plan = %v", g)
	}
	if fmt.Sprint(path(t, g, "folders")) != "[map[folder:2026/12 inbox:1 sent:0]]" {
		t.Errorf("the Gmail account's folders = %v", path(t, g, "folders"))
	}
	if fmt.Sprint(path(t, g, "kept_by_rule")) != "[map[count:1 rule:1 summary:from *@northwind.example]]" {
		t.Errorf("the Gmail account's kept_by_rule = %v", path(t, g, "kept_by_rule"))
	}
	if path(t, o, "email") != applemailtest.OutlookAddress || path(t, o, "due") != float64(1) || path(t, o, "backlog") != float64(1) || len(path(t, o, "kept_by_rule").([]any)) != 0 {
		t.Errorf("the Outlook account's plan = %v", o)
	}

	human := w.ok("file", "--dry-run")
	for _, want := range []string{
		applemailtest.GmailAddress + " (gmail)", "FOLDER", "FROM INBOX", "FROM SENT", "2026/12",
		"Kept where it is by rule 1 (from *@northwind.example): 1",
		"Waiting to be read: 1",
		"Already there before sully started (the backlog): 2",
		"To file now: 2 messages into 2 folders.",
		"The backlog is only filed by `sully file --backfill`, which asks first.",
	} {
		if !strings.Contains(human.stdout, want) {
			t.Errorf("the plan for people does not say %q:\n%s", want, human.stdout)
		}
	}

	// With --backfill the plan includes the backlog, month by month. It still moves nothing.
	back := w.object(exitOK, "file", "--dry-run", "--backfill", "--json")
	if path(t, back, "plan", "due") != float64(5) || path(t, back, "plan", "folder_count") != float64(4) || path(t, back, "plan", "backlog") != float64(0) || path(t, back, "backfill") != true {
		t.Errorf("the backfill plan = %v", back)
	}
	if got := fmt.Sprint(path(t, back, "plan", "accounts", 0, "folders")); got != "[map[folder:2026/11 inbox:2 sent:0] map[folder:2026/12 inbox:1 sent:0]]" {
		t.Errorf("the Gmail account's backfill folders = %v", got)
	}
	one := w.object(exitOK, "file", "--dry-run", "--account", applemailtest.OutlookAddress, "--json")
	if list := path(t, one, "plan", "accounts").([]any); len(list) != 1 || path(t, list[0], "email") != applemailtest.OutlookAddress {
		t.Errorf("the plan for one account = %v", one)
	}
	if res := w.sully("file", "--dry-run", "--account", "nobody@example.org"); res.code != exitFailure || !strings.Contains(res.stderr, "sully knows no account nobody@example.org") {
		t.Errorf("an unknown account: exit %d, stderr %q", res.code, res.stderr)
	}

	// A dry run asks the mail app for nothing at all.
	if after, _ := os.ReadFile(w.state); !bytes.Equal(before, after) {
		t.Errorf("a dry run reached the mail app")
	}
	w.places("after the dry runs", map[int64]string{ids[0]: "INBOX", ids[1]: "INBOX", ids[2]: "INBOX", ids[3]: "Inbox"})
}

func TestBackfillAsksFirst(t *testing.T) {
	w := newWorld(t)
	w.settings("[file]\ndelay = \"0\"\nbatch = 2\n")
	var november []int64
	for i := range 5 {
		november = append(november, w.deliver(mail{subject: fmt.Sprint("november ", i), received: lastNovember.Add(time.Duration(i) * time.Hour)}))
	}
	october := w.deliver(mail{subject: "october", received: lastOctober})
	contoso := []int64{
		w.deliver(mail{account: outlook, subject: "contoso one", received: lastOctober}),
		w.deliver(mail{account: outlook, subject: "contoso two", received: lastOctober.Add(time.Hour)}),
	}
	w.ok("sync")
	untouched := map[int64]string{october: "INBOX", contoso[0]: "Inbox", contoso[1]: "Inbox"}
	for _, id := range november {
		untouched[id] = "INBOX"
	}
	filed := map[int64]string{october: "2026/10", contoso[0]: "2026/10", contoso[1]: "2026/10"}
	for _, id := range november {
		filed[id] = "2026/11"
	}
	nothingAsked := func(when string) {
		t.Helper()
		w.places(when, untouched)
		if r := w.requests(); r[scripts.Move] != 0 || r[scripts.EnsureMailbox] != 0 || r[scripts.NewMailbox] != 0 {
			t.Errorf("%s: the mail app was asked for %v", when, r)
		}
	}

	// A plain run never touches the backlog.
	if res := w.ok("file"); !strings.Contains(res.stdout, "Filed 0 messages.") {
		t.Errorf("a plain run printed %q", res.stdout)
	}
	nothingAsked("after a plain run")

	// Nobody at the keyboard and no --yes: the plan is shown and nothing moves.
	unattended := w.sully("file", "--backfill")
	if unattended.code != exitFailure || !strings.Contains(unattended.stderr, needsYes) {
		t.Errorf("backfill with nobody to ask: exit %d, stderr %q", unattended.code, unattended.stderr)
	}
	for _, want := range []string{"2026/10", "2026/11", "To file now: 8 messages into 3 folders."} {
		if !strings.Contains(unattended.stdout, want) {
			t.Errorf("backfill did not show its plan first (%q is missing):\n%s", want, unattended.stdout)
		}
	}
	nothingAsked("after a backfill with nobody to ask")
	asJSON := w.object(exitFailure, "file", "--backfill", "--json")
	if path(t, asJSON, "needs_yes") != true || path(t, asJSON, "ran") != false || path(t, asJSON, "plan", "due") != float64(8) {
		t.Errorf("backfill --json with nobody to ask = %v", asJSON)
	}
	nothingAsked("after a backfill --json with nobody to ask")

	// Somebody at the keyboard who says no, or just presses Return.
	answer(t, true)
	for _, typed := range []string{"n\n", "\n", ""} {
		no := w.sullyWith(context.Background(), typed, "file", "--backfill")
		if no.code != exitOK || !strings.Contains(no.stderr, "File 8 messages into 3 folders? [y/N]") || !strings.Contains(no.stderr, "Nothing was moved.") {
			t.Errorf("backfill answered with %q: exit %d, stderr %q", typed, no.code, no.stderr)
		}
	}
	nothingAsked("after saying no")
	answer(t, false)

	// With --yes nobody is asked: the backlog moves, in batches of file.batch.
	yes := w.sully("file", "--backfill", "--yes")
	if yes.code != exitOK || !strings.Contains(yes.stdout, "Filed 8 messages.") || strings.Contains(yes.stderr, "[y/N]") {
		t.Fatalf("backfill --yes: exit %d\n%s\n%s", yes.code, yes.stdout, yes.stderr)
	}
	if !strings.Contains(yes.stdout, "To file now: 8 messages into 3 folders.") {
		t.Errorf("backfill --yes did not show its plan first:\n%s", yes.stdout)
	}
	w.places("after the backfill", filed)
	for _, want := range []string{"moved 3 of 8 (now: 2026/11)", "moved 5 of 8 (now: 2026/11)", "moved 8 of 8 (now: "} {
		if !strings.Contains(yes.stderr, want) {
			t.Errorf("the backfill showed no progress like %q:\n%s", want, yes.stderr)
		}
	}
	for _, want := range []string{"INBOX -> 2026/11  5", "INBOX -> 2026/10  1", "Inbox -> 2026/10  2"} {
		if !strings.Contains(yes.stdout, want) {
			t.Errorf("the report does not say %q:\n%s", want, yes.stdout)
		}
	}
	// Five messages into 2026/11 two at a time is three requests; the two other folders take one each.
	// Three folders: two on Gmail (2026/11 is already in Mail's index so only 2026/10 needs a script
	// run) and one on Outlook, made level by level through Mail's New Mailbox menu (2026, then 10 inside it).
	if r := w.requests(); r[scripts.Move] != 5 || r[scripts.EnsureMailbox] != 1 || r[scripts.NewMailbox] != 2 {
		t.Errorf("the backfill asked the mail app for %v, want 5 moves, 1 scripted folder and 2 menu levels", r)
	}
	state := w.mailApp()
	for _, box := range [][2]string{{gmail, "2026/10"}, {gmail, "2026/11"}, {outlook, "2026/10"}} {
		if !state.HasMailbox(box[0], box[1]) {
			t.Errorf("the folder %s was not created", box[1])
		}
	}

	// Running it again finds nothing left to do.
	w.mailSyncs()
	again := w.ok("file", "--backfill", "--yes")
	if !strings.Contains(again.stdout, "To file now: 0 messages into 0 folders.") || w.requests()[scripts.Move] != 5 {
		t.Errorf("a second backfill: %q, requests %v", again.stdout, w.requests())
	}

	// Moving it all back needs no sync in between: sully still knows each message by the mail app's
	// own number, though the mail app gave no new one when it moved them.
	back := w.ok("unfile", "--all", "--yes")
	if !strings.Contains(back.stdout, "8 messages would move back") || !strings.Contains(back.stdout, "Moved back 8 messages.") {
		t.Errorf("unfile --all printed:\n%s", back.stdout)
	}
	w.places("after moving it all back", untouched)
}

func TestBackfillAnsweredWithYes(t *testing.T) {
	w := newWorld(t)
	old := w.deliver(mail{subject: "old", received: lastNovember})
	older := w.deliver(mail{account: outlook, subject: "older", received: lastOctober})
	w.ok("sync")

	// Somebody at the keyboard says yes, for one account.
	answer(t, true)
	typed := w.sullyWith(context.Background(), "Y\n", "file", "--backfill", "--account", applemailtest.GmailAddress)
	if typed.code != exitOK || !strings.Contains(typed.stderr, "File 1 message into 1 folder? [y/N]") || !strings.Contains(typed.stdout, "Filed 1 message.") {
		t.Errorf("backfill answered with yes: exit %d\n%s\n%s", typed.code, typed.stdout, typed.stderr)
	}
	answer(t, false)
	w.places("after saying yes for one account", map[int64]string{old: "2026/11", older: "Inbox"})
	w.mailSyncs()

	// The rest with --yes, as JSON.
	v := w.object(exitOK, "file", "--backfill", "--yes", "--json")
	if path(t, v, "ran") != true || path(t, v, "needs_yes") != false || path(t, v, "backfill") != true {
		t.Errorf("file --backfill --yes --json = %v", v)
	}
	report := path(t, v, "report")
	for key, want := range map[string]any{
		"moved": float64(1), "failed": float64(0), "remaining": float64(0),
		"paused": false, "client_not_running": false, "permission_needed": false,
	} {
		if path(t, report, key) != want {
			t.Errorf("report.%s = %v, want %v", key, path(t, report, key), want)
		}
	}
	if got := fmt.Sprint(path(t, report, "moves")); got != "[map[account:"+applemailtest.OutlookAddress+" count:1 from:Inbox to:2026/10]]" {
		t.Errorf("report.moves = %v", got)
	}
	if len(path(t, report, "failures").([]any)) != 0 {
		t.Errorf("report.failures = %v", path(t, report, "failures"))
	}
	w.places("after file --backfill --yes --json", map[int64]string{old: "2026/11", older: "2026/10"})
}

func TestAStoppedBackfillIsPaused(t *testing.T) {
	w := newWorld(t)
	w.settings("[file]\ndelay = \"0\"\nbatch = 1\n")
	var old []int64
	for i := range 4 {
		old = append(old, w.deliver(mail{subject: fmt.Sprint("old ", i), received: lastNovember.Add(time.Duration(i) * time.Hour)}))
	}
	w.ok("sync")
	filedSoFar := func() int {
		n := 0
		for _, id := range old {
			if w.where(id) == "2026/11" {
				n++
			}
		}
		return n
	}

	// The mail app is slow, and the person presses Ctrl-C after the first batch.
	t.Setenv("FAKE_MAIL_DELAY", "300ms")
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	stderr, done := w.begin(ctx, "file", "--backfill", "--yes")
	waitFor(t, "the first batch", func() bool { return strings.Contains(stderr.String(), "moved 1 of 4") })
	stop()
	res := <-done
	if res.code != exitFailure || !strings.Contains(res.stderr, "Paused: run the same command again to continue. What was moved so far stays moved.") {
		t.Errorf("a stopped backfill: exit %d, stderr %q", res.code, res.stderr)
	}
	if strings.Contains(res.stderr, "sully needs") || strings.Contains(res.stderr, "sully: ") {
		t.Errorf("a stopped backfill was explained as a failure: %q", res.stderr)
	}
	if n := filedSoFar(); n < 1 || n > 3 {
		t.Fatalf("after stopping, %d of 4 messages are filed; want some, not all", n)
	}

	// The same command again carries on where it stopped, and moves nothing twice.
	t.Setenv("FAKE_MAIL_DELAY", "")
	w.mailSyncs()
	again := w.ok("file", "--backfill", "--yes")
	if n := filedSoFar(); n != 4 {
		t.Errorf("after running it again, %d of 4 messages are filed\n%s\n%s", n, again.stdout, again.stderr)
	}

	// Stopped before it began, it says so and has done nothing.
	w.mailSyncs()
	w.ok("unfile", "--all", "--yes")
	w.mailSyncs()
	stop2, cancel := context.WithCancel(context.Background())
	cancel()
	early := w.sullyWith(stop2, "", "file", "--backfill", "--refile", "--yes")
	if early.code != exitFailure || filedSoFar() != 0 {
		t.Errorf("a backfill stopped before it began: exit %d, %d filed, stderr %q", early.code, filedSoFar(), early.stderr)
	}
}

// whereNow returns the folder the made-up Mail shows an account's message in, found by a word in its
// text. An Exchange move renumbers a message, so tests on a real Mac's habits cannot go by number.
func (w *world) whereNow(account, word string) string {
	w.t.Helper()
	for _, m := range w.mailApp().Messages {
		if m.Account == account && strings.Contains(m.Content, word) {
			return m.Mailbox
		}
	}
	return ""
}

// TestFilingWithARealMacsHabits files and unfiles mail on a made-up Mail that treats moves as the
// real one did on a Mac: Exchange renumbers a moved message, and Gmail only adds a label. Outlook
// mail must move and move back; Gmail mail must be reported as labelled but still in the Inbox, never
// as moved, and not asked for again.
func TestFilingWithARealMacsHabits(t *testing.T) {
	w := newWorld(t)
	w.save(applemailtest.RealHabits(w.mailApp()))
	w.deliver(mail{subject: "gmail old", body: "word-gmail", received: lastNovember})
	w.deliver(mail{account: outlook, subject: "outlook old", body: "word-outlook", received: lastOctober})
	w.ok("sync")

	res := w.sully("file", "--backfill", "--yes", "--json")
	if res.code != exitFailure {
		t.Fatalf("file --backfill: exit %d, want %d (one message could not be moved)\n%s\n%s", res.code, exitFailure, res.stdout, res.stderr)
	}
	report := path(t, w.parse("file", res.stdout), "report")
	if path(t, report, "moved") != float64(1) || path(t, report, "failed") != float64(1) {
		t.Errorf("report = %v, want 1 moved (Outlook) and 1 failed (Gmail)", report)
	}
	failures := fmt.Sprint(path(t, report, "failures"))
	if !strings.Contains(failures, `labelled \"2026/11\" but still in the Inbox`) && !strings.Contains(failures, `labelled "2026/11" but still in the Inbox`) {
		t.Errorf("the Gmail failure should say it was labelled but is still in the Inbox: %s", failures)
	}
	if got := w.whereNow(gmail, "word-gmail"); got != "INBOX" {
		t.Errorf("the Gmail message shows in %q, want INBOX", got)
	}
	if got := w.whereNow(outlook, "word-outlook"); got != "2026/10" {
		t.Errorf("the Outlook message shows in %q, want 2026/10", got)
	}
	w.mailSyncs()

	// Filing again does not ask Mail about the Gmail message again: it is held back for good.
	moves := w.requests()[scripts.Move]
	w.sully("file", "--backfill", "--yes")
	if n := w.requests()[scripts.Move]; n != moves {
		t.Errorf("Mail was asked %d more time(s) to move the Gmail message that only gets labelled", n-moves)
	}

	// Undo: the Outlook message has a new number since it moved; it must still be found and moved back.
	w.ok("sync")
	back := w.object(exitOK, "unfile", "--all", "--yes", "--json")
	if path(t, back, "report", "moved") != float64(1) || path(t, back, "report", "failed") != float64(0) {
		t.Errorf("unfile --all = %v, want the Outlook message moved back", back)
	}
	if got := w.whereNow(outlook, "word-outlook"); got != "Inbox" {
		t.Errorf("after unfile the Outlook message shows in %q, want Inbox", got)
	}
}

func TestFileHelp(t *testing.T) {
	w := newWorld(t)
	for _, args := range [][]string{{"help", "file"}, {"file", "--help"}, {"file", "-h"}} {
		res := w.ok(args...)
		if !strings.Contains(res.stdout, "--backfill") || !strings.Contains(res.stdout, "asks before moving anything") {
			t.Errorf("sully %v does not explain the command:\n%s", args, res.stdout)
		}
	}
}
