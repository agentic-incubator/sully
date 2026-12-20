package brief

import (
	"context"
	"strings"
	"testing"

	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/query"
)

// The line under the title says how much mail came and how much of it is in the Inbox, in words that
// follow the person's choice for each account (R-BRIEF-2): sully never assumes the mail is there, and
// says nothing about filing.
func TestTheSummaryFollowsTheInboxChoice(t *testing.T) {
	accounts := func(unknown int) []query.AccountCount {
		return []query.AccountCount{
			{Account: me, Provider: "gmail", Received: 30, Bulk: 24, InInbox: 8, SkippedInbox: 20, InboxUnknown: unknown},
			{Account: meWork, Provider: "outlook", Received: 10, Sent: 2, Bulk: 4, InInbox: 4, SkippedInbox: 3},
		}
	}
	const head = "42 messages in 2 accounts, Fri 06:00 to Sat 06:00 (PST). "
	for _, tc := range []struct {
		name    string
		bulk    []string
		unknown int
		want    string
	}{
		{name: "no account has the rule", want: head + "12 still in the Inbox."},
		{name: "every account has the rule", bulk: []string{me, meWork}, want: head + "12 in the Inbox, 23 skipped it."},
		{name: "one account has the rule", bulk: []string{me}, want: head + "12 in the Inbox; 20 skipped it on " + me + "."},
		{name: "the rule's account is named whatever its case", bulk: []string{"Casey@Example.com"}, want: head + "12 in the Inbox; 20 skipped it on " + me + "."},
		// Part of the span is from before the index noted who reached the Inbox: sully gives no count
		// of what skipped it rather than a short one.
		{name: "not all of it is known", bulk: []string{me, meWork}, unknown: 2, want: head + "12 in the Inbox."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := Bundle{Start: testStart, End: testEnd, Inbox: config.Inbox{Bulk: tc.bulk},
				Data: query.WindowData{Total: 42, Accounts: accounts(tc.unknown), Personal: query.MessageList{Count: 1}}}
			st := &stitcher{b: b, r: testRecipe(t, nil), now: testEnd}
			if got := st.summary(); got != tc.want {
				t.Errorf("summary =\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}

// The step's "done when": `sully brief preview` writes the new layout from the sample mailbox for each
// of the three Inbox choices. The line on top follows the choice, and nothing is said about filing.
func TestThePreviewForEachInboxChoice(t *testing.T) {
	const head = "60 messages in 2 accounts, Fri 06:00 to Sat 06:00 (PST). "
	for _, tc := range []struct {
		name string
		use  []string
		bulk []string
		want string
	}{
		{"leave every Inbox alone", nil, nil, head + "58 still in the Inbox."},
		{"a rule on every account", []string{"dana@example.com", "dana@contoso.example"}, []string{"dana@example.com", "dana@contoso.example"},
			head + "16 in the Inbox, 42 skipped it."},
		{"a rule on some accounts", []string{"dana@example.com", "dana@contoso.example"}, []string{"dana@example.com"},
			head + "20 in the Inbox; 38 skipped it on casey@example.com."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.Default()
			cfg.Brief.OutputDir = t.TempDir()
			cfg.Accounts.Use, cfg.Inbox.Bulk = tc.use, tc.bulk
			res, err := Preview(context.Background(), Deps{Config: cfg, Model: &fakeModel{answers: []string{sampleAnswer(t)}}}, Options{Now: testEnd})
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(res.Markdown, "\n"+tc.want+"\n") {
				t.Errorf("the preview's line on top is not\n%s\nin\n%s", tc.want, res.Markdown)
			}
			for _, text := range []string{res.Markdown, res.Full, res.HTML} {
				if strings.Contains(strings.ToLower(text), "filed") {
					t.Errorf("the preview still talks about filing:\n%s", text)
				}
			}
			for _, address := range append(tc.use, tc.bulk...) {
				if strings.Contains(res.Full, address) {
					t.Errorf("the preview shows %s from the settings: it is written from made-up mail only", address)
				}
			}
		})
	}
}
