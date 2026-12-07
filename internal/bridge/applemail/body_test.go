package applemail

import (
	"context"
	"encoding/base64"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/applemail/applemailtest"
)

func TestEmlxShard(t *testing.T) {
	// The folders between Data and Messages: the digits of ROWID/1000, least significant first.
	cases := map[int64][]string{
		42:     nil,
		84:     nil,
		999:    nil,
		1000:   {"1"},
		8632:   {"8"},
		12345:  {"2", "1"},
		105895: {"5", "0", "1"},
		106847: {"6", "0", "1"},
		198594: {"8", "9", "1"},
	}
	for rowid, want := range cases {
		if got := emlxShard(rowid); !reflect.DeepEqual(got, want) {
			t.Errorf("emlxShard(%d) = %v, want %v", rowid, got, want)
		}
	}
}

func TestFindEmlx(t *testing.T) {
	md := applemailtest.NewMailDir(t, applemailtest.VariantMacOS26)
	allMail, _ := parseMailboxURL(md.MailboxURL(applemailtest.GmailAccount, "[Gmail]/All Mail"))

	full := md.WriteEmlx(applemailtest.GmailAccount, "[Gmail]/All Mail", 198594, []byte("Subject: a\r\n\r\nx"), false)
	wantTail := filepath.Join(applemailtest.GmailAccount, "[Gmail].mbox", "All Mail.mbox")
	wantEnd := filepath.Join("Data", "8", "9", "1", "Messages", "198594.emlx")
	if !strings.Contains(full, wantTail) || !strings.HasSuffix(full, wantEnd) {
		t.Fatalf("the fixture wrote %q", full)
	}
	path, partial, ok := findEmlx(md.VersionDir, allMail, 198594, storeLister{})
	if !ok || partial || path != full {
		t.Errorf("got %q partial %v ok %v, want %q", path, partial, ok, full)
	}

	// Only a partial file: it is used. A complete file beside it wins.
	onlyPartial := md.WriteEmlx(applemailtest.GmailAccount, "[Gmail]/All Mail", 84, []byte("Subject: b\r\n\r\ny"), true)
	path, partial, ok = findEmlx(md.VersionDir, allMail, 84, storeLister{})
	if !ok || !partial || path != onlyPartial || !strings.HasSuffix(path, filepath.Join("Data", "Messages", "84.partial.emlx")) {
		t.Errorf("partial: got %q partial %v ok %v", path, partial, ok)
	}
	complete := md.WriteEmlx(applemailtest.GmailAccount, "[Gmail]/All Mail", 84, []byte("Subject: b\r\n\r\ny"), false)
	if path, partial, ok = findEmlx(md.VersionDir, allMail, 84, storeLister{}); !ok || partial || path != complete {
		t.Errorf("complete beside partial: got %q partial %v ok %v", path, partial, ok)
	}

	// Not downloaded, and a folder that has no files at all.
	if _, _, ok := findEmlx(md.VersionDir, allMail, 4242, storeLister{}); ok {
		t.Error("found a file that does not exist")
	}
	drafts, _ := parseMailboxURL(md.MailboxURL(applemailtest.GmailAccount, "[Gmail]/Drafts"))
	if _, _, ok := findEmlx(md.VersionDir, drafts, 84, storeLister{}); ok {
		t.Error("found a file in an empty folder")
	}
}

func TestParseEmlx(t *testing.T) {
	message := "Subject: Hi\r\n\r\nBody text\r\n"
	cases := []struct {
		name    string
		data    string
		want    string
		wantErr bool
	}{
		{"exact count", "26\n" + message + applemailtest.Plist, message, false},
		{"spaces around the count", "  26  \n" + message + applemailtest.Plist, message, false},
		{"no property list", "26\n" + message, message, false},
		{"count too large: stop before the property list", "99999\n" + message + applemailtest.Plist, message, false},
		{"count too large, no property list: take everything", "99999\n" + message, message, false},
		{"count too small is honoured", "12\n" + message + applemailtest.Plist, "Subject: Hi\r", false},
		{"a property list quoted inside the message is not the end", "99999\nSubject: x\r\n\r\n<plist></plist> and more text\r\n" + applemailtest.Plist, "Subject: x\r\n\r\n<plist></plist> and more text\r\n", false},
		{"empty file", "", "", true},
		{"no first line", "26", "", true},
		{"count is not a number", "abc\n" + message, "", true},
		{"negative count", "-5\n" + message, "", true},
	}
	for _, c := range cases {
		got, err := parseEmlx([]byte(c.data))
		if (err != nil) != c.wantErr {
			t.Errorf("%s: err = %v", c.name, err)
			continue
		}
		if string(got) != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// bodyOf adds one message with the given raw RFC 822 text to a Gmail Inbox and reads its body.
func bodyOf(t *testing.T, raw string, maxChars int) (bridge.Body, error) {
	t.Helper()
	var id int64
	f := newFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) {
		id = md.AddMessage(applemailtest.Message{Labels: []string{"INBOX"}, Subject: "x", Raw: []byte(raw)})
	})
	f.runner.state.Running = false // no falling back to Mail: the file must be enough
	return f.b.Body(ctx, bridge.MessageRef{AccountRef: applemailtest.GmailAccount, FolderRef: f.md.MailboxURL(applemailtest.GmailAccount, "INBOX"), Ref: itoa(id)}, maxChars)
}

func TestBodyFromEmlx(t *testing.T) {
	crlf := func(lines ...string) string { return strings.Join(lines, "\r\n") }
	cases := []struct {
		name      string
		raw       string
		wantText  string
		wantLinks []string
		absent    []string // must not appear in the text
	}{
		{
			name: "plain text",
			raw: crlf("From: Dana Reyes <dana@example.org>", "Subject: Venue", "Content-Type: text/plain; charset=utf-8", "",
				"Can you confirm the venue deposit by Monday?", "", "Details: https://venue.example.org/booking/77.", "Thanks,", "Dana", ""),
			wantText:  "Can you confirm the venue deposit by Monday?\n\nDetails: https://venue.example.org/booking/77.\nThanks,\nDana",
			wantLinks: []string{"https://venue.example.org/booking/77"},
			absent:    []string{"plist", "date-received", "Subject:"},
		},
		{
			name:     "no content type means plain text",
			raw:      crlf("Subject: Old style", "", "Just text.", ""),
			wantText: "Just text.",
		},
		{
			name: "multipart/alternative prefers the plain version and keeps links from both",
			raw: crlf("Subject: Both", "MIME-Version: 1.0", `Content-Type: multipart/alternative; boundary="b1"`, "",
				"--b1", "Content-Type: text/plain; charset=utf-8", "", "Plain version. See https://acme.example/plain", "",
				"--b1", "Content-Type: text/html; charset=utf-8", "", `<p>HTML version. <a href="https://acme.example/html">here</a></p>`, "",
				"--b1--", ""),
			wantText:  "Plain version. See https://acme.example/plain",
			wantLinks: []string{"https://acme.example/plain", "https://acme.example/html"},
			absent:    []string{"HTML version"},
		},
		{
			name: "multipart/alternative with an empty plain version uses the HTML",
			raw: crlf("Subject: Lazy sender", `Content-Type: multipart/alternative; boundary=b1`, "",
				"--b1", "Content-Type: text/plain", "", "   ", "",
				"--b1", "Content-Type: text/html", "", "<div>Only here</div>", "",
				"--b1--", ""),
			wantText: "Only here",
		},
		{
			name: "HTML only: scripts and styles dropped, link addresses kept",
			raw: crlf("Subject: Offer", "Content-Type: text/html; charset=utf-8", "",
				"<html><head><title>Offer</title><style>p { color: red; }</style></head><body>",
				"<script>track('open');</script>",
				"<h1>Your   order</h1><p>Paid &pound;18.40 &amp; shipped.<br>Track it <a href='https://shop.example/track?id=5&amp;x=1'>here</a>.</p>",
				"<ul><li>One</li><li>Two</li></ul><!-- hidden note -->",
				`<a href="javascript:steal()">bad</a> <a href="https://shop.example/unsubscribe">https://shop.example/unsubscribe</a>`,
				"</body></html>", ""),
			wantText:  "Your order\n\nPaid £18.40 & shipped.\nTrack it here (https://shop.example/track?id=5&x=1).\n\n- One\n- Two\nbad https://shop.example/unsubscribe",
			wantLinks: []string{"https://shop.example/track?id=5&x=1", "https://shop.example/unsubscribe"},
			absent:    []string{"track('open')", "color: red", "Offer", "hidden note", "javascript", "<"},
		},
		{
			name: "quoted-printable",
			raw: crlf("Subject: QP", "Content-Type: text/plain; charset=utf-8", "Content-Transfer-Encoding: quoted-printable", "",
				"Caf=C3=A9 for two: =E2=82=AC5. A long line that is wrapped with a soft bre=", "ak in the middle.", ""),
			wantText: "Café for two: €5. A long line that is wrapped with a soft break in the middle.",
		},
		{
			name: "base64",
			raw: crlf("Subject: B64", "Content-Type: text/plain; charset=utf-8", "Content-Transfer-Encoding: base64", "",
				wrap(base64.StdEncoding.EncodeToString([]byte("Grüße aus Köln.\nSee https://contoso.example/a\n")), 20), ""),
			wantText:  "Grüße aus Köln.\nSee https://contoso.example/a",
			wantLinks: []string{"https://contoso.example/a"},
		},
		{
			name: "windows-1252",
			raw: crlf("Subject: Old mailer", "Content-Type: text/plain; charset=windows-1252", "Content-Transfer-Encoding: quoted-printable", "",
				"=93Quoted=94 =96 caf=E9 for =805 =85", ""),
			wantText: "“Quoted” – café for €5 …",
		},
		{
			name:     "iso-8859-1 sent as raw bytes",
			raw:      crlf("Subject: Latin", "Content-Type: text/plain; charset=ISO-8859-1", "Content-Transfer-Encoding: 8bit", "", "na\xefve r\xe9sum\xe9", ""),
			wantText: "naïve résumé",
		},
		{
			name:     "an unknown character set that is not valid UTF-8 is still read",
			raw:      crlf("Subject: Odd", "Content-Type: text/plain; charset=x-made-up", "", "caf\xe9", ""),
			wantText: "café",
		},
		{
			name: "attachments are not body text",
			raw: crlf("Subject: With file", `Content-Type: multipart/mixed; boundary="mix"`, "",
				"--mix", "Content-Type: text/plain; charset=utf-8", "", "The contract is attached.", "",
				"--mix", "Content-Type: text/plain; name=notes.txt", "Content-Disposition: attachment; filename=notes.txt", "", "SECRET NOTES FILE", "",
				"--mix", "Content-Type: application/pdf; name=contract.pdf", "Content-Transfer-Encoding: base64", "", "JVBERi0xLjQK", "",
				"--mix--", ""),
			wantText: "The contract is attached.",
			absent:   []string{"SECRET NOTES FILE", "JVBER"},
		},
		{
			name: "nested multipart",
			raw: crlf("Subject: Nested", `Content-Type: multipart/mixed; boundary="outer"`, "",
				"--outer", `Content-Type: multipart/alternative; boundary="inner"`, "",
				"--inner", "Content-Type: text/plain", "", "Inner plain.", "",
				"--inner", "Content-Type: text/html", "", "<b>Inner html.</b>", "",
				"--inner--", "",
				"--outer", "Content-Type: text/plain", "", "A footer added by the list.", "",
				"--outer--", ""),
			wantText: "Inner plain.\n\nA footer added by the list.",
			absent:   []string{"Inner html"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			body, err := bodyOf(t, c.raw, 0)
			if err != nil {
				t.Fatal(err)
			}
			if body.Text != c.wantText {
				t.Errorf("text:\n got %q\nwant %q", body.Text, c.wantText)
			}
			if !reflect.DeepEqual(body.Links, c.wantLinks) {
				t.Errorf("links: got %v, want %v", body.Links, c.wantLinks)
			}
			for _, s := range c.absent {
				if strings.Contains(body.Text, s) {
					t.Errorf("text contains %q: %q", s, body.Text)
				}
			}
			if body.Truncated {
				t.Error("Truncated set with no limit")
			}
		})
	}
}

func wrap(s string, width int) string {
	var lines []string
	for len(s) > width {
		lines = append(lines, s[:width])
		s = s[width:]
	}
	return strings.Join(append(lines, s), "\r\n")
}

func TestBodyIsCutOnACharacterBoundary(t *testing.T) {
	// 200,000 two-byte characters, a link at the very end, and a limit that lands mid-way.
	huge := strings.Repeat("é", 200_000) + " https://example.org/at-the-end"
	body, err := bodyOf(t, "Subject: Huge\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n"+huge+"\r\n", 1001)
	if err != nil {
		t.Fatal(err)
	}
	if !body.Truncated {
		t.Error("Truncated should be set")
	}
	if !utf8.ValidString(body.Text) {
		t.Error("the cut fell inside a character")
	}
	if n := utf8.RuneCountInString(body.Text); n != 1001 {
		t.Errorf("got %d characters, want 1001", n)
	}
	// Links are collected from the whole message, before the cut: the link guard needs them all.
	if !reflect.DeepEqual(body.Links, []string{"https://example.org/at-the-end"}) {
		t.Errorf("links %v", body.Links)
	}

	// A text that fits is returned whole and not marked as cut.
	body, err = bodyOf(t, "Subject: Short\r\n\r\nfünf\r\n", 4)
	if err != nil || body.Text != "fünf" || body.Truncated {
		t.Errorf("exact fit: %+v %v", body, err)
	}
	body, err = bodyOf(t, "Subject: Short\r\n\r\nfünf\r\n", 3)
	if err != nil || body.Text != "fün" || !body.Truncated {
		t.Errorf("one over: %+v %v", body, err)
	}
}

func TestBodyWithAWrongByteCount(t *testing.T) {
	var id int64
	f := newFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) {
		id = md.AddMessage(applemailtest.Message{Labels: []string{"INBOX"}, Subject: "x", NoFile: true})
		data := "999999\nSubject: x\r\nContent-Type: text/plain\r\n\r\nThe count above is wrong.\r\n" + applemailtest.Plist
		md.WriteEmlxBytes(applemailtest.GmailAccount, "[Gmail]/All Mail", id, []byte(data), false)
	})
	f.runner.state.Running = false
	body, err := f.b.Body(ctx, bridge.MessageRef{Ref: itoa(id)}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if body.Text != "The count above is wrong." {
		t.Errorf("got %q: Mail's property list must not be glued onto the text", body.Text)
	}
}

func TestBodyFallsBackToMail(t *testing.T) {
	const fromMail = "Text that only Mail has. See https://fabrikam.example/x for more."
	partialNoText := strings.Join([]string{
		"Subject: Big file", `Content-Type: multipart/mixed; boundary="p"`, "",
		"--p", "Content-Type: application/pdf; name=big.pdf", "Content-Disposition: attachment; filename=big.pdf",
		"Content-Transfer-Encoding: base64", "X-Apple-Content-Length: 40891", "", "",
		"--p--", "",
	}, "\r\n")
	partialWithText := strings.Join([]string{
		"Subject: Big file", `Content-Type: multipart/mixed; boundary="p"`, "",
		"--p", "Content-Type: text/plain; charset=utf-8", "", "The text part was downloaded.", "",
		"--p", "Content-Type: application/pdf; name=big.pdf", "Content-Disposition: attachment; filename=big.pdf",
		"X-Apple-Content-Length: 40891", "", "",
		"--p--", "",
	}, "\r\n")

	type setup struct {
		raw     string // "" = no file at all
		partial bool
		garbage bool // write a file that is not an .emlx
	}
	cases := []struct {
		name     string
		setup    setup
		mailOpen bool
		wantText string
		wantErr  error
		wantRuns int
	}{
		{"partial file with text: no need to ask Mail", setup{raw: partialWithText, partial: true}, true, "The text part was downloaded.", nil, 0},
		{"partial file without text: ask Mail", setup{raw: partialNoText, partial: true}, true, fromMail, nil, 1},
		{"no file: ask Mail", setup{}, true, fromMail, nil, 1},
		{"damaged file: ask Mail", setup{garbage: true}, true, fromMail, nil, 1},
		{"no file and Mail is closed", setup{}, false, "", bridge.ErrBodyNotLocal, 1},
		{"partial without text and Mail is closed", setup{raw: partialNoText, partial: true}, false, "", bridge.ErrBodyNotLocal, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var id int64
			f := newFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) {
				id = md.AddMessage(applemailtest.Message{Labels: []string{"INBOX"}, Subject: "Big file", NoFile: true, Body: fromMail})
				switch {
				case c.setup.garbage:
					md.WriteEmlxBytes(applemailtest.GmailAccount, "[Gmail]/All Mail", id, []byte("this is not a message file"), false)
				case c.setup.raw != "":
					md.WriteEmlx(applemailtest.GmailAccount, "[Gmail]/All Mail", id, []byte(c.setup.raw), c.setup.partial)
				}
			})
			f.runner.state.Running = c.mailOpen
			launched := false
			f.b.launch = func(context.Context) error { launched = true; return nil }

			ref := bridge.MessageRef{AccountRef: applemailtest.GmailAccount, FolderRef: f.md.MailboxURL(applemailtest.GmailAccount, "INBOX"), Ref: itoa(id)}
			body, err := f.b.Body(ctx, ref, 0)
			if c.wantErr != nil {
				if !errors.Is(err, c.wantErr) {
					t.Fatalf("err = %v, want %v", err, c.wantErr)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if body.Text != c.wantText {
				t.Errorf("text %q, want %q", body.Text, c.wantText)
			}
			if c.wantText == fromMail && !reflect.DeepEqual(body.Links, []string{"https://fabrikam.example/x"}) {
				t.Errorf("links %v", body.Links)
			}
			if got := f.runner.calls("body"); got != c.wantRuns {
				t.Errorf("the body script ran %d times, want %d", got, c.wantRuns)
			}
			if launched {
				t.Error("reading a body must never open Mail")
			}
		})
	}

	t.Run("the text from Mail is cut too", func(t *testing.T) {
		var id int64
		f := newFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) {
			id = md.AddMessage(applemailtest.Message{Labels: []string{"INBOX"}, NoFile: true, Body: fromMail})
		})
		ref := bridge.MessageRef{FolderRef: f.md.MailboxURL(applemailtest.GmailAccount, "INBOX"), Ref: itoa(id)}
		body, err := f.b.Body(ctx, ref, 9)
		if err != nil || body.Text != "Text that" || !body.Truncated {
			t.Errorf("%+v %v", body, err)
		}
	})
}

// LocalBody never asks Mail, and TextState tells from the files alone whether the text is here.
func TestLocalBodyAndTextState(t *testing.T) {
	const fromMail = "Text that only Mail has."
	full := strings.Join([]string{"Subject: Full", "Content-Type: text/plain; charset=utf-8", "", "The whole text is here.", ""}, "\r\n")
	fullEmpty := strings.Join([]string{
		"Subject: Only a file", `Content-Type: multipart/mixed; boundary="p"`, "",
		"--p", "Content-Type: application/pdf; name=a.pdf", "Content-Disposition: attachment; filename=a.pdf", "", "JVBERi0=", "",
		"--p--", "",
	}, "\r\n")
	partialNoText := strings.Join([]string{
		"Subject: Big file", `Content-Type: multipart/mixed; boundary="p"`, "",
		"--p", "Content-Type: application/pdf; name=big.pdf", "Content-Disposition: attachment; filename=big.pdf",
		"X-Apple-Content-Length: 40891", "", "",
		"--p--", "",
	}, "\r\n")

	cases := []struct {
		name      string
		raw       string // "" = no file at all
		partial   bool
		wantText  string
		wantLocal error // LocalBody's error
		wantState bridge.TextState
		bodyRuns  int // body script runs for Body
	}{
		{"full file", full, false, "The whole text is here.", nil, bridge.TextOnComputer, 0},
		{"full file without text: not asked of Mail", fullEmpty, false, "", nil, bridge.TextOnComputer, 0},
		{"partial file without text", partialNoText, true, "", bridge.ErrBodyNotLocal, bridge.TextNotLocal, 1},
		{"no file", "", false, "", bridge.ErrBodyNotLocal, bridge.TextNotLocal, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var id int64
			f := newFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) {
				id = md.AddMessage(applemailtest.Message{Labels: []string{"INBOX"}, Subject: "Text state", NoFile: true, Body: fromMail})
				if c.raw != "" {
					md.WriteEmlx(applemailtest.GmailAccount, "[Gmail]/All Mail", id, []byte(c.raw), c.partial)
				}
			})
			f.runner.state.Running = true
			ref := bridge.MessageRef{AccountRef: applemailtest.GmailAccount, FolderRef: f.md.MailboxURL(applemailtest.GmailAccount, "INBOX"), Ref: itoa(id)}

			body, err := f.b.LocalBody(ctx, ref, 0)
			if c.wantLocal != nil {
				if !errors.Is(err, c.wantLocal) {
					t.Fatalf("LocalBody err = %v, want %v", err, c.wantLocal)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if body.Text != c.wantText {
				t.Errorf("LocalBody text %q, want %q", body.Text, c.wantText)
			}
			state, err := f.b.TextState(ctx, ref)
			if err != nil || state != c.wantState {
				t.Errorf("TextState = %v, %v; want %v", state, err, c.wantState)
			}
			if got := f.runner.calls("body"); got != 0 {
				t.Fatalf("LocalBody and TextState ran the body script %d times; they must never ask Mail", got)
			}

			if _, err := f.b.Body(ctx, ref, 0); err != nil {
				t.Fatal(err)
			}
			if got := f.runner.calls("body"); got != c.bodyRuns {
				t.Errorf("Body ran the body script %d times, want %d", got, c.bodyRuns)
			}
		})
	}

	t.Run("an unknown message", func(t *testing.T) {
		f := newFixture(t, applemailtest.VariantMacOS26, nil)
		if _, err := f.b.TextState(ctx, bridge.MessageRef{Ref: "not-a-number"}); !errors.Is(err, bridge.ErrNotFound) {
			t.Errorf("TextState err = %v, want ErrNotFound", err)
		}
	})
}

func TestBodyOfAnUnknownMessage(t *testing.T) {
	f := newFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) {
		md.AddMessage(applemailtest.Message{Labels: []string{"INBOX"}, Deleted: true})
	})
	for _, ref := range []string{"999", "1", "abc", "", "-3"} {
		if _, err := f.b.Body(ctx, bridge.MessageRef{Ref: ref}, 0); !errors.Is(err, bridge.ErrNotFound) {
			t.Errorf("ref %q: err = %v, want bridge.ErrNotFound", ref, err)
		}
	}
	if f.runner.calls("body") != 0 {
		t.Error("Mail was asked about a message that is not in the index")
	}
}

func TestDecodeCharset(t *testing.T) {
	cases := []struct {
		charset string
		in      string
		want    string
	}{
		{"utf-8", "caf\xc3\xa9", "café"},
		{"UTF-8", "caf\xc3\xa9", "café"},
		{"us-ascii", "plain", "plain"},
		{"", "caf\xc3\xa9", "café"},
		{"iso-8859-1", "caf\xe9 \xa35", "café £5"},
		{"ISO-8859-1", "\x93", "\u0093"},
		{"windows-1252", "\x93hi\x94 \x80 \x99", "“hi” € ™"},
		{"cp1252", "\x85", "…"},
		{"utf-8", "broken \xe9", "broken é"},
		{"koi8-r", "caf\xc3\xa9", "café"},
	}
	for _, c := range cases {
		if got := decodeCharset([]byte(c.in), c.charset); got != c.want {
			t.Errorf("decodeCharset(%q, %q) = %q, want %q", c.in, c.charset, got, c.want)
		}
	}
}

func TestReadingABodyChangesNothing(t *testing.T) {
	var id int64
	f := newFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) {
		id = md.AddMessage(applemailtest.Message{Labels: []string{"INBOX"}, Subject: "Venue", Body: "See you on Monday.\r\n"})
	})
	file := f.md.EmlxPath(applemailtest.GmailAccount, "[Gmail]/All Mail", id, false)
	check := unchanged(t, f.md.IndexPath, file)
	body, err := f.b.Body(ctx, bridge.MessageRef{Ref: itoa(id)}, 0)
	if err != nil || body.Text != "See you on Monday." {
		t.Fatalf("%+v %v", body, err)
	}
	if err := f.b.Close(); err != nil {
		t.Fatal(err)
	}
	check()
}
