package archive

import "time"

// Defaults for adaptive batch archiving: start conservatively at 25, ramp up to 100 while Mail's
// Envelope Index flushes quickly (< 1s), and back off + pause if Mail's IMAP queue starts lagging
// (> 4s) so large 5k-100k backlogs stay fast without choking Mail or Gmail IMAP.
const (
	initialArchiveBatch = 25
	minArchiveBatch     = 5
	maxArchiveBatch     = 100
	fastArchiveLag      = time.Second
	slowArchiveLag      = 4 * time.Second
	maxArchivePause     = 10 * time.Second
)

// batchPacer adjusts batch size and inter-batch cooldown from Mail's observed index flush lag.
type batchPacer struct {
	size int
}

func newBatchPacer() *batchPacer {
	return &batchPacer{size: initialArchiveBatch}
}

// observe records how long Mail's index took to reflect a batch archive and returns the next batch
// size and any cooldown pause before the next batch.
func (p *batchPacer) observe(lag time.Duration) (nextSize int, pause time.Duration) {
	switch {
	case lag < fastArchiveLag:
		p.size = min(p.size*2, maxArchiveBatch)
	case lag > slowArchiveLag:
		p.size = max(p.size/2, minArchiveBatch)
		pause = min(lag, maxArchivePause)
	}
	return p.size, pause
}
