package schedule

import (
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// awkward is a plan whose every path and value needs care: spaces, an ampersand, angle brackets, quotes,
// a percent sign, a dollar sign and a backslash.
func awkward() Plan {
	return Plan{
		Sully:  `/Users/dana/My Tools & Co/sully <beta>`,
		Watch:  true,
		Brief:  true,
		Embed:  true,
		Every:  4 * time.Hour,
		LogDir: `/Users/dana/Logs & "notes"/50% done`,
		Env: map[string]string{
			"SULLY_CONFIG": `/Users/dana/My Settings/R&D "2026" $HOME 100%\config.toml`,
			"ZED":          "last",
			"ALPHA":        "first",
			"PATH":         "/custom/bin:/usr/bin",
		},
	}
}

// decodePlist reads a property list into Go values with encoding/xml: dict to map[string]any, array to
// []any, string to string, integer to int, true/false to bool. It fails the test on anything malformed.
func decodePlist(t *testing.T, doc string) map[string]any {
	t.Helper()
	d := xml.NewDecoder(strings.NewReader(doc))
	var value func(start xml.StartElement) any
	text := func() string {
		var s strings.Builder
		for {
			tok, err := d.Token()
			if err != nil {
				t.Fatalf("plist is not well-formed XML: %v", err)
			}
			switch x := tok.(type) {
			case xml.CharData:
				s.Write(x)
			case xml.EndElement:
				return s.String()
			default:
				t.Fatalf("unexpected %T inside a text element", tok)
			}
		}
	}
	next := func() (xml.StartElement, bool) {
		for {
			tok, err := d.Token()
			if err != nil {
				t.Fatalf("plist is not well-formed XML: %v", err)
			}
			switch x := tok.(type) {
			case xml.StartElement:
				return x, true
			case xml.EndElement:
				return xml.StartElement{}, false
			}
		}
	}
	value = func(start xml.StartElement) any {
		switch start.Name.Local {
		case "string":
			return text()
		case "integer":
			var n int
			if _, err := fmt.Sscanf(text(), "%d", &n); err != nil {
				t.Fatalf("bad integer: %v", err)
			}
			return n
		case "true", "false":
			text()
			return start.Name.Local == "true"
		case "array":
			out := []any{}
			for {
				el, ok := next()
				if !ok {
					return out
				}
				out = append(out, value(el))
			}
		case "dict":
			out := map[string]any{}
			for {
				k, ok := next()
				if !ok {
					return out
				}
				if k.Name.Local != "key" {
					t.Fatalf("dict holds <%s> where a <key> belongs", k.Name.Local)
				}
				name := text()
				v, ok := next()
				if !ok {
					t.Fatalf("key %q has no value", name)
				}
				out[name] = value(v)
			}
		}
		t.Fatalf("unexpected element <%s>", start.Name.Local)
		return nil
	}
	for {
		tok, err := d.Token()
		if err != nil {
			t.Fatalf("plist is not well-formed XML: %v", err)
		}
		if el, ok := tok.(xml.StartElement); ok && el.Name.Local == "plist" {
			root, ok := next()
			if !ok || root.Name.Local != "dict" {
				t.Fatal("plist has no top-level dict")
			}
			top := value(root).(map[string]any)
			for {
				tok, err := d.Token()
				if err == io.EOF {
					return top
				}
				if err != nil {
					t.Fatalf("plist is not well-formed XML: %v", err)
				}
				switch x := tok.(type) {
				case xml.EndElement:
				case xml.CharData:
					if strings.TrimSpace(string(x)) != "" {
						t.Fatalf("stray text after the top-level dict: %q", x)
					}
				default:
					t.Fatalf("unexpected %T after the top-level dict", tok)
				}
			}
		}
	}
}

func TestPlistsAreWellFormed(t *testing.T) {
	everies := []time.Duration{0, 4 * time.Hour, 30 * time.Minute, 90 * time.Minute, 7 * time.Hour, 72 * time.Hour}
	for _, p := range []Plan{all3(), awkward()} {
		for _, every := range everies {
			p.Every = every
			for name, doc := range fileMap(t, mac, p) {
				top := decodePlist(t, doc)
				if got := top["Label"]; got != strings.TrimSuffix(name, ".plist") {
					t.Errorf("%s: Label = %v", name, got)
				}
				if top["ProcessType"] != "Background" {
					t.Errorf("%s: ProcessType = %v", name, top["ProcessType"])
				}
			}
		}
	}
}

func TestPlistKeepsAwkwardValues(t *testing.T) {
	p := awkward()
	m := fileMap(t, mac, p)
	watch := decodePlist(t, m[WatchLabel+".plist"])
	if got, want := watch["ProgramArguments"], []any{p.Sully, "watch"}; !reflect.DeepEqual(got, want) {
		t.Errorf("watch arguments = %q, want %q", got, want)
	}
	wantEnv := map[string]any{"ALPHA": "first", "PATH": "/custom/bin:/usr/bin", "SULLY_CONFIG": p.Env["SULLY_CONFIG"], "ZED": "last"}
	if got := watch["EnvironmentVariables"]; !reflect.DeepEqual(got, wantEnv) {
		t.Errorf("environment = %q, want %q", got, wantEnv)
	}
	if got, want := watch["StandardOutPath"], filepath.Join(p.LogDir, "watch.log"); got != want {
		t.Errorf("log path = %q, want %q", got, want)
	}
	if watch["StandardErrorPath"] != watch["StandardOutPath"] {
		t.Error("stdout and stderr should share one log file")
	}
	if got := watch["KeepAlive"]; !reflect.DeepEqual(got, map[string]any{"SuccessfulExit": false}) {
		t.Errorf("KeepAlive = %v", got)
	}
	if watch["RunAtLoad"] != true || watch["LowPriorityIO"] != true || watch["ThrottleInterval"] != 60 {
		t.Errorf("watcher keys wrong: %v", watch)
	}

	brief := decodePlist(t, m[BriefLabel+".plist"])
	if got, want := brief["ProgramArguments"], []any{p.Sully, "brief", "--scheduled"}; !reflect.DeepEqual(got, want) {
		t.Errorf("brief arguments = %q, want %q", got, want)
	}
	slots, ok := brief["StartCalendarInterval"].([]any)
	if !ok || len(slots) != 6 || !reflect.DeepEqual(slots[1], map[string]any{"Hour": 4, "Minute": 0}) {
		t.Errorf("4h start times = %v", brief["StartCalendarInterval"])
	}
	for _, k := range []string{"KeepAlive", "RunAtLoad", "StartInterval"} {
		if _, has := brief[k]; has {
			t.Errorf("the brief job must not have %s", k)
		}
	}
	// The raw text must carry the escapes, and the environment must come out in name order.
	raw := m[WatchLabel+".plist"]
	if !strings.Contains(raw, "<string>/Users/dana/My Tools &amp; Co/sully &lt;beta&gt;</string>") {
		t.Errorf("ampersand and angle brackets are not escaped:\n%s", raw)
	}
	if a, z := strings.Index(raw, "<key>ALPHA</key>"), strings.Index(raw, "<key>ZED</key>"); a < 0 || z < a {
		t.Error("environment variables are not in name order")
	}
}

func TestPlistNoteIsAValidComment(t *testing.T) {
	inner := strings.TrimSuffix(strings.TrimPrefix(plistNote, "<!--"), "-->")
	if strings.Contains(inner, "--") {
		t.Error("an XML comment must not contain two hyphens in a row")
	}
}

func TestSystemdKeepsAwkwardValues(t *testing.T) {
	m := fileMap(t, linux, awkward())
	watch := m[WatchService]
	for _, want := range []string{
		// The program: quoted, "%" doubled, "$" left alone (there is none here), "&" and "<" literal.
		`ExecStart="/Users/dana/My Tools & Co/sully <beta>" watch` + "\n",
		// Environment values: quoted, backslash and quote escaped, "%" doubled, "$" left as it is.
		`Environment="SULLY_CONFIG=/Users/dana/My Settings/R&D \"2026\" $HOME 100%%\\config.toml"` + "\n",
		"Environment=ALPHA=first\nEnvironment=PATH=/custom/bin:/usr/bin\nEnvironment=\"SULLY_CONFIG=",
		"Environment=ZED=last\nRestart=on-failure\nRestartSec=60\n",
		// Log path: runs to the end of the line, only "%" doubled.
		`StandardOutput=append:/Users/dana/Logs & "notes"/50%% done/watch.log` + "\n",
		`StandardError=append:/Users/dana/Logs & "notes"/50%% done/watch.log` + "\n",
	} {
		if !strings.Contains(watch, want) {
			t.Errorf("watch unit is missing %q:\n%s", want, watch)
		}
	}
	if want := `ExecStart="/Users/dana/My Tools & Co/sully <beta>" brief --scheduled` + "\n"; !strings.Contains(m[BriefService], want) {
		t.Errorf("brief unit is missing %q:\n%s", want, m[BriefService])
	}
}

func TestQuoteExec(t *testing.T) {
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"/usr/bin/sully", "brief", "--scheduled"}, "/usr/bin/sully brief --scheduled"},
		{[]string{"/opt/my tools/sully", "watch"}, `"/opt/my tools/sully" watch`},
		{[]string{"/opt/a$b/sully", "x$y", "50%", `q"uote`, `back\slash`, "", ";"},
			`"/opt/a$b/sully" "x$$y" "50%%" "q\"uote" "back\\slash" "" ";"`},
	}
	for _, c := range cases {
		if got := quoteExec(c.args); got != c.want {
			t.Errorf("quoteExec(%q) = %s, want %s", c.args, got, c.want)
		}
	}
}

// TestPlutilAcceptsThePlists asks macOS's own checker, where it exists. It reads a file and changes nothing.
func TestPlutilAcceptsThePlists(t *testing.T) {
	plutil, err := exec.LookPath("plutil")
	if err != nil {
		t.Skip("plutil is not on this computer (it is part of macOS)")
	}
	dir := t.TempDir()
	withRhythms := all3()
	withRhythms.Rhythms, withRhythms.BriefAt = allRhythms(), "06:00"
	for _, p := range []Plan{all3(), awkward(), withRhythms} {
		for _, every := range []time.Duration{0, 30 * time.Minute, 90 * time.Minute, 7 * time.Hour} {
			p.Every = every
			for name, doc := range fileMap(t, mac, p) {
				path := filepath.Join(dir, name)
				if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
					t.Fatal(err)
				}
				if out, err := exec.Command(plutil, "-lint", path).CombinedOutput(); err != nil {
					t.Errorf("plutil rejects %s (every %s): %s", name, every, out)
				}
			}
		}
	}
}

// TestSystemdAcceptsTheCalendarLines asks systemd's own parser, where it exists. `systemd-analyze
// calendar` only reads an expression and prints when it would next fire.
func TestSystemdAcceptsTheCalendarLines(t *testing.T) {
	analyze, err := exec.LookPath("systemd-analyze")
	if err != nil {
		t.Skip("systemd-analyze is not on this computer")
	}
	at, _ := parseAt("18:30")
	for _, every := range []time.Duration{24 * time.Hour, 12 * time.Hour, 4 * time.Hour, time.Hour, 30 * time.Minute, 10 * time.Minute, 90 * time.Minute, 45 * time.Minute} {
		c, err := cadenceFor(every, at)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(strings.TrimSpace(c.timerLines()), "\n") {
			expr, ok := strings.CutPrefix(line, "OnCalendar=")
			if !ok {
				continue
			}
			if out, err := exec.Command(analyze, "calendar", expr).CombinedOutput(); err != nil {
				t.Errorf("systemd rejects %q (every %s): %s", expr, every, out)
			}
		}
	}
}
