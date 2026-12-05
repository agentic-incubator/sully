package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// sully never signs in to a mail account. It reads the copy of the mail that Apple Mail or Thunderbird
// keeps on the computer, and asks that mail app to create folders and move messages. So nothing in the
// program may speak IMAP, SMTP or POP, talk to Gmail's or Microsoft's servers, run an OAuth sign-in,
// or keep a password in the keychain.
//
// TestNoSignIn reads every Go file that can end up in the sully program and fails on anything that
// looks like that. It also reads the scripts sully hands to the mail app.

// Words that must not appear in the path of an imported package.
var signInImports = []string{
	"net/smtp", "imap", "smtp", "pop3", "gmail", "graph.microsoft", "msgraph", "oauth",
	"keyring", "keychain", "libsecret", "wincred",
}

// Mail servers and sign-in services by name. Matching is on lower-case text. The web pages a person
// opens in a browser (mail.google.com, outlook.office.com, outlook.live.com) are not in this list: a
// link the person clicks is not sully signing in.
var signInHosts = []string{
	"imap.gmail.com", "smtp.gmail.com", "pop.gmail.com", "gmail.googleapis.com", "googleapis.com/gmail",
	"outlook.office365.com", "smtp.office365.com", "smtp-mail.outlook.com", "imap-mail.outlook.com",
	"graph.microsoft.com", "login.microsoftonline.com", "login.live.com",
	"accounts.google.com", "oauth2.googleapis.com", "xoauth2",
	"smtp://", "smtps://", "imaps://", "pop3://", "pop3s://",
}

// Any other host that names a mail protocol: "smtp.example.com", "imap.fastmail.example".
var signInHostPattern = regexp.MustCompile(`(^|[^a-z0-9])(imap|imap4|smtp|pop|pop3)[.-][a-z0-9-]+\.[a-z]`)

// The ports mail servers listen on for a sign-in: IMAP over TLS, mail submission, SMTP over TLS, POP
// over TLS. The port must end there, so the llama.cpp address 127.0.0.1:9931 is not taken for :993.
var signInPortPattern = regexp.MustCompile(`:(993|587|465|995)([^0-9]|$)`)

// Ways to store or read a password in the system's keychain.
var keychainWords = []string{
	"add-generic-password", "find-generic-password", "add-internet-password", "find-internet-password",
	"secret-tool", "org.freedesktop.secrets", "kwallet", "secitemadd", "secitemcopymatching", "seckeychain", "ksecclass",
}

// Programs that store passwords, when started as a command.
var keychainPrograms = map[string]bool{"security": true, "secret-tool": true, "kwallet-query": true, "kwalletcli": true}

// Raw TLS connections. An HTTPS request to a model server never needs these; a mail protocol does.
var rawTLS = map[string]bool{"Dial": true, "DialWithDialer": true, "Dialer": true, "Client": true}

// textFindings checks one piece of text: a string in the code, or a line of a script.
func textFindings(text string) []string {
	lower := strings.ToLower(text)
	var found []string
	for _, host := range signInHosts {
		if strings.Contains(lower, host) {
			found = append(found, fmt.Sprintf("names the mail or sign-in service %q", host))
		}
	}
	if m := signInHostPattern.FindString(lower); m != "" {
		found = append(found, fmt.Sprintf("names a mail server (%q)", strings.TrimLeft(m, " \t\"'(/@")))
	}
	if m := signInPortPattern.FindStringSubmatch(lower); m != nil {
		found = append(found, fmt.Sprintf("names the mail port :%s", m[1]))
	}
	for _, word := range keychainWords {
		if strings.Contains(lower, word) {
			found = append(found, fmt.Sprintf("touches the keychain (%q)", word))
		}
	}
	return found
}

// goFindings checks one Go file and returns what is wrong with it, each with its place.
func goFindings(fset *token.FileSet, file *ast.File) []string {
	var found []string
	add := func(pos token.Pos, what string) {
		found = append(found, fmt.Sprintf("%s: %s", fset.Position(pos), what))
	}
	tlsName := ""
	for _, imp := range file.Imports {
		p, _ := strconv.Unquote(imp.Path.Value)
		for _, word := range signInImports {
			if strings.Contains(strings.ToLower(p), word) {
				add(imp.Pos(), fmt.Sprintf("imports %q (%q is not allowed in an import path)", p, word))
				break
			}
		}
		if p == "crypto/tls" {
			tlsName = "tls"
			if imp.Name != nil {
				tlsName = imp.Name.Name
			}
		}
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.ImportSpec:
			return false // import paths were checked above
		case *ast.BasicLit:
			if n.Kind != token.STRING {
				return true
			}
			text, err := strconv.Unquote(n.Value)
			if err != nil {
				text = n.Value
			}
			for _, what := range textFindings(text) {
				add(n.Pos(), what)
			}
		case *ast.SelectorExpr:
			if x, ok := n.X.(*ast.Ident); ok && tlsName != "" && x.Name == tlsName && rawTLS[n.Sel.Name] {
				add(n.Pos(), fmt.Sprintf("opens a raw TLS connection (tls.%s), as a mail protocol would", n.Sel.Name))
			}
		case *ast.CallExpr:
			sel, ok := n.Fun.(*ast.SelectorExpr)
			if !ok || (sel.Sel.Name != "Command" && sel.Sel.Name != "CommandContext" && sel.Sel.Name != "LookPath") {
				return true
			}
			for _, arg := range n.Args {
				lit, ok := arg.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					continue
				}
				if program, _ := strconv.Unquote(lit.Value); keychainPrograms[filepath.Base(program)] {
					add(lit.Pos(), fmt.Sprintf("runs %q, which stores passwords", program))
				}
			}
		}
		return true
	})
	return found
}

// importsTesting reports whether a file imports the testing package. Such a file is test support (a
// made-up Mail folder, a temporary index): it is not checked, and nothing in the program may import
// its package.
func importsTesting(file *ast.File) bool {
	for _, imp := range file.Imports {
		if imp.Path.Value == `"testing"` {
			return true
		}
	}
	return false
}

func TestNoSignIn(t *testing.T) {
	root := moduleRoot(t)
	module := modulePath(t, root)
	fset := token.NewFileSet()

	type source struct {
		rel  string
		file *ast.File
	}
	var program []source               // files that can end up in the sully program
	testSupport := map[string]string{} // import path of a test-support package -> one of its files
	scriptsChecked := 0
	var findings []string

	tree := os.DirFS(root) // everything below is read through it, so the walk can't leave the module
	err := fs.WalkDir(tree, ".", func(rel string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			switch {
			case rel == ".":
				return nil
			case strings.HasPrefix(name, "."), name == "testdata", name == "vendor", name == "node_modules":
				return fs.SkipDir // not part of the program: version control, and other checkouts kept in dot-folders
			case rel == "tools":
				return fs.SkipDir // test tools, never shipped
			}
			if _, err := fs.Stat(tree, rel+"/go.mod"); err == nil {
				return fs.SkipDir // another module
			}
			return nil
		}
		switch {
		case strings.HasSuffix(rel, "_test.go"):
			return nil
		case strings.HasSuffix(rel, ".go"):
			data, err := fs.ReadFile(tree, rel)
			if err != nil {
				return err
			}
			file, err := parser.ParseFile(fset, rel, data, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			if importsTesting(file) {
				testSupport[module+"/"+filepath.ToSlash(filepath.Dir(rel))] = rel
				return nil
			}
			program = append(program, source{rel, file})
		case strings.HasPrefix(rel, "bridges/"):
			// The scripts sully hands to the mail app, and anything else embedded beside them.
			data, err := fs.ReadFile(tree, rel)
			if err != nil {
				return err
			}
			scriptsChecked++
			for i, line := range strings.Split(string(data), "\n") {
				for _, what := range textFindings(line) {
					findings = append(findings, fmt.Sprintf("%s:%d: %s", rel, i+1, what))
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, src := range program {
		findings = append(findings, goFindings(fset, src.file)...)
		for _, imp := range src.file.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if helper, ok := testSupport[p]; ok {
				findings = append(findings, fmt.Sprintf("%s: imports the test-support package %q (%s imports testing), which is not checked",
					fset.Position(imp.Pos()), p, helper))
			}
		}
	}
	sort.Strings(findings)
	for _, f := range findings {
		t.Errorf("sully must never sign in to a mail account: %s", f)
	}

	// Make sure the walk saw the program, so that this test can't pass by looking at nothing.
	seen := map[string]bool{}
	for _, src := range program {
		seen[src.rel] = true
	}
	for _, must := range []string{
		"cmd/sully/main.go", "internal/bridge/applemail/applemail.go", "internal/bridge/applemail/organizer.go",
		"internal/filer/run.go", "internal/syncer/syncer.go", "internal/store/store.go", "internal/config/engine.go",
		"bridges/applemail/scripts.go",
	} {
		if !seen[must] {
			t.Errorf("the check did not read %s", must)
		}
	}
	if len(program) < 40 || scriptsChecked < 5 {
		t.Errorf("the check read %d Go files and %d scripts; that is too few to be the whole program", len(program), scriptsChecked)
	}
	var skipped []string
	for _, rel := range testSupport {
		skipped = append(skipped, rel)
	}
	sort.Strings(skipped)
	t.Logf("read %d Go files and %d scripts; not read, because they import testing and nothing in the program imports them: %s",
		len(program), scriptsChecked, strings.Join(skipped, ", "))
}

// The check must catch what it is there for, and must leave alone what only looks similar.
func TestNoSignInCatchesSignIns(t *testing.T) {
	//nolint:gosec // G101: made-up source text for the check to catch; no credential is in it
	bad := map[string]string{
		"an SMTP import":            `package p; import "net/smtp"; var _ = smtp.SendMail`,
		"an IMAP library":           `package p; import "github.com/emersion/go-imap/v2/imapclient"; var _ = imapclient.Options{}`,
		"a POP3 library":            `package p; import pop "example.org/x/pop3"; var _ = pop.Dial`,
		"the Gmail API":             `package p; import "google.golang.org/api/gmail/v1"; var _ = gmail.New`,
		"an OAuth library":          `package p; import "golang.org/x/oauth2"; var _ = oauth2.Config{}`,
		"Microsoft Graph":           `package p; import "github.com/microsoftgraph/msgraph-sdk-go"; var _ = msgraphsdk.X`,
		"a keyring library":         `package p; import "github.com/zalando/go-keyring"; var _ = keyring.Set`,
		"Gmail's IMAP server":       `package p; const host = "imap.gmail.com"`,
		"Gmail's server and port":   `package p; var addr = "IMAP.Gmail.com:993"`,
		"Outlook's server":          "package p; var addr = `outlook.office365.com`",
		"some other SMTP server":    `package p; var addr = "smtp.fastmail.example"`,
		"some other IMAP server":    `package p; var addr = "mail via imap.example.org today"`,
		"a POP server":              `package p; var addr = "pop.example.org"`,
		"the IMAP port":             `package p; import "net"; func f() { net.Dial("tcp", host+":993") }; var host string`,
		"the submission port":       `package p; var addr = "mail.example.org:587"`,
		"the SMTP over TLS port":    `package p; var addr = ":465"`,
		"an smtp URL":               `package p; var u = "smtp://mail.example.org"`,
		"Microsoft Graph by name":   `package p; var u = "https://graph.microsoft.com/v1.0/me/messages"`,
		"Google's sign-in":          `package p; var u = "https://accounts.google.com/o/oauth2/auth"`,
		"XOAUTH2":                   `package p; var mech = "XOAUTH2"`,
		"a raw TLS dial":            `package p; import "crypto/tls"; func f() { tls.Dial("tcp", "mail.example.org:1", nil) }`,
		"a raw TLS dial, renamed":   `package p; import t "crypto/tls"; func f() { t.DialWithDialer(nil, "tcp", "x", nil) }`,
		"a TLS client on a socket":  `package p; import "crypto/tls"; func f() { tls.Client(nil, nil) }`,
		"the keychain, by command":  `package p; import "os/exec"; func f() { exec.Command("security", "add-generic-password", "-s", "sully") }`,
		"the keychain, by path":     `package p; import "os/exec"; func f() { exec.Command("/usr/bin/security", "delete") }`,
		"the keychain, to read":     `package p; var args = []string{"find-generic-password", "-w"}`,
		"the Linux secret service":  `package p; import "os/exec"; func f() { exec.CommandContext(nil, "secret-tool", "store") }`,
		"the keychain's own calls":  `package p; var name = "SecItemAdd"`,
		"a keychain in a raw quote": "package p; var s = `find-internet-password`",
	}
	for name, src := range bad {
		if len(checkSource(t, src)) == 0 {
			t.Errorf("the check missed %s:\n%s", name, src)
		}
	}

	fine := map[string]string{
		"the llama.cpp address":      `package p; var u = "http://127.0.0.1:9931/v1"`,
		"Ollama's address":           `package p; var u = "http://127.0.0.1:11434/v1"`,
		"a clock layout":             `package p; var layout = "2006-01-02 15:04:05"`,
		"a time of day":              `package p; var at = "06:00"; var quiet = "22:00-06:00"`,
		"Mail's own folder address":  `package p; var u = "imap://3F2A9C41-7B6D-4E18-9A55-0C1D2E3F4A5B/INBOX"`,
		"an Exchange folder address": `package p; var u = "ews://A81B5D20-4C3E-4F7A-8B19-6D5E4F3A2B1C/Inbox"`,
		"the word in a sentence":     `package p; var s = "sully never speaks IMAP or SMTP, and never signs in."`,
		"an address pattern":         `package p; var s = "boss@example.com, *@school.example.org"`,
		"a made-up domain":           `package p; var s = "dana@contoso.example"`,
		"TLS settings for HTTPS":     `package p; import ("crypto/tls"; "net/http"); var c = http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}}`,
		"osascript":                  `package p; import "os/exec"; func f() { exec.Command("osascript", "-l", "JavaScript", "-") }`,
		"the mail package":           `package p; import "net/mail"; var _ = mail.ParseAddress`,
		"this module's packages":     `package p; import "github.com/agentic-incubator/sully/internal/bridge/applemail"; var _ = applemail.New`,
		"a count with a colon":       `package p; var s = "moved: 5870 of 9930"`,
		"security as a plain word":   `package p; var s = "Privacy & Security > Automation"`,
		"words that only look alike": `package p; var s = "pop-up menu; popular; snap.shot"`,
		"a link for the browser":     `package p; var u = "https://outlook.office.com/mail/deeplink/search?query=" + "https://mail.google.com/mail/u/0/"`,
	}
	for name, src := range fine {
		if got := checkSource(t, src); len(got) != 0 {
			t.Errorf("the check stumbled over %s: %v\n%s", name, got, src)
		}
	}

	for line, wantBad := range map[string]bool{
		`const server = "imap.gmail.com";`:                         true,
		`app.doShellScript("security find-generic-password -w")`:   true,
		`var mail = Application("Mail"); mail.accounts.whose({});`: false,
		`// move the messages to "2026/12"`:                        false,
	} {
		if got := textFindings(line); (len(got) > 0) != wantBad {
			t.Errorf("a script line %q: findings %v, want bad=%v", line, got, wantBad)
		}
	}
}

func checkSource(t *testing.T, src string) []string {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "made-up.go", src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("the made-up source does not parse: %v\n%s", err, src)
	}
	return goFindings(fset, file)
}

// moduleRoot returns the folder that holds go.mod.
func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found above the working directory")
		}
		dir = parent
	}
}

// modulePath reads the module's name from go.mod.
func modulePath(t *testing.T, root string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if name, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
			return strings.TrimSpace(name)
		}
	}
	t.Fatal("go.mod names no module")
	return ""
}
