package main

import (
	"context"
	"strings"
	"testing"

	"github.com/agentic-incubator/sully/internal/schedule"
)

// doctorCheck runs `sully doctor --json` and returns the one check with this name.
func (w *world) doctorCheck(name string) map[string]any {
	w.t.Helper()
	res := w.sully("doctor", "--json")
	v := w.parse("doctor --json", res.stdout)
	for _, c := range path(w.t, v, "checks").([]any) {
		if check := c.(map[string]any); check["name"] == name {
			return check
		}
	}
	w.t.Fatalf("doctor has no check %q:\n%s", name, res.stdout)
	return nil
}

// sully doctor checks the nightly job like the other jobs, and says how much mail waits for it, from
// the index alone: the model is never asked.
func TestDoctorChecksTheNightlyJob(t *testing.T) {
	w := newWorld(t)
	const name = "Nightly search preparation"
	if c := w.doctorCheck(name); c["ok"] != true || c["warning"] != false || !strings.Contains(c["detail"].(string), "Not needed") {
		t.Errorf("with search by meaning off: %v", c)
	}

	m := newModels(t)
	w.settings(searchAt(m.url))
	w.threeMessages()
	w.ok("sync")
	oldStatus := scheduleStatus
	t.Cleanup(func() { scheduleStatus = oldStatus })
	status := func(embed schedule.JobStatus) {
		embed.Job = "embed"
		scheduleStatus = func(context.Context) ([]schedule.JobStatus, error) {
			return []schedule.JobStatus{{Job: "watch", Installed: true, Loaded: true, Running: true}, embed}, nil
		}
	}

	status(schedule.JobStatus{})
	c := w.doctorCheck(name)
	if c["ok"] != true || c["warning"] != true || !strings.Contains(c["detail"].(string), "Not set up") ||
		!strings.Contains(c["detail"].(string), "3 messages are waiting.") || !strings.Contains(c["fix"].(string), "sully schedule install") {
		t.Errorf("not set up, with mail waiting: %v", c)
	}

	status(schedule.JobStatus{Installed: true, Loaded: true, Exited: true, LastExit: 1})
	if c := w.doctorCheck(name); c["ok"] != false || !strings.Contains(c["detail"].(string), "code 1") || !strings.Contains(c["fix"].(string), "sully embed") {
		t.Errorf("a last run that failed: %v", c)
	}

	status(schedule.JobStatus{Installed: true})
	if c := w.doctorCheck(name); c["ok"] != false || !strings.Contains(c["fix"].(string), "sully schedule install") {
		t.Errorf("set up but not started: %v", c)
	}

	status(schedule.JobStatus{Installed: true, Loaded: true, Exited: true})
	c = w.doctorCheck(name)
	if c["ok"] != true || c["warning"] != false || !strings.Contains(c["detail"].(string), "each night from 02:00 to 06:00") || !strings.Contains(c["detail"].(string), "3 messages are waiting.") {
		t.Errorf("set up: %v", c)
	}

	w.ok("embed")
	if c := w.doctorCheck(name); !strings.Contains(c["detail"].(string), "Nothing is waiting.") {
		t.Errorf("with nothing waiting: %v", c)
	}
	// Only `sully embed` sent anything to the model.
	if embedded, _ := m.sent(); len(embedded) != 3 {
		t.Errorf("the model was sent %d texts, want the 3 from embed", len(embedded))
	}
}
