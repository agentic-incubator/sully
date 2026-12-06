package atomicfile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.toml")

	for _, tc := range []struct {
		content string
		mode    os.FileMode
	}{
		{"first", 0o600},
		{"second, in place of the first", 0o600},
		{"a file another program must read", 0o644},
		{"", 0o600},
	} {
		if err := Write(path, []byte(tc.content), tc.mode); err != nil {
			t.Fatalf("Write(%q): %v", tc.content, err)
		}
		got, err := os.ReadFile(path)
		if err != nil || string(got) != tc.content {
			t.Errorf("the file holds %q (%v), want %q", got, err, tc.content)
		}
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != tc.mode {
			t.Errorf("mode = %v (%v), want %v", info.Mode().Perm(), err, tc.mode)
		}
	}
	// Nothing is left beside the file.
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "settings.toml" {
		t.Errorf("the folder holds %v (%v), want the one file", entries, err)
	}
}

func TestWriteLeavesTheOldFileWhenItFails(t *testing.T) {
	dir := t.TempDir()

	// A folder that is not there: nothing is created, not even the folder.
	missing := filepath.Join(dir, "no-such-folder", "brief.md")
	if err := Write(missing, []byte("x"), 0o600); err == nil {
		t.Error("want an error for a folder that does not exist")
	}
	if _, err := os.Stat(filepath.Dir(missing)); !os.IsNotExist(err) {
		t.Errorf("the folder was created: %v", err)
	}

	// A path that cannot be replaced (a folder with something in it): the write fails, what was there
	// stays, and the new file is cleaned up.
	taken := filepath.Join(dir, "taken")
	if err := os.MkdirAll(filepath.Join(taken, "inside"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := Write(taken, []byte("x"), 0o600); err == nil {
		t.Error("want an error when the path is a folder with something in it")
	}
	if info, err := os.Stat(filepath.Join(taken, "inside")); err != nil || !info.IsDir() {
		t.Errorf("what was there is gone: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Errorf("the folder holds %v (%v), want only what was there before", entries, err)
	}
}
