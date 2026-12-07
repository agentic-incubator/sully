package schedule

import (
	"context"
	"os"
	"strconv"
	"strings"
)

// Status reports on every job: is the unit file there, does launchd or systemd have it, is it running,
// and how did the last run end. A job that is not installed is reported, not an error.
func Status(ctx context.Context) ([]JobStatus, error) {
	t, err := current()
	if err != nil {
		return nil, err
	}
	return t.status(ctx)
}

func (t target) status(ctx context.Context) ([]JobStatus, error) {
	watch := JobStatus{Job: "watch", Unit: WatchLabel, Path: t.watchPath()}
	brief := JobStatus{Job: "brief", Unit: BriefLabel, Path: t.briefPaths()[0]}
	embed := JobStatus{Job: "embed", Unit: EmbedLabel, Path: t.embedPaths()[0]}
	if t.goos == "linux" {
		watch.Unit = WatchService
		brief.Unit = BriefTimer
		brief.Path = t.briefPaths()[1]
		embed.Unit = EmbedTimer
		embed.Path = t.embedPaths()[1]
	}
	watch.Installed = exists(watch.Path)
	brief.Installed = exists(brief.Path)
	embed.Installed = exists(embed.Path)
	if t.goos == "darwin" {
		t.launchdState(ctx, &watch)
		t.launchdState(ctx, &brief)
		t.launchdState(ctx, &embed)
	} else {
		systemdState(ctx, &watch, WatchService, WatchService)
		systemdState(ctx, &brief, BriefTimer, BriefService)
		systemdState(ctx, &embed, EmbedTimer, EmbedService)
	}
	jobs := []JobStatus{watch, brief, embed}
	if t.goos == "darwin" {
		archive := JobStatus{Job: "archive", Unit: ArchiveLabel, Path: t.archivePath()}
		archive.Installed = exists(archive.Path)
		t.launchdState(ctx, &archive)
		jobs = append(jobs, archive)
	}
	return jobs, ctx.Err()
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// launchdState reads `launchctl print gui/<uid>/<label>`. The command fails when the job is not loaded.
// Its output is meant for people, so only three well-worn lines are read: "state = running",
// "pid = 123" and "last exit code = 0" (or "(never exited)"). Some macOS versions add a name after the
// number ("78: EX_CONFIG"), so only the leading digits are read.
//
// UNVERIFIED: checked against `launchctl print` for a running system agent on macOS 27 only. Apple
// does not promise this layout; if a line is missing the matching field simply stays false.
func (t target) launchdState(ctx context.Context, s *JobStatus) {
	out, err := runOne(ctx, []string{"launchctl", "print", "gui/" + strconv.Itoa(t.uid) + "/" + s.Unit})
	if err != nil {
		return
	}
	s.Loaded = true
	for _, line := range strings.Split(string(out), "\n") {
		if !strings.HasPrefix(line, "\t") || strings.HasPrefix(line, "\t\t") {
			continue // only the job's own top-level lines, not the nested sections
		}
		k, v, ok := strings.Cut(strings.TrimSpace(line), " = ")
		if !ok {
			continue
		}
		switch k {
		case "state":
			s.Running = s.Running || v == "running"
		case "pid":
			s.Running = true
		case "last exit code":
			if n, ok := leadingInt(v); ok {
				s.Exited, s.LastExit = true, n
			}
		}
	}
}

// leadingInt reads the number a value starts with: "0", "78: EX_CONFIG", "-9".
func leadingInt(v string) (int, bool) {
	end := 0
	for end < len(v) && (v[end] >= '0' && v[end] <= '9' || end == 0 && v[end] == '-') {
		end++
	}
	n, err := strconv.Atoi(v[:end])
	return n, err == nil
}

// systemdState reads `systemctl --user show`, whose KEY=VALUE output is stable. trigger is the unit that
// must be switched on (the service itself for the watcher, the timer for the brief); service is the unit
// that runs the program. Loaded means what it means on macOS: the job is switched on and will be started
// at sign-in, whether or not a process is running this minute.
//
// UNVERIFIED: the property names are from the systemctl manual; not run on a Linux computer.
func systemdState(ctx context.Context, s *JobStatus, trigger, service string) {
	tp := systemdShow(ctx, trigger, "LoadState", "UnitFileState", "ActiveState")
	s.Loaded = tp["LoadState"] == "loaded" && (tp["UnitFileState"] == "enabled" || tp["ActiveState"] == "active")
	sp := systemdShow(ctx, service, "ActiveState", "ExecMainStatus", "ExecMainExitTimestampMonotonic")
	s.Running = sp["ActiveState"] == "active" || sp["ActiveState"] == "activating"
	if service != trigger {
		s.Running = sp["ActiveState"] == "activating" // a oneshot is "activating" while it works
	}
	if ended := sp["ExecMainExitTimestampMonotonic"]; ended != "" && ended != "0" {
		if n, err := strconv.Atoi(sp["ExecMainStatus"]); err == nil {
			s.Exited, s.LastExit = true, n
		}
	}
}

func systemdShow(ctx context.Context, unit string, props ...string) map[string]string {
	out, err := runOne(ctx, []string{"systemctl", "--user", "show", unit, "--property=" + strings.Join(props, ",")})
	if err != nil {
		return nil
	}
	m := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			m[k] = v
		}
	}
	return m
}
