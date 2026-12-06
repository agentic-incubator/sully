package thunderbird

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"time"

	addon "github.com/agentic-incubator/sully/bridges/thunderbird"
	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/thunderbird/wire"
)

// Names of the checks, as `sully doctor` prints them.
const (
	CheckInstalled = "Thunderbird"
	CheckHelper    = "Thunderbird helper file"
	CheckAddon     = "Thunderbird add-on"
	CheckVersion   = "Thunderbird add-on version"
)

const doctorPingTimeout = 5 * time.Second

func lookPath(name string) (string, error) { return exec.LookPath(name) }

// Doctor checks, in order: that Thunderbird is installed in a form sully supports, that the file
// which tells Thunderbird where sully is exists and is right, that the add-on answers, and that
// the add-on is the version this sully ships. It never starts Thunderbird and never looks inside
// a Thunderbird profile.
func (b *Bridge) Doctor(ctx context.Context) []bridge.Check {
	checks := []bridge.Check{b.checkInstalled(), b.checkHelper()}
	return append(checks, b.checkAddon(ctx)...)
}

func (b *Bridge) exists(path string) bool {
	if b.places.stat == nil {
		return false
	}
	_, err := b.places.stat(path)
	return err == nil
}

// checkInstalled looks for Thunderbird in the usual places. It only looks at where programs are
// installed, never at mail.
//
// UNVERIFIED: the Flatpak and Snap folders named here are the standard ones for those systems;
// they were not checked on a computer that has Thunderbird installed that way.
func (b *Bridge) checkInstalled() bridge.Check {
	c := bridge.Check{Name: CheckInstalled}
	home := b.places.home
	var found, sandboxed string
	switch b.places.goos {
	case "darwin":
		for _, app := range []string{"/Applications/Thunderbird.app", filepath.Join(home, "Applications", "Thunderbird.app")} {
			if b.exists(app) {
				found = app
				break
			}
		}
	case "linux":
		if path, err := b.lookPath("thunderbird"); err == nil {
			if filepath.Dir(path) == "/snap/bin" || filepath.Dir(path) == "/var/lib/snapd/snap/bin" {
				sandboxed = "Snap"
			} else {
				found = path
			}
		}
		if found == "" && sandboxed == "" {
			switch {
			case b.exists("/snap/bin/thunderbird"), b.exists("/var/lib/snapd/snap/bin/thunderbird"):
				sandboxed = "Snap"
			case b.exists("/var/lib/flatpak/app/org.mozilla.Thunderbird"),
				b.exists(filepath.Join(home, ".local", "share", "flatpak", "app", "org.mozilla.Thunderbird")):
				sandboxed = "Flatpak"
			}
		}
	default:
		c.Detail = "sully works with Thunderbird on macOS and Linux only"
		return c
	}
	switch {
	case found != "":
		c.OK = true
		c.Detail = "found at " + found
	case sandboxed != "":
		c.Detail = "Thunderbird is installed from " + sandboxed + ". That kind of install keeps add-ons from reaching other programs, so sully cannot talk to it yet"
		c.Fix = "Install Thunderbird from your Linux system's own packages or from thunderbird.net instead, then run `sully bridge install`."
	default:
		c.Detail = "Thunderbird was not found in the usual places"
		c.Fix = "Install Thunderbird (version " + addon.MinThunderbird() + " or newer) from thunderbird.net and sign in to your mail account there. If it is installed somewhere unusual, the next checks still tell you whether it works."
	}
	return c
}

// checkHelper looks at the file that tells Thunderbird where the sully program is.
func (b *Bridge) checkHelper() bridge.Check {
	c := bridge.Check{Name: CheckHelper, Fix: "Run `sully bridge install`."}
	path, err := NativeManifestPath(b.places.goos, b.places.home)
	if err != nil {
		c.Detail = err.Error()
		c.Fix = ""
		return c
	}
	m, err := readHostManifest(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		c.Detail = "not installed yet (" + path + " is missing)"
	case err != nil:
		c.Detail = "the file cannot be read: " + err.Error()
	case m.Name != addon.HostName || m.Type != "stdio":
		c.Detail = path + " does not describe sully"
	case !slices.Contains(m.AllowedExtensions, addon.ID()):
		c.Detail = path + " does not allow the sully add-on (" + addon.ID() + ") to start sully"
	case !isProgram(m.Path):
		c.Detail = fmt.Sprintf("%s points at %q, where there is no sully program any more (was sully moved or updated?)", path, m.Path)
	default:
		c.OK = true
		c.Detail = "points at " + m.Path
		c.Fix = ""
	}
	return c
}

func isProgram(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && !fi.IsDir() && fi.Mode().Perm()&0o111 != 0
}

// checkAddon asks the add-on for a sign of life, which only works while Thunderbird is open and
// the add-on is installed and turned on.
func (b *Bridge) checkAddon(ctx context.Context) []bridge.Check {
	alive := bridge.Check{Name: CheckAddon}
	var ping wire.PingResult
	err := b.callWithin(ctx, doctorPingTimeout, wire.OpPing, nil, &ping)
	switch {
	case err == nil:
	case errors.Is(err, bridge.ErrPermission):
		alive.Detail = "sully is not connected to Thunderbird yet"
		alive.Fix = "Run `sully bridge install` and follow its steps."
		return []bridge.Check{alive}
	case errors.Is(err, bridge.ErrClientNotRunning):
		alive.Detail = "no answer: Thunderbird is closed, or the sully add-on is not installed or not turned on"
		alive.Fix = "Open Thunderbird. In its menu choose \"Add-ons and Themes\" and check that \"sully companion\" is listed and turned on. If it is missing, run `sully bridge install`."
		return []bridge.Check{alive}
	default:
		alive.Detail = "the add-on did not answer properly: " + err.Error()
		alive.Fix = "Restart Thunderbird and run `sully doctor` again."
		return []bridge.Check{alive}
	}
	alive.OK = true
	alive.Detail = "connected"
	if ping.App != "" || ping.AppVersion != "" {
		alive.Detail = fmt.Sprintf("connected to %s %s", ping.App, ping.AppVersion)
	}

	version := bridge.Check{Name: CheckVersion}
	switch {
	case ping.Protocol != wire.Protocol || ping.Addon != addon.Version():
		version.Detail = fmt.Sprintf("Thunderbird has add-on version %s; this sully ships version %s", orUnknown(ping.Addon), addon.Version())
		version.Fix = "Run `sully bridge install` and add the new add-on file in Thunderbird. It replaces the old one."
	default:
		version.OK = true
		version.Detail = "version " + ping.Addon + ", the one this sully ships"
	}
	return []bridge.Check{alive, version}
}

func orUnknown(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}
