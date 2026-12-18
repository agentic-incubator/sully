package config

import (
	"reflect"
	"strings"
	"testing"
)

// R-SETUP-1: [inbox] bulk names the accounts whose bulk mail the person chose to keep out of the
// Inbox with their own filter or rule. Every other account is "leave the Inbox alone". sully reads the
// choice; it never sets up a filter itself.
func TestInboxSetting(t *testing.T) {
	c, err := Parse([]byte("[inbox]\nbulk = [\"dana@example.com\", \"dana.reyes@contoso.example\"]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"dana@example.com", "dana.reyes@contoso.example"}; !reflect.DeepEqual(c.Inbox.Bulk, want) {
		t.Errorf("inbox.bulk = %v, want %v", c.Inbox.Bulk, want)
	}
	if !c.Inbox.HidesBulk("Dana@Example.com") || c.Inbox.HidesBulk("dana@fabrikam.example") {
		t.Error("HidesBulk should match the listed accounts only, whatever their case")
	}

	// The default leaves every Inbox alone.
	if d := Default(); len(d.Inbox.Bulk) != 0 || d.Inbox.HidesBulk("dana@example.com") {
		t.Errorf("default inbox.bulk = %v, want none", d.Inbox.Bulk)
	}

	// It is set whole, with commas, like accounts.use, and reads back the same.
	d := Default()
	if err := d.Set("inbox.bulk", "dana@example.com, dana.reyes@contoso.example"); err != nil {
		t.Fatal(err)
	}
	if got, err := d.Get("inbox.bulk"); err != nil || got != "dana@example.com,dana.reyes@contoso.example" {
		t.Errorf("Get(inbox.bulk) = %q, %v", got, err)
	}
	// Setting it again without an account takes that account out: there is no separate unset.
	if err := d.Set("inbox.bulk", "dana@example.com"); err != nil || d.Inbox.HidesBulk("dana.reyes@contoso.example") {
		t.Errorf("setting the list again kept the account it left out (%v)", err)
	}
}

// Decided 18 December 2026: there is no "everything" choice. A settings file that still has one is
// refused with a message that names it, like any setting sully does not know.
func TestInboxEverythingIsRefused(t *testing.T) {
	_, err := Parse([]byte("[inbox]\neverything = [\"dana@example.com\"]\n"))
	if err == nil || !strings.Contains(err.Error(), "inbox.everything") {
		t.Errorf("an inbox.everything line should be refused by name, got %v", err)
	}
	c := Default()
	if err := c.Set("inbox.everything", "dana@example.com"); err == nil {
		t.Error("Set(inbox.everything) should fail")
	}
}

// The choice survives a save and a load: Marshal writes [inbox] like every other section.
func TestInboxSettingIsSaved(t *testing.T) {
	c := Default()
	if err := c.Set("inbox.bulk", "dana@example.com"); err != nil {
		t.Fatal(err)
	}
	data, err := Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	back, err := Parse(data)
	if err != nil {
		t.Fatalf("%v\n%s", err, data)
	}
	if !back.Inbox.HidesBulk("dana@example.com") {
		t.Errorf("inbox.bulk was lost on saving:\n%s", data)
	}
}
