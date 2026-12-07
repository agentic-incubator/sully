package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// watchLockName is the watcher's lock file. It lives beside sully's index, so two watchers on the
// same index can never run at once, while a second index (another --db) gets a watcher of its own.
const watchLockName = "sully-watch.lock"

// errWatcherRunning means another `sully watch` holds the lock.
var errWatcherRunning = errors.New("sully is already watching your mail on this computer, so this one is not needed and has stopped. `sully schedule show` says how the background service is doing")

// watchLock is the lock a running watcher holds. The file also notes when the watcher started and
// stopped, which `sully doctor` reads. It never holds anything about mail.
type watchLock struct {
	file *os.File
	path string
}

// watchLockPath returns the lock file for an index.
func watchLockPath(indexFile string) string {
	return filepath.Join(filepath.Dir(indexFile), watchLockName)
}

// acquireWatchLock takes the lock, or returns errWatcherRunning when another watcher has it. The
// operating system lets go of the lock when the process ends, however it ends, so a crash never
// leaves a stale lock behind.
func acquireWatchLock(path string, now time.Time) (*watchLock, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("could not create the folder for sully's lock file: %w", err)
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("could not open sully's lock file %s: %w", path, err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errWatcherRunning
		}
		return nil, fmt.Errorf("could not lock %s: %w", path, err)
	}
	l := &watchLock{file: f, path: path}
	l.note(lockNote{PID: os.Getpid(), Started: now})
	return l, nil
}

// release notes when the watcher stopped and lets go of the lock.
func (l *watchLock) release(now time.Time) {
	if l == nil || l.file == nil {
		return
	}
	note, _ := readLockNote(l.file)
	note.Stopped = now
	l.note(note)
	_ = syscall.Flock(int(l.file.Fd()), syscall.LOCK_UN)
	_ = l.file.Close()
	l.file = nil
}

// lockNote is what the lock file says.
type lockNote struct {
	PID     int
	Started time.Time
	Stopped time.Time // zero while the watcher runs, and after a crash
}

func (l *watchLock) note(n lockNote) {
	text := fmt.Sprintf("pid %d\nstarted %s\n", n.PID, n.Started.UTC().Format(time.RFC3339))
	if !n.Stopped.IsZero() {
		text += fmt.Sprintf("stopped %s\n", n.Stopped.UTC().Format(time.RFC3339))
	}
	if err := l.file.Truncate(0); err != nil {
		return
	}
	_, _ = l.file.WriteAt([]byte(text), 0)
}

func readLockNote(f *os.File) (lockNote, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return lockNote{}, err
	}
	data, err := io.ReadAll(io.LimitReader(f, 4096))
	if err != nil {
		return lockNote{}, err
	}
	var n lockNote
	for _, line := range strings.Split(string(data), "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok {
			continue
		}
		switch key {
		case "pid":
			n.PID, _ = strconv.Atoi(value)
		case "started":
			n.Started, _ = time.Parse(time.RFC3339, value)
		case "stopped":
			n.Stopped, _ = time.Parse(time.RFC3339, value)
		}
	}
	return n, nil
}

// watcherState is what `sully doctor` says about the watcher.
type watcherState struct {
	Known   bool // a lock file exists, so a watcher ran here at least once
	Running bool // a watcher holds the lock right now
	Note    lockNote
}

// inspectWatchLock reports on the watcher without disturbing one that is running. It never creates
// the lock file.
func inspectWatchLock(path string) (watcherState, error) {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if errors.Is(err, os.ErrNotExist) {
		return watcherState{}, nil
	}
	if err != nil {
		return watcherState{}, err
	}
	defer f.Close()
	state := watcherState{Known: true}
	state.Note, _ = readLockNote(f)
	switch err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); {
	case err == nil:
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	case errors.Is(err, syscall.EWOULDBLOCK):
		state.Running = true
	default:
		return state, err
	}
	return state, nil
}

// filingLockName is the lock held while sully asks a mail app to change mail: around each round of
// filing in the watcher and `sully file`, and around each message of the archive pass. It lives beside
// the index, like the watcher's lock, but is held for moments rather than for a whole watcher's life,
// so the archive pass and the watcher take turns instead of shutting each other out.
const filingLockName = "sully-filing.lock"

// errFilingBusy means another sully is asking the mail app for a change right now.
var errFilingBusy = errors.New("another sully is filing or archiving mail right now")

// filingLockPath returns the filing lock file for an index.
func filingLockPath(indexFile string) string {
	return filepath.Join(filepath.Dir(indexFile), filingLockName)
}

// tryFilingLock takes the filing lock if it is free and returns the function that lets go of it. When
// another sully holds it, it returns errFilingBusy at once. The operating system lets go of the lock
// when the process ends, however it ends.
func tryFilingLock(path string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("could not create the folder for sully's lock file: %w", err)
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("could not open sully's lock file %s: %w", path, err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errFilingBusy
		}
		return nil, fmt.Errorf("could not lock %s: %w", path, err)
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}

// filingLockWait is how long waitFilingLock waits, and how often it looks.
var (
	filingLockWait = 10 * time.Minute
	filingLockPoll = 250 * time.Millisecond
)

// waitFilingLock takes the filing lock, waiting while another sully holds it, up to filingLockWait.
func waitFilingLock(ctx context.Context, path string) (func(), error) {
	deadline := time.Now().Add(filingLockWait)
	for {
		release, err := tryFilingLock(path)
		if !errors.Is(err, errFilingBusy) {
			return release, err
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("%w, and still was after %s; sully tried no change. Run the same command again later", errFilingBusy, filingLockWait)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(filingLockPoll):
		}
	}
}
