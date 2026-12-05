package main

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge/applemail/applemailtest"
)

func TestFirstSyncDrawsTheLineOnce(t *testing.T) {
	w := newWorld(t)
	w.deliver(mail{subject: "before sully", received: start.Add(-48 * time.Hour)})

	// The line is drawn at the moment the first sync starts, as a time in UTC.
	w.now = start.Add(17*time.Second + 300*time.Millisecond)
	first := w.object(exitOK, "sync", "--json")
	want := "2026-12-05T10:00:17Z"
	if path(t, first, "first_sync") != true || path(t, first, "filing_since") != want || path(t, first, "new") != float64(1) {
		t.Errorf("first sync = %v", first)
	}
	if got := w.filingSince(); got != want {
		t.Errorf("filing-since in the index = %q, want %q", got, want)
	}

	// Later syncs and full ones never move it.
	w.now = start.Add(3 * time.Hour)
	w.deliver(mail{subject: "after sully", received: start.Add(2 * time.Hour), unread: true})
	second := w.object(exitOK, "sync", "--json")
	if path(t, second, "first_sync") != false || path(t, second, "filing_since") != want || path(t, second, "new") != float64(1) {
		t.Errorf("second sync = %v", second)
	}
	w.now = start.Add(4 * time.Hour)
	if full := w.object(exitOK, "sync", "--full", "--json"); path(t, full, "first_sync") != false || path(t, full, "filing_since") != want {
		t.Errorf("full sync = %v", full)
	}
	if got := w.filingSince(); got != want {
		t.Errorf("filing-since moved to %q", got)
	}

	human := w.ok("sync")
	if strings.Contains(human.stdout, "first look") {
		t.Errorf("a later sync claims to be the first:\n%s", human.stdout)
	}
	if !strings.Contains(human.stderr, applemailtest.GmailAddress+": ") {
		t.Errorf("sync shows no progress on standard error: %q", human.stderr)
	}
}

func TestFirstSyncThatFailsDrawsNoLine(t *testing.T) {
	w := newWorld(t)
	w.md.Exec(`ALTER TABLE mailboxes RENAME TO folders`) // a Mail index sully can't read
	res := w.sully("sync")
	if res.code != exitFailure {
		t.Fatalf("sync on an unreadable index: exit %d\n%s", res.code, res.stderr)
	}
	if _, err := os.Stat(w.db); err == nil {
		if since := w.filingSince(); since != "" {
			t.Errorf("a sync that failed set filing-since to %q", since)
		}
	}
}

func TestSyncOptionsAndHelp(t *testing.T) {
	w := newWorld(t)
	badFlag := w.sully("sync", "--sideways")
	if badFlag.code != exitUsage || !strings.Contains(badFlag.stderr, "there is no option -sideways here") || !strings.Contains(badFlag.stderr, "sully sync [--full] [--json]") {
		t.Errorf("unknown option: exit %d, stderr %q", badFlag.code, badFlag.stderr)
	}
	extra := w.sully("sync", "everything")
	if extra.code != exitUsage || !strings.Contains(extra.stderr, "one word too many") {
		t.Errorf("extra word: exit %d, stderr %q", extra.code, extra.stderr)
	}
	// Neither mistake reached the mail app or created sully's index.
	if _, err := os.Stat(w.db); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a mistyped sync created sully's index: %v", err)
	}
	if n := len(w.mailApp().Calls); n != 0 {
		t.Errorf("a mistyped sync ran %d scripts", n)
	}
}
