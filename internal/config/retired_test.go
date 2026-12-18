package config

import (
	"slices"
	"strings"
	"testing"
)

// A settings file written by sully 0.1.1, with filing and the archive pass set up. Made up.
const settings011 = `
[accounts]
use = ["dana@example.com"]

[file]
delay = "10m"
folders = "{yyyy}/{mm} {Mon}"
keep_unread = true

[[file.rule]]
from = ["*@school.example.org"]
folder = "School"

[archive]
every = "nightly"
at = "02:30"
`

// A 0.1.1 settings file still loads in 0.2.0. Its [file] and [archive] sections do nothing any more,
// and sully names them so the person can delete them.
func TestRetiredSectionsLoadWithANotice(t *testing.T) {
	c, err := Parse([]byte(settings011))
	if err != nil {
		t.Fatalf("a 0.1.1 settings file must still load: %v", err)
	}
	if !slices.Equal(c.Retired, []string{"archive", "file"}) {
		t.Errorf("Retired = %v, want [archive file]", c.Retired)
	}
	if !c.Accounts.Uses("dana@example.com") {
		t.Error("the rest of the file was not read")
	}
	notice := c.RetiredNotice()
	for _, want := range []string{"[file]", "[archive]", "0.2.0", "delete"} {
		if !strings.Contains(notice, want) {
			t.Errorf("the notice does not say %q:\n%s", want, notice)
		}
	}

	// Saving the settings drops the old sections, so the notice goes away once the file is saved.
	data, err := Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"[file]", "[archive]", "[[file.rule]]", "keep_unread"} {
		if strings.Contains(string(data), gone) {
			t.Errorf("saved settings still hold %s:\n%s", gone, data)
		}
	}
	back, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(back.Retired) != 0 || back.RetiredNotice() != "" {
		t.Errorf("after saving, Retired = %v", back.Retired)
	}
}

// A fresh install never sees the notice: the defaults hold no filing or archive settings.
func TestAFreshInstallHasNoRetiredSections(t *testing.T) {
	data, err := Marshal(Default())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "[file]") || strings.Contains(string(data), "[archive]") {
		t.Errorf("the default settings still write [file] or [archive]:\n%s", data)
	}
	c, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if c.RetiredNotice() != "" {
		t.Errorf("a fresh install shows a notice: %q", c.RetiredNotice())
	}
}

// The old keys can't be set any more, and the message says why.
func TestRetiredKeysAreRefused(t *testing.T) {
	c := Default()
	for _, key := range []string{"file.delay", "file.folders", "file.keep_unread", "file.sent", "file.batch",
		"archive.every", "archive.at", "archive.day", "archive.batch"} {
		err := c.Set(key, "1")
		if err == nil {
			t.Errorf("Set(%s) should fail", key)
			continue
		}
		if !strings.Contains(err.Error(), "0.2.0") {
			t.Errorf("Set(%s): %v, want it to say the setting left in 0.2.0", key, err)
		}
	}
	// A typing mistake elsewhere is still an error.
	if _, err := Parse([]byte("[brief]\nevry = \"1d\"\n")); err == nil {
		t.Error("an unknown setting outside [file] and [archive] must still be refused")
	}
}
