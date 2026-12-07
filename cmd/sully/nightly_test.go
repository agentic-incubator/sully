package main

import (
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// tonight is a time of the made-up night after start, in the zone sully shows times in.
func tonight(hour, minute int) time.Time {
	return time.Date(2026, 12, 6, hour, minute, 0, 0, time.Local)
}

// The nightly job does nothing, says so in one line and ends cleanly whenever there is nothing for it
// to do: so `sully schedule show` never shows it as broken for that.
func TestNightlyEmbedHasNothingToDo(t *testing.T) {
	w := newWorld(t)
	if res := w.ok("embed", "--scheduled"); !strings.Contains(res.stdout, "switched off (embed.enabled)") {
		t.Errorf("with search by meaning off:\n%s", res.stdout)
	}
	m := newModels(t)
	w.settings(searchAt(m.url))
	w.now = tonight(3, 0)
	if res := w.ok("embed", "--scheduled"); !strings.Contains(res.stdout, "has not read your mail yet") {
		t.Errorf("before the first sync:\n%s", res.stdout)
	}
	w.threeMessages()
	w.ok("sync")
	for _, at := range []time.Time{tonight(1, 58), tonight(6, 0), tonight(14, 0)} {
		w.now = at
		if res := w.ok("embed", "--scheduled"); !strings.Contains(res.stdout, "it is not between 02:00 and 06:00 (embed.at and embed.until), so nothing was prepared") {
			t.Errorf("at %s:\n%s", at.Format("15:04"), res.stdout)
		}
	}
	if embedded, _ := m.sent(); len(embedded) != 0 {
		t.Fatalf("outside the night, %d texts went to the model", len(embedded))
	}
	if res := w.sully("embed", "--scheduled", "--limit", "2"); res.code != exitUsage {
		t.Errorf("--scheduled with --limit: exit %d", res.code)
	}

	// In the night, it prepares what waits (a start a moment early counts); the next night there is
	// nothing left.
	w.now = tonight(1, 59).Add(30 * time.Second)
	res := w.ok("embed", "--scheduled")
	if !strings.Contains(res.stdout, "preparing 3 messages for search by meaning until 06:00") || !strings.Contains(res.stdout, "prepared 3 messages; nothing is waiting") {
		t.Errorf("a night with three messages waiting:\n%s", res.stdout)
	}
	w.now = tonight(2, 0).AddDate(0, 0, 1)
	if res := w.ok("embed", "--scheduled"); !strings.Contains(res.stdout, "nothing is waiting for search by meaning") {
		t.Errorf("the next night:\n%s", res.stdout)
	}
	if embedded, _ := m.sent(); len(embedded) != 3 {
		t.Errorf("the model was sent %d texts, want 3", len(embedded))
	}
	w.noTextInTheIndex()
}

// The night may run past midnight.
func TestNightlyEmbedPastMidnight(t *testing.T) {
	w := newWorld(t)
	m := newModels(t)
	w.settings(searchAt(m.url) + "at = \"23:00\"\nuntil = \"01:30\"\n")
	w.threeMessages()
	w.ok("sync")
	w.now = tonight(0, 45)
	if res := w.ok("embed", "--scheduled"); !strings.Contains(res.stdout, "until 01:30") || !strings.Contains(res.stdout, "prepared 3 messages") {
		t.Errorf("at 00:45 in a night from 23:00 to 01:30:\n%s", res.stdout)
	}
}

// At embed.until it stops after the step under way, and the next night carries on.
func TestNightlyEmbedStopsAtUntil(t *testing.T) {
	w := newWorld(t)
	m := newModels(t)
	w.settings(searchAt(m.url) + "batch = 1\n") // four messages a step
	w.threeMessages()
	for _, subject := range []string{"parking permit", "library card", "garden plot"} {
		w.deliver(mail{subject: subject, received: lastNovember.Add(time.Hour), body: "Made-up text about the " + subject + "."})
	}
	w.ok("sync")
	// The clock reads 05:58 until the model has been sent something, and 06:00 after.
	var late atomic.Bool
	clock = func() time.Time {
		if late.Load() {
			return tonight(6, 0)
		}
		if embedded, _ := m.sent(); len(embedded) > 0 {
			late.Store(true)
			return tonight(6, 0)
		}
		return tonight(5, 58)
	}
	// It stops once the batches already under way are done: at least one, and not all six.
	res := w.ok("embed", "--scheduled")
	first := regexp.MustCompile(`it is 06:00 \(embed.until\): prepared (\d) messages?, and (\d) messages? (?:is|are) still waiting for the next night`).FindStringSubmatch(res.stdout)
	if first == nil || first[1] == "0" || atoi(first[1])+atoi(first[2]) != 6 {
		t.Fatalf("a night that ends with mail waiting:\n%s", res.stdout)
	}
	clock = func() time.Time { return tonight(2, 0).AddDate(0, 0, 1) }
	if res := w.ok("embed", "--scheduled"); !strings.Contains(res.stdout, "prepared "+count(atoi(first[2]), "message")+"; nothing is waiting") {
		t.Errorf("the next night:\n%s", res.stdout)
	}
	if embedded, _ := m.sent(); len(embedded) != 6 {
		t.Errorf("the model was sent %d texts, want each of the 6 once", len(embedded))
	}
}

// A model that does not answer at night is a failed run, in sully's own words: worth seeing in
// `sully schedule show`.
func TestNightlyEmbedWithTheModelDown(t *testing.T) {
	w := newWorld(t)
	w.settings(searchAt(nowhereServer))
	w.threeMessages()
	w.ok("sync")
	w.now = tonight(3, 0)
	res := w.sully("embed", "--scheduled")
	if res.code != exitFailure || !strings.Contains(res.stdout, "not answering at "+nowhereServer) || !strings.Contains(res.stderr, "stopped early") {
		t.Errorf("a night with the model down: exit %d\nstdout: %s\nstderr: %s", res.code, res.stdout, res.stderr)
	}
}

func atoi(s string) int {
	n := 0
	for _, c := range s {
		n = n*10 + int(c-'0')
	}
	return n
}
