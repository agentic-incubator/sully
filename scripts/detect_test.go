// Package scripts_test checks scripts/detect.sh: it must print one valid JSON object whatever is or is not
// installed, and it must find things by the rules the setup skill relies on.
//
// The script is run with a made-up home folder, a made-up folder tree for app locations and a PATH that
// holds only stand-in programs, so no real mail client, model server or scheduler is ever asked anything.
package scripts_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// shells returns every bash worth testing with: the one on the PATH and, when different, /bin/bash
// (version 3.2 on macOS).
func shells(t *testing.T) []string {
	t.Helper()
	var out []string
	if p, err := exec.LookPath("bash"); err == nil {
		out = append(out, p)
	}
	if _, err := os.Stat("/bin/bash"); err == nil && (len(out) == 0 || out[0] != "/bin/bash") {
		out = append(out, "/bin/bash")
	}
	if len(out) == 0 {
		t.Skip("bash is not installed")
	}
	return out
}

// detect runs the script and decodes what it prints.
func detect(t *testing.T, bash string, env ...string) map[string]any {
	t.Helper()
	cmd := exec.Command(bash, "detect.sh")
	cmd.Env = env
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("detect.sh failed: %v\n%s", err, out)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("detect.sh did not print valid JSON: %v\n%s", err, out)
	}
	return got
}

func section(t *testing.T, m map[string]any, keys ...string) map[string]any {
	t.Helper()
	for _, k := range keys {
		next, ok := m[k].(map[string]any)
		if !ok {
			t.Fatalf("%q is missing or not an object in %v", k, m)
		}
		m = next
	}
	return m
}

func wantOS() string {
	if runtime.GOOS == "darwin" {
		return "macos"
	}
	return runtime.GOOS
}

var topKeys = []string{"os", "os_version", "arch", "memory_gb", "sully", "mail", "homebrew", "ollama",
	"lmstudio", "llama_cpp", "agents", "skills_dirs", "scheduler"}

func TestDetectWithNothingInstalled(t *testing.T) {
	for _, bash := range shells(t) {
		t.Run(bash, func(t *testing.T) {
			home := t.TempDir()
			// An empty PATH folder: not one helper program can be found, not even uname.
			got := detect(t, bash, "PATH="+t.TempDir(), "HOME="+home, "SULLY_DETECT_ROOT="+t.TempDir())
			for _, k := range topKeys {
				if _, ok := got[k]; !ok {
					t.Errorf("key %q is missing", k)
				}
			}
			if len(got) != len(topKeys) {
				t.Errorf("got %d top-level keys, want %d", len(got), len(topKeys))
			}
			if got["os"] != wantOS() {
				t.Errorf("os = %v, want %s (from bash's own OSTYPE when uname is missing)", got["os"], wantOS())
			}
			wantSully := map[string]any{"present": false, "path": "", "version": "",
				"config": filepath.Join(home, ".config", "sully", "config.toml"), "config_exists": false}
			if s := section(t, got, "sully"); !reflect.DeepEqual(s, wantSully) {
				t.Errorf("sully = %v, want %v", s, wantSully)
			}
			for _, client := range []string{"apple_mail", "thunderbird"} {
				if c := section(t, got, "mail", client); c["present"] != false || c["path"] != "" {
					t.Errorf("%s = %v, want absent", client, c)
				}
			}
			o := section(t, got, "ollama")
			if models, ok := o["models"].([]any); !ok || len(models) != 0 || o["running"] != false || o["present"] != false {
				t.Errorf("ollama = %v, want absent with an empty model list", o)
			}
			for name, there := range section(t, got, "agents") {
				if there != false {
					t.Errorf("agent %s reported present", name)
				}
			}
			dirs := section(t, got, "skills_dirs")
			if len(dirs) != 6 {
				t.Errorf("got %d skills folders, want 6", len(dirs))
			}
			for name := range dirs {
				if section(t, dirs, name)["exists"] != false {
					t.Errorf("skills folder %s reported present", name)
				}
			}
			if s := section(t, got, "scheduler"); s["available"] != false || s["watch_installed"] != false {
				t.Errorf("scheduler = %v, want unavailable", s)
			}
		})
	}
}

// standIn writes a tiny program that only uses the shell's own commands.
func standIn(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil { //nolint:gosec // G306: a test stand-in must be executable
		t.Fatal(err)
	}
}

const curlStandIn = `case "$*" in
  *127.0.0.1:11434/api/version*) printf '{"version":"0.99.0"}' ;;
  *127.0.0.1:11434/api/tags*) printf '{"models":[{"name":"nomic-embed-text:latest","model":"nomic-embed-text:latest","details":{"family":"nomic-bert"}},{"name": "qwen3:8b","model":"qwen3:8b"}]}' ;;
  *) exit 7 ;;
esac`

func mkdirs(t *testing.T, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if err := os.MkdirAll(p, 0o750); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDetectFindsWhatIsThere(t *testing.T) {
	for _, bash := range shells(t) {
		t.Run(bash, func(t *testing.T) {
			bin, home, root := t.TempDir(), t.TempDir(), t.TempDir()
			standIn(t, bin, "sully", `printf 'sully 1.2.3\n'`)
			standIn(t, bin, "ollama", "exit 0")
			standIn(t, bin, "claude", "exit 0")
			standIn(t, bin, "hermes", "exit 0")
			standIn(t, bin, "llama-server", "exit 0")
			standIn(t, bin, "curl", curlStandIn)
			// The scheduler stand-ins say: usable, with the watcher installed and the brief not.
			standIn(t, bin, "launchctl", `case "$*" in *sully.watch) exit 0 ;; *) exit 113 ;; esac`)
			standIn(t, bin, "systemctl", `case "$*" in
  *show-environment*) exit 0 ;;
  *"is-enabled sully-watch.service") echo enabled ;;
  *) echo disabled; exit 1 ;;
esac`)

			mkdirs(t, filepath.Join(home, ".claude", "skills"), filepath.Join(home, ".hermes", "skills"),
				filepath.Join(home, ".config", "sully"))
			if err := os.WriteFile(filepath.Join(home, ".config", "sully", "config.toml"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			wantMail, wantBird := "", ""
			if runtime.GOOS == "darwin" {
				wantMail, wantBird = "/System/Applications/Mail.app", "/Applications/Thunderbird.app"
				mkdirs(t, filepath.Join(root, wantMail), filepath.Join(root, wantBird))
			} else {
				wantBird = "/snap/bin/thunderbird"
				mkdirs(t, filepath.Join(root, "snap", "bin"))
				standIn(t, filepath.Join(root, "snap", "bin"), "thunderbird", "exit 0")
			}

			got := detect(t, bash, "PATH="+bin, "HOME="+home, "SULLY_DETECT_ROOT="+root)

			s := section(t, got, "sully")
			if s["present"] != true || s["path"] != filepath.Join(bin, "sully") || s["version"] != "1.2.3" || s["config_exists"] != true {
				t.Errorf("sully = %v", s)
			}
			if c := section(t, got, "mail", "thunderbird"); c["present"] != true || c["path"] != wantBird {
				t.Errorf("thunderbird = %v, want %s", c, wantBird)
			}
			if c := section(t, got, "mail", "apple_mail"); c["path"] != wantMail || c["present"] != (wantMail != "") {
				t.Errorf("apple_mail = %v, want %q", c, wantMail)
			}
			o := section(t, got, "ollama")
			wantModels := []any{"nomic-embed-text:latest", "qwen3:8b"}
			if o["present"] != true || o["running"] != true || o["version"] != "0.99.0" || !reflect.DeepEqual(o["models"], wantModels) {
				t.Errorf("ollama = %v, want running 0.99.0 with models %v", o, wantModels)
			}
			if l := section(t, got, "llama_cpp"); l["present"] != true {
				t.Errorf("llama_cpp = %v", l)
			}
			wantAgents := map[string]any{"claude": true, "codex": false, "opencode": false, "grok": false, "antigravity": false, "hermes": true}
			if a := section(t, got, "agents"); !reflect.DeepEqual(a, wantAgents) {
				t.Errorf("agents = %v, want %v", a, wantAgents)
			}
			dirs := section(t, got, "skills_dirs")
			wantDirs := map[string]string{"claude": ".claude/skills", "agents": ".agents/skills", "antigravity": ".gemini/config/skills",
				"hermes": ".hermes/skills", "opencode": ".config/opencode/skills", "grok": ".grok/skills"}
			for name, rel := range wantDirs {
				d := section(t, dirs, name)
				if d["path"] != filepath.Join(home, rel) || d["exists"] != (name == "claude" || name == "hermes") {
					t.Errorf("skills folder %s = %v", name, d)
				}
			}
			sch := section(t, got, "scheduler")
			wantKind := "launchd"
			if runtime.GOOS != "darwin" {
				wantKind = "systemd"
			}
			if sch["kind"] != wantKind || sch["available"] != true || sch["watch_installed"] != true || sch["brief_installed"] != false {
				t.Errorf("scheduler = %v", sch)
			}
		})
	}
}

// TestDetectEscapesAwkwardText gives the script a home folder whose name needs escaping.
func TestDetectEscapesAwkwardText(t *testing.T) {
	for _, bash := range shells(t) {
		t.Run(bash, func(t *testing.T) {
			home := filepath.Join(t.TempDir(), `Dana "D" Reyes \ R&D`)
			mkdirs(t, filepath.Join(home, ".agents", "skills"))
			bin := t.TempDir()
			standIn(t, bin, "sully", `printf 'sully 0.1.0 "nightly"\tbuild\\7\nsecond line\n'`)
			got := detect(t, bash, "PATH="+bin, "HOME="+home, "SULLY_DETECT_ROOT="+t.TempDir())
			d := section(t, got, "skills_dirs", "agents")
			if d["path"] != filepath.Join(home, ".agents", "skills") || d["exists"] != true {
				t.Errorf("skills folder = %v", d)
			}
			if v := section(t, got, "sully")["version"]; v != `0.1.0 "nightly" build\7` {
				t.Errorf("version = %q", v)
			}
		})
	}
}

// TestDetectNeverLooksAtMail reads the script itself: it may not name a mailbox folder or a Thunderbird
// profile outside its comments, and may not write, install or send anything.
func TestDetectNeverLooksAtMail(t *testing.T) {
	raw, err := os.ReadFile("detect.sh")
	if err != nil {
		t.Fatal(err)
	}
	for n, line := range strings.Split(string(raw), "\n") {
		code := strings.TrimSpace(line)
		if strings.HasPrefix(code, "#") {
			continue
		}
		for _, banned := range []string{"Library/Mail", "com.apple.mail", "Library/Accounts", ".thunderbird", "Thunderbird/Profiles",
			"osascript", "brew install", "ollama pull", "ollama run", "ollama serve", "mkdir", "rm ", " > ", ">>", "sudo"} {
			if strings.Contains(code, banned) {
				t.Errorf("detect.sh line %d must not use %q: %s", n+1, banned, code)
			}
		}
	}
}
