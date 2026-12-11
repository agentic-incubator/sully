package config

import (
	"path/filepath"
	"strings"
	"testing"
)

const viewSettings = `
[calendar]
week_starts = "sunday"

[views]
skip = ["promotions"]

[lists]
vip = ["boss@example.com", "*@family.example"]
dev = "ci.internal.example"

[[view]]
name = "school"
from = ["@vip", "*@school.example.org"]
when = "this month"

[view.except]
subject = ["*lunch menu*"]

[[view]]
name = "broken"
form = "typo@example.com"
`

// R-VIEW-6: a view with a mistake does not stop the settings from loading.
func TestViewsLoadEvenWhenOneIsBroken(t *testing.T) {
	c, err := Parse([]byte(viewSettings))
	if err != nil {
		t.Fatalf("a broken view stopped the settings from loading: %v", err)
	}
	if len(c.View) != 2 || c.View[0]["name"] != "school" || c.View[1]["form"] != "typo@example.com" {
		t.Errorf("views = %v", c.View)
	}
	if strings.Join(c.Views.Skip, ",") != "promotions" {
		t.Errorf("views.skip = %v", c.Views.Skip)
	}
	if strings.Join(c.Lists["vip"], ",") != "boss@example.com,*@family.example" || strings.Join(c.Lists["dev"], ",") != "ci.internal.example" {
		t.Errorf("lists = %v", c.Lists)
	}
}

func TestViewsWithOneBracketAreAProblemNotAFailure(t *testing.T) {
	c, err := Parse([]byte("[view]\nname = \"school\"\nfrom = \"a@example.org\"\n"))
	if err != nil {
		t.Fatalf("one bracket stopped sully: %v", err)
	}
	if len(c.ViewProblems) != 1 || !strings.Contains(c.ViewProblems[0], "[[view]]") {
		t.Errorf("problems = %q", c.ViewProblems)
	}
}

// Saving a setting keeps every view, the calendar, the lists and views.skip.
func TestSaveKeepsViewsAndTheCalendar(t *testing.T) {
	c, err := Parse([]byte(viewSettings))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Set("calendar.work_days", "sun-thu"); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "config.toml")
	if err := SaveFile(p, c); err != nil {
		t.Fatal(err)
	}
	back, err := LoadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if back.Calendar.WeekStarts != "sunday" || back.Calendar.WorkDays != "sun-thu" {
		t.Errorf("calendar after a save = %+v", back.Calendar)
	}
	if len(back.View) != 2 || back.View[0]["name"] != "school" || back.View[1]["form"] != "typo@example.com" {
		t.Errorf("views after a save = %v", back.View)
	}
	if except, ok := back.View[0]["except"].(map[string]any); !ok || except["subject"] == nil {
		t.Errorf("[view.except] after a save = %v", back.View[0]["except"])
	}
	if strings.Join(back.Views.Skip, ",") != "promotions" || len(back.Lists["vip"]) != 2 {
		t.Errorf("views.skip %v, lists %v after a save", back.Views.Skip, back.Lists)
	}
}

func TestViewsSkipIsASetting(t *testing.T) {
	c := Default()
	if err := c.Set("views.skip", "promotions, developer notifications"); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.Get("views.skip"); got != "promotions,developer notifications" {
		t.Errorf("views.skip = %q", got)
	}
}
