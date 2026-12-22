// Package addon holds the sully companion add-on for Thunderbird, embedded in the binary so that
// `sully bridge install` can hand the person a file to install.
//
// The add-on is three small scripts and a manifest:
//
//   - manifest.json asks Thunderbird for three permissions, all for reading, and no others
//     (TestAddonPermissions);
//   - background.js starts the add-on;
//   - core.js answers sully's six requests, and every one only reads (TestAddonOnlyReads);
//   - rules.js holds the folder rules: which folder names look like a year and a month, and which
//     folder a message in several is reported in.
//
// TestAddonNeverSends reads the scripts on every build and fails if they could send, delete, tag or
// mark mail, rename or delete folders, reach the network, or use a Thunderbird function that is not
// on a short list. The add-on's own behaviour is tested with Node (the test folder), against a
// stand-in for Thunderbird.
//
// UNVERIFIED: the add-on has not run inside a real Thunderbird yet.
package addon

import (
	"archive/zip"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"time"
)

// Only these files ship. Tests, package.json and a stray .xpi in this folder never do.
//
//go:embed manifest.json background.js core.js rules.js
var files embed.FS

// shipped lists the embedded files in the order they are written to the .xpi (sorted).
var shipped = []string{"background.js", "core.js", "manifest.json", "rules.js"}

// HostName is the name of the native-messaging host the add-on connects to. It is also the file
// name of the host's manifest ("sully.json") and must match HOST in rules.js.
const HostName = "sully"

// Permissions are the only permissions the add-on may ask for.
var Permissions = []string{"accountsRead", "messagesRead", "nativeMessaging"}

// Manifest is the part of manifest.json that sully reads.
type Manifest struct {
	ManifestVersion int      `json:"manifest_version"`
	Name            string   `json:"name"`
	Version         string   `json:"version"`
	Permissions     []string `json:"permissions"`
	Settings        struct {
		Gecko struct {
			ID         string `json:"id"`
			MinVersion string `json:"strict_min_version"`
		} `json:"gecko"`
	} `json:"browser_specific_settings"`
}

// Files lists the files of the add-on, sorted.
func Files() []string {
	return append([]string(nil), shipped...)
}

// Read returns one file of the add-on.
func Read(name string) ([]byte, error) {
	for _, known := range shipped {
		if known == name {
			return files.ReadFile(name)
		}
	}
	return nil, fmt.Errorf("the add-on has no file named %q", name)
}

// ReadManifest parses the embedded manifest.json.
func ReadManifest() (Manifest, error) {
	var m Manifest
	raw, err := files.ReadFile("manifest.json")
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return m, fmt.Errorf("the add-on's manifest.json is not valid: %w", err)
	}
	return m, nil
}

// mustManifest is ReadManifest for an embedded file that the tests already prove is valid.
func mustManifest() Manifest {
	m, err := ReadManifest()
	if err != nil {
		panic(err)
	}
	return m
}

// Version is the add-on's version, from manifest.json. release-please keeps it equal to sully's.
func Version() string { return mustManifest().Version }

// ID is the add-on's id in Thunderbird. The host's manifest names it as the only add-on allowed to
// start the host.
func ID() string { return mustManifest().Settings.Gecko.ID }

// MinThunderbird is the oldest Thunderbird the add-on installs on.
func MinThunderbird() string { return mustManifest().Settings.Gecko.MinVersion }

// xpiTime is the timestamp of every file in the .xpi, so that two builds of the same sources give
// the same bytes.
var xpiTime = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// WriteXPI writes the add-on as an .xpi: a zip with manifest.json at the top level. The output is
// the same, byte for byte, every time it is built from the same files.
func WriteXPI(w io.Writer) error {
	zw := zip.NewWriter(w)
	for _, name := range shipped {
		data, err := files.ReadFile(name)
		if err != nil {
			return err
		}
		header := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: xpiTime}
		header.SetMode(0o644)
		entry, err := zw.CreateHeader(header)
		if err != nil {
			return err
		}
		if _, err := entry.Write(data); err != nil {
			return err
		}
	}
	return zw.Close()
}
