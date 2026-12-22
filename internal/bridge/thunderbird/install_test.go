package thunderbird

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	addon "github.com/agentic-incubator/sully/bridges/thunderbird"
	"github.com/agentic-incubator/sully/internal/bridge"
)

func TestNativeManifestPath(t *testing.T) {
	cases := []struct {
		goos, home, want string
		all              []string
	}{
		{"darwin", "/Users/dana", "/Users/dana/Library/Mozilla/NativeMessagingHosts/sully.json", []string{
			"/Users/dana/Library/Mozilla/NativeMessagingHosts/sully.json",
			"/Users/dana/Library/Application Support/Mozilla/NativeMessagingHosts/sully.json",
		}},
		{"linux", "/home/dana", "/home/dana/.mozilla/native-messaging-hosts/sully.json", []string{
			"/home/dana/.mozilla/native-messaging-hosts/sully.json",
		}},
	}
	for _, tc := range cases {
		got, err := NativeManifestPath(tc.goos, tc.home)
		if err != nil || got != tc.want {
			t.Errorf("NativeManifestPath(%s, %s) = %q, %v; want %q", tc.goos, tc.home, got, err, tc.want)
		}
		all, err := nativeManifestPaths(tc.goos, tc.home)
		if err != nil || !reflect.DeepEqual(all, tc.all) {
			t.Errorf("nativeManifestPaths(%s, %s) = %v, %v; want %v", tc.goos, tc.home, all, err, tc.all)
		}
	}
	for _, goos := range []string{"windows", "freebsd", ""} {
		if _, err := NativeManifestPath(goos, "/home/dana"); !errors.Is(err, bridge.ErrUnsupported) {
			t.Errorf("NativeManifestPath(%q) = %v, want ErrUnsupported", goos, err)
		}
	}
	for _, home := range []string{"", "relative/home"} {
		if _, err := NativeManifestPath("linux", home); err == nil {
			t.Errorf("a home folder of %q was accepted", home)
		}
	}
}

func TestNativeManifest(t *testing.T) {
	raw, err := NativeManifest("/opt/homebrew/bin/../bin/sully")
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("not valid JSON: %v\n%s", err, raw)
	}
	want := map[string]any{
		"name":               "sully",
		"description":        m["description"],
		"path":               "/opt/homebrew/bin/sully",
		"type":               "stdio",
		"allowed_extensions": []any{addon.ID()},
	}
	if !reflect.DeepEqual(m, want) {
		t.Errorf("manifest = %v\nwant %v", m, want)
	}
	if desc, _ := m["description"].(string); desc == "" {
		t.Error("the manifest has no description")
	}
	if !bytes.HasSuffix(raw, []byte("}\n")) {
		t.Error("the manifest does not end with a newline")
	}
	if _, err := NativeManifest("sully"); err == nil {
		t.Error("a path that is not a full path was accepted; Thunderbird needs a full path")
	}
}

func fakeSully(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sully")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil { // #nosec G306 -- a stand-in program
		t.Fatal(err)
	}
	return path
}

func TestInstallAndUninstallHost(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			home := t.TempDir()
			sully := fakeSully(t)
			path, err := installHost(goos, home, sully)
			if err != nil {
				t.Fatal(err)
			}
			if want, _ := NativeManifestPath(goos, home); path != want {
				t.Errorf("installed at %q, want %q", path, want)
			}
			all, _ := nativeManifestPaths(goos, home)
			for _, p := range all {
				m, err := readHostManifest(p)
				if err != nil {
					t.Fatalf("%s: %v", p, err)
				}
				if m.Name != "sully" || m.Path != sully || m.Type != "stdio" || !reflect.DeepEqual(m.AllowedExtensions, []string{addon.ID()}) {
					t.Errorf("%s holds %+v", p, m)
				}
				fi, err := os.Stat(p)
				if err != nil {
					t.Fatal(err)
				}
				if fi.Mode().Perm() != 0o644 {
					t.Errorf("%s has mode %v, want 0644", p, fi.Mode().Perm())
				}
			}

			// Installing again, for a sully that moved, replaces the file.
			moved := fakeSully(t)
			if _, err := installHost(goos, home, moved); err != nil {
				t.Fatal(err)
			}
			if m, _ := readHostManifest(path); m.Path != moved {
				t.Errorf("after installing again the manifest names %q, want %q", m.Path, moved)
			}
			leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".sully-*"))
			if len(leftovers) > 0 {
				t.Errorf("temporary files were left behind: %v", leftovers)
			}

			if err := uninstallHost(goos, home); err != nil {
				t.Fatal(err)
			}
			for _, p := range all {
				if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("%s is still there after uninstalling", p)
				}
			}
			if err := uninstallHost(goos, home); err != nil {
				t.Errorf("uninstalling twice: %v", err)
			}
		})
	}
}

func TestInstallHostNeedsARealProgram(t *testing.T) {
	home := t.TempDir()
	for _, sully := range []string{filepath.Join(home, "no-such-sully"), home, "sully"} {
		if _, err := installHost("linux", home, sully); err == nil {
			t.Errorf("installHost accepted %q", sully)
		}
	}
	if entries, _ := os.ReadDir(home); len(entries) > 0 {
		t.Errorf("something was written although nothing could be installed: %v", entries)
	}
	if _, err := installHost("windows", home, fakeSully(t)); !errors.Is(err, bridge.ErrUnsupported) {
		t.Errorf("err = %v, want ErrUnsupported", err)
	}
}

func TestUninstallHostLeavesOtherProgramsAlone(t *testing.T) {
	home := t.TempDir()
	path, _ := NativeManifestPath("linux", home)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { // #nosec G301 -- test folder
		t.Fatal(err)
	}
	other := `{"name":"someone_else","path":"/usr/bin/other","type":"stdio","allowed_extensions":["other@example.org"]}`
	if err := os.WriteFile(path, []byte(other), 0o644); err != nil { // #nosec G306 -- test file
		t.Fatal(err)
	}
	if err := uninstallHost("linux", home); err == nil {
		t.Error("a manifest that names another program was removed without a word")
	}
	if got, _ := os.ReadFile(path); string(got) != other { // #nosec G304 -- test file
		t.Error("a manifest that names another program was changed")
	}
}

func TestWriteXPIAndVersion(t *testing.T) {
	var first, second bytes.Buffer
	if err := WriteXPI(&first); err != nil {
		t.Fatal(err)
	}
	if err := WriteXPI(&second); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first.Bytes(), second.Bytes()) {
		t.Error("two builds of the .xpi differ")
	}
	zr, err := zip.NewReader(bytes.NewReader(first.Bytes()), int64(first.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Version string `json:"version"`
	}
	found := false
	for _, f := range zr.File {
		if f.Name != "manifest.json" {
			continue
		}
		found = true
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		err = json.NewDecoder(rc).Decode(&manifest)
		_ = rc.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	if !found {
		t.Fatal("the .xpi has no manifest.json at its top level")
	}
	if manifest.Version == "" || manifest.Version != AddonVersion() {
		t.Errorf("the .xpi says version %q, AddonVersion() says %q", manifest.Version, AddonVersion())
	}
	if XPIName() != "sully-thunderbird-"+AddonVersion()+".xpi" {
		t.Errorf("XPIName() = %q", XPIName())
	}
	if AddonID() == "" || MinThunderbird() == "" {
		t.Error("the add-on's id or oldest Thunderbird is missing")
	}
}

func TestInstallSteps(t *testing.T) {
	steps := InstallSteps("/Users/dana/Downloads/sully-thunderbird-0.3.0.xpi")
	for _, want := range []string{
		"/Users/dana/Downloads/sully-thunderbird-0.3.0.xpi",
		"Add-ons and Themes",
		"Install Add-on From File",
		"sully doctor",
		MinThunderbird(),
		"cannot send, delete, move or change mail",
		"Flatpak or Snap",
	} {
		if !strings.Contains(steps, want) {
			t.Errorf("the steps do not mention %q:\n%s", want, steps)
		}
	}
	for _, jargon := range []string{"native messaging", "manifest", "WebExtension", "stdio", "socket"} {
		if strings.Contains(strings.ToLower(steps), strings.ToLower(jargon)) {
			t.Errorf("the steps use the word %q, which the person does not need:\n%s", jargon, steps)
		}
	}
}
