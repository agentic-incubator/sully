package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
	"github.com/agentic-incubator/sully/internal/bridge/applemail/applemailtest"
)

func TestTheBacklogStaysAndNewMailIsFiled(t *testing.T) {
	w := newWorld(t)
	oldG := w.deliver(mail{subject: "old one", received: lastNovember})
	oldO := w.deliver(mail{account: outlook, subject: "old two", received: lastOctober})
	oldSent := w.deliver(mail{account: outlook, sent: true, subject: "old sent", to: []string{"pat@fabrikam.example"}, received: lastOctober})

	// The watcher's own first look draws the line. Everything already there is the backlog.
	first := w.ok("watch", "--once")
	if !strings.Contains(first.stderr, "first look at your mail") || first.stdout != "" {
		t.Errorf("the first check printed %q and logged %q", first.stdout, first.stderr)
	}
	if since := w.filingSince(); since != "2026-12-05T10:00:00Z" {
		t.Errorf("filing-since = %q", since)
	}
	backlog := map[int64]string{oldG: "INBOX", oldO: "Inbox", oldSent: "Sent Items"}
	w.places("after the first check", backlog)
	if r := w.requests(); r[scripts.Move] != 0 || r[scripts.EnsureMailbox] != 0 || r[scripts.NewMailbox] != 0 {
		t.Errorf("the first check asked the mail app for %v", r)
	}

	// Mail that arrives afterwards is filed into the folder of its month, Sent mail too.
	newG := w.deliver(mail{subject: "new one", received: start.Add(5 * time.Minute)})
	newO := w.deliver(mail{account: outlook, subject: "new two", received: start.Add(5 * time.Minute), unread: true})
	newSent := w.deliver(mail{account: outlook, sent: true, subject: "new sent", to: []string{"pat@fabrikam.example"}, received: start.Add(6 * time.Minute)})
	w.now = start.Add(10 * time.Minute)
	second := w.ok("watch", "--once")
	w.places("after new mail arrived", map[int64]string{newG: "2026/12", newO: "2026/12", newSent: "2026/12"})
	w.places("after new mail arrived", backlog)
	for _, want := range []string{
		"2026-12-05 10:10:00 recorded 3 new messages",
		"2026-12-05 10:10:00 filed 1 message: INBOX -> 2026/12",
		"filed 1 message: Inbox -> 2026/12",
		"filed 1 message: Sent Items -> 2026/12",
	} {
		if !strings.Contains(second.stderr, want) {
			t.Errorf("the watcher's log does not say %q:\n%s", want, second.stderr)
		}
	}
	for _, own := range []string{applemailtest.GmailAddress, applemailtest.OutlookAddress} {
		if strings.Contains(second.stderr, own) {
			t.Errorf("the watcher's log names an address:\n%s", second.stderr)
		}
	}
	state := w.mailApp()
	if !state.HasMailbox(gmail, "2026/12") || !state.HasMailbox(outlook, "2026/12") {
		t.Errorf("the month folders were not created: %v", state.Mailboxes)
	}

	// Once Mail has caught up, further checks find nothing to do, and the backlog is still there.
	w.mailSyncs()
	moves := w.requests()[scripts.Move]
	for i := range 3 {
		w.now = w.now.Add(2 * time.Minute)
		again := w.ok("watch", "--once")
		if strings.Contains(again.stderr, "filed") || w.requests()[scripts.Move] != moves {
			t.Errorf("check %d after everything was filed moved mail again: %q", i+1, again.stderr)
		}
	}
	w.places("at the end", backlog)
	plan := w.object(exitOK, "file", "--dry-run", "--json")
	if path(t, plan, "plan", "backlog") != float64(3) || path(t, plan, "plan", "due") != float64(0) {
		t.Errorf("the plan at the end = %v", plan)
	}
}

func TestNewMailWaitsForTheDelay(t *testing.T) {
	w := newWorld(t)
	w.settings("[file]\ndelay = \"30m\"\n")
	w.ok("sync")
	id := w.deliver(mail{subject: "fresh", received: start.Add(time.Minute)})

	w.now = start.Add(2 * time.Minute) // sully first sees it now
	w.ok("watch", "--once")
	w.places("before the delay has passed", map[int64]string{id: "INBOX"})
	if plan := w.object(exitOK, "file", "--dry-run", "--json"); path(t, plan, "plan", "not_due") != float64(1) || path(t, plan, "plan", "due") != float64(0) {
		t.Errorf("the plan while waiting = %v", plan)
	}
	if human := w.ok("file", "--dry-run"); !strings.Contains(human.stdout, "Not due yet (the delay has not passed): 1") {
		t.Errorf("the plan for people while waiting:\n%s", human.stdout)
	}

	w.now = start.Add(31 * time.Minute) // 29 minutes after sully first saw it
	w.ok("watch", "--once")
	w.places("one minute before the delay has passed", map[int64]string{id: "INBOX"})

	w.now = start.Add(33 * time.Minute)
	w.ok("watch", "--once")
	w.places("after the delay has passed", map[int64]string{id: "2026/12"})
}

func TestUnfileAndRefile(t *testing.T) {
	w := newWorld(t)
	w.ok("sync")
	a := w.deliver(mail{subject: "a", received: start.Add(5 * time.Minute)})
	b := w.deliver(mail{account: outlook, subject: "b", received: start.Add(5 * time.Minute)})
	w.now = start.Add(10 * time.Minute)
	w.ok("sync")
	ran := w.object(exitOK, "file", "--json")
	if path(t, ran, "ran") != true || path(t, ran, "report", "moved") != float64(2) || path(t, ran, "dry_run") != false {
		t.Errorf("file --json = %v", ran)
	}
	w.mailSyncs()

	// Three hours later one more arrives and is filed by the watcher.
	w.now = start.Add(3 * time.Hour)
	c := w.deliver(mail{subject: "c", received: start.Add(170 * time.Minute)})
	w.ok("watch", "--once")
	w.mailSyncs()
	allFiled := map[int64]string{a: "2026/12", b: "2026/12", c: "2026/12"}
	w.places("after filing", allFiled)

	// unfile needs to be told which mail, and needs a yes.
	for _, args := range [][]string{{"unfile"}, {"unfile", "--yes"}, {"unfile", "--all", "--since", "1h"}, {"unfile", "--since", "never"}, {"unfile", "--since", "-2h"}} {
		if res := w.sully(args...); res.code != exitUsage {
			t.Errorf("sully %v: exit %d, want %d", args, res.code, exitUsage)
		}
	}
	unattended := w.sully("unfile", "--since", "1h")
	if unattended.code != exitFailure || !strings.Contains(unattended.stdout, "1 message would move back") || !strings.Contains(unattended.stderr, needsYes) {
		t.Errorf("unfile with nobody to ask: exit %d\n%s\n%s", unattended.code, unattended.stdout, unattended.stderr)
	}
	if v := w.object(exitFailure, "unfile", "--since", "1h", "--json"); path(t, v, "found") != float64(1) || path(t, v, "needs_yes") != true || path(t, v, "ran") != false {
		t.Errorf("unfile --json with nobody to ask = %v", v)
	}
	answer(t, true)
	no := w.sullyWith(context.Background(), "no\n", "unfile", "--since", "1h")
	if no.code != exitOK || !strings.Contains(no.stderr, "Move 1 message back? [y/N]") || !strings.Contains(no.stderr, "Nothing was moved.") {
		t.Errorf("unfile answered with no: exit %d, stderr %q", no.code, no.stderr)
	}
	w.places("after not saying yes", allFiled)

	// --since 1h takes only what was filed in the last hour.
	yes := w.sullyWith(context.Background(), "yes\n", "unfile", "--since", "1h")
	if yes.code != exitOK || !strings.Contains(yes.stdout, "Moved back 1 message.") || !strings.Contains(yes.stdout, "2026/12 -> INBOX") {
		t.Errorf("unfile --since 1h: exit %d\n%s\n%s", yes.code, yes.stdout, yes.stderr)
	}
	answer(t, false)
	w.places("after unfile --since 1h", map[int64]string{a: "2026/12", b: "2026/12", c: "INBOX"})
	w.mailSyncs()

	// What the person moved back stays where they put it, check after check.
	moves := w.requests()[scripts.Move]
	for i := range 3 {
		w.now = w.now.Add(5 * time.Minute)
		w.ok("watch", "--once")
		if got := w.requests()[scripts.Move]; got != moves {
			t.Errorf("check %d after unfile asked for %d more moves", i+1, got-moves)
		}
	}
	w.ok("file")
	w.places("after more checks", map[int64]string{c: "INBOX"})
	plan := w.object(exitOK, "file", "--dry-run", "--json")
	if path(t, plan, "plan", "moved_back") != float64(1) || path(t, plan, "plan", "due") != float64(0) {
		t.Errorf("the plan after unfile = %v", plan)
	}
	if human := w.ok("file", "--dry-run"); !strings.Contains(human.stdout, "Moved back by you, so left alone: 1") || !strings.Contains(human.stdout, "only filed again with --refile") {
		t.Errorf("the plan for people after unfile:\n%s", human.stdout)
	}

	// --refile files it again.
	if res := w.ok("file", "--refile"); !strings.Contains(res.stdout, "Filed 1 message.") {
		t.Errorf("file --refile printed %q", res.stdout)
	}
	w.places("after --refile", allFiled)
	w.mailSyncs()

	// By folder, by date, and everything.
	byFolder := w.object(exitOK, "unfile", "--folder", "2026/12", "--yes", "--json")
	if path(t, byFolder, "found") != float64(3) || path(t, byFolder, "ran") != true || path(t, byFolder, "report", "moved") != float64(3) {
		t.Errorf("unfile --folder --json = %v", byFolder)
	}
	w.places("after unfile --folder", map[int64]string{a: "INBOX", b: "Inbox", c: "INBOX"})
	w.mailSyncs()
	if res := w.ok("unfile", "--since", "2026-12-05", "--yes"); !strings.Contains(res.stdout, "nothing to move back") {
		t.Errorf("unfile with nothing left printed %q", res.stdout)
	}
	if v := w.object(exitOK, "unfile", "--all", "--yes", "--json"); path(t, v, "found") != float64(0) || path(t, v, "ran") != false {
		t.Errorf("unfile --all --json with nothing left = %v", v)
	}
}

func TestWhenTheMailAppIsClosedOrSaysNo(t *testing.T) {
	w := newWorld(t)
	old := w.deliver(mail{subject: "old", received: lastNovember})
	w.ok("sync")
	fresh := w.deliver(mail{account: outlook, subject: "fresh", received: start.Add(time.Minute)})
	w.now = start.Add(10 * time.Minute)
	w.ok("sync")
	unmoved := map[int64]string{old: "INBOX", fresh: "Inbox"}
	changing := [][]string{{"file"}, {"file", "--backfill", "--yes"}, {"watch", "--once"}}

	// Mail is closed. sully says so, says what to do, and changes nothing.
	state := w.mailApp()
	state.Running = false
	w.save(state)
	mailBefore, foldersBefore := fmt.Sprint(state.Messages), fmt.Sprint(state.Mailboxes)
	for _, args := range changing {
		res := w.sully(args...)
		if res.code != exitFailure {
			t.Errorf("sully %v with Mail closed: exit %d", args, res.code)
		}
		for _, want := range []string{"your mail app is not open", "open your mail app and run the same command again", "`sully doctor`"} {
			if !strings.Contains(res.stderr, want) {
				t.Errorf("sully %v with Mail closed does not say %q:\n%s", args, want, res.stderr)
			}
		}
	}
	closed := w.sully("file", "--json")
	if v := w.parse("file --json with Mail closed", closed.stdout); closed.code != exitFailure || path(t, v, "report", "client_not_running") != true || path(t, v, "report", "moved") != float64(0) || path(t, v, "report", "remaining") != float64(1) {
		t.Errorf("file --json with Mail closed: exit %d, %v", closed.code, v)
	}
	if state := w.mailApp(); fmt.Sprint(state.Messages) != mailBefore || fmt.Sprint(state.Mailboxes) != foldersBefore {
		t.Errorf("with Mail closed something changed: %v %v", state.Messages, state.Mailboxes)
	}
	w.places("with Mail closed", unmoved)
	status := w.sully("bridge", "status", "--json")
	if v := w.parse("bridge status --json", status.stdout); status.code != exitFailure || path(t, v, "ok") != false {
		t.Errorf("bridge status with Mail closed: exit %d, %v", status.code, v)
	}
	state = w.mailApp()
	state.Running = true
	w.save(state)

	// macOS refuses: sully may not control Mail. The made-up Mail is not reached at all.
	t.Setenv("FAKE_MAIL_ERROR", "-1743")
	before, _ := os.ReadFile(w.state)
	for _, args := range changing {
		res := w.sully(args...)
		if res.code != exitFailure {
			t.Errorf("sully %v without the permission: exit %d", args, res.code)
		}
		for _, want := range []string{"sully needs a permission it does not have yet", "What to do: run `sully doctor`"} {
			if !strings.Contains(res.stderr, want) {
				t.Errorf("sully %v without the permission does not say %q:\n%s", args, want, res.stderr)
			}
		}
	}
	refused := w.sully("file", "--json")
	if v := w.parse("file --json without the permission", refused.stdout); refused.code != exitFailure || path(t, v, "report", "permission_needed") != true || path(t, v, "report", "failed") != float64(0) {
		t.Errorf("file --json without the permission: exit %d, %v", refused.code, v)
	}
	if after, _ := os.ReadFile(w.state); !bytes.Equal(before, after) {
		t.Errorf("without the permission the made-up Mail changed")
	}
	w.places("without the permission", unmoved)

	// Nothing was lost: once Mail answers again, the same commands do the work.
	t.Setenv("FAKE_MAIL_ERROR", "")
	w.ok("watch", "--once")
	w.places("after Mail answers again", map[int64]string{old: "INBOX", fresh: "2026/12"})
	w.mailSyncs()

	// The same goes for moving mail back.
	t.Setenv("FAKE_MAIL_ERROR", "-1743")
	back := w.sully("unfile", "--all", "--yes")
	if back.code != exitFailure || !strings.Contains(back.stderr, "sully needs a permission it does not have yet") {
		t.Errorf("unfile without the permission: exit %d, stderr %q", back.code, back.stderr)
	}
	w.places("after an unfile that was refused", map[int64]string{fresh: "2026/12"})
	t.Setenv("FAKE_MAIL_ERROR", "")
	w.ok("unfile", "--all", "--yes")
	w.places("after unfile", map[int64]string{fresh: "Inbox"})
}
