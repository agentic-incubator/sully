package main

import (
	"strings"
	"testing"
)

// When the model for search by meaning or its settings change, what was prepared the earlier way is
// dropped and all mail is prepared again: also when nothing was waiting, and by whichever command
// prepares mail next.
func TestEmbedStartsOverWhenItsSettingsChange(t *testing.T) {
	w := newWorld(t)
	m := newModels(t)
	w.settings(searchAt(m.url))
	w.threeMessages()
	w.ok("sync")
	v := w.object(exitOK, "embed", "--json")
	if path(t, v, "prepared") != float64(0) || path(t, v, "waiting") != float64(0) || path(t, v, "started_over") != false {
		t.Fatalf("after a sync nothing should be waiting: %v", v)
	}

	// Another size of the numbers: nothing looks like it is waiting, and all of it is.
	w.settings(searchAt(m.url) + "dims = 32\n")
	res := w.ok("embed")
	if !strings.Contains(res.stdout, "Prepared 3 messages for search by meaning. Nothing is waiting.") || !strings.Contains(res.stdout, "all your mail is prepared again") {
		t.Errorf("embed after the size changed:\n%s", res.stdout)
	}
	if v = w.object(exitOK, "embed", "--json"); path(t, v, "prepared") != float64(0) || path(t, v, "started_over") != false {
		t.Errorf("a second run should have nothing to do: %v", v)
	}
	// Back again, and this time the next sync notices: a small round, and the rest waits.
	w.settings(searchAt(m.url) + "batch = 1\n")
	old := syncEmbedRound
	syncEmbedRound = 2
	t.Cleanup(func() { syncEmbedRound = old })
	res = w.ok("sync", "--json")
	v = w.parse("sync --json", res.stdout)
	if path(t, v, "prepared_for_search") != float64(2) || path(t, v, "waiting_for_search") != float64(1) || !strings.Contains(res.stderr, "all your mail is prepared again") {
		t.Errorf("sync after the size changed back: %v\n%s", v, res.stderr)
	}
	w.noTextInTheIndex()
}
