package view

import (
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// R-CUR-1 and R-CUR-2: the curated set reads with no problem and holds every view the requirement
// names.
func TestTheCuratedViews(t *testing.T) {
	curated, lists := Curated()
	s := Load(Source{Curated: curated, ShippedLists: lists})
	if len(s.Problems) > 0 {
		t.Fatal(s.Problems)
	}
	want := []string{
		"by year", "by month", "by week", "by sender", "by company", "from people", "newsletters", "promotions",
		"receipts", "subscriptions", "travel", "deliveries", "invitations", "attachments", "security",
		"developer notifications", "community and groups", "jobs and career", "product news",
		"waiting on a reply", "needs you", "unread", "vips",
	}
	for _, name := range want {
		v, ok := s.Get(name)
		if !ok {
			t.Errorf("there is no curated view %q", name)
			continue
		}
		if !v.Curated || v.About == "" {
			t.Errorf("%q: curated %v, about %q", name, v.Curated, v.About)
		}
	}
	if len(s.All()) != len(want) {
		t.Errorf("%d curated views, want %d", len(s.All()), len(want))
	}
	if dev, _ := s.List("dev"); !slices.Contains(dev, "github.com") || len(dev) < 30 {
		t.Errorf("the dev list = %v", dev)
	}
	// A list of your own with a shipped list's name adds to it.
	mine := Load(Source{Curated: curated, ShippedLists: lists, Lists: map[string][]string{"dev": {"ci.internal.example"}}})
	if dev, _ := mine.List("dev"); !slices.Contains(dev, "github.com") || !slices.Contains(dev, "ci.internal.example") {
		t.Errorf("dev with one of your own = %v", dev)
	}
	// views.skip hides one; the others stay.
	skipped := Load(Source{Curated: curated, ShippedLists: lists, Skip: []string{"Promotions"}})
	if _, ok := skipped.Get("promotions"); ok || len(skipped.All()) != len(want)-1 || len(skipped.Problems) > 0 {
		t.Errorf("skip: %d views, problems %v", len(skipped.All()), skipped.Problems)
	}
}

// R-CUR-4: what `sully view show` prints for a curated view works when pasted into the settings file,
// under the same name once the curated one is skipped, or under a new name.
func TestACuratedViewPastesBack(t *testing.T) {
	curated, lists := Curated()
	all := Load(Source{Curated: curated, ShippedLists: lists})
	for _, v := range all.All() {
		text := Format(v)
		pasted := Load(Source{Curated: curated, ShippedLists: lists, Skip: []string{v.Name}, Own: blocks(t, text)})
		if len(pasted.Problems) > 0 {
			t.Errorf("%q pasted back: %v\n%s", v.Name, pasted.Problems, text)
			continue
		}
		mine, ok := pasted.Get(v.Name)
		if !ok || mine.Curated {
			t.Errorf("%q pasted back is not a view of your own", v.Name)
			continue
		}
		mine.Curated = true
		if !reflect.DeepEqual(mine, v) {
			t.Errorf("%q pasted back reads differently:\n%+v\n%+v", v.Name, mine, v)
		}
		renamed := regexp.MustCompile(`(?m)^(name *= )"`).ReplaceAllString(text, `${1}"my `)
		if r := Load(Source{Curated: curated, ShippedLists: lists, Own: blocks(t, renamed)}); len(r.Problems) > 0 {
			t.Errorf("%q copied under a new name: %v\n%s", v.Name, r.Problems, renamed)
		} else if _, ok := r.Get("my " + v.Name); !ok {
			t.Errorf("%q copied under a new name is missing:\n%s", v.Name, renamed)
		}
	}
}

// An empty list matches no one: a view of @vip with nobody on the list shows nothing, not everything.
func TestAnEmptyListMatchesNoOne(t *testing.T) {
	s := Load(Source{
		Own:          blocks(t, "[[view]]\nname = \"vips\"\nfrom = [\"@vip\"]\nwhen = \"last 30d\"\n[[view]]\nname = \"not vips\"\nwhen = \"last 30d\"\n[view.except]\nfrom = [\"@vip\"]\n"),
		ShippedLists: map[string][]string{"vip": {}},
	})
	if len(s.Problems) > 0 {
		t.Fatal(s.Problems)
	}
	f := Facts{From: "boss@example.com", FromDomain: "example.com"}
	vips, _ := s.Resolve("vips")
	notVips, _ := s.Resolve("not vips")
	if vips.Match.Match(f) || !notVips.Match.Match(f) {
		t.Error("an empty list should match no one")
	}
}

// open = "waiting" looks at the person's own mail with no direction written: the message that waits
// for an answer is theirs.
func TestWaitingLooksAtYourOwnMail(t *testing.T) {
	s := load(t, "[[view]]\nname = \"w\"\nopen = \"waiting\"\n[[view]]\nname = \"n\"\nopen = \"needs-you\"\n")
	mine := Facts{From: "me@example.com", Sent: true, Open: OpenWaiting}
	w, _ := s.Resolve("w")
	n, _ := s.Resolve("n")
	if !w.Match.Match(mine) || n.Match.Match(Facts{Sent: true, Open: OpenNeedsYou}) {
		t.Error("waiting should show your own mail, and needs-you only mail you received")
	}
}

// The settings reference shows the curated views exactly as they ship.
func TestTheReferenceShowsTheCuratedViews(t *testing.T) {
	doc, err := os.ReadFile("../../maintainers/product/views.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(doc)
	start := strings.Index(text, "These are the curated views as they ship")
	if start < 0 {
		t.Fatal("the reference no longer introduces the curated views")
	}
	block := text[start:]
	block = block[strings.Index(block, "```toml")+len("```toml"):]
	block = block[:strings.Index(block, "```")]
	curated, _ := Curated()
	if shown := blocks(t, block); !reflect.DeepEqual(shown, curated) {
		t.Errorf("the reference shows %d curated views that differ from the %d sully ships; copy them from curated.toml", len(shown), len(curated))
	}
}

// Step 5: the seven families of the Gmail filter file are curated views, and three of them are new:
// community and groups, jobs and career, product news. Each new one reads its senders from a list
// sully ships, as developer notifications reads @dev. The keep list names senders whose mail always
// reaches the Inbox (school, messages from people sent through a social network, meeting and work-app
// notices, bank mail), so no family list may name one of them.
func TestTheFamilyLists(t *testing.T) {
	curated, lists := Curated()
	s := Load(Source{Curated: curated, ShippedLists: lists})
	family := map[string]string{"community and groups": "community", "jobs and career": "jobs", "product news": "product", "developer notifications": "dev"}
	owner := map[string]string{}
	for name, list := range family {
		v, ok := s.Get(name)
		if !ok {
			t.Errorf("there is no curated view %q", name)
			continue
		}
		if !strings.Contains(Format(v), "@"+list) {
			t.Errorf("%q does not read the @%s list:\n%s", name, list, Format(v))
		}
		entries, _ := s.List(list)
		if len(entries) < 5 {
			t.Errorf("the %s list has %d entries", list, len(entries))
		}
		for _, e := range entries {
			if other, dup := owner[e]; dup {
				t.Errorf("%q is in both the %s and the %s lists", e, other, list)
			}
			owner[e] = list
		}
	}
	keep, _ := s.List("keep")
	if len(keep) < 8 {
		t.Errorf("the keep list has %d entries", len(keep))
	}
	for _, e := range keep {
		if list, dup := owner[e]; dup {
			t.Errorf("%q is on the keep list and in the %s family", e, list)
		}
	}
}
