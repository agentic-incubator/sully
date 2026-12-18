package applemail

import (
	"context"
	"errors"
	"strings"
	"testing"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/applemail/applemailtest"
)

// These tests were in organizer_test.go, which left with filing in 0.2.0: how sully reads what a
// script answers, and the link that opens a message in Mail.

func TestMapScriptError(t *testing.T) {
	cases := []struct {
		code, message string
		want          error  // nil = a general problem, none of the named errors
		says          string // words the person must see
	}{
		{"-600", "Application isn't running.", bridge.ErrClientNotRunning, "Open Mail"},
		{"MAIL_NOT_RUNNING", "Mail is closed.", bridge.ErrClientNotRunning, "Open Mail"},
		{"-1743", "Not authorized to send Apple events to Mail.", bridge.ErrPermission, "Privacy & Security > Automation"},
		{"-1744", "", bridge.ErrPermission, AutomationLink},
		{"SCRIPT_ERROR", "Error: Not authorized to send Apple events to Mail.", bridge.ErrPermission, "Automation"},
		{"-1728", "Can't get object.", bridge.ErrNotFound, "Can't get object."},
		{"-1728", "", bridge.ErrNotFound, "could not find"},
		{"NOT_FOUND", "The message is not in that folder.", bridge.ErrNotFound, "not in that folder"},
		{"MAILBOX_MISSING", "Mail has no folder with that name.", bridge.ErrNotFound, "no folder"},
		{"ACCOUNT_MISSING", "Mail has no account with that id.", bridge.ErrNotFound, "no account"},
		{"-1712", "AppleEvent timed out.", ErrTooSlow, "try again in a few minutes"},
		{"TIMEOUT", "Not tried: Mail took too long.", ErrTooSlow, "try again"},
		{"BAD_REQUEST", "The request has an empty field.", nil, "empty field"},
		{"-10000", "AppleEvent handler failed.", nil, "-10000"},
		{"", "", nil, "no details given"},
	}
	named := []error{bridge.ErrClientNotRunning, bridge.ErrPermission, bridge.ErrNotFound, ErrTooSlow, bridge.ErrUnsupported, bridge.ErrBodyNotLocal}
	for _, c := range cases {
		err := mapScriptError(c.code, c.message)
		if err == nil {
			t.Errorf("%s: no error", c.code)
			continue
		}
		for _, n := range named {
			if got, want := errors.Is(err, n), n == c.want; got != want {
				t.Errorf("code %q: errors.Is(%v) = %v, want %v (%v)", c.code, n, got, want, err)
			}
		}
		if !strings.Contains(err.Error(), c.says) {
			t.Errorf("code %q: the message should contain %q: %v", c.code, c.says, err)
		}
	}
}

func TestCodeInText(t *testing.T) {
	cases := map[string]string{
		"execution error: Error: Not authorized to send Apple events to Mail. (-1743)": "-1743",
		"exit status 1: execution error: Error: Application isn't running. (-600)":     "-600",
		"execution error: Error: AppleEvent timed out. (-1712)":                        "-1712",
		"Error: An error occurred.":                                                    "",
		"moved 3 messages (25 asked)":                                                  "",
		"a made-up amount (-5)":                                                        "",
		"":                                                                             "",
	}
	for text, want := range cases {
		if got := codeInText(text); got != want {
			t.Errorf("codeInText(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestScriptAnswersThatMakeNoSense(t *testing.T) {
	f := newFixture(t, applemailtest.VariantMacOS26, nil)
	answers := map[string]string{
		"not JSON":             "Mail got an error: something",
		"empty":                "",
		"failed with no error": `{"ok":false,"data":null,"error":null}`,
		"code hidden in text":  `{"ok":false,"data":null,"error":{"code":"SCRIPT_ERROR","message":"Error: Can't get object. (-1728)"}}`,
		"wrong shape of data":  `{"ok":true,"data":"a string","error":null}`,
	}
	for name, answer := range answers {
		t.Run(name, func(t *testing.T) {
			b, err := New(Options{MailDir: f.md.Dir, AccountsDB: f.md.AccountsDB, Runner: answerRunner(answer)})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = b.Close() }()
			var out pingResult
			err = b.runScript(ctx, scripts.Ping, struct{}{}, &out)
			if err == nil {
				t.Fatal("a broken answer was accepted")
			}
			if name == "code hidden in text" && !errors.Is(err, bridge.ErrNotFound) {
				t.Errorf("err = %v, want not found", err)
			}
		})
	}
}

// answerRunner answers every script with the same text.
type answerRunner string

func (a answerRunner) Run(context.Context, string, string) ([]byte, error) { return []byte(a), nil }

func TestClientLink(t *testing.T) {
	b := &Bridge{}
	cases := map[string]string{
		"<abc123@mail.example.org>":        "message://%3Cabc123@mail.example.org%3E",
		"abc123@mail.example.org":          "message://%3Cabc123@mail.example.org%3E",
		"  <abc123@mail.example.org>\r\n":  "message://%3Cabc123@mail.example.org%3E",
		"<a b/c%d?e#f@example.org>":        "message://%3Ca%20b%2Fc%25d%3Fe%23f@example.org%3E",
		"<CAF+x=1$2.3_4-5~6@mail.example>": "message://%3CCAF+x=1$2.3_4-5~6@mail.example%3E",
		"<ünïcode@example.org>":            "message://%3C%C3%BCn%C3%AFcode@example.org%3E",
		"<\"quoted\"<inner>@example.org>":  "message://%3C%22quoted%22%3Cinner%3E@example.org%3E",
		"":                                 "",
		"   ":                              "",
		"<>":                               "",
	}
	for id, want := range cases {
		if got := b.ClientLink(id); got != want {
			t.Errorf("ClientLink(%q) = %q, want %q", id, got, want)
		}
	}
	if b.Client() != bridge.ClientAppleMail {
		t.Errorf("Client() = %q", b.Client())
	}
}
