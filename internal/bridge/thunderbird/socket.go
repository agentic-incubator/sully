package thunderbird

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
)

// SocketEnv names the environment variable that overrides where the host listens and where sully
// connects. Both sides must see the same value, and Thunderbird starts the host with its own
// environment, so this is mostly for tests.
const SocketEnv = "SULLY_TB_SOCKET"

const socketFile = "tb.sock"

// maxSocketPath is the longest socket path that works on both macOS (103 bytes) and Linux (107).
const maxSocketPath = 100

// places is what the choice of folders depends on, so tests can set it without touching the real
// home folder or environment.
type places struct {
	goos   string
	home   string
	getenv func(string) string
	uid    int
	stat   func(string) (os.FileInfo, error)
}

func realPlaces() (places, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return places{}, fmt.Errorf("find your home folder: %w", err)
	}
	return places{goos: runtime.GOOS, home: home, getenv: os.Getenv, uid: os.Getuid(), stat: os.Stat}, nil
}

// stateDir is sully's private per-user folder: ~/Library/Application Support/sully on macOS,
// $XDG_STATE_HOME/sully or ~/.local/state/sully on Linux.
func (p places) stateDir() string {
	if p.goos == "darwin" {
		return filepath.Join(p.home, "Library", "Application Support", "sully")
	}
	if x := p.getenv("XDG_STATE_HOME"); x != "" {
		return filepath.Join(x, "sully")
	}
	return filepath.Join(p.home, ".local", "state", "sully")
}

// sockets lists where the socket may be, most likely first. The host listens on the first one.
//
// On Linux that is $XDG_RUNTIME_DIR/sully when the variable is set: a folder that only this
// person can open and that is emptied at log-out. Thunderbird and sully do not always see the
// same environment (a timer or a remote shell may lack the variable), so sully also looks in
// /run/user/<uid> and in the state folder.
func (p places) sockets() []string {
	if override := p.getenv(SocketEnv); override != "" {
		return []string{override}
	}
	state := filepath.Join(p.stateDir(), socketFile)
	if p.goos != "linux" {
		return []string{state}
	}
	if x := p.getenv("XDG_RUNTIME_DIR"); x != "" {
		return []string{filepath.Join(x, "sully", socketFile), state}
	}
	out := []string{state}
	run := filepath.Join("/run/user", strconv.Itoa(p.uid))
	if fi, err := p.stat(run); err == nil && fi.IsDir() {
		out = append(out, filepath.Join(run, "sully", socketFile))
	}
	return out
}

// DefaultSocket returns where the host listens: $SULLY_TB_SOCKET when set, else a socket in a
// private per-user folder.
func DefaultSocket() (string, error) {
	p, err := realPlaces()
	if err != nil {
		return "", err
	}
	return p.sockets()[0], nil
}

func checkSocketPath(path string) error {
	if path == "" {
		return errors.New("no socket path was given")
	}
	if !filepath.IsAbs(path) {
		return fmt.Errorf("the socket path %q must be a full path starting with /", path)
	}
	if len(path) > maxSocketPath {
		return fmt.Errorf("the socket path %q is too long for this computer (%d characters, the limit is %d); set %s to a shorter path for both Thunderbird and sully",
			path, len(path), maxSocketPath, SocketEnv)
	}
	return nil
}
