package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Every name, address and subject in these tests is made up.

// `sully file` reads what is new in the mail app before it decides anything, so it files mail that
// arrived since the last look and sees what the person did by hand since then.
func TestFileReadsWhatIsNewFirst(t *testing.T) {
	w := newWorld(t)
	old := w.deliver(mail{subject: "old", received: lastNovember})
	w.ok("sync")
	fresh := w.deliver(mail{subject: "fresh", received: start.Add(time.Minute)})
	w.now = start.Add(10 * time.Minute)
	known := w.messagesInIndex()

	// With --no-sync sully works from what it knew: the new message is not there for it.
	dry := w.object(exitOK, "file", "--dry-run", "--no-sync", "--json")
	if path(t, dry, "synced") != false || path(t, dry, "new_messages") != float64(0) || path(t, dry, "plan", "due") != float64(0) || w.messagesInIndex() != known {
		t.Errorf("file --dry-run --no-sync = %v, with %d messages in the index", dry, w.messagesInIndex())
	}
	if v := w.object(exitOK, "file", "--no-sync", "--json"); path(t, v, "synced") != false || path(t, v, "report", "moved") != float64(0) {
		t.Errorf("file --no-sync = %v", v)
	}
	w.places("after file --no-sync", map[int64]string{fresh: "INBOX", old: "INBOX"})

	// A dry run reads what is new too, shows it in the plan, and moves nothing.
	res := w.ok("file", "--dry-run", "--json")
	dry = w.parse("file --dry-run --json", res.stdout)
	if path(t, dry, "synced") != true || path(t, dry, "new_messages") != float64(1) || path(t, dry, "plan", "due") != float64(1) || path(t, dry, "ran") != false {
		t.Errorf("file --dry-run = %v", dry)
	}
	if !strings.Contains(res.stderr, "Read what is new in your mail app first: 1 new message.") {
		t.Errorf("file --dry-run did not say that it read what is new: %q", res.stderr)
	}
	w.places("after file --dry-run", map[int64]string{fresh: "INBOX", old: "INBOX"})

	// Another message arrives, and a plain `sully file` records and files it with the first.
	later := w.deliver(mail{subject: "later", received: start.Add(11 * time.Minute)})
	w.now = start.Add(20 * time.Minute)
	res = w.ok("file")
	if !strings.Contains(res.stderr, "Read what is new in your mail app first: 1 new message.") || !strings.Contains(res.stdout, "Filed 2 messages.") {
		t.Errorf("file: stdout %q, stderr %q", res.stdout, res.stderr)
	}
	w.places("after file", map[int64]string{fresh: "2026/12", later: "2026/12", old: "INBOX"})
	// With nothing new it says nothing about it.
	w.mailSyncs()
	if res := w.ok("file"); strings.Contains(res.stderr, "Read what is new") || !strings.Contains(res.stdout, "Filed 0 messages.") {
		t.Errorf("file with nothing new: stdout %q, stderr %q", res.stdout, res.stderr)
	}

	// The first read never draws the line between old mail and new: that stays where the first sync put it.
	if since := w.filingSince(); since != start.Format(time.RFC3339) {
		t.Errorf("after filing, mail is filed since %s, want %s", since, start.Format(time.RFC3339))
	}
	for _, want := range []string{"--no-sync", "reads what is new in your mail app"} {
		if help := w.ok("help", "file").stdout; !strings.Contains(help, want) {
			t.Errorf("sully help file does not mention %q:\n%s", want, help)
		}
	}
}

// When sully can't read the mail app's copy, it does not file from what it knew without being told to.
func TestFileStopsWhenItCannotReadWhatIsNew(t *testing.T) {
	w := newWorld(t)
	w.ok("sync")
	fresh := w.deliver(mail{subject: "fresh", received: start.Add(time.Minute)})
	w.now = start.Add(10 * time.Minute)
	w.ok("sync")
	before := w.mailApp()
	t.Setenv("SULLY_MAIL_DIR", filepath.Join(t.TempDir(), "no-mail-here"))
	for _, args := range [][]string{{"file"}, {"file", "--dry-run"}, {"file", "--backfill", "--yes"}} {
		if res := w.sully(args...); res.code != exitFailure || res.stdout != "" || !strings.Contains(res.stderr, "nothing was moved (--no-sync files from what sully already knows)") {
			t.Errorf("sully %v without the mail app's copy: exit %d, stdout %q, stderr %q", args, res.code, res.stdout, res.stderr)
		}
	}
	if after := w.mailApp(); len(after.Calls) != len(before.Calls) {
		t.Errorf("sully asked the mail app for something without having read what is new")
	}
	// The plan from what sully already knows is still there for the asking.
	if v := w.object(exitOK, "file", "--dry-run", "--no-sync", "--json"); path(t, v, "plan", "due") != float64(1) {
		t.Errorf("file --dry-run --no-sync = %v", v)
	}
	w.places("without the mail app's copy", map[int64]string{fresh: "INBOX"})
}
