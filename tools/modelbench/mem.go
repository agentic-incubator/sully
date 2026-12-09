package main

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// memWatch notes the most memory the model server's processes held at once, by sampling ps.
type memWatch struct {
	match []string
	peak  atomic.Int64 // kilobytes
}

func (m *memWatch) reset() { m.peak.Store(0) }

// peakMB is the most memory seen since the last reset, in megabytes.
func (m *memWatch) peakMB() int { return int(m.peak.Load() / 1024) }

func (m *memWatch) watch(ctx context.Context, every time.Duration) {
	if len(m.match) == 0 {
		return
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		out, err := exec.CommandContext(ctx, "ps", "-axo", "rss=,command=").Output()
		if err == nil {
			if kb := residentKB(string(out), m.match); kb > m.peak.Load() {
				m.peak.Store(kb)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// residentKB adds up the resident memory of the processes in ps output whose command line holds any
// of match.
func residentKB(ps string, match []string) int64 {
	var sum int64
	for line := range strings.Lines(ps) {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		cmd := strings.Join(f[1:], " ")
		for _, s := range match {
			if strings.Contains(cmd, s) {
				if kb, err := strconv.ParseInt(f[0], 10, 64); err == nil {
					sum += kb
				}
				break
			}
		}
	}
	return sum
}
