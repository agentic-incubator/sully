package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/applemail"
)

var bridgeCommand = command{
	name: "bridge",
	usage: []usageLine{
		{"bridge status [--json]", "check that sully can read and move mail in your mail app"},
		{"bridge probe [--out FILE]", "write a layout report of the mail app's index (no mail)"},
		{"bridge install", "for Thunderbird, in 0.3; Apple Mail needs nothing installed"},
	},
	notes: "`bridge status` changes nothing and never opens your mail app. It exits with 1 when a check fails.\n" +
		"`bridge probe` helps sully support a new macOS version: the report lists table and column names only.\n" +
		"Without --out it is written to sully-probe.txt in your home folder.\n",
	run: runBridge,
}

func runBridge(ctx context.Context, a *app, args []string) error {
	fs := a.flags()
	asJSON := fs.Bool("json", false, "")
	out := fs.String("out", "", "")
	words, err := a.parse(fs, args)
	if err != nil {
		return err
	}
	if len(words) != 1 {
		return usagef("say which: status, probe or install")
	}
	switch words[0] {
	case "status":
		return bridgeStatus(ctx, a, *asJSON)
	case "probe":
		return bridgeProbe(ctx, a, *out)
	case "install":
		a.out("There is nothing to install for Apple Mail: it needs two permissions instead, and `sully bridge status` checks them.\n" +
			"`sully bridge install` is for the Thunderbird add-on, which arrives in sully 0.3.\n")
		return nil
	}
	return usagef("%q is not something `sully bridge` knows: use status, probe or install", words[0])
}

func bridgeStatus(ctx context.Context, a *app, asJSON bool) error {
	mail, err := a.bridge()
	if err != nil {
		return err
	}
	doctor, ok := mail.(bridge.Doctor)
	if !ok {
		return fmt.Errorf("sully has no checks for %s yet", clientName(mail.Client()))
	}
	return reportChecks(a, viewOf(doctor.Doctor(ctx)), asJSON)
}

// prober is a bridge that can describe the layout of the mail app's index.
type prober interface {
	Probe(ctx context.Context) (applemail.ProbeReport, error)
}

func bridgeProbe(ctx context.Context, a *app, out string) error {
	mail, err := a.bridge()
	if err != nil {
		return err
	}
	p, ok := mail.(prober)
	if !ok {
		return fmt.Errorf("sully has no layout report for %s", clientName(mail.Client()))
	}
	report, err := p.Probe(ctx)
	if err != nil {
		return err
	}
	if out == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return fmt.Errorf("could not find your home folder (%w). Say where to write the report with --out FILE", err)
		}
		out = filepath.Join(home, "sully-probe.txt")
	}
	if err := os.WriteFile(out, []byte(probeText(mail.Client(), report)), 0o600); err != nil {
		return fmt.Errorf("could not write the report: %w. Choose another place with --out FILE", err)
	}
	a.out("Wrote the layout report to %s\nIt contains table and column names only: no messages, names, addresses or subjects.\n", out)
	return nil
}

// probeText lays the report out for a person to read before they share it.
func probeText(client string, r applemail.ProbeReport) string {
	yesNo := func(b bool) string {
		if b {
			return "yes"
		}
		return "no"
	}
	list := func(items []string) string {
		if len(items) == 0 {
			return "  none\n"
		}
		return "  " + strings.Join(items, "\n  ") + "\n"
	}
	var sb strings.Builder
	sb.WriteString("sully layout report\n")
	sb.WriteString("This file lists table and column names from the mail app's index, so that sully can support\n")
	sb.WriteString("this version. It holds no mail: no messages, names, addresses, subjects, counts or file paths.\n\n")
	fmt.Fprintf(&sb, "sully version:        %s\n", version)
	fmt.Fprintf(&sb, "mail app:             %s\n", clientName(client))
	fmt.Fprintf(&sb, "macOS:                %s\n", orUnknown(r.MacOS))
	fmt.Fprintf(&sb, "mail data folder:     %s\n", orUnknown(r.MailVersionDir))
	fmt.Fprintf(&sb, "layout recognised as: %s\n", orUnknown(r.Variant))
	fmt.Fprintf(&sb, "supported by sully:   %s\n", yesNo(r.Supported))
	fmt.Fprintf(&sb, "index user_version:   %d\n", r.UserVersion)
	fmt.Fprintf(&sb, "message-id column:    %s\n", yesNo(r.HasMessageID))
	fmt.Fprintf(&sb, "labels table:         %s\n", yesNo(r.HasLabels))
	fmt.Fprintf(&sb, "recipients table:     %s\n", yesNo(r.HasRecipients))
	fmt.Fprintf(&sb, "attachments table:    %s\n", yesNo(r.HasAttachments))
	sb.WriteString("\nExpected by sully but not found:\n" + list(r.Missing))
	sb.WriteString("\nDifferent from the layout sully knows:\n" + list(r.Differences))
	sb.WriteString("\nTables and columns:\n")
	for _, t := range r.Tables {
		sb.WriteString("  " + t.Name + "\n")
		for _, c := range t.Columns {
			fmt.Fprintf(&sb, "    %s %s\n", c.Name, c.Type)
		}
	}
	return sb.String()
}

func orUnknown(s string) string {
	if s == "" {
		return "not known"
	}
	return s
}
