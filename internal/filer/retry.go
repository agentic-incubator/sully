package filer

import "time"

// retry remembers a message whose move the client refused, so the watcher does not ask again on every
// check and fill the filing log with the same failure.
type retry struct {
	failures int
	after    time.Time
}

const (
	retryFirst = time.Minute
	retryMax   = time.Hour
)

func (f *Filer) retryingAt(messageID int64, now time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.retries[messageID]
	return ok && now.Before(r.after)
}

func (f *Filer) noteFailure(messageID int64, now time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.retries == nil {
		f.retries = map[int64]retry{}
	}
	r := f.retries[messageID]
	wait := retryFirst << min(r.failures, 10)
	if wait > retryMax {
		wait = retryMax
	}
	f.retries[messageID] = retry{failures: r.failures + 1, after: now.Add(wait)}
}

func (f *Filer) noteMoved(messageID int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.retries, messageID)
}
