// Package schedule installs sully's three background jobs: the watcher (`sully watch`), the brief
// (`sully brief --scheduled`) and the nightly job that prepares mail for search by meaning
// (`sully embed --scheduled`).
//
//   - macOS: three launchd agents in ~/Library/LaunchAgents.
//   - Linux: systemd user units in ~/.config/systemd/user (a service for the watcher; a service plus a
//     timer for the brief, and the same for the nightly job).
//
// The jobs run as the person, and only while they are signed in. Nothing here needs admin rights.
//
// What the unit files do NOT hold: quiet hours and days off. `sully brief --scheduled` reads those from
// the settings each time it starts and leaves quietly when it should not write a brief. The same goes for
// intervals longer than a day: the job still starts once a day at the chosen time, and
// `sully brief --scheduled` skips the days when the interval has not passed since the last brief. That
// keeps the unit files simple and means a change to quiet hours needs no reinstall. The nightly job is
// the same: its unit holds only the time it starts (embed.at); `sully embed --scheduled` reads when to
// stop (embed.until) each night, and does nothing when it starts outside the night.
//
// The package takes plain values and knows nothing about the rest of sully. Every launchctl and systemctl
// call goes through one runner, so tests never start a real job. Scheduling is adapted from willy (MIT).
package schedule

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/config"
)

// The names the jobs are known by.
const (
	WatchLabel   = "io.github.agentic-incubator.sully.watch" // launchd label of the watcher
	BriefLabel   = "io.github.agentic-incubator.sully.brief" // launchd label of the brief
	WatchService = "sully-watch.service"                     // systemd unit of the watcher
	BriefService = "sully-brief.service"                     // systemd unit that writes one brief
	BriefTimer   = "sully-brief.timer"                       // systemd timer that starts BriefService
	EmbedLabel   = "io.github.agentic-incubator.sully.embed" // launchd label of the nightly job
	EmbedService = "sully-embed.service"                     // systemd unit that runs one night's work
	EmbedTimer   = "sully-embed.timer"                       // systemd timer that starts EmbedService
	// ArchiveLabel is the launchd label of the archive pass. It exists on macOS only: the pass is for
	// Gmail in Apple Mail.
	ArchiveLabel = "io.github.agentic-incubator.sully.archive"
)

// Plan describes the jobs to install.
type Plan struct {
	Sully string        // absolute path of the sully binary
	Watch bool          // install the background service `sully watch`
	Brief bool          // install the brief job `sully brief --scheduled`
	Every time.Duration // brief interval: 24h when zero; 1h, 4h, 30m, any
	At    string        // "06:00": anchors daily-or-longer intervals to a time of day ("06:00" when empty)
	// Embed installs the nightly job `sully embed --scheduled`, started each day at EmbedAt ("02:00"
	// when empty).
	Embed   bool
	EmbedAt string
	// Archive is the archive pass's settings. Its job, `sully archive --scheduled`, is installed only
	// when Archive.Scheduled() (every is nightly, weekly or monthly), and only on macOS.
	Archive config.Archive
	// Rhythms are the weekly and monthly briefs and the yearly review. Each one that is on adds a start
	// of the brief job on its own day and time (BriefAt fills in a rhythm with no time of its own).
	Rhythms config.Rhythms
	BriefAt string
	LogDir  string            // where stdout and stderr go; DefaultLogDir when empty
	Env     map[string]string // extra environment (for example SULLY_CONFIG), usually empty
}

// File is one unit file the plan writes.
type File struct {
	Path    string
	Content string
	Mode    os.FileMode
}

// JobStatus says how one job is doing, for `sully schedule show` and `sully doctor`.
type JobStatus struct {
	Job       string // "watch", "brief" or "embed"
	Unit      string // the launchd label, or the systemd unit that starts the job
	Path      string // the unit file
	Installed bool   // the unit file is on disk
	Loaded    bool   // launchd or systemd has the job and will start it
	Running   bool   // a process is running right now
	Exited    bool   // the job has finished at least once, so LastExit means something
	LastExit  int    // exit code of the last finished run; 0 is a clean finish
}

// Runner runs one command and returns what it printed (stdout and stderr together).
type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)

// run is the one door to launchctl and systemctl. Tests swap it for a recorder.
var run Runner = func(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).CombinedOutput()
}

// pause waits between tries when launchd is still letting go of an old job. Tests make it instant.
var pause = time.Sleep

// commandTimeout bounds one launchctl or systemctl call.
const commandTimeout = 30 * time.Second

// target is the computer the units are written for. Tests build one for each flavour, so the launchd and
// the systemd code are both tested on every OS.
type target struct {
	goos       string // "darwin" (launchd) or "linux" (systemd)
	home       string
	uid        int
	configHome string // $XDG_CONFIG_HOME, or ""
	stateHome  string // $XDG_STATE_HOME, or ""
}

// errUnsupported is returned on anything but macOS and Linux.
var errUnsupported = errors.New("sully can schedule its jobs on macOS (launchd) and Linux (systemd) only")

func current() (target, error) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return target{}, errUnsupported
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return target{}, fmt.Errorf("could not find your home folder: %w", err)
	}
	return target{
		goos:       runtime.GOOS,
		home:       home,
		uid:        os.Getuid(),
		configHome: os.Getenv("XDG_CONFIG_HOME"),
		stateHome:  os.Getenv("XDG_STATE_HOME"),
	}, nil
}

// DefaultLogDir is where the jobs write their output when Plan.LogDir is empty: ~/Library/Logs/sully on
// macOS, $XDG_STATE_HOME/sully or ~/.local/state/sully on Linux.
func DefaultLogDir() (string, error) {
	t, err := current()
	if err != nil {
		return "", err
	}
	return t.logDir(), nil
}

func (t target) logDir() string {
	if t.goos == "darwin" {
		return filepath.Join(t.home, "Library", "Logs", "sully")
	}
	if filepath.IsAbs(t.stateHome) {
		return filepath.Join(t.stateHome, "sully")
	}
	return filepath.Join(t.home, ".local", "state", "sully")
}

// unitDir is where the unit files live.
func (t target) unitDir() string {
	if t.goos == "darwin" {
		return filepath.Join(t.home, "Library", "LaunchAgents")
	}
	if filepath.IsAbs(t.configHome) {
		return filepath.Join(t.configHome, "systemd", "user")
	}
	return filepath.Join(t.home, ".config", "systemd", "user")
}

func (t target) watchPath() string {
	if t.goos == "darwin" {
		return filepath.Join(t.unitDir(), WatchLabel+".plist")
	}
	return filepath.Join(t.unitDir(), WatchService)
}

// briefPaths lists the brief's unit files: one plist on macOS, the service and its timer on Linux.
func (t target) briefPaths() []string {
	if t.goos == "darwin" {
		return []string{filepath.Join(t.unitDir(), BriefLabel+".plist")}
	}
	return []string{filepath.Join(t.unitDir(), BriefService), filepath.Join(t.unitDir(), BriefTimer)}
}

// embedPaths lists the nightly job's unit files, the same way.
func (t target) embedPaths() []string {
	if t.goos == "darwin" {
		return []string{filepath.Join(t.unitDir(), EmbedLabel+".plist")}
	}
	return []string{filepath.Join(t.unitDir(), EmbedService), filepath.Join(t.unitDir(), EmbedTimer)}
}

// allPaths lists every unit file sully may write, for install and remove to tidy up.
func (t target) allPaths() []string {
	paths := append(append([]string{t.watchPath()}, t.briefPaths()...), t.embedPaths()...)
	if t.goos == "darwin" {
		paths = append(paths, t.archivePath())
	}
	return paths
}

// archivePath is the archive pass's plist. There is no systemd unit for it.
func (t target) archivePath() string {
	return filepath.Join(t.unitDir(), ArchiveLabel+".plist")
}

// archives reports whether the plan installs the archive pass on this computer.
func (p Plan) archives(t target) bool {
	return t.goos == "darwin" && p.Archive.Scheduled()
}

// defaultPath is the PATH the jobs get when Plan.Env has none. launchd and systemd do not read the
// shell's start-up files, so without this a job would not find tools that sit beside sully (Homebrew) or
// in the person's own bin folder. A caller that wants the person's full PATH passes it in Plan.Env.
func (t target) defaultPath(sully string) string {
	dirs := []string{filepath.Dir(sully)}
	if t.goos == "darwin" {
		dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin", "/usr/sbin", "/sbin")
	} else {
		dirs = append(dirs, filepath.Join(t.home, ".local", "bin"), "/usr/local/bin", "/usr/bin", "/bin")
	}
	seen := map[string]bool{}
	var out []string
	for _, d := range dirs {
		if !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	return strings.Join(out, ":")
}

// job is a plan with every default filled in and every value checked.
type job struct {
	sully   string
	watch   bool
	brief   bool
	embed   bool
	embedAt clock
	archive *archiveWhen // nil: no archive pass
	cadence cadence
	rhythms []rhythmStart // extra starts of the brief job
	logDir  string
	env     []envVar // sorted by name, PATH included
}

type envVar struct{ name, value string }

// resolve fills in the defaults and refuses values that would make a broken unit file.
func (p Plan) resolve(t target) (job, error) {
	if !p.Watch && !p.Brief && !p.Embed && !p.archives(t) {
		return job{}, errors.New("nothing to schedule: choose the watcher, the brief, the nightly job or the archive pass")
	}
	if p.Sully == "" || !filepath.IsAbs(p.Sully) {
		return job{}, fmt.Errorf("the path to sully must be a full path starting with /, got %q", p.Sully)
	}
	if err := printable("the path to sully", p.Sully); err != nil {
		return job{}, err
	}
	j := job{sully: p.Sully, watch: p.Watch, brief: p.Brief, embed: p.Embed, logDir: p.LogDir}
	if j.logDir == "" {
		j.logDir = t.logDir()
	}
	if !filepath.IsAbs(j.logDir) {
		return job{}, fmt.Errorf("the log folder must be a full path starting with /, got %q", j.logDir)
	}
	if err := printable("the log folder", j.logDir); err != nil {
		return job{}, err
	}
	at, err := parseAt(p.At)
	if err != nil {
		return job{}, err
	}
	if j.cadence, err = cadenceFor(p.Every, at); err != nil {
		return job{}, err
	}
	if p.Brief {
		if j.rhythms, err = rhythmStarts(p.Rhythms, config.Brief{At: p.BriefAt}); err != nil {
			return job{}, err
		}
	}
	if j.embedAt, err = parseEmbedAt(p.EmbedAt); err != nil {
		return job{}, err
	}
	if p.archives(t) {
		if j.archive, err = archiveWhenOf(p.Archive); err != nil {
			return job{}, err
		}
	}
	if j.env, err = p.environment(t); err != nil {
		return job{}, err
	}
	return j, nil
}

// environment returns the job's environment sorted by name, so the unit files come out the same every time.
func (p Plan) environment(t target) ([]envVar, error) {
	env := map[string]string{"PATH": t.defaultPath(p.Sully)}
	for k, v := range p.Env {
		if !validEnvName(k) {
			return nil, fmt.Errorf("%q is not a valid environment variable name (use letters, digits and _)", k)
		}
		if err := printable("the value of "+k, v); err != nil {
			return nil, err
		}
		env[k] = v
	}
	names := make([]string, 0, len(env))
	for k := range env {
		names = append(names, k)
	}
	sort.Strings(names)
	out := make([]envVar, 0, len(names))
	for _, k := range names {
		out = append(out, envVar{k, env[k]})
	}
	return out, nil
}

func validEnvName(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		letter := r == '_' || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z')
		if !letter && (i == 0 || r < '0' || r > '9') {
			return false
		}
	}
	return true
}

// printable refuses line breaks and other control characters: a unit file is line-based, and one stray
// newline would turn the rest of a value into a new setting.
func printable(what, s string) error {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("%s contains a line break or control character, which a schedule file cannot hold", what)
		}
	}
	return nil
}

func (j job) watchArgs() []string { return []string{j.sully, "watch"} }
func (j job) briefArgs() []string { return []string{j.sully, "brief", "--scheduled"} }
func (j job) watchLog() string    { return filepath.Join(j.logDir, "watch.log") }
func (j job) briefLog() string    { return filepath.Join(j.logDir, "brief.log") }
func (j job) embedArgs() []string { return []string{j.sully, "embed", "--scheduled"} }
func (j job) embedLog() string    { return filepath.Join(j.logDir, "embed.log") }

func (j job) archiveArgs() []string { return []string{j.sully, "archive", "--scheduled"} }
func (j job) archiveLog() string    { return filepath.Join(j.logDir, "archive.log") }

// unitMode is the mode of a unit file. launchd and systemd expect them readable; they hold no secrets.
const unitMode os.FileMode = 0o644

// Files returns the unit files Install would write on this computer, without writing them.
func (p Plan) Files() ([]File, error) {
	t, err := current()
	if err != nil {
		return nil, err
	}
	return p.files(t)
}

func (p Plan) files(t target) ([]File, error) {
	j, err := p.resolve(t)
	if err != nil {
		return nil, err
	}
	var out []File
	if t.goos == "darwin" {
		if j.watch {
			out = append(out, File{t.watchPath(), j.watchPlist(), unitMode})
		}
		if j.brief {
			out = append(out, File{t.briefPaths()[0], j.briefPlist(), unitMode})
		}
		if j.embed {
			out = append(out, File{t.embedPaths()[0], j.embedPlist(), unitMode})
		}
		if j.archive != nil {
			out = append(out, File{t.archivePath(), j.archivePlist(), unitMode})
		}
		return out, nil
	}
	if j.watch {
		out = append(out, File{t.watchPath(), j.watchUnit(), unitMode})
	}
	if j.brief {
		paths := t.briefPaths()
		out = append(out, File{paths[0], j.briefUnit(), unitMode}, File{paths[1], j.timerUnit(), unitMode})
	}
	if j.embed {
		paths := t.embedPaths()
		out = append(out, File{paths[0], j.embedUnit(), unitMode}, File{paths[1], j.embedTimerUnit(), unitMode})
	}
	return out, nil
}
