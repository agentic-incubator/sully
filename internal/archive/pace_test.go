package archive

import (
	"testing"
	"time"
)

func TestBatchPacer(t *testing.T) {
	p := newBatchPacer()
	if p.size != initialArchiveBatch {
		t.Fatalf("initial size = %d, want %d", p.size, initialArchiveBatch)
	}
	// Fast lag doubles up to maxArchiveBatch with no pause.
	size, pause := p.observe(200 * time.Millisecond)
	if size != 50 || pause != 0 {
		t.Errorf("after 200ms lag: size=%d pause=%v, want 50, 0", size, pause)
	}
	size, pause = p.observe(500 * time.Millisecond)
	if size != 100 || pause != 0 {
		t.Errorf("after 500ms lag: size=%d pause=%v, want 100, 0", size, pause)
	}
	size, pause = p.observe(100 * time.Millisecond)
	if size != maxArchiveBatch || pause != 0 {
		t.Errorf("capped at max: size=%d pause=%v, want %d, 0", size, pause, maxArchiveBatch)
	}
	// Moderate lag holds steady with no pause.
	size, pause = p.observe(2 * time.Second)
	if size != maxArchiveBatch || pause != 0 {
		t.Errorf("after 2s lag: size=%d pause=%v, want %d, 0", size, pause, maxArchiveBatch)
	}
	// Slow lag halves batch size and returns a capped cooldown pause.
	size, pause = p.observe(6 * time.Second)
	if size != 50 || pause != 6*time.Second {
		t.Errorf("after 6s lag: size=%d pause=%v, want 50, 6s", size, pause)
	}
	size, pause = p.observe(20 * time.Second)
	if size != 25 || pause != maxArchivePause {
		t.Errorf("after 20s lag: size=%d pause=%v, want 25, %v", size, pause, maxArchivePause)
	}
	for range 10 {
		size, _ = p.observe(10 * time.Second)
	}
	if size != minArchiveBatch {
		t.Errorf("floor size = %d, want %d", size, minArchiveBatch)
	}
}
