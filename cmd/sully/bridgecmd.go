package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/agentic-incubator/sully/internal/atomicfile"
	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/applemail"
	"github.com/agentic-incubator/sully/internal/config"
)

var bridgeCommand = command{
	name: "bridge",
	usage: []usageLine{
		{"bridge status [--client C] [--json]", "check that sully can read and move mail in your mail app"},
		{"bridge probe [--out FILE]", "write a layout report of Apple Mail's index (no mail)"},
		{"bridge install [--client C] [--dry-run]", "set a mail app up for sully (Thunderbird needs an add-on)"},
		{"bridge uninstall [--client C] [--dry-run]", "take away what `bridge install` wrote for Thunderbird"},
	},
	notes: "sully never signs in to your mail. It works through the mail app that already holds your mail: Apple\n" +
		"Mail, Thunderbird, or both. --client applemail or --client thunderbird names one of them.\n\n" +
		"`bridge status` changes nothing and never opens your mail app. It runs the checks of every mail app\n" +
		"sully works through, and exits with 1 when a check fails.\n\n" +
		"`bridge install` is for Thunderbird: `sully bridge install --client thunderbird`. It writes a small\n" +
		"helper file that lets Thunderbird start sully, saves the sully add-on into your Downloads folder, and\n" +
		"lists the few clicks that add it to Thunderbird. The add-on can't send, delete or change mail: it can\n" +
		"only create month folders and move mail into them. --dry-run shows what would be written. Apple Mail\n" +
		"needs nothing installed, only two permissions, and `bridge install` says which.\n\n" +
		"`bridge probe` helps sully support a new macOS version: the report lists table and column names only.\n" +
		"Without --out it is written to sully-probe.txt in your home folder.\n",
	run: runBridge,
}

func runBridge(ctx context.Context, a *app, args []string) error {
	fs := a.flags()
	asJSON := fs.Bool("json", false, "")
	out := fs.String("out", "", "")
	client := fs.String("client", "", "")
	dryRun := fs.Bool("dry-run", false, "")
	words, err := a.parse(fs, args)
	if err != nil {
		return err
	}
	if err := a.useClient(*client); err != nil {
		return err
	}
	if len(words) != 1 {
		return usagef("say which: status, install, uninstall or probe")
	}
	switch words[0] {
	case "status":
		if err := optionsFor(fs, "bridge status", "client", "json"); err != nil {
			return err
		}
		return bridgeStatus(ctx, a, *asJSON)
	case "probe":
		if err := optionsFor(fs, "bridge probe", "out"); err != nil {
			return err
		}
		return bridgeProbe(ctx, a, *out)
	case "install":
		if err := optionsFor(fs, "bridge install", "client", "dry-run"); err != nil {
			return err
		}
		return bridgeInstall(a, *dryRun)
	case "uninstall":
		if err := optionsFor(fs, "bridge uninstall", "client", "dry-run"); err != nil {
			return err
		}
		return bridgeUninstall(a, *dryRun)
	}
	return usagef("%q is not something `sully bridge` knows: use status, install, uninstall or probe", words[0])
}

func bridgeStatus(ctx context.Context, a *app, asJSON bool) error {
	cfg, err := a.config()
	if err != nil {
		return err
	}
	return reportChecks(a, checkMailApps(ctx, cfg, a.onlyClient), asJSON)
}

// checkMailApps runs the checks of every mail app in use (or of the one named). It opens its own doors
// and closes them again. A mail app that can't be worked through on this computer is one failed check
// that says what to do.
func checkMailApps(ctx context.Context, cfg config.Config, only string) []checkView {
	var checks []checkView
	for _, client := range clientsInUse(cfg, only) {
		mail, err := openMailBridge(client)
		if err != nil {
			c := checkView{Name: "Mail app", Detail: clientName(client) + ": " + err.Error(), Fix: "Please report this, with the text above."}
			if errors.Is(err, bridge.ErrUnsupported) {
				c.Fix = "On a Mac sully works through Apple Mail or Thunderbird, on Linux through Thunderbird. " +
					"Let sully pick: `sully config set accounts.client auto`. For Thunderbird, then run `sully bridge install`."
			}
			checks = append(checks, c)
			continue
		}
		if doctor, ok := mail.(bridge.Doctor); ok {
			checks = append(checks, viewOf(doctor.Doctor(ctx))...)
		} else {
			checks = append(checks, checkView{Name: "Mail app", OK: true, Detail: clientName(mail.Client()) + " (sully has no checks for it yet)"})
		}
		closeBridge(mail)
	}
	return checks
}

// prober is a bridge that can describe the layout of the mail app's index. Only Apple Mail has one.
type prober interface {
	Probe(ctx context.Context) (applemail.ProbeReport, error)
}

func bridgeProbe(ctx context.Context, a *app, out string) error {
	a.onlyClient = config.ClientAppleMail // the report is about Apple Mail's index; Thunderbird has no such file
	mail, err := a.bridge()
	if err != nil {
		return err
	}
	var p prober
	for _, b := range mail.open {
		if found, ok := b.(prober); ok {
			p = found
		}
	}
	if p == nil {
		return fmt.Errorf("sully has no layout report for %s", mail.names())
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
	if err := atomicfile.Write(out, []byte(probeText(mail.Client(), report)), 0o600); err != nil {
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
