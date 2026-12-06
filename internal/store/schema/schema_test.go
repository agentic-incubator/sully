package schema

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Everything below is made up.

func TestStripReplyPrefixes(t *testing.T) {
	for in, want := range map[string]string{
		"Re: Kitchen remodel quote":      "Kitchen remodel quote",
		"RE: Fwd:  re: Paint colours":    "Paint colours",
		"FW: Offsite planning":           "Offsite planning",
		"AW: SV: Angebot Nr. 12":         "Angebot Nr. 12",
		"Regarding the lease":            "Regarding the lease",
		"Awesome news":                   "Awesome news",
		"Re:":                            "",
		"":                               "",
		"  Lunch on  Friday?  ":          "Lunch on  Friday?",
		"Fwd:Re:Statement of work (Re:)": "Statement of work (Re:)",
		"Ré: not a prefix":               "Ré: not a prefix",
	} {
		if got := StripReplyPrefixes(in); got != want {
			t.Errorf("StripReplyPrefixes(%q) = %q, want %q", in, got, want)
		}
		// Threading compares the same text, lowercased and with single spaces.
		if got, want := NormalizeSubject(in), strings.ToLower(strings.Join(strings.Fields(want), " ")); got != want {
			t.Errorf("NormalizeSubject(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestHeaderOfKey(t *testing.T) {
	for key, want := range map[string]string{
		"a1@example.org":      "a1@example.org",
		NoIDPrefix + "17":     "",
		NoIDPrefix:            "",
		"":                    "",
		"noid@example.org":    "noid@example.org",
		"x" + NoIDPrefix + "": "x" + NoIDPrefix,
	} {
		if got := HeaderOfKey(key); got != want {
			t.Errorf("HeaderOfKey(%q) = %q, want %q", key, got, want)
		}
	}
}

func TestVectorBlobRoundTrip(t *testing.T) {
	v := []int8{0, 1, -1, 127, -128, 64, -64}
	blob := VectorBlob(v)
	if len(blob) != len(v) || blob[2] != 0xff || blob[4] != 0x80 {
		t.Errorf("VectorBlob(%v) = %v", v, blob)
	}
	if got := BlobVector(blob); !slices.Equal(got, v) {
		t.Errorf("BlobVector(VectorBlob(%v)) = %v", v, got)
	}
	if len(VectorBlob(nil)) != 0 || len(BlobVector(nil)) != 0 {
		t.Error("an empty vector must stay empty")
	}
}

func TestHeaderBulk(t *testing.T) {
	bare := HeaderBulk("")
	if strings.Contains(bare, ".") || !strings.HasPrefix(bare, "(list_id <> ''") {
		t.Errorf("HeaderBulk(\"\") = %s", bare)
	}
	for _, alias := range []string{"m", "wm", "msg_2"} {
		got := HeaderBulk(alias)
		// The same condition, with every column behind the alias.
		if want := strings.NewReplacer("list_id", alias+".list_id", "list_unsubscribe", alias+".list_unsubscribe",
			"precedence", alias+".precedence", "auto_submitted", alias+".auto_submitted").Replace(bare); got != want {
			t.Errorf("HeaderBulk(%q) =\n%s\nwant\n%s", alias, got, want)
		}
	}
	if !strings.HasPrefix(bare, "(") || !strings.HasSuffix(bare, ")") {
		t.Error("the condition must be wrapped, so NOT and AND apply to all of it")
	}
	// An alias is a name from sully's own source. Anything else never reaches a database.
	for _, bad := range []string{"m.x", "m ", "m;", "m--", "m'", "é", "m) OR 1=1"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("HeaderBulk(%q) must refuse the alias", bad)
				}
			}()
			_ = HeaderBulk(bad)
		}()
	}
}

func TestPresentAndPutAside(t *testing.T) {
	if strings.ContainsAny(ElsewherePath, `'"\`) {
		t.Fatalf("ElsewherePath %q is written into SQL text as it is, so it must hold no quote", ElsewherePath)
	}
	for alias, column := range map[string]string{"": "folder_id", "m": "m.folder_id", "wm": "wm.folder_id"} {
		list := ` (SELECT id FROM folder WHERE path = '(elsewhere)')`
		if got, want := Present(alias), column+` NOT IN`+list; got != want {
			t.Errorf("Present(%q) = %s, want %s", alias, got, want)
		}
		if got, want := PutAside(alias), column+` IN`+list; got != want {
			t.Errorf("PutAside(%q) = %s, want %s", alias, got, want)
		}
	}
	for _, f := range []func(string) string{Present, PutAside} {
		func() {
			defer func() {
				if recover() == nil {
					t.Error("an alias that is not a plain name must be refused")
				}
			}()
			_ = f("m) OR 1=1 --")
		}()
	}
}

func TestStatementPieces(t *testing.T) {
	if got := Lines("SELECT 1", "FROM message", "WHERE id = ?"); got != "SELECT 1\nFROM message\nWHERE id = ?" {
		t.Errorf("Lines = %q", got)
	}
	if got := Lines(); got != "" {
		t.Errorf("Lines() = %q", got)
	}
	for n, want := range map[int]string{-1: "", 0: "", 1: "?", 3: "?,?,?"} {
		if got := Marks(n); got != want {
			t.Errorf("Marks(%d) = %q, want %q", n, got, want)
		}
	}
	if BoolInt(true) != 1 || BoolInt(false) != 0 {
		t.Error("BoolInt must give 1 for yes and 0 for no")
	}
}

// The package is safe for a reader of the index to import only as long as it can reach nothing: no
// database, no file, no network, and nothing else of sully's.
func TestPackageReachesNothing(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		checked++
		for _, imp := range file.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			if path != "strings" {
				t.Errorf("%s imports %q: this package may import nothing but strings", name, path)
			}
		}
	}
	if checked == 0 {
		t.Error("no source file was checked; is the test running in the package's folder?")
	}
}
