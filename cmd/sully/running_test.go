package main

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

// begin starts sully and returns at once: what it has written to standard error so far, and a channel
// that delivers the result when it ends. Stop it by cancelling ctx, as Ctrl-C does.
func (w *world) begin(ctx context.Context, args ...string) (*lockedBuffer, <-chan result) {
	w.t.Helper()
	var stdout, stderr lockedBuffer
	done := make(chan result, 1)
	go func() {
		code := run(ctx, append([]string{"--config", w.config, "--db", w.db}, args...), strings.NewReader(""), &stdout, &stderr)
		done <- result{code: code, stdout: stdout.String(), stderr: stderr.String()}
	}()
	return &stderr, done
}

// waitFor waits until something a running sully does has happened.
func waitFor(t *testing.T, what string, happened func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !happened() {
		if time.Now().After(deadline) {
			t.Fatalf("waited 30 seconds for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// lockedBuffer is a buffer a test may read while sully still writes to it.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
