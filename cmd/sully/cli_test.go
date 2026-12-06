package main

import (
	"errors"
	"os"
	"strings"
	"testing"
)

// Every name, address and subject in these tests is made up.

// An option that one form of a command takes is turned away by the forms that would ignore it. Above
// all --json: an agent that asks for JSON never gets plain text back with exit code 0.
func TestAnOptionOfAnotherFormIsTurnedAway(t *testing.T) {
	w := newWorld(t)
	before := w.setting("file.delay")
	for line, option := range map[string]string{
		"bridge install --json":                              "--json",
		"bridge install --client thunderbird --json":         "--json",
		"bridge uninstall --json":                            "--json",
		"bridge probe --json":                                "--json",
		"bridge probe --dry-run":                             "--dry-run",
		"bridge status --out report.txt":                     "--out",
		"bridge status --dry-run":                            "--dry-run",
		"schedule install --json":                            "--json",
		"schedule remove --json":                             "--json",
		"schedule remove --no-watch":                         "--no-watch",
		"schedule show --no-brief":                           "--no-brief",
		"config set file.delay 9h --json":                    "--json",
		"config path --json":                                 "--json",
		"config edit --json":                                 "--json",
		"config rule add --from a@example.com --keep --json": "--json",
		"config rule remove 1 --json":                        "--json",
		"config rule remove 1 --keep":                        "--keep",
		"config rule list --from a@example.com":              "--from",
	} {
		res := w.sully(strings.Fields(line)...)
		if res.code != exitUsage || !strings.Contains(res.stderr, "there is no option "+option+" for `sully ") || res.stdout != "" {
			t.Errorf("sully %s: exit %d, stdout %q, stderr %q", line, res.code, res.stdout, res.stderr)
		}
	}
	// Nothing was done on the way to saying no.
	if after := w.setting("file.delay"); after != before {
		t.Errorf("a refused command changed file.delay from %s to %s", before, after)
	}
	if rules := w.object(exitOK, "config", "rule", "list", "--json"); len(path(t, rules, "rules").([]any)) != 0 {
		t.Errorf("a refused command added a rule: %v", rules)
	}
	// The forms that do answer in JSON still do.
	for _, line := range []string{"config show --json", "config get file.delay --json", "schedule show --json"} {
		w.object(exitOK, strings.Fields(line)...)
	}
}

func TestUsageHelpAndVersion(t *testing.T) {
	w := newWorld(t)

	none := w.sully()
	if none.code != exitUsage || !strings.Contains(none.stderr, "Usage:") || none.stdout != "" {
		t.Errorf("no command: exit %d, stdout %q, stderr %q", none.code, none.stdout, none.stderr)
	}
	help := w.ok("help")
	for _, c := range registry() {
		if !strings.Contains(help.stdout, "  sully "+c.name) {
			t.Errorf("the usage text does not list %q:\n%s", c.name, help.stdout)
		}
	}
	for _, line := range strings.Split(help.stdout, "\n") {
		if len(line) > 100 {
			t.Errorf("a line of the usage text is %d characters wide: %q", len(line), line)
		}
	}
	if dash := w.ok("--help"); dash.stdout != help.stdout {
		t.Errorf("--help and help print different text")
	}

	unknown := w.sully("frobnicate")
	if unknown.code != exitUsage || !strings.Contains(unknown.stderr, `no command "frobnicate"`) {
		t.Errorf("unknown command: exit %d, stderr %q", unknown.code, unknown.stderr)
	}
	badFlag := w.sully("version", "--sideways")
	if badFlag.code != exitUsage || !strings.Contains(badFlag.stderr, "there is no option -sideways here") || !strings.Contains(badFlag.stderr, "sully version") {
		t.Errorf("unknown option: exit %d, stderr %q", badFlag.code, badFlag.stderr)
	}
	extra := w.sully("version", "please")
	if extra.code != exitUsage || !strings.Contains(extra.stderr, "one word too many") {
		t.Errorf("extra word: exit %d, stderr %q", extra.code, extra.stderr)
	}
	badGlobal := w.sully("--sideways", "version")
	if badGlobal.code != exitUsage || !strings.Contains(badGlobal.stderr, "there is no option -sideways here") || !strings.Contains(badGlobal.stderr, "Usage:") {
		t.Errorf("unknown option before the command: exit %d, stderr %q", badGlobal.code, badGlobal.stderr)
	}

	for _, args := range [][]string{{"help", "version"}, {"version", "--help"}, {"version", "-h"}} {
		if res := w.ok(args...); !strings.Contains(res.stdout, "Usage:\n  sully version\n      print sully's version") {
			t.Errorf("sully %v does not explain the command:\n%s", args, res.stdout)
		}
	}
	for _, c := range registry() {
		if c.name != "version" && c.notes == "" {
			t.Errorf("the command %q has no help of its own", c.name)
		}
		// `sully help <command>` fits a terminal too, and every form of the command is in it.
		own := w.ok("help", c.name).stdout
		for _, line := range strings.Split(own, "\n") {
			if len(line) > 105 {
				t.Errorf("a line of `sully help %s` is %d characters wide: %q", c.name, len(line), line)
			}
		}
		for _, u := range c.usage {
			if !strings.Contains(own, "  sully "+u.form) {
				t.Errorf("`sully help %s` does not show the form %q:\n%s", c.name, u.form, own)
			}
		}
	}

	for _, args := range [][]string{{"version"}, {"--version"}} {
		if res := w.ok(args...); res.stdout != "sully "+version+"\n" {
			t.Errorf("sully %v printed %q", args, res.stdout)
		}
	}
	// None of that needed the mail app, the settings or the index.
	if _, err := os.Stat(w.db); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("help and version created sully's index: %v", err)
	}
	if n := len(w.mailApp().Calls); n != 0 {
		t.Errorf("help and version ran %d scripts", n)
	}
}
