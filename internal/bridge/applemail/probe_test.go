package applemail

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/applemail/applemailtest"
)

func TestProbeHasNoMailContent(t *testing.T) {
	secrets := []string{
		"Venue deposit confirmation", "dana.reyes", "example.com", "sam.sender@northwind.example", "Sam Sender",
		"lease-signed.pdf", "probe-secret@mail.example.org", "Receipts", "INBOX", "Gmail",
		applemailtest.GmailAccount, applemailtest.OutlookAccount, "contoso", "The body mentions Fabrikam",
	}
	f := newFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) {
		md.AddMessage(applemailtest.Message{
			Labels: []string{"INBOX", "Receipts"}, MessageID: "probe-secret@mail.example.org",
			Subject: "Venue deposit confirmation", From: "sam.sender@northwind.example", FromName: "Sam Sender",
			To: []string{applemailtest.GmailAddress}, Attachments: []string{"lease-signed.pdf"},
			Body: "The body mentions Fabrikam.\r\n",
		})
	})
	report, err := f.b.Probe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	text := string(out)
	for _, s := range append(secrets, f.md.Dir, filepath.Dir(f.md.Dir), "/Users/", "/home/") {
		if strings.Contains(strings.ToLower(text), strings.ToLower(s)) {
			t.Errorf("the layout report contains %q; it must hold structure only", s)
		}
	}

	if report.MacOS != "27.2" || report.MailVersionDir != "V10" || report.UserVersion != 0 {
		t.Errorf("report header: %+v", report)
	}
	if !report.HasLabels || !report.HasRecipients || !report.HasAttachments || len(report.Missing) != 0 {
		t.Errorf("report flags: %+v", report)
	}
	if len(report.Differences) != 0 {
		t.Errorf("the macOS 26 fixture should match the pinned layout, got differences %v", report.Differences)
	}
	var messages *ProbeTable
	for i := range report.Tables {
		if report.Tables[i].Name == "messages" {
			messages = &report.Tables[i]
		}
	}
	if messages == nil {
		t.Fatal("no messages table in the report")
	}
	found := false
	for _, c := range messages.Columns {
		if c.Name == "date_received" && c.Type == "INTEGER" {
			found = true
		}
	}
	if !found {
		t.Errorf("messages.date_received INTEGER not reported: %+v", messages.Columns)
	}
}

func TestProbeReportsDifferences(t *testing.T) {
	f := newFixture(t, applemailtest.VariantMacOS15, func(md *applemailtest.MailDir) {
		md.Exec(`ALTER TABLE messages ADD COLUMN priority_score INTEGER`)
		md.Exec(`DROP TABLE labels`)
	})
	report, err := f.b.Probe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"labels: table not present", "message_global_data: no column message_id_header", "messages: new column priority_score"}
	if !reflect.DeepEqual(report.Differences, want) {
		t.Errorf("Differences = %v, want %v", report.Differences, want)
	}
	if report.Variant != VariantMacOS15 || !report.Supported || report.HasLabels {
		t.Errorf("report: %+v", report)
	}
}

func TestProbeDescribesAnUnknownLayout(t *testing.T) {
	// The layout report is how support for a new macOS gets added, so it must work exactly when
	// everything else refuses.
	f := newFixture(t, applemailtest.VariantMacOS26, nil)
	f.md.Exec(`ALTER TABLE messages RENAME COLUMN sender TO sender_address`)
	if _, err := f.b.Messages(ctx, bridge.ListQuery{}); !errors.Is(err, bridge.ErrUnsupported) {
		t.Fatalf("Messages: %v", err)
	}
	report, err := f.b.Probe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if report.Supported || report.Variant != "" || !reflect.DeepEqual(report.Missing, []string{"messages.sender"}) {
		t.Errorf("report: supported %v, variant %q, missing %v", report.Supported, report.Variant, report.Missing)
	}
	if !reflect.DeepEqual(report.Differences, []string{"messages: no column sender", "messages: new column sender_address"}) {
		t.Errorf("differences %v", report.Differences)
	}
}
