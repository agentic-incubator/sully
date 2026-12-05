package thunderbird

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	addon "github.com/agentic-incubator/sully/bridges/thunderbird"
	"github.com/agentic-incubator/sully/internal/bridge"
)

// Thunderbird finds the host through a small JSON file, the "native manifest", in a fixed folder
// in the person's home. It names the sully program and the one add-on allowed to start it.
// Nothing here needs administrator rights, and nothing is written into Thunderbird's own folders.

// hostManifest is the native manifest, as Thunderbird reads it.
type hostManifest struct {
	Name              string   `json:"name"`
	Description       string   `json:"description"`
	Path              string   `json:"path"`
	Type              string   `json:"type"`
	AllowedExtensions []string `json:"allowed_extensions"`
}

// NativeManifest returns the contents of the host's manifest for the sully program at sullyPath,
// which must be a full path.
func NativeManifest(sullyPath string) ([]byte, error) {
	if !filepath.IsAbs(sullyPath) {
		return nil, fmt.Errorf("the path to sully must be a full path starting with /, not %q", sullyPath)
	}
	raw, err := json.MarshalIndent(hostManifest{
		Name:              addon.HostName,
		Description:       "sully: lets the sully companion add-on in Thunderbird talk to sully on this computer",
		Path:              filepath.Clean(sullyPath),
		Type:              "stdio",
		AllowedExtensions: []string{addon.ID()},
	}, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}

// NativeManifestPath returns where Thunderbird looks for the host's manifest for one person:
// ~/Library/Mozilla/NativeMessagingHosts/sully.json on macOS and
// ~/.mozilla/native-messaging-hosts/sully.json on Linux. goos is runtime.GOOS.
//
// UNVERIFIED: the macOS folder was read from Thunderbird's source, not tried.
func NativeManifestPath(goos, home string) (string, error) {
	paths, err := nativeManifestPaths(goos, home)
	if err != nil {
		return "", err
	}
	return paths[0], nil
}

// nativeManifestPaths lists every place the manifest is written. The first is the one
// Thunderbird's source names. On macOS the second is where Firefox-family programs look
// (~/Library/Application Support/Mozilla): cheap insurance in case a Thunderbird build looks
// there instead. The manifest only allows sully's own add-on, so the extra copy is harmless.
func nativeManifestPaths(goos, home string) ([]string, error) {
	if home == "" || !filepath.IsAbs(home) {
		return nil, fmt.Errorf("the home folder %q is not a full path", home)
	}
	file := addon.HostName + ".json"
	switch goos {
	case "darwin":
		return []string{
			filepath.Join(home, "Library", "Mozilla", "NativeMessagingHosts", file),
			filepath.Join(home, "Library", "Application Support", "Mozilla", "NativeMessagingHosts", file),
		}, nil
	case "linux":
		return []string{filepath.Join(home, ".mozilla", "native-messaging-hosts", file)}, nil
	}
	return nil, fmt.Errorf("sully works with Thunderbird on macOS and Linux only: %w", bridge.ErrUnsupported)
}

// InstallHost writes the host's manifest into the person's home so that Thunderbird can start
// sullyPath when the add-on connects. It returns the path of the manifest. Running it again
// replaces the file.
func InstallHost(sullyPath string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find your home folder: %w", err)
	}
	return installHost(runtime.GOOS, home, sullyPath)
}

func installHost(goos, home, sullyPath string) (string, error) {
	paths, err := nativeManifestPaths(goos, home)
	if err != nil {
		return "", err
	}
	if fi, err := os.Stat(sullyPath); err != nil || fi.IsDir() {
		return "", fmt.Errorf("the sully program was not found at %q; give the full path of the installed sully", sullyPath)
	}
	content, err := NativeManifest(sullyPath)
	if err != nil {
		return "", err
	}
	for _, path := range paths {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { // #nosec G301 -- a folder Thunderbird and Firefox share; nothing private is in it
			return "", fmt.Errorf("create the folder for Thunderbird's helper file: %w", err)
		}
		if err := writeFileAtomic(path, content); err != nil {
			return "", fmt.Errorf("write Thunderbird's helper file %s: %w", path, err)
		}
	}
	return paths[0], nil
}

func writeFileAtomic(path string, content []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".sully-*.tmp")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil { // #nosec G302 -- Thunderbird must be able to read it; it holds no secret
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// UninstallHost removes the host's manifest. It is not an error if it was not there. It removes
// only files that are sully's own: a manifest that names another program is left alone.
func UninstallHost() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("find your home folder: %w", err)
	}
	return uninstallHost(runtime.GOOS, home)
}

func uninstallHost(goos, home string) error {
	paths, err := nativeManifestPaths(goos, home)
	if err != nil {
		return err
	}
	for _, path := range paths {
		m, err := readHostManifest(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err == nil && m.Name != addon.HostName {
			return fmt.Errorf("%s does not belong to sully, so it was left alone", path)
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove Thunderbird's helper file %s: %w", path, err)
		}
	}
	return nil
}

func readHostManifest(path string) (hostManifest, error) {
	var m hostManifest
	raw, err := os.ReadFile(path) // #nosec G304 -- one of the fixed manifest paths
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return m, fmt.Errorf("%s is not valid JSON: %w", path, err)
	}
	return m, nil
}

// WriteXPI writes the companion add-on as an .xpi file, the form Thunderbird installs. The bytes
// are the same every time for the same version of sully.
func WriteXPI(w io.Writer) error { return addon.WriteXPI(w) }

// AddonVersion is the version of the add-on that ships inside this sully.
func AddonVersion() string { return addon.Version() }

// AddonID is the add-on's id in Thunderbird.
func AddonID() string { return addon.ID() }

// MinThunderbird is the oldest Thunderbird the add-on installs on.
func MinThunderbird() string { return addon.MinThunderbird() }

// XPIName is the file name sully gives the add-on, such as "sully-thunderbird-0.3.0.xpi".
func XPIName() string { return "sully-thunderbird-" + addon.Version() + ".xpi" }

// InstallSteps returns what the person has to do by hand in Thunderbird, in plain words. xpiPath
// is where the add-on file was saved.
//
// UNVERIFIED: these steps follow Thunderbird's own guide for installing an add-on from a file;
// the menu names were not checked against a running Thunderbird.
func InstallSteps(xpiPath string) string {
	steps := []string{
		"Open Thunderbird.",
		"Open the menu (the three lines at the top right) and choose \"Add-ons and Themes\".",
		"Click the gear at the top of that page and choose \"Install Add-on From File...\".",
		"Pick this file: " + xpiPath,
		"Thunderbird lists what the add-on may do: see your accounts and folders, read your mail, move mail, and talk to the sully program on this computer. Click \"Add\".",
		"Leave Thunderbird open. Then run `sully doctor` to check that sully and Thunderbird can talk.",
	}
	var b strings.Builder
	b.WriteString("To finish, add the sully add-on to Thunderbird (version " + addon.MinThunderbird() + " or newer):\n\n")
	for i, s := range steps {
		fmt.Fprintf(&b, "  %d. %s\n", i+1, s)
	}
	b.WriteString("\nThe add-on cannot send, delete or change mail. It can only create month folders and move mail into them.\n")
	b.WriteString("Thunderbird installed from Flatpak or Snap is not supported yet: there the add-on cannot reach sully.\n")
	return b.String()
}
