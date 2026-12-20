package brief

import (
	"context"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/recipe"
)

var hostRE = regexp.MustCompile(`(?i)(?:@|https?://)([a-z0-9.-]+)`)

// The sample mailbox is made up, and it must stay that way: every address and every link is on a
// domain kept for examples.
func TestSampleIsMadeUp(t *testing.T) {
	hosts := hostRE.FindAllStringSubmatch(string(sampleJSON), -1)
	if len(hosts) < 60 {
		t.Fatalf("found only %d addresses and links in the sample", len(hosts))
	}
	for _, m := range hosts {
		host := strings.ToLower(strings.TrimRight(m[1], "."))
		// The Code section knows the code hosts by their real domains, so the sample's code mail comes
		// from the one address GitHub sends its notifications from. Nothing else may be real.
		ok := m[0] == "@github.com" || m[0] == "notifications@github.com"
		for _, reserved := range []string{"example.com", "example.org", "example.net"} {
			if host == reserved || strings.HasSuffix(host, "."+reserved) {
				ok = true
			}
		}
		if !ok {
			t.Errorf("%q is not on a domain kept for examples", m[0])
		}
	}
}

func TestSampleMailbox(t *testing.T) {
	s, err := newSample(testEnd, config.Inbox{})
	if err != nil {
		t.Fatal(err)
	}
	if len(s.file.Accounts) != 2 || s.file.Accounts[0].Provider != "gmail" || s.file.Accounts[1].Provider != "outlook" {
		t.Errorf("accounts = %+v, want one Gmail and one Outlook account", s.file.Accounts)
	}
	if n := len(s.file.Messages); n < 55 || n > 70 {
		t.Errorf("the sample has %d messages, want about 60", n)
	}
	// Everything the lists point at is there.
	for _, l := range append(append([]sampleLoop(nil), s.file.NeedsYou...), s.file.WaitingOn...) {
		if _, ok := s.byID[l.Message]; !ok {
			t.Errorf("a conversation points at message %d, which is not in the sample", l.Message)
		}
	}
	for _, th := range s.file.Threads {
		if _, ok := s.byID[th.Latest]; !ok {
			t.Errorf("the conversation %q points at message %d, which is not in the sample", th.Subject, th.Latest)
		}
	}
	for _, p := range s.file.Purchases {
		if m, ok := s.byID[p.Message]; !ok || !tagged(m, "receipt") {
			t.Errorf("the amount for %s points at message %d, which is not a receipt in the sample", p.Merchant, p.Message)
		}
	}
	for _, l := range s.file.WaitingOn {
		if m := s.byID[l.Message]; m.Kind != "sent" || len(m.To) == 0 {
			t.Errorf("message %d is waited on but was not sent by the reader to someone", l.Message)
		}
	}

	d, err := s.Window(context.Background(), testEnd.Add(-sampleSpan), testEnd)
	if err != nil {
		t.Fatal(err)
	}
	if d.Total != 60 || d.Personal.Count != 16 || d.Bulk.Count != 42 || d.Sent.Count != 2 {
		t.Errorf("window: %d in all, %d from people, %d bulk, %d sent; want 60, 16, 42, 2", d.Total, d.Personal.Count, d.Bulk.Count, d.Sent.Count)
	}
	if d.Security.Count != 3 || d.Receipts.Count != 5 || d.Travel.Count != 3 || d.Deliveries.Count != 3 {
		t.Errorf("window: %d security, %d receipts, %d travel, %d deliveries", d.Security.Count, d.Receipts.Count, d.Travel.Count, d.Deliveries.Count)
	}
	if d.NewSendersCount != 5 || d.ThreadsMovedCount != 2 || len(d.AttachmentsReceived) != 5 || d.AttachmentsReceived[0].Kind != "image" {
		t.Errorf("window: %d new senders, %d conversations, attachments %+v", d.NewSendersCount, d.ThreadsMovedCount, d.AttachmentsReceived)
	}
	for i := 1; i < len(d.Bulk.Messages); i++ {
		if d.Bulk.Messages[i].Date.After(d.Bulk.Messages[i-1].Date) {
			t.Fatalf("the bulk list is not newest first at %d", i)
		}
	}
	for _, m := range d.Bulk.Messages {
		if !m.Bulk || m.Provider == "" || m.WebLink == "" {
			t.Fatalf("bulk message %d = %+v", m.ID, m)
		}
	}

	// An hour of the day holds an hour's mail, and a day long past holds none.
	hour, err := s.Window(context.Background(), testEnd.Add(-time.Hour), testEnd)
	if err != nil {
		t.Fatal(err)
	}
	if hour.Total != 0 {
		t.Errorf("the last hour holds %d messages, want none (the newest sample mail is 100 minutes old)", hour.Total)
	}
	old, err := s.Window(context.Background(), testEnd.Add(-60*24*time.Hour), testEnd.Add(-30*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if old.Total != 0 || old.Accounts[0].InInbox != 0 || len(old.Accounts) != 2 {
		t.Errorf("a month long past = %+v", old)
	}

	// The texts are cut where the caller says.
	ref, err := s.Ref(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	body, err := s.Body(context.Background(), ref, 12)
	if err != nil || body.Text != "Hi Casey,\n\nT" || !body.Truncated || len(body.Links) != 1 {
		t.Errorf("body = %+v, err = %v", body, err)
	}
	if _, err := s.Ref(context.Background(), 999); err == nil {
		t.Error("a message that is not in the sample has a reference")
	}

	// Waiting on: only what has waited long enough.
	if loops, _ := s.WaitingOnSince(context.Background(), 6*24*time.Hour, time.Time{}); len(loops) != 1 || loops[0].DaysWaiting != 8 {
		t.Errorf("waiting for six days or more = %+v", loops)
	}
	if renewals, _ := s.Renewals(context.Background(), 10*24*time.Hour); len(renewals) != 1 || renewals[0].Name != "StreamCo" {
		t.Errorf("renewals within ten days = %+v", renewals)
	}
}

// The sample has something for every section a recipe can turn on, so a preview shows each of them.
func TestSampleFeedsEverySection(t *testing.T) {
	s, err := newSample(testEnd, config.Inbox{})
	if err != nil {
		t.Fatal(err)
	}
	r, err := recipe.FromConfig(config.Default().Brief)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Collect(context.Background(), Sources{Recipe: r, Index: s, Mail: s, Purchases: s.purchases}, Window{Start: testEnd.Add(-sampleSpan), End: testEnd})
	if err != nil {
		t.Fatal(err)
	}
	for _, sec := range r.ModelSections() {
		if sec.Name == recipe.AtAGlance || sec.Name == recipe.Deadlines {
			continue // written from the other sections' mail
		}
		if _, ok := blockOf(b, sec.Name); !ok {
			t.Errorf("the sample has nothing for the section %q", sec.Name)
		}
	}
	for _, name := range []string{recipe.Money, recipe.Attachments, recipe.Newsletters, recipe.Code, recipe.Unsubscribe} {
		if sec := b.own[name]; sec == nil || len(sec.rows) == 0 {
			t.Errorf("the sample has nothing for the section %q, which sully writes", name)
		}
	}
	// Waiting on: message 21 was sent three and a half days ago, so its three-day wait ran out inside the
	// sample's day. Message 22's ran out days before it.
	waiting, _ := blockOf(b, recipe.WaitingOn)
	if len(waiting.entries) != 1 || waiting.entries[0].msg.sum.ID != 21 {
		t.Errorf("waiting-on entries = %+v, want message 21 alone", waiting.entries)
	}
	// Messages 22 and 23 are open conversations from before the window: no section may show them.
	for _, id := range []int64{22, 23} {
		if b.messageByID(id) != nil {
			t.Errorf("message %d is from before the window, and is in the brief's input", id)
		}
	}
	if listed, read := b.Messages(); listed < 25 || read < 15 {
		t.Errorf("the sample gives %d messages, %d of them read", listed, read)
	}
	if len(b.Flagged) != 2 {
		t.Errorf("flagged = %+v, want the two messages that try to give orders", b.Flagged)
	}
	if len(b.Purchases) != 4 {
		t.Errorf("purchases = %d", len(b.Purchases))
	}
}

// The sample is seen from the moment the preview runs: the same day of mail, whenever that is.
func TestSampleMovesWithTheClock(t *testing.T) {
	for _, now := range []time.Time{testEnd, time.Date(2027, 3, 14, 17, 45, 0, 0, time.UTC), time.Date(2028, 2, 29, 0, 5, 0, 0, pst)} {
		s, err := newSample(now, config.Inbox{})
		if err != nil {
			t.Fatal(err)
		}
		d, err := s.Window(context.Background(), now.Add(-sampleSpan), now)
		if err != nil {
			t.Fatal(err)
		}
		if d.Total != 60 {
			t.Errorf("seen from %s: %d messages", now, d.Total)
		}
	}
}

func TestSampleThatCannotBeRead(t *testing.T) {
	good := sampleJSON
	defer func() { sampleJSON = good }()
	for name, broken := range map[string]string{
		"not JSON":            `{"messages": [`,
		"a field of its own":  `{"messages": [], "shade": "blue"}`,
		"a number used twice": `{"accounts": [{"account": "a@example.com", "provider": "gmail"}], "messages": [{"id": 1, "account": "a@example.com"}, {"id": 1, "account": "a@example.com"}]}`,
		"an unknown account":  `{"accounts": [], "messages": [{"id": 1, "account": "a@example.com"}]}`,
	} {
		sampleJSON = []byte(broken)
		if _, err := newSample(testEnd, config.Inbox{}); err == nil || !strings.Contains(err.Error(), "the sample mailbox that ships with sully") {
			t.Errorf("%s: err = %v", name, err)
		}
		if _, err := Run(context.Background(), Deps{Config: config.Default()}, Options{Now: testEnd, Preview: true}); err == nil {
			t.Errorf("%s: a preview was written from a sample that cannot be read", name)
		}
	}
}

func TestWithNotice(t *testing.T) {
	got := withNotice("# Title\nA line.\n\n## Section\n", "*Note.*")
	if want := "# Title\n\n*Note.*\n\nA line.\n\n## Section\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := withNotice("No title here.", "*Note.*"); got != "*Note.*\n\nNo title here." {
		t.Errorf("got %q", got)
	}
}

// The preview takes the shape of the person's Inbox setting (R-BRIEF-2), never their accounts: none
// has the rule, all of them have it, or some do. It reads the settings only, never the index.
func TestPreviewInboxFollowsTheSettingsShape(t *testing.T) {
	for _, tc := range []struct {
		name  string
		use   []string
		bulk  []string
		shape []string
	}{
		{name: "no rule anywhere", bulk: nil, shape: nil},
		{name: "a blank entry is no rule", bulk: []string{" "}, shape: nil},
		{name: "every account in use", use: []string{"dana@example.com", "dana@contoso.example"}, bulk: []string{"DANA@example.com", "dana@contoso.example"},
			shape: []string{"casey@example.com", "casey@contoso.example.com"}},
		{name: "some accounts in use", use: []string{"dana@example.com", "dana@contoso.example"}, bulk: []string{"dana@example.com"},
			shape: []string{"casey@example.com"}},
		{name: "every account found, so sully can't tell", bulk: []string{"dana@example.com"}, shape: []string{"casey@example.com"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.Default()
			cfg.Accounts.Use, cfg.Inbox.Bulk = tc.use, tc.bulk
			if got := previewInbox(cfg).Bulk; !slices.Equal(got, tc.shape) {
				t.Errorf("the preview's inbox.bulk = %q, want %q", got, tc.shape)
			}
		})
	}
}

// In the sample, bulk mail on an account with the rule skipped the Inbox and the rest is in it, so the
// numbers the brief gives fit its words.
func TestSampleInboxFollowsTheRule(t *testing.T) {
	for _, tc := range []struct {
		name string
		bulk []string
		want map[string][2]int // in the Inbox, skipped it
	}{
		{"none", nil, map[string][2]int{"casey@example.com": {47, 0}, "casey@contoso.example.com": {11, 0}}},
		{"all", []string{"casey@example.com", "casey@contoso.example.com"}, map[string][2]int{"casey@example.com": {9, 38}, "casey@contoso.example.com": {7, 4}}},
		{"some", []string{"casey@example.com"}, map[string][2]int{"casey@example.com": {9, 38}, "casey@contoso.example.com": {11, 0}}},
	} {
		s, err := newSample(testEnd, config.Inbox{Bulk: tc.bulk})
		if err != nil {
			t.Fatal(err)
		}
		d, err := s.Window(context.Background(), testEnd.Add(-sampleSpan), testEnd)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string][2]int{}
		for _, a := range d.Accounts {
			got[a.Account] = [2]int{a.InInbox, a.SkippedInbox}
			if a.InboxUnknown != 0 {
				t.Errorf("%s: the sample knows where all its mail is, yet %d is not known", tc.name, a.InboxUnknown)
			}
		}
		if !maps.Equal(got, tc.want) {
			t.Errorf("%s: in the Inbox, skipped it = %v, want %v", tc.name, got, tc.want)
		}
	}
}
