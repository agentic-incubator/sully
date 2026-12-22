package main

import (
	"encoding/json"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/agentic-incubator/sully/internal/bridge/thunderbird"
)

// The guides tell a person what sully does. Until 0.2.0 sully filed mail into month folders; now it
// only reads. These tests read every page a person can open (the README, each guide, the explainer,
// the architecture picture and the plugin's descriptions) and the help sully prints, and fail when one
// still says sully moves mail, names a command that left, or names one that does not exist. A
// sentence about a release before 0.2.0 may still say what that release did.

// repoRoot is the repository's top folder, seen from this package's folder.
const repoRoot = "../.."

// guidePage is one page a person reads, as plain text.
type guidePage struct {
	name string
	text string // plain text, for the wording checks
	raw  string // the page as written, for the command checks
}

// guidePages reads every page a person can open, and the help sully prints.
func guidePages(t *testing.T) []guidePage {
	t.Helper()
	var names []string
	for _, pattern := range []string{"README.md", "docs/*.md", "docs/index.html", "docs/assets/*.svg"} {
		found, err := filepath.Glob(filepath.Join(repoRoot, pattern))
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, found...)
	}
	sort.Strings(names)
	var pages []guidePage
	for _, name := range names {
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		short, _ := filepath.Rel(repoRoot, name)
		pages = append(pages, guidePage{name: short, text: plainText(short, string(raw)), raw: string(raw)})
	}
	for _, name := range []string{".claude-plugin/plugin.json", ".claude-plugin/marketplace.json"} {
		raw, err := os.ReadFile(filepath.Join(repoRoot, name))
		if err != nil {
			t.Fatal(err)
		}
		pages = append(pages, guidePage{name: name, text: strings.Join(descriptions(t, raw), "\n\n")})
	}
	release, err := os.ReadFile(filepath.Join(repoRoot, ".goreleaser.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var cask []string // what Homebrew shows about the cask
	for _, line := range strings.Split(string(release), "\n") {
		if d, ok := strings.CutPrefix(strings.TrimSpace(line), "description:"); ok {
			cask = append(cask, strings.Trim(strings.TrimSpace(d), `"`))
		}
	}
	if len(cask) == 0 {
		t.Fatal(".goreleaser.yaml has no description for the Homebrew cask")
	}
	pages = append(pages, guidePage{name: ".goreleaser.yaml", text: strings.Join(cask, "\n\n")})
	for _, c := range registry() {
		help := commandHelp(c)
		pages = append(pages, guidePage{name: "sully help " + c.name, text: help, raw: help})
	}
	steps := thunderbird.InstallSteps("~/Downloads/sully-thunderbird.xpi")
	pages = append(pages, guidePage{name: "sully bridge install --client thunderbird", text: steps})
	return pages
}

// descriptions finds every "description" in a JSON file, however deep.
func descriptions(t *testing.T, raw []byte) []string {
	t.Helper()
	var doc any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	var out []string
	var walk func(any)
	walk = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			for k, x := range v {
				if s, ok := x.(string); ok && k == "description" {
					out = append(out, s)
				}
				walk(x)
			}
		case []any:
			for _, x := range v {
				walk(x)
			}
		}
	}
	walk(doc)
	return out
}

var (
	scriptOrStyle = regexp.MustCompile(`(?is)<(script|style)\b.*?</(script|style)>`)
	readAttr      = regexp.MustCompile(`(?i)\b(alt|content|aria-label|title|data-copy)="([^"]*)"`)
	blockEnd      = regexp.MustCompile(`(?i)</(p|li|h[1-6]|dt|dd|desc|title|figcaption|div|section|article|tr|td|th)>|<br\s*/?>`)
	anyTag        = regexp.MustCompile(`<[^>]*>`)
)

// plainText turns a page into what a person reads. Markdown is read as it is. In HTML and SVG the
// tags go, the words and the text in alt, content, aria-label, title and data-copy stay, and each
// paragraph, item or heading ends a block.
func plainText(name, raw string) string {
	if !strings.HasSuffix(name, ".html") && !strings.HasSuffix(name, ".svg") {
		return raw
	}
	raw = scriptOrStyle.ReplaceAllString(raw, "")
	var attrs []string
	for _, m := range readAttr.FindAllStringSubmatch(raw, -1) {
		attrs = append(attrs, html.UnescapeString(m[2]))
	}
	raw = blockEnd.ReplaceAllString(raw, "\n\n")
	if strings.HasSuffix(name, ".svg") {
		raw = strings.ReplaceAll(raw, "</text>", " </text>") // a picture's lines of text run on
	}
	raw = anyTag.ReplaceAllString(raw, "")
	return html.UnescapeString(raw) + "\n\n" + strings.Join(attrs, "\n\n")
}

var (
	listItem = regexp.MustCompile(`^\s*([-*+>]|\d+\.)\s`)
	sentence = regexp.MustCompile(`[.!?]["”’)*]*\s+`)
)

// passages cuts plain text into the pieces a person reads one at a time: sentences, list items and
// table cells. Lines of one paragraph are joined first, so a sentence that wraps is still one.
func passages(text string) []string {
	var out []string
	var para []string
	flush := func() {
		joined := strings.Join(para, " ")
		para = nil
		for _, s := range sentence.Split(joined, -1) {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
	}
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "":
			flush()
		case strings.HasPrefix(trimmed, "|"):
			flush()
			for _, cell := range strings.Split(trimmed, "|") {
				para = append(para, cell)
				flush()
			}
		case listItem.MatchString(line) || strings.HasPrefix(trimmed, "#"):
			flush()
			para = append(para, trimmed)
		default:
			para = append(para, trimmed)
		}
	}
	flush()
	return out
}

var (
	// aboutOldSully marks a passage about a release before 0.2.0, which may say what it did.
	aboutOldSully = regexp.MustCompile(`(?i)\b0\.1\b|\b0\.1\.|\b(before|until) 0\.2\.0\b|left (sully|the brief) in 0\.2\.0`)

	// Words that only ever described filing. Outside a passage about an older sully, none may appear.
	oldFiling = []*regexp.Regexp{
		regexp.MustCompile(`\bsully (file|unfile|archive)\b`),
		regexp.MustCompile(`\bsully config rule\b`),
		regexp.MustCompile(`(^|[^a-z_])(file|archive)\.[a-z_]+`),
		regexp.MustCompile(`(?i)\bfil(ing|ed)\b`),
		regexp.MustCompile(`(?i)\bunfile\b`),
		regexp.MustCompile(`(?i)\bmonth folders?\b`),
		regexp.MustCompile(`(?i)\barchive pass\b`),
	}

	// Links to pages and places that left with filing. Never allowed, since they lead nowhere.
	goneLinks = regexp.MustCompile(`filing\.md|#known-limits|#when-a-move-does-not-work|#gmail-in-apple-mail-the-archive-pass|#before-anything-moves|#taking-it-back|#what-filing-never-does`)

	// sully as the one that changes mail. "sully never moves" does not match, so no exemption is needed.
	sullyChanges = regexp.MustCompile(`(?i)\b(sully|she|it) (moves|files|archives|labels|flags|marks|creates (a |the )?folders?|makes (a |the )?folders?)\b`)
	// "move mail" with nothing that says it does not happen.
	movesMail = regexp.MustCompile(`(?i)\bmoves? (mail|messages|letters|it)\b`)
	notSo     = regexp.MustCompile(`(?i)\b(never|not|cannot|can't|don't|doesn't|won't|no|nothing|nor|without|you|your|yourself|person|rule|gmail|outlook|filter)\b`)
)

// wordingProblems says what in one page still describes filing as something sully does.
func wordingProblems(name, text string) []string {
	var problems []string
	for _, p := range passages(text) {
		if m := goneLinks.FindString(p); m != "" {
			problems = append(problems, name+": links to "+m+", which left with filing: "+quote(p))
		}
		if !aboutOldSully.MatchString(p) {
			for _, re := range oldFiling {
				if m := re.FindString(p); m != "" {
					problems = append(problems, name+": says "+quote(strings.TrimSpace(m))+", which sully no longer does: "+quote(p))
				}
			}
		}
		if m := sullyChanges.FindString(p); m != "" {
			problems = append(problems, name+": says "+quote(m)+", but sully only reads: "+quote(p))
		}
		if m := movesMail.FindString(p); m != "" && !notSo.MatchString(p) && !aboutOldSully.MatchString(p) {
			problems = append(problems, name+": says mail is moved ("+quote(m)+"), but sully only reads: "+quote(p))
		}
	}
	return problems
}

func quote(s string) string {
	if len(s) > 160 {
		s = s[:160] + "..."
	}
	return "\"" + s + "\""
}

var codeTag = regexp.MustCompile(`(?is)<code>(.*?)</code>|data-copy="([^"]*)"`)

// commandProblems says which `sully` commands a page names that sully does not have.
func commandProblems(name, raw string) []string {
	body := raw
	if strings.HasSuffix(name, ".html") || strings.HasSuffix(name, ".svg") {
		var spans []string
		for _, m := range codeTag.FindAllStringSubmatch(raw, -1) {
			spans = append(spans, "`"+html.UnescapeString(anyTag.ReplaceAllString(m[1]+m[2], ""))+"`")
		}
		body = strings.Join(spans, "\n")
	}
	var problems []string
	for _, line := range skillLines(name, body) {
		args := line.args
		for len(args) > 1 && (args[0] == "--config" || args[0] == "--db") {
			args = args[2:]
		}
		if len(args) == 0 || args[0] == "help" || strings.HasPrefix(args[0], "<") {
			continue
		}
		if _, ok := commandNamed(args[0]); !ok {
			problems = append(problems, name+": `"+line.text+"` names a command sully does not have")
		}
	}
	return problems
}

func TestGuidesSayOnlyWhatSullyDoes(t *testing.T) {
	pages := guidePages(t)
	if len(pages) < 15 {
		t.Fatalf("only %d pages were read, so this test proves little", len(pages))
	}
	for _, page := range pages {
		for _, p := range wordingProblems(page.name, page.text) {
			t.Error(p)
		}
		if page.raw != "" {
			for _, p := range commandProblems(page.name, page.raw) {
				t.Error(p)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(repoRoot, "docs/filing.md")); err == nil {
		t.Error("docs/filing.md is still there: docs/views.md and docs/inbox.md replace it")
	}
}

// The checks above can fail: each of these pages says something a guide once did, or might by mistake.
func TestGuideCheckCatchesBadPages(t *testing.T) {
	for _, bad := range []struct{ name, text, want string }{
		{"README.md", "Start with `sully file --dry-run`, which moves nothing.", "sully file"},
		{"README.md", "| `sully unfile --since 24h` | move what was filed back |", "sully unfile"},
		{"docs/commands.md", "Schedule it with `archive.every`.", "archive.every"},
		{"docs/commands.md", "The wait is `file.delay`.", "file.delay"},
		{"docs/commands.md", "List them with `sully config rule list`.", "sully config rule"},
		{"docs/install.md", "Before you turn on filing, read the\n[known limits](views.md).", "filing"},
		{"docs/install.md", "Read the [known limits](filing.md#known-limits) first.", "filing.md"},
		{"docs/bridges.md", "See [the table](#when-a-move-does-not-work).", "#when-a-move-does-not-work"},
		{"docs/architecture.md", "About a minute later sully files the message\ninto its month folder.", "sully files"},
		{"docs/architecture.md", "sully never sends, and it moves each message into its month.", "moves each"},
		{"docs/bridges.md", "Mail has to be open for creating folders and moving mail. It does need to move mail.", "move mail"},
		{"docs/index.html", "<p>About a minute later, Sully files it in the pigeonhole.</p>", "Sully files"},
		{"docs/index.html", `<img alt="sully never sends, and it creates a folder for each month">`, "creates a folder"},
		{"docs/assets/how-it-works.svg", `<text x="1">Undo anytime: sully</text><text x="2">unfile puts it back</text>`, "unfile"},
		{".claude-plugin/plugin.json", "It files mail into Year/Month folders.", "It files"},
		{"docs/privacy.md", "Every move goes in the archive pass log.", "archive pass"},
		{"docs/brief.md", "The Filed section says how many were filed.", "filed"},
	} {
		got := strings.Join(wordingProblems(bad.name, plainText(bad.name, bad.text)), "\n")
		if !strings.Contains(got, bad.want) {
			t.Errorf("%s: %q should be caught (naming %q), got %q", bad.name, bad.text, bad.want, got)
		}
	}
	for _, good := range []struct{ name, text string }{
		{"docs/privacy.md", "It cannot send, reply, forward, delete, flag, mark, label, move or archive mail."},
		{"docs/inbox.md", "If you want newsletters to stop landing in your Inbox, you set a rule yourself. Outlook's rule can move mail to Archive."},
		{"docs/install.md", "If you used sully 0.1, the month folders it filed into stay where they are."},
		{"docs/brief.md", "Before 0.2.0 the brief had a Filed section."},
		{"docs/bridges.md", "sully never moves, files or archives mail."},
		{"docs/views.md", "A view shows mail wherever it is. Nothing moves."},
	} {
		if got := wordingProblems(good.name, plainText(good.name, good.text)); len(got) > 0 {
			t.Errorf("%s: %q is fine, but was caught: %q", good.name, good.text, got)
		}
	}
	for text, want := range map[string]string{
		"Run `sully tidy --dry-run`.":                  "sully tidy",
		"```sh\nsully file --backfill --yes\n```":      "sully file",
		"<code>sully organize</code> sorts your mail.": "sully organize",
	} {
		name := "README.md"
		if strings.HasPrefix(text, "<") {
			name = "docs/index.html"
		}
		if got := strings.Join(commandProblems(name, text), "\n"); !strings.Contains(got, want) {
			t.Errorf("%q should be caught as not a command, got %q", text, got)
		}
	}
	if got := commandProblems("README.md", "Run `sully view list`, `sully --config c.toml doctor` or `sully help view`."); len(got) > 0 {
		t.Errorf("real commands were caught: %q", got)
	}
}

// leadWords is how a line of the usage text starts, up to its first value or choice: "find --similar"
// for `find --similar ID [--limit N]`.
func leadWords(form string) string {
	var lead []string
	for _, w := range strings.Fields(form) {
		if strings.ContainsAny(w[:1], "[<\"") || strings.Contains(w, "|") || w == strings.ToUpper(w) {
			break
		}
		lead = append(lead, w)
	}
	return strings.Join(lead, " ")
}

func TestCommandsGuideListsEveryCommand(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repoRoot, "docs/commands.md"))
	if err != nil {
		t.Fatal(err)
	}
	guide := string(raw)
	n := 0
	for _, c := range registry() {
		for _, l := range c.usage {
			lead := leadWords(l.form)
			n++
			if !regexp.MustCompile("`sully " + regexp.QuoteMeta(lead) + "[ `]").MatchString(guide) {
				t.Errorf("docs/commands.md does not list `sully %s` (from the usage line `sully %s`)", lead, l.form)
			}
		}
	}
	if n < 40 {
		t.Errorf("only %d usage lines were found", n)
	}
	if got := leadWords(`find --similar ID [--limit N] [--json]`); got != "find --similar" {
		t.Errorf("leadWords = %q", got)
	}
}

func TestReadmeCarriesThePromiseAndTheRoadmap(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repoRoot, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	readme := string(raw)
	if !strings.Contains(readme, "**Your mail stays put. sully shows you what matters.**") {
		t.Error("the README does not open with the promise decided for 0.2.0")
	}
	_, roadmap, ok := strings.Cut(readme, "\n## Coming next\n")
	if !ok {
		t.Fatal("the README has no \"## Coming next\" section")
	}
	roadmap, _, _ = strings.Cut(roadmap, "\n## ")
	for _, want := range []string{"0.3.0", "Linux", "0.4.0", "Windows"} {
		if !strings.Contains(roadmap, want) {
			t.Errorf("the README's roadmap does not name %s", want)
		}
	}
	for _, guide := range []string{"docs/views.md", "docs/inbox.md"} {
		if !strings.Contains(readme, "("+guide+")") {
			t.Errorf("the README's guides do not link %s", guide)
		}
	}
}
