package applemail

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
)

// stubMail is a small made-up Mail object model in JavaScript, just enough for ensure_mailbox.js.
// It records every folder the script asks for as [the folder it was pushed into, the name given].
// A name with "/" in it is nested below the folder it was pushed into, as Mail does, so a full path
// pushed into a lower level makes a stray folder such as "2026/2026/12".
const stubMail = `
var pushes = [];
var folders = {};
var refuseNested = 0;
function collection(parentPath) {
  return {
    byName: function (name) {
      var full = parentPath === '' ? name : parentPath + '/' + name;
      return { exists: function () { return folders[full] === true; }, mailboxes: collection(full) };
    },
    push: function (spec) {
      pushes.push([parentPath, spec.name]);
      if (refuseNested !== 0 && parentPath !== '') {
        throw { errorNumber: refuseNested, message: 'refused' };
      }
      var levels = spec.name.split('/');
      var at = parentPath;
      for (var i = 0; i < levels.length; i++) {
        at = at === '' ? levels[i] : at + '/' + levels[i];
        folders[at] = true;
      }
    }
  };
}
var account = { exists: function () { return true; }, id: function () { return 'ACCT'; }, mailboxes: collection('') };
function Application(name) {
  return {
    running: function () { return true; },
    accounts: { byId: function () { return account; } },
    Mailbox: function (props) { return props; }
  };
}
function delay() {}
`

// TestEnsureMailboxScriptCreatesEachLevelOnce runs the real ensure_mailbox.js under node against
// stubMail. Each missing level must be pushed once, by its own name, into the level above it. The
// script that pushed the full "a/b" path at every level fails this test.
func TestEnsureMailboxScriptCreatesEachLevelOnce(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed; skipping the run of ensure_mailbox.js")
	}
	cases := []struct {
		name     string
		refuse   int // the error Mail gives for a folder inside another (0: none)
		existing []string
		path     string
		pushes   [][]string
		created  []string
	}{
		{"nothing there yet", 0, nil, "2026/12", [][]string{{"", "2026"}, {"2026", "12"}}, []string{"2026", "2026/12"}},
		{"the year is there", 0, []string{"2026"}, "2026/12", [][]string{{"2026", "12"}}, []string{"2026/12"}},
		{"three levels", 0, nil, "Clients/Acme/2027", [][]string{{"", "Clients"}, {"Clients", "Acme"}, {"Clients/Acme", "2027"}}, []string{"Clients", "Clients/Acme", "Clients/Acme/2027"}},
		{"all there", 0, []string{"2026", "2026/12"}, "2026/12", [][]string{}, []string{}},
		// If Mail will not make a folder inside another, the full path is pushed onto the account once.
		{"nesting refused", -10000, []string{"2026"}, "2026/12", [][]string{{"2026", "12"}, {"", "2026/12"}}, []string{"2026/12"}},
		// A timeout (or a lost connection) is not a refusal: Mail may still be making the folder, so the
		// full path is not pushed as well, and the script says it failed.
		{"timed out", -1712, []string{"2026"}, "2026/12", [][]string{{"2026", "12"}}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			setup := ""
			if c.refuse != 0 {
				setup += "refuseNested = " + strconv.Itoa(c.refuse) + ";\n"
			}
			for _, f := range c.existing {
				setup += "folders[" + mustJSON(t, f) + "] = true;\n"
			}
			arg := mustJSON(t, map[string]any{"accountId": "ACCT", "path": c.path, "timeout": 5})
			src := stubMail + setup + scripts.MustSource(scripts.EnsureMailbox) +
				"\nvar out = JSON.parse(run([" + mustJSON(t, arg) + "]));\n" +
				"console.log(JSON.stringify({ out: out, pushes: pushes, folders: Object.keys(folders).sort() }));\n"
			file := filepath.Join(t.TempDir(), "run.js")
			if err := os.WriteFile(file, []byte(src), 0o600); err != nil {
				t.Fatal(err)
			}
			raw, err := exec.Command(node, file).CombinedOutput()
			if err != nil {
				t.Fatalf("node: %v\n%s", err, raw)
			}
			var got struct {
				Out struct {
					OK   bool `json:"ok"`
					Data struct {
						Created []string `json:"created"`
					} `json:"data"`
				} `json:"out"`
				Pushes  [][]string `json:"pushes"`
				Folders []string   `json:"folders"`
			}
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatalf("%v\n%s", err, raw)
			}
			if c.created == nil {
				if got.Out.OK || !reflect.DeepEqual(got.Pushes, c.pushes) {
					t.Errorf("want a failure after pushes %v; got %s", c.pushes, raw)
				}
				return
			}
			if !got.Out.OK {
				t.Fatalf("the script failed: %s", raw)
			}
			if !reflect.DeepEqual(got.Pushes, c.pushes) {
				t.Errorf("pushes = %v, want %v", got.Pushes, c.pushes)
			}
			if !reflect.DeepEqual(got.Out.Data.Created, c.created) {
				t.Errorf("created = %v, want %v", got.Out.Data.Created, c.created)
			}
			// Afterwards exactly the levels of the path exist: no stray "2026/2026/12".
			want := map[string]bool{}
			for _, f := range c.existing {
				want[f] = true
			}
			levels := strings.Split(c.path, "/")
			for i := range levels {
				want[strings.Join(levels[:i+1], "/")] = true
			}
			wantList := make([]string, 0, len(want))
			for f := range want {
				wantList = append(wantList, f)
			}
			sort.Strings(wantList)
			if !reflect.DeepEqual(got.Folders, wantList) {
				t.Errorf("folders afterwards = %v, want %v", got.Folders, wantList)
			}
		})
	}
}
