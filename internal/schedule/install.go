package schedule

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// step is one command. A step that may fail is one that only tidies up (stopping a job that might not exist).
type step struct {
	argv    []string
	mayFail bool
}

// stopSteps unload every job. They fail harmlessly when a job was never installed. On Linux the
// nightly job's service is stopped as well as its timer: switching a timer off does not stop a run
// that is under way, and that run may last hours.
func (t target) stopSteps() []step {
	if t.goos == "darwin" {
		domain := "gui/" + strconv.Itoa(t.uid)
		return []step{
			{[]string{"launchctl", "bootout", domain + "/" + ArchiveLabel}, true},
			{[]string{"launchctl", "bootout", domain + "/" + EmbedLabel}, true},
			{[]string{"launchctl", "bootout", domain + "/" + BriefLabel}, true},
			{[]string{"launchctl", "bootout", domain + "/" + WatchLabel}, true},
		}
	}
	return []step{
		{[]string{"systemctl", "--user", "disable", "--now", EmbedTimer}, true},
		{[]string{"systemctl", "--user", "stop", EmbedService}, true},
		{[]string{"systemctl", "--user", "disable", "--now", BriefTimer}, true},
		{[]string{"systemctl", "--user", "disable", "--now", WatchService}, true},
	}
}

// startSteps load the jobs the plan asks for.
func (t target) startSteps(watch, brief, embed, archive bool) []step {
	var out []step
	if t.goos == "darwin" {
		domain := "gui/" + strconv.Itoa(t.uid)
		if watch {
			out = append(out, step{[]string{"launchctl", "bootstrap", domain, t.watchPath()}, false})
		}
		if brief {
			out = append(out, step{[]string{"launchctl", "bootstrap", domain, t.briefPaths()[0]}, false})
		}
		if embed {
			out = append(out, step{[]string{"launchctl", "bootstrap", domain, t.embedPaths()[0]}, false})
		}
		if archive {
			out = append(out, step{[]string{"launchctl", "bootstrap", domain, t.archivePath()}, false})
		}
		return out
	}
	out = append(out, step{[]string{"systemctl", "--user", "daemon-reload"}, false})
	if watch {
		out = append(out, step{[]string{"systemctl", "--user", "enable", "--now", WatchService}, false})
	}
	if brief {
		out = append(out, step{[]string{"systemctl", "--user", "enable", "--now", BriefTimer}, false})
	}
	if embed {
		out = append(out, step{[]string{"systemctl", "--user", "enable", "--now", EmbedTimer}, false})
	}
	return out
}

func argvs(steps []step) [][]string {
	out := make([][]string, 0, len(steps))
	for _, s := range steps {
		out = append(out, s.argv)
	}
	return out
}

// Commands returns the launchctl or systemctl commands Install runs, in order: first it stops any job
// already there (so a changed schedule takes effect, and a job the plan no longer wants goes away), then
// it loads the jobs the plan asks for.
func (p Plan) Commands() [][]string {
	t, err := current()
	if err != nil {
		return nil
	}
	return p.commands(t)
}

func (p Plan) commands(t target) [][]string {
	return argvs(append(t.stopSteps(), t.startSteps(p.Watch, p.Brief, p.Embed, p.archives(t))...))
}

// UninstallCommands returns the commands Uninstall runs.
func UninstallCommands() [][]string {
	t, err := current()
	if err != nil {
		return nil
	}
	return argvs(t.uninstallSteps())
}

func (t target) uninstallSteps() []step {
	return append(t.stopSteps(), t.forgetSteps()...)
}

// forgetSteps run after the unit files are deleted. systemd keeps a unit in memory until it is told to
// read the folder again; launchd forgets a job at bootout.
func (t target) forgetSteps() []step {
	if t.goos == "linux" {
		return []step{{[]string{"systemctl", "--user", "daemon-reload"}, true}}
	}
	return nil
}

// Install writes the unit files and loads the jobs. It is safe to run again: the jobs are replaced, and
// a job the plan leaves out (Watch, Brief or Embed false) is removed.
func (p Plan) Install() error {
	t, err := current()
	if err != nil {
		return err
	}
	return p.install(context.Background(), t)
}

func (p Plan) install(ctx context.Context, t target) error {
	files, err := p.files(t)
	if err != nil {
		return err
	}
	j, err := p.resolve(t)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(j.logDir, 0o700); err != nil {
		return fmt.Errorf("could not create the log folder %s: %w", j.logDir, err)
	}
	if err := t.runSteps(ctx, t.stopSteps()); err != nil {
		return err
	}
	keep := map[string]bool{}
	for _, f := range files {
		keep[f.Path] = true
	}
	for _, path := range t.allPaths() {
		if !keep[path] {
			if err := removeIfThere(path); err != nil {
				return err
			}
		}
	}
	for _, f := range files {
		if err := os.MkdirAll(filepath.Dir(f.Path), 0o755); err != nil { //nolint:gosec // G301: ~/Library/LaunchAgents and the systemd user folder are normally 0755
			return fmt.Errorf("could not create %s: %w", filepath.Dir(f.Path), err)
		}
		if err := os.WriteFile(f.Path, []byte(f.Content), f.Mode); err != nil { //nolint:gosec // G306: launchd and systemd expect readable unit files; they hold no secrets
			return fmt.Errorf("could not write %s: %w", f.Path, err)
		}
	}
	return t.runSteps(ctx, t.startSteps(p.Watch, p.Brief, p.Embed, p.archives(t)))
}

// Uninstall stops every job and deletes their unit files. It is fine to call when nothing is installed.
func Uninstall() error {
	t, err := current()
	if err != nil {
		return err
	}
	return t.uninstall(context.Background())
}

func (t target) uninstall(ctx context.Context) error {
	for _, s := range t.stopSteps() {
		_, _ = runOne(ctx, s.argv) // nothing to stop is fine, and so is a computer without the tool
	}
	for _, path := range t.allPaths() {
		if err := removeIfThere(path); err != nil {
			return err
		}
	}
	for _, s := range t.forgetSteps() { // only after the files are gone, or systemd would keep them
		_, _ = runOne(ctx, s.argv)
	}
	return nil
}

func removeIfThere(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("could not remove %s: %w", path, err)
	}
	return nil
}

func runOne(ctx context.Context, argv []string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	return run(ctx, argv[0], argv[1:]...)
}

// bootstrapTries is how often a `launchctl bootstrap` is tried. launchd lets go of an old job a moment
// after `bootout` returns, and a bootstrap in that moment fails with "Input/output error".
const bootstrapTries = 3

func (t target) runSteps(ctx context.Context, steps []step) error {
	for _, s := range steps {
		tries := 1
		if len(s.argv) > 1 && s.argv[1] == "bootstrap" {
			tries = bootstrapTries
		}
		var out []byte
		var err error
		for i := 0; i < tries; i++ {
			if i > 0 {
				pause(time.Second)
			}
			if out, err = runOne(ctx, s.argv); err == nil {
				break
			}
		}
		if err == nil {
			continue
		}
		if errors.Is(err, exec.ErrNotFound) {
			return t.missingTool(s.argv[0])
		}
		if s.mayFail {
			continue
		}
		return t.stepError(s.argv, out, err)
	}
	return nil
}

func (t target) missingTool(name string) error {
	if t.goos == "darwin" {
		return fmt.Errorf("%s was not found, so the jobs cannot be scheduled. It is part of macOS; check that /bin is on your PATH", name)
	}
	return fmt.Errorf("%s was not found, so the jobs cannot be scheduled. sully needs systemd for this; on a computer without it, start `sully watch` and `sully brief` from your own scheduler", name)
}

func (t target) stepError(argv []string, out []byte, err error) error {
	hint := "Check that you are signed in to this Mac at its own screen (not only over a remote shell), then run `sully schedule install` again."
	if t.goos == "linux" {
		hint = "Check that `systemctl --user status` works in this session, then run `sully schedule install` again."
	}
	detail := strings.TrimSpace(string(out))
	if detail == "" {
		detail = err.Error()
	}
	return fmt.Errorf("could not load the job (%s): %s. %s", strings.Join(argv, " "), detail, hint)
}
