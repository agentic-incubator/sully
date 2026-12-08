package brief

import (
	"strings"
	"testing"
)

// The model's columns come back in the fixed order, whatever order it wrote them in, and a column
// empty in every row is left out.
func TestTableColumnsInTheirOrder(t *testing.T) {
	cols := headingColumns("| Link | What | **Date** | From | Notes |")
	r := rowFrom(`| [open](#m1) | the deposit | Mon 7 Dec | Dana | a \| b | extra |`, cols)
	want := row{colWhen: "Mon 7 Dec", colWho: "Dana", colWhat: `the deposit · a \| b · extra`, colLink: "[open](#m1)"}
	if r != want {
		t.Errorf("row = %q\nwant  %q", r, want)
	}
	var out strings.Builder
	writeTable(&out, []row{r}, 0)
	if got := out.String(); got != "| When | Who | What | Link |\n| --- | --- | --- | --- |\n| Mon 7 Dec | **Dana** | the deposit · a \\| b · extra | [open](#m1) |\n" {
		t.Errorf("table:\n%s", got)
	}
	// A short row leaves its last cells empty; nothing is lost from a long one.
	if r := rowFrom("| Sam |", headingColumns("| Who | What | Link |")); r != (row{colWho: "Sam"}) {
		t.Errorf("short row = %q", r)
	}
}

// A bullet the model wrote in place of a row becomes a row: bold lead to Who (or When, for a date),
// links to Link.
func TestBulletBecomesARow(t *testing.T) {
	for text, want := range map[string]row{
		"**Dana Reyes** (Gmail, VIP): the deposit by Mon 7 Dec. [open](#m1)": {colWho: "**Dana Reyes** (Gmail, VIP)", colWhat: "the deposit by Mon 7 Dec.", colLink: "[open](#m1)"},
		"**Thu 10 Dec, 14:00**: Q1 sign-off (Riley)":                         {colWhen: "Thu 10 Dec, 14:00", colWhat: "Q1 sign-off (Riley)"},
		"plain words with a | bar":                                           {colWhat: `plain words with a \| bar`},
	} {
		if got := rowFromBullet(text); got != want {
			t.Errorf("rowFromBullet(%q) = %q\nwant %q", text, got, want)
		}
	}
}

// A list folded away whole is its "and N more" and a table with no row in view.
func TestTableFoldedWhole(t *testing.T) {
	var out strings.Builder
	writeTable(&out, []row{{colWho: "A", colCount: "2"}, {colWho: "B", colCount: "1"}}, foldAll)
	want := "- and 2 more\n\n| Who | Count |\n| --- | ---: |\n| **A** | 2 |\n| **B** | 1 |\n"
	if out.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", out.String(), want)
	}
}

// Two calls that both saw a message list it once, in a table as in a list.
func TestRowsJoinedOnce(t *testing.T) {
	r := testRecipe(t, nil)
	b := testBundle(t, r)
	one := "## Needs you\n| Who | What | Link |\n|---|---|---|\n| Dana | the deposit | [open](#m1) |\n"
	two := "## Needs you\n| What | Who | Link |\n|---|---|---|\n| again | Dana | [open](#m1) |\n| the plan | Riley | [open](#m2) |\n"
	md := stitch(b, r, []string{one, two}, testEnd)
	if strings.Count(md, "**Dana**") != 1 || !strings.Contains(md, "| **Riley** | the plan |") || !strings.Contains(md, "## Needs you (2)") {
		t.Errorf("got:\n%s", md)
	}
}
