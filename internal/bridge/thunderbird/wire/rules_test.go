package wire

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	addon "github.com/agentic-incubator/sully/bridges/thunderbird"
)

type guardCases struct {
	MonthPaths []struct {
		Path string `json:"path"`
		Want bool   `json:"want"`
	} `json:"month_paths"`
	Priorities []struct {
		Path    string   `json:"path"`
		Special []string `json:"special"`
		Want    int      `json:"want"`
	} `json:"priorities"`
}

func loadGuardCases(t *testing.T) guardCases {
	t.Helper()
	raw, err := os.ReadFile("../../../../testdata/thunderbird/guard_cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases guardCases
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases.MonthPaths) < 20 || len(cases.Priorities) < 6 {
		t.Fatalf("guard_cases.json looks cut short: %d, %d cases", len(cases.MonthPaths), len(cases.Priorities))
	}
	return cases
}

// TestGuardRules runs the Go copy of the folder rules against the table the add-on's copy is
// tested against (bridges/thunderbird/test/rules.test.js).
func TestGuardRules(t *testing.T) {
	cases := loadGuardCases(t)
	for _, c := range cases.MonthPaths {
		if got := IsMonthPath(c.Path); got != c.Want {
			t.Errorf("IsMonthPath(%q) = %v, want %v", c.Path, got, c.Want)
		}
	}
	for _, c := range cases.Priorities {
		if got := Priority(c.Special, c.Path); got != c.Want {
			t.Errorf("Priority(%v, %q) = %d, want %d", c.Special, c.Path, got, c.Want)
		}
	}
}

func TestListable(t *testing.T) {
	for _, special := range []string{"trash", "junk", "drafts", "templates", "outbox"} {
		if Listable([]string{special}) {
			t.Errorf("a %s folder must not be listed", special)
		}
	}
	for _, special := range [][]string{nil, {"inbox"}, {"sent"}, {"archives"}} {
		if !Listable(special) {
			t.Errorf("a folder with %v must be listed", special)
		}
	}
}

func TestLevels(t *testing.T) {
	if _, ok := Levels(strings.Repeat("a", MaxPath)); !ok {
		t.Error("a path of exactly the longest length was refused")
	}
	if _, ok := Levels(strings.Repeat("a", MaxPath+1)); ok {
		t.Error("a path over the longest length was accepted")
	}
	for _, path := range []string{"2026/" + string(rune(0xA0)) + "/12", "2026/" + string(rune(0xFEFF)) + "/12", "2026/\t/12"} {
		if _, ok := Levels(path); ok {
			t.Errorf("%q has a blank level and was accepted", path)
		}
	}
	levels, ok := Levels("Filed/2026/12 Dec")
	if !ok || !reflect.DeepEqual(levels, []string{"Filed", "2026", "12 Dec"}) {
		t.Errorf("Levels = %v, %v", levels, ok)
	}
}

// jsConst reads a constant out of the add-on's rules.js.
func jsConst(t *testing.T, name string) string {
	t.Helper()
	src, err := addon.Read("rules.js")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^(?:export )?const ` + name + ` = (.+);$`).FindSubmatch(src)
	if m == nil {
		t.Fatalf("rules.js has no constant named %s", name)
	}
	return string(m[1])
}

func jsList(t *testing.T, name string) []string {
	t.Helper()
	var list []string
	if err := json.Unmarshal([]byte(jsConst(t, name)), &list); err != nil {
		t.Fatalf("%s in rules.js is not a list of strings: %v", name, err)
	}
	return list
}

// TestGoAndAddonAgree ties the constants here to the ones the add-on is built with.
func TestGoAndAddonAgree(t *testing.T) {
	if got := jsList(t, "OPS"); !reflect.DeepEqual(got, Ops) {
		t.Errorf("the add-on answers %v, sully asks %v", got, Ops)
	}
	codes := []string{CodeBadRequest, CodeUnknownOp, CodeRefused, CodeNotFound, CodeBodyNotLocal, CodeTooLarge, CodeFailed}
	if got := jsList(t, "CODES"); !reflect.DeepEqual(got, codes) {
		t.Errorf("the add-on's error codes are %v, sully's are %v", got, codes)
	}
	numbers := map[string]int{
		"PROTOCOL": Protocol, "FRAME_LIMIT": FrameLimit, "MAX_LIMIT": MaxLimit,
		"DEFAULT_LIMIT": DefaultLimit, "MAX_PATH": MaxPath, "MAX_LEVELS": MaxLevels, "MAX_ID": MaxID,
	}
	for name, want := range numbers {
		if got, err := strconv.Atoi(jsConst(t, name)); err != nil || got != want {
			t.Errorf("%s is %s in rules.js and %d in Go", name, jsConst(t, name), want)
		}
	}
	lists := map[string][]string{
		"NOT_LISTED": notListed,
	}
	for name, want := range lists {
		if got := jsList(t, name); !reflect.DeepEqual(got, want) {
			t.Errorf("%s is %v in rules.js and %v in Go", name, got, want)
		}
	}
	if got, want := jsConst(t, "YEAR"), fmt.Sprintf("new RegExp(%q)", yearPattern.String()); got != want {
		t.Errorf("the year pattern is %s in rules.js and %s in Go", got, want)
	}
	if jsConst(t, "HOST") != strconv.Quote(addon.HostName) {
		t.Errorf("HOST in rules.js is %s, want %q", jsConst(t, "HOST"), addon.HostName)
	}
}

func TestKnownOp(t *testing.T) {
	// The requests are exactly these six, all of them reads. "ensure_folder" and "move" left in 0.2.0:
	// the host refuses them before they reach Thunderbird, even if an older add-on would obey.
	if want := []string{"ping", "accounts", "folders", "list", "get", "body"}; !slices.Equal(Ops, want) {
		t.Fatalf("the requests are %v, want exactly %v", Ops, want)
	}
	for _, op := range Ops {
		if !KnownOp(op) {
			t.Errorf("%q is not known", op)
		}
	}
	for _, op := range []string{"", "delete", "archive", "send", "update", "copy", "tags", "PING", "ping ", "move\x00", "rename_folder", "move", "ensure_folder"} {
		if KnownOp(op) {
			t.Errorf("%q must not be a known request", op)
		}
	}
	if !KnownEvent(EventNewMail) || !KnownEvent(EventMoved) || KnownEvent("deleted") || KnownEvent("") {
		t.Error("KnownEvent accepts the wrong events")
	}
}

func TestCheck(t *testing.T) {
	cases := []struct {
		name string
		op   string
		args string
		want string // "" = allowed
	}{
		{"ping without details", "ping", ``, ""},
		{"ping with null", "ping", `null`, ""},
		{"accounts", "accounts", `{}`, ""},
		{"folders", "folders", `{"account":"account1"}`, ""},
		{"list", "list", `{"account":"account1","limit":50}`, ""},
		{"get", "get", `{"account":"account1","path":"INBOX","id":"a@example.com"}`, ""},
		{"body", "body", `{"account":"account1","path":"INBOX","id":"a@example.com"}`, ""},

		// Since 0.2.0 the host refuses the two requests that changed mail, however they are worded.
		{"ensure a month folder", "ensure_folder", `{"account":"account1","path":"2026/12"}`, CodeUnknownOp},
		{"move into a month folder", "move", `{"account":"account1","from":"INBOX","to":"2026/12","ids":["a@example.com"]}`, CodeUnknownOp},
		{"undo into the Inbox", "move", `{"account":"account1","from":"2026/12","to":"INBOX","ids":["a@example.com"],"restore":true}`, CodeUnknownOp},
		{"move without details", "move", ``, CodeUnknownOp},

		{"delete", "delete", `{}`, CodeUnknownOp},
		{"send", "send", `{}`, CodeUnknownOp},
		{"empty", "", `{}`, CodeUnknownOp},
		{"upper case", "MOVE", `{}`, CodeUnknownOp},
		{"details as a list", "list", `[1,2]`, CodeBadRequest},
		{"details as text", "ping", `"x"`, CodeBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := Check(tc.op, json.RawMessage(tc.args))
			switch {
			case tc.want == "" && err != nil:
				t.Errorf("refused with %s: %s", err.Code, err.Message)
			case tc.want != "" && err == nil:
				t.Errorf("allowed, want %s", tc.want)
			case tc.want != "" && err.Code != tc.want:
				t.Errorf("code = %s, want %s", err.Code, tc.want)
			}
		})
	}
}
