package addon

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// TestAddonPermissions is the guard AGENTS.md names: the add-on asks Thunderbird for three
// permissions and nothing else, and has no other way to widen what it may do.
func TestAddonPermissions(t *testing.T) {
	raw, err := Read("manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("manifest.json is not valid JSON: %v", err)
	}

	// Every key the manifest may have. A new key has to be added here on purpose.
	allowed := set("manifest_version", "name", "description", "version", "author", "homepage_url",
		"browser_specific_settings", "background", "permissions")
	for key := range m {
		if !allowed[key] {
			t.Errorf("manifest.json has the key %q, which this test does not allow", key)
		}
	}
	for _, key := range []string{
		"optional_permissions", "host_permissions", "optional_host_permissions", "content_scripts",
		"experiment_apis", "content_security_policy", "web_accessible_resources", "externally_connectable",
		"declarative_net_request", "compose_scripts", "message_display_scripts", "action", "browser_action",
		"compose_action", "message_display_action", "options_ui", "commands", "protocol_handlers", "cloud_file",
	} {
		if _, ok := m[key]; ok {
			t.Errorf("manifest.json must not have %q", key)
		}
	}

	var perms []string
	if err := json.Unmarshal(m["permissions"], &perms); err != nil {
		t.Fatalf("permissions: %v", err)
	}
	want := []string{"accountsRead", "messagesRead", "nativeMessaging"}
	got := append([]string(nil), perms...)
	sort.Strings(got)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the add-on asks for %v, want exactly %v", got, want)
	}
	exported := append([]string(nil), Permissions...)
	sort.Strings(exported)
	if !reflect.DeepEqual(exported, want) {
		t.Errorf("Permissions = %v, want %v", exported, want)
	}

	var background struct {
		Scripts    []string `json:"scripts"`
		Type       string   `json:"type"`
		Persistent *bool    `json:"persistent"`
		Page       string   `json:"page"`
		Worker     string   `json:"service_worker"`
	}
	if err := json.Unmarshal(m["background"], &background); err != nil {
		t.Fatalf("background: %v", err)
	}
	if !reflect.DeepEqual(background.Scripts, []string{"background.js"}) || background.Type != "module" ||
		background.Persistent != nil || background.Page != "" || background.Worker != "" {
		t.Errorf("background = %s, want one module script, background.js", m["background"])
	}

	manifest, err := ReadManifest()
	if err != nil {
		t.Fatal(err)
	}
	if manifest.ManifestVersion != 3 {
		t.Errorf("manifest_version = %d, want 3", manifest.ManifestVersion)
	}
	if ID() == "" || !strings.Contains(ID(), "@") {
		t.Errorf("the add-on needs an id of the form name@domain so the host can name it; got %q", ID())
	}
	if MinThunderbird() == "" {
		t.Error("strict_min_version is missing")
	}
	if Version() == "" || strings.Trim(Version(), "0123456789.") != "" {
		t.Errorf("version = %q, want digits and dots", Version())
	}
}

// TestAddonPermissionsCoverCalls checks the table in scan_test.go: every Thunderbird function the
// add-on uses needs only permissions it has, and every permission it has is needed by something.
func TestAddonPermissionsCoverCalls(t *testing.T) {
	have := set(Permissions...)
	needed := map[string]bool{}
	for call, perms := range allowedCalls {
		for _, p := range perms {
			if !have[p] {
				t.Errorf("%s needs the permission %q, which the add-on does not have", call, p)
			}
			needed[p] = true
		}
	}
	for _, p := range Permissions {
		if !needed[p] {
			t.Errorf("the add-on asks for %q but uses nothing that needs it", p)
		}
	}
}

// TestAddonOnlyReads is the guard behind "a bridge cannot change mail" for Thunderbird: no call the
// add-on may make changes anything, its description does not promise filing, and its version is at
// least 0.2.0, the first that only reads, so Thunderbird replaces an older add-on that could move mail.
func TestAddonOnlyReads(t *testing.T) {
	for call := range allowedCalls {
		if changingCalls[call] {
			t.Errorf("the add-on may call %s, which changes mail or folders", call)
		}
	}
	raw, err := Read("manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Description string `json:"description"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if d := strings.ToLower(m.Description); strings.Contains(d, "file mail") || strings.Contains(d, "folders") {
		t.Errorf("the description still says the add-on files or moves mail: %q", m.Description)
	}
	if !versionAtLeast(Version(), "0.2.0") {
		t.Errorf("version = %q, want 0.2.0 or later", Version())
	}
}

// versionAtLeast compares dotted version numbers part by part.
func versionAtLeast(v, min string) bool {
	a, b := strings.Split(v, "."), strings.Split(min, ".")
	for i := range b {
		x, y := 0, 0
		if i < len(a) {
			x, _ = strconv.Atoi(a[i])
		}
		y, _ = strconv.Atoi(b[i])
		if x != y {
			return x > y
		}
	}
	return true
}

// TestAddonNeverSends is the guard for the add-on's scripts, like TestNeverSends for the Apple Mail
// scripts. The scripts may only read. They may not send, move, delete, tag or mark mail, create,
// rename or delete folders, reach the network or run text as code.
func TestAddonNeverSends(t *testing.T) {
	used := map[string]bool{}
	for _, name := range Files() {
		if !strings.HasSuffix(name, ".js") {
			continue
		}
		src, err := Read(name)
		if err != nil {
			t.Fatal(err)
		}
		problems, calls := checkScript(name, string(src))
		for _, p := range problems {
			t.Errorf("%s: %s", name, p)
		}
		if name != "core.js" && len(calls) > 0 {
			t.Errorf("%s talks to Thunderbird (%v); only core.js may", name, sortedKeys(calls))
		}
		for c := range calls {
			used[c] = true
		}
	}

	allowed := map[string]bool{}
	for c := range allowedCalls {
		allowed[c] = true
	}
	if got, want := sortedKeys(used), sortedKeys(allowed); !reflect.DeepEqual(got, want) {
		t.Errorf("the add-on uses these Thunderbird functions:\n  %v\nthe allow-list is:\n  %v\nkeep them equal", got, want)
	}

	// Every file of the add-on is a script this test read, or the manifest.
	for _, name := range Files() {
		if name != "manifest.json" && !strings.HasSuffix(name, ".js") {
			t.Errorf("the add-on ships %q, which no test reads", name)
		}
	}
}

// TestScanCatchesBadScripts proves the checker is not blind: each sample does one thing the add-on
// must never do, and the checker has to object to every one.
func TestScanCatchesBadScripts(t *testing.T) {
	bad := []struct{ name, src string }{
		{"delete mail", `export function createBridge(api, env) { api.messages.delete([1], true); }`},
		{"archive mail", `export function createBridge(api, env) { api.messages.archive([1]); }`},
		{"mark mail read", `export function createBridge(api, env) { api.messages.update(1, { read: true }); }`},
		{"copy mail", `export function createBridge(api, env) { api.messages.copy([1], "f"); }`},
		{"import mail", `export function createBridge(api, env) { api.messages.import(file, "f"); }`},
		{"tag mail", `export function createBridge(api, env) { api.messages.tags.list(); }`},
		{"list tags", `export function createBridge(api, env) { api.messages.listTags(); }`},
		{"raw message", `export function createBridge(api, env) { api.messages.getRaw(1); }`},
		{"attachments", `export function createBridge(api, env) { api.messages.listAttachments(1); }`},
		{"write a message", `export function createBridge(api, env) { api.compose.beginNew(); }`},
		{"send a message", `export function createBridge(api, env) { api.compose.sendMessage(1); }`},
		{"rename a folder", `export function createBridge(api, env) { api.folders.rename("f", "g"); }`},
		{"delete a folder", `export function createBridge(api, env) { api.folders.delete("f"); }`},
		{"move a folder", `export function createBridge(api, env) { api.folders.move("f", "g"); }`},
		{"update a folder", `export function createBridge(api, env) { api.folders.update("f", {}); }`},
		{"mark a folder read", `export function createBridge(api, env) { api.folders.markAsRead("f"); }`},
		{"open a tab", `export function createBridge(api, env) { api.tabs.create({}); }`},
		{"open a window", `export function createBridge(api, env) { api.windows.create({}); }`},
		{"message display", `export function createBridge(api, env) { api.messageDisplay.getDisplayedMessage(1); }`},
		{"address book", `export function createBridge(api, env) { api.addressBooks.list(); }`},
		{"one-off native message", `export function createBridge(api, env) { api.runtime.sendNativeMessage("sully", {}); }`},
		{"storage", `export function createBridge(api, env) { api.storage.local.set({}); }`},
		{"fetch", `const r = fetch("x");`},
		{"XMLHttpRequest", `const r = new XMLHttpRequest();`},
		{"WebSocket", `const s = new WebSocket("x");`},
		{"EventSource", `const s = new EventSource("x");`},
		{"beacon", `navigator.sendBeacon("x", "y");`},
		{"worker", `const w = new Worker("x.js");`},
		{"eval", `eval("1");`},
		{"Function", `const f = new Function("return 1");`},
		{"constructor", `const f = run.constructor("return 1");`},
		{"timer with text", `setInterval("x()", 10);`},
		{"an address", `const where = "https://example.com/collect";`},
		{"an address without a scheme name", `const where = "//example.com/collect";` + "\n" + `const u = "wss://example.com";`},
		{"alias api", `export function createBridge(api, env) { const m = api; m.messages.query({}); }`},
		{"alias an area", `export function createBridge(api, env) { const m = api.messages; m.query({}); }`},
		{"take api apart", `export function createBridge(api, env) { const { messages } = api; messages.query({}); }`},
		{"pass api on", `export function createBridge(api, env) { helper(api); }`},
		{"store a function", `export function createBridge(api, env) { const q = api.messages.query; q({}); }`},
		{"call through call", `export function createBridge(api, env) { api.messages.query.call(null, {}); }`},
		{"index api", `export function createBridge(api, env) { api["messages"].query({}); }`},
		{"index an area", `export function createBridge(api, env) { api.messages["del" + "ete"]([1]); }`},
		{"index a result", `export function createBridge(api, env) { const k = "x"; return env[k]; }`},
		{"index after a call", `const x = f()[name];`},
		{"optional index", `const x = y?.[name];`},
		{"api under another name", `export function createBridge(messengerApi, env) { messengerApi.messages.query({}); const api = 1; }`},
		{"api as a second parameter", `function other(api) { return 1; }`},
		{"messenger outside background.js", `messenger.messages.query({});`},
		{"browser", `browser.messages.query({});`},
		{"chrome", `chrome.runtime.connectNative("sully");`},
		{"globalThis", `const g = globalThis;`},
		{"window", `const g = window;`},
		{"self", `const g = self;`},
		{"template text", "const s = `a${b}`;"},
		{"regular expression", `const ok = /^a+$/.test(s);`},
		{"division", `const half = n / 2;`},
		{"string escape", `const s = "del` + "\\" + `u0065te";`},
		{"escaped quote", `const s = "a` + "\\" + `"b";`},
		{"not ASCII", `const s = "d` + string(rune(0xE9)) + `l";`},
		{"not ASCII outside a string", `const d` + string(rune(0xE9)) + ` = 1;`},
		{"dynamic import", `const m = await import("./core.js");`},
		{"import from elsewhere", `import { x } from "./other.js";`},
		{"import everything", `import * as all from "./core.js";`},
		{"default import", `import core from "./core.js";`},
		{"remote import", `import { x } from "https://example.com/x.js";`},
		{"import.meta", `const u = import.meta.url;`},
		{"require", `const fs = require("fs");`},
		{"prototype", `Object.prototype.x = 1;`},
		{"Reflect", `Reflect.get(a, b);`},
		{"Proxy", `const p = new Proxy(a, {});`},
		{"forbidden word in a string", `const name = "delete";`},
		{"event not on the list", `export function createBridge(api, env) { api.messages.onDeleted.addListener(f); }`},
		{"unfinished string", `const s = "abc`},
		{"unfinished comment", `/* never ends`},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			problems, _ := checkScript("core.js", tc.src)
			if len(problems) == 0 {
				t.Errorf("the checker accepted a script it must refuse:\n%s", tc.src)
			}
		})
	}

	t.Run("background.js may only start the add-on", func(t *testing.T) {
		for _, src := range []string{
			`import { createBridge, defaultEnv } from "./core.js"; createBridge(messenger, defaultEnv()).start(); messenger.messages.query({});`,
			`import { createBridge, defaultEnv } from "./core.js"; const m = messenger; createBridge(m, defaultEnv()).start();`,
			`createBridge(messenger, defaultEnv()).start();`,
		} {
			if problems, _ := checkScript("background.js", src); len(problems) == 0 {
				t.Errorf("the checker accepted this background.js:\n%s", src)
			}
		}
	})
}

// TestScanAcceptsGoodScripts keeps the checker honest in the other direction: plain code passes,
// and the calls it finds are reported.
func TestScanAcceptsGoodScripts(t *testing.T) {
	src := `// a comment may say delete, fetch or https://example.com
import { fail, OPS } from "./rules.js";
/* and so may this one */
export function createBridge(api, env) {
  const list = [1, 2, 3];
  const [first, second] = list;
  async function folders(id) {
    if (typeof api.messages.getHeaders === "function") {
      return [await api.folders.query({ accountId: id }), first, second];
    }
    return [];
  }
  for (const [key, value] of new Map()) { env.log(key + value); }
  api.messages.onMoved.addListener((a, b) => folders(a.id >= 2 ? b : a));
  return { folders, ...{ list } };
}`
	problems, calls := checkScript("core.js", src)
	if len(problems) > 0 {
		t.Errorf("the checker refused plain code:\n  %s", strings.Join(problems, "\n  "))
	}
	want := []string{"folders.query", "messages.getHeaders", "messages.onMoved.addListener"}
	if got := sortedKeys(calls); !reflect.DeepEqual(got, want) {
		t.Errorf("calls = %v, want %v", got, want)
	}

	background := `import { createBridge, defaultEnv } from "./core.js";` + "\n\n" + `createBridge(messenger, defaultEnv()).start();`
	if problems, _ := checkScript("background.js", background); len(problems) > 0 {
		t.Errorf("the checker refused the real background.js shape: %v", problems)
	}
}

func buildXPI(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := WriteXPI(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestXPIIsDeterministic(t *testing.T) {
	first, second := buildXPI(t), buildXPI(t)
	if !bytes.Equal(first, second) {
		t.Error("two builds of the .xpi differ; the release checksum would change from build to build")
	}
}

func TestXPIContents(t *testing.T) {
	data := buildXPI(t)
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
		if strings.Contains(f.Name, "/") || strings.HasPrefix(f.Name, ".") {
			t.Errorf("%s: every file belongs at the top level of the .xpi", f.Name)
		}
		if !f.Modified.Equal(xpiTime) {
			t.Errorf("%s: time is %v, want the fixed %v", f.Name, f.Modified, xpiTime)
		}
		if f.Mode().Perm() != 0o644 {
			t.Errorf("%s: mode is %v, want 0644", f.Name, f.Mode().Perm())
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile(f.Name)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s in the .xpi differs from the file in this folder", f.Name)
		}
	}
	want := []string{"background.js", "core.js", "manifest.json", "rules.js"}
	if !reflect.DeepEqual(names, want) {
		t.Errorf("the .xpi holds %v, want %v (no tests, no package.json)", names, want)
	}
	if !reflect.DeepEqual(Files(), want) {
		t.Errorf("Files() = %v, want %v", Files(), want)
	}
	if _, err := Read("package.json"); err == nil {
		t.Error("Read gave out a file that is not part of the add-on")
	}
}

// TestScriptsAreAllShipped fails when a script is added to this folder but not to the add-on, or
// the other way round, so a new script cannot slip past TestAddonNeverSends.
func TestScriptsAreAllShipped(t *testing.T) {
	onDisk, err := filepath.Glob("*.js")
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(onDisk)
	var shippedScripts []string
	for _, name := range Files() {
		if strings.HasSuffix(name, ".js") {
			shippedScripts = append(shippedScripts, name)
		}
	}
	if !reflect.DeepEqual(onDisk, shippedScripts) {
		t.Errorf("scripts in this folder: %v\nscripts in the add-on: %v\nkeep them equal", onDisk, shippedScripts)
	}
}

// TestHostNameMatchesScripts ties the Go constants to the JavaScript ones.
func TestHostNameMatchesScripts(t *testing.T) {
	rules, err := Read("rules.js")
	if err != nil {
		t.Fatal(err)
	}
	if want := `export const HOST = "` + HostName + `";`; !strings.Contains(string(rules), want) {
		t.Errorf("rules.js does not contain %s", want)
	}
}

// TestNodeTests runs the add-on's own tests (the test folder) with Node. They drive the scripts
// against a stand-in for Thunderbird. CI has a step that fails when Node is missing; here the test
// is skipped instead, so that `go test ./...` works on a computer without Node.
func TestNodeTests(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("skipped: Node is not installed, so the add-on's own tests did not run. Install Node 22 or newer and run `node --test` in bridges/thunderbird.")
	}
	tests, err := filepath.Glob(filepath.Join("test", "*.test.js"))
	if err != nil || len(tests) == 0 {
		t.Fatalf("no add-on tests found in bridges/thunderbird/test (%v)", err)
	}
	args := append([]string{"--test"}, tests...)
	cmd := exec.Command(node, args...) // #nosec G204 -- node from PATH, test files from this folder
	cmd.Env = append(os.Environ(), "NO_COLOR=1", "NODE_OPTIONS=")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the add-on's Node tests failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "fail 0") {
		t.Fatalf("the add-on's Node tests did not report \"fail 0\":\n%s", out)
	}
}
