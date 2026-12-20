package main

import (
	"strings"
	"testing"
)

// `sully brief preview` shows the 0.2.0 layout on the made-up mailbox for each of the three Inbox
// choices (plan step 7): the line on top follows inbox.bulk, nothing is said about filing, a section
// with a view ends with the command that opens it, and a view put in the brief stands in its place.
func TestBriefPreviewForEachInboxChoice(t *testing.T) {
	const view = "\n[[view]]\nname = \"school\"\nfrom = [\"*@school.example.org\"]\nbrief = true\n"
	const accounts = "\n[accounts]\nuse = [\"dana@example.com\", \"dana@contoso.example\"]\n"
	for _, tc := range []struct{ name, inbox, want string }{
		{"leave every Inbox alone", "", "58 still in the Inbox."},
		{"a rule on every account", "\n[inbox]\nbulk = [\"dana@example.com\", \"dana@contoso.example\"]\n", "16 in the Inbox, 42 skipped it."},
		{"a rule on some accounts", "\n[inbox]\nbulk = [\"dana@example.com\"]\n", "20 in the Inbox; 38 skipped it on casey@example.com."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, _, _ := briefing(t, accounts+tc.inbox+view)
			res := w.ok("brief", "preview", "--print")
			for _, want := range []string{tc.want, "All of it: `sully view receipts`", "## School", "`sully view school`"} {
				if !strings.Contains(res.stdout, want) {
					t.Errorf("the preview does not say %q:\n%s", want, res.stdout)
				}
			}
			if strings.Contains(strings.ToLower(res.stdout), "filed") || strings.Contains(res.stdout, "dana@") {
				t.Errorf("the preview talks about filing, or shows an address from the settings:\n%s", res.stdout)
			}
		})
	}
}

// A settings file from 0.1.1 that skips the Filed section still works, with step 6's notice, and
// `sully brief sections` neither lists Filed nor counts it as skipped. Setting it again is refused in
// plain words.
func TestTheOldFiledSectionIsRetired(t *testing.T) {
	w, _, _ := briefing(t, "skip = [\"filed\", \"travel\"]\n")
	res := w.ok("brief", "sections")
	if strings.Contains(strings.ToLower(res.stdout), "filed  (") || !strings.Contains(res.stderr, `"filed" section in [brief]`) {
		t.Errorf("brief sections with an old skip of filed:\nstdout:\n%s\nstderr:\n%s", res.stdout, res.stderr)
	}
	if v := w.object(exitOK, "brief", "sections", "--json"); path(t, v, "skipped", 0) != "travel" || path(t, v, "problem") != "" {
		t.Errorf("brief sections --json: %v", v)
	}
	if set := w.sully("config", "set", "brief.skip", "filed"); set.code == exitOK || !strings.Contains(set.stderr, "Filed left the brief in 0.2.0") {
		t.Errorf("config set brief.skip filed: exit %d, %q", set.code, set.stderr)
	}
}
