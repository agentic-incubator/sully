package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	addon "github.com/agentic-incubator/sully/bridges/thunderbird"
)

func TestRunWritesTheAddon(t *testing.T) {
	out := filepath.Join(t.TempDir(), "build", "sully-thunderbird.xpi")
	var stdout bytes.Buffer
	if err := run([]string{"-o", out, "-version", "v" + addon.Version()}, &stdout, io.Discard); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(out) // #nosec G304 -- a file this test just wrote
	if err != nil {
		t.Fatal(err)
	}
	var want bytes.Buffer
	if err := addon.WriteXPI(&want); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want.Bytes()) {
		t.Error("the file differs from what the add-on package writes")
	}
	if !strings.Contains(stdout.String(), addon.Version()) || !strings.Contains(stdout.String(), out) {
		t.Errorf("output = %q", stdout.String())
	}

	// Writing it again gives the same bytes.
	if err := run([]string{"-o", out}, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	again, _ := os.ReadFile(out) // #nosec G304 -- a file this test just wrote
	if !bytes.Equal(got, again) {
		t.Error("two runs gave different files")
	}
}

func TestRunRefuses(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]struct {
		args []string
		want string
	}{
		"no output file":      {nil, "usage"},
		"stray arguments":     {[]string{"-o", filepath.Join(dir, "a.xpi"), "extra"}, "usage"},
		"an unknown flag":     {[]string{"-nope"}, "not defined"},
		"the wrong version":   {[]string{"-o", filepath.Join(dir, "b.xpi"), "-version", "99.0.0"}, "release-please"},
		"an unwritable place": {[]string{"-o", filepath.Join(dir, "a-file", "c.xpi")}, ""},
	}
	if err := os.WriteFile(filepath.Join(dir, "a-file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := run(tc.args, io.Discard, io.Discard)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want one that says %q", err, tc.want)
			}
		})
	}
	if _, err := os.Stat(filepath.Join(dir, "b.xpi")); err == nil {
		t.Error("a file was written although the version was wrong")
	}
}
