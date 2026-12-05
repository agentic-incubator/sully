package filer

import (
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/store"
)

func TestRetryWaitsLongerEachTime(t *testing.T) {
	f := &Filer{}
	const id = 42
	start := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	if f.retryingAt(id, start) {
		t.Fatal("a message that never failed is not waiting")
	}
	now := start
	for i, wait := range []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute} {
		f.noteFailure(id, now)
		if !f.retryingAt(id, now.Add(wait-time.Second)) {
			t.Errorf("failure %d: should still wait just before %v", i+1, wait)
		}
		if f.retryingAt(id, now.Add(wait)) {
			t.Errorf("failure %d: should ask again after %v", i+1, wait)
		}
		now = now.Add(wait)
	}
	for i := 0; i < 20; i++ { // many failures later the wait is capped, not ever-growing
		f.noteFailure(id, now)
	}
	if !f.retryingAt(id, now.Add(59*time.Minute)) || f.retryingAt(id, now.Add(time.Hour)) {
		t.Error("the wait is capped at an hour")
	}
	if f.retryingAt(7, now) {
		t.Error("one message's failure must not hold back another")
	}
	f.noteMoved(id)
	if f.retryingAt(id, now) {
		t.Error("a message that was moved is no longer waiting")
	}
	f.noteFailure(id, now)
	if f.retryingAt(id, now.Add(time.Minute)) {
		t.Error("after a success the wait starts short again")
	}
}

func TestJudgeHoldsBackAMessageThatJustFailed(t *testing.T) {
	f := &Filer{Config: config.Default().File, Zone: time.UTC}
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	c := store.Candidate{MessageID: 9, FolderRole: bridge.RoleInbox, Seen: true, Received: now.Add(-time.Hour), FirstSeenAt: now.Add(-time.Hour)}
	if got := f.judge(c, now, Options{}).verdict; got != verdictFile {
		t.Fatalf("verdict = %d, want due", got)
	}
	f.noteFailure(c.MessageID, now)
	if got := f.judge(c, now.Add(15*time.Second), Options{}).verdict; got != verdictRetrying {
		t.Errorf("15 seconds after a failed move the verdict is %d, want waiting to retry", got)
	}
	if got := f.judge(c, now.Add(time.Minute), Options{}).verdict; got != verdictFile {
		t.Errorf("a minute later the verdict is %d, want due again", got)
	}
}
