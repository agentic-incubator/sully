package main

import (
	"encoding/json"
	"strings"
	"testing"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
)

// `sully embed --check` says, per account, how much text is on this computer, without asking Mail or
// preparing anything; `--recheck` prepares again the mail that was prepared from its subject alone.
func TestEmbedCheckAndRecheck(t *testing.T) {
	w := newWorld(t)
	w.threeMessages()
	w.deliver(mail{subject: "not downloaded", received: lastNovember, absent: true})
	w.ok("sync")

	var views []textCheckView
	res := w.ok("embed", "--check", "--json")
	if err := json.Unmarshal([]byte(res.stdout), &views); err != nil {
		t.Fatalf("embed --check --json: %v\n%s", err, res.stdout)
	}
	if len(views) != 1 || views[0].Messages != 4 || views[0].OnComputer != 3 || views[0].NotDownloaded != 1 || views[0].Prepared != 0 {
		t.Errorf("embed --check --json = %+v", views)
	}
	res = w.ok("embed", "--check")
	for _, want := range []string{"NOT DOWNLOADED", "1 (25%)", "decides for itself", "fetch_from_mail"} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("embed --check does not say %q:\n%s", want, res.stdout)
		}
	}
	// Neither of these makes Apple Mail download older messages' text.
	for _, wrong := range []string{"Download Attachments", "Synchronize"} {
		if strings.Contains(res.stdout, wrong) {
			t.Errorf("embed --check points at %q, which does not download the text:\n%s", wrong, res.stdout)
		}
	}
	if n := w.requests()[scripts.Body]; n != 0 {
		t.Errorf("embed --check asked Mail for %d messages' text", n)
	}
	for _, args := range [][]string{{"embed", "--check", "--limit", "2"}, {"embed", "--recheck", "--limit", "2"}} {
		if res := w.sully(args...); res.code != exitUsage {
			t.Errorf("sully %v: exit %d, want a usage error", args, res.code)
		}
	}

	// By default only what is on this computer is read: the fourth is prepared from its subject.
	m := newModels(t)
	w.settings(searchAt(m.url))
	res = w.ok("embed")
	if !strings.Contains(res.stdout, "1 message had no text on this computer, so it was prepared from the subject") {
		t.Errorf("embed did not say what it prepared from the subject:\n%s", res.stdout)
	}
	if n := w.requests()[scripts.Body]; n != 0 {
		t.Errorf("embed asked Mail for %d messages' text with fetch_from_mail off", n)
	}
	if res := w.ok("embed", "--check", "--json"); !strings.Contains(res.stdout, `"subject_only": 1`) && !strings.Contains(res.stdout, `"subject_only":1`) {
		t.Errorf("embed --check after embed:\n%s", res.stdout)
	}
	if res := w.sully("doctor"); !strings.Contains(res.stdout, "prepared from the subject alone") {
		t.Errorf("doctor does not mention mail prepared from the subject:\n%s", res.stdout)
	}

	// --recheck with the text still not here changes nothing; with fetch_from_mail on, Mail is asked.
	res = w.ok("embed", "--recheck", "--json")
	if v := w.parse("embed --recheck --json", res.stdout); v["rechecked"] != nil && v["rechecked"] != float64(0) {
		t.Errorf("embed --recheck with the text still missing = %v", v)
	}
	w.settings(searchAt(m.url) + "fetch_from_mail = true\n")
	res = w.ok("embed", "--recheck")
	if !strings.Contains(res.stdout, "Prepared 1 message again") {
		t.Errorf("embed --recheck with fetch_from_mail:\n%s", res.stdout)
	}
	if n := w.requests()[scripts.Body]; n != 1 {
		t.Errorf("embed --recheck asked Mail for %d messages' text, want 1", n)
	}
	w.noTextInTheIndex()
}
