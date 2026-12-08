package deliver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/config"
)

// Everything here is made up: names, addresses, subjects and links.

const full = `# Mail brief, Saturday 5 December
143 messages in 2 accounts, Fri 06:00 to Sat 06:00 (PST).

## Needs you (4)
- **Dana Reyes** (Gmail): can you confirm the venue deposit? [open](message://%3Cvenue-1@example.org%3E)
- **Acme billing** (Outlook): invoice 2291 disputed. [open](https://outlook.example.com/mail/id/AAMk2291)
- and 2 more
- **Riley Chen** (Outlook): Q1 plan sign-off. [open](message://%3Cq1@example.org%3E)
- **Sam Okafor** (Gmail): kitchen quote. [open](message://%3Ckitchen@example.org%3E)

## Money (1)
- Paid: Northwind Internet $64.00.

*Filed: 131 into 2026/12. Kept in Inbox by rules: 12.*
`

func testBrief() Brief {
	return Brief{
		Title:    "Mail brief, Saturday 5 December",
		Markdown: full,
		HTML:     "<!doctype html><title>Mail brief</title><p>the page</p>",
		Date:     time.Date(2026, 12, 5, 6, 0, 0, 0, time.FixedZone("PST", -8*3600)),
	}
}

func testConfig(t *testing.T, formats ...string) config.Config {
	t.Helper()
	c := config.Default()
	c.Brief.Deliver = formats
	c.Brief.OutputDir = filepath.Join(t.TempDir(), "briefs")
	return c
}

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func TestFiles(t *testing.T) {
	c := testConfig(t, config.FormatMarkdown, config.FormatHTML)
	results := All(context.Background(), c, testBrief())
	if len(results) != 2 {
		t.Fatalf("results = %+v", results)
	}
	md, page := filepath.Join(c.Brief.OutputDir, "2026-12-05-0600.md"), filepath.Join(c.Brief.OutputDir, "2026-12-05-0600.html")
	for i, want := range []Result{{Format: config.FormatMarkdown, Where: md}, {Format: config.FormatHTML, Where: page}} {
		if results[i] != want {
			t.Errorf("result %d = %+v, want %+v", i, results[i], want)
		}
	}
	if runtime.GOOS != "windows" {
		if got := mode(t, c.Brief.OutputDir); got != 0o700 {
			t.Errorf("the folder's mode is %o, want 700", got)
		}
		for _, path := range []string{md, page} {
			if got := mode(t, path); got != 0o600 {
				t.Errorf("%s has mode %o, want 600", path, got)
			}
		}
	}
	gotPage, _ := os.ReadFile(page)
	if string(gotPage) != testBrief().HTML {
		t.Errorf("the page was changed on the way: %s", gotPage)
	}
	gotMD, _ := os.ReadFile(md)
	if string(gotMD) != full {
		t.Errorf("the file keeps every item as it is:\n%s\nwant:\n%s", gotMD, full)
	}
	left, _ := os.ReadDir(c.Brief.OutputDir)
	if len(left) != 2 {
		t.Errorf("only the two files should be left in the folder, found %d", len(left))
	}

	// A second brief the same day gets its own files; a brief written again replaces its own.
	later := testBrief()
	later.Date = later.Date.Add(8 * time.Hour)
	All(context.Background(), c, later)
	All(context.Background(), c, later)
	if left, _ := os.ReadDir(c.Brief.OutputDir); len(left) != 4 {
		t.Errorf("want 4 files after a second brief, found %d", len(left))
	}
}

func TestMarkdownAlone(t *testing.T) {
	c := testConfig(t, config.FormatMarkdown)
	results := All(context.Background(), c, testBrief())
	if len(results) != 1 || results[0].Err != nil {
		t.Fatalf("results = %+v", results)
	}
	got, _ := os.ReadFile(results[0].Where)
	if string(got) != full {
		t.Errorf("the text is written as it is:\n%s", got)
	}
}

// A preview is written under a name of its own, so that it never replaces a real brief. The name is
// used as a file name and as nothing else: it cannot point out of the folder.
func TestFileName(t *testing.T) {
	c := testConfig(t, config.FormatMarkdown, config.FormatHTML)
	b := testBrief()
	b.File = "preview-" + Name(b.Date)
	results := All(context.Background(), c, b)
	md, page := filepath.Join(c.Brief.OutputDir, "preview-2026-12-05-0600.md"), filepath.Join(c.Brief.OutputDir, "preview-2026-12-05-0600.html")
	if len(results) != 2 || results[0].Where != md || results[1].Where != page || results[0].Err != nil || results[1].Err != nil {
		t.Fatalf("results = %+v", results)
	}

	for file, want := range map[string]string{
		"../../outside":      "outside",
		"/etc/briefs":        "etcbriefs",
		"..":                 "2026-12-05-0600",
		"a b\\c.d":           "abc.d",
		".hidden":            "hidden",
		"":                   "2026-12-05-0600",
		"preview-2026_12.05": "preview-2026_12.05",
	} {
		b.File = file
		if got := b.name(); got != want {
			t.Errorf("name of %q = %q, want %q", file, got, want)
		}
	}
}

func TestHTMLIsMadeWhenMissing(t *testing.T) {
	c := testConfig(t, config.FormatHTML)
	b := testBrief()
	b.HTML = ""
	results := All(context.Background(), c, b)
	if results[0].Err != nil {
		t.Fatal(results[0].Err)
	}
	got, _ := os.ReadFile(results[0].Where)
	if !strings.Contains(string(got), `<section id="needs-you">`) {
		t.Errorf("the page should be made from the Markdown:\n%.300s", got)
	}
}

func TestObsidian(t *testing.T) {
	vault := t.TempDir()
	c := testConfig(t, config.FormatObsidian)
	c.Obsidian = config.Obsidian{Vault: vault, Folder: "Mail/Briefs"}
	results := All(context.Background(), c, testBrief())
	path := filepath.Join(vault, "Mail", "Briefs", "2026-12-05-0600.md")
	if results[0].Err != nil || results[0].Where != path {
		t.Fatalf("results = %+v", results)
	}
	got, _ := os.ReadFile(path)
	want := "---\ndate: 2026-12-05\ntime: \"06:00\"\ntags: [mail, mail-brief]\nsource: sully\n---\n\n" + strings.Replace(full,
		"- and 2 more\n- **Riley", "\n> [!note]- and 2 more\n> - **Riley", 1)
	want = strings.Replace(want, "\n- **Sam Okafor** (Gmail): kitchen quote. [open](message://%3Ckitchen@example.org%3E)",
		"\n> - **Sam Okafor** (Gmail): kitchen quote. [open](message://%3Ckitchen@example.org%3E)", 1)
	if string(got) != want {
		t.Errorf("note:\n%s\nwant:\n%s", got, want)
	}
	if runtime.GOOS != "windows" && mode(t, path) != 0o600 {
		t.Errorf("the note has mode %o, want 600", mode(t, path))
	}
	if _, err := os.Stat(c.Brief.OutputDir); !os.IsNotExist(err) {
		t.Error("nothing was asked for in brief.output_dir, so it must not be made")
	}

	c.Obsidian.Vault = ""
	if r := All(context.Background(), c, testBrief()); r[0].Err == nil || !strings.Contains(r[0].Err.Error(), "sully config set obsidian.vault") {
		t.Errorf("an unset vault should say what to do: %v", r[0].Err)
	}
	c.Obsidian.Vault = filepath.Join(vault, "missing")
	if r := All(context.Background(), c, testBrief()); r[0].Err == nil || !strings.Contains(r[0].Err.Error(), "was not found") {
		t.Errorf("a missing vault should not be made: %v", r[0].Err)
	}
	if _, err := os.Stat(c.Obsidian.Vault); !os.IsNotExist(err) {
		t.Error("a missing vault was created")
	}
}

func TestOneFailureDoesNotStopTheRest(t *testing.T) {
	c := testConfig(t, config.FormatObsidian, "fax", config.FormatMarkdown)
	results := All(context.Background(), c, testBrief())
	if len(results) != 3 || results[0].Err == nil || results[1].Err == nil || results[2].Err != nil {
		t.Fatalf("results = %+v", results)
	}
	if !strings.Contains(results[1].Err.Error(), "markdown, html, obsidian or notion") {
		t.Errorf("an unknown format should name the ones there are: %v", results[1].Err)
	}
	c.Brief.OutputDir = " "
	if r := All(context.Background(), c, testBrief()); r[2].Err == nil || !strings.Contains(r[2].Err.Error(), "sully config set brief.output_dir") {
		t.Errorf("an unset folder should say what to do: %v", r[2].Err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if r := All(ctx, testConfig(t, config.FormatMarkdown), testBrief()); !errors.Is(r[0].Err, context.Canceled) {
		t.Errorf("a stopped run delivers nothing: %v", r[0].Err)
	}
}

// refuse fails the test if anything tries to reach the network.
type refuse struct{ t *testing.T }

func (r refuse) RoundTrip(req *http.Request) (*http.Response, error) {
	r.t.Errorf("something dialled %s", req.URL)
	return nil, errors.New("no network in this test")
}

func useNotion(t *testing.T, api string, client *http.Client) {
	t.Helper()
	oldAPI, oldClient := notionAPI, notionClient
	notionAPI, notionClient = api, client
	t.Cleanup(func() { notionAPI, notionClient = oldAPI, oldClient })
}

const parentPage = "https://www.notion.so/Briefs-0123456789abcdef0123456789abcdef"

func TestNotionIsRefusedWhenLocalOnly(t *testing.T) {
	useNotion(t, "https://api.notion.example.com/v1", &http.Client{Transport: refuse{t}})
	t.Setenv(NotionTokenEnv, "made-up-token")
	c := testConfig(t, config.FormatNotion, config.FormatMarkdown)
	c.Notion.ParentPage = parentPage
	c.Engine.LocalOnly = true
	results := All(context.Background(), c, testBrief())
	if !errors.Is(results[0].Err, ErrNotionNotLocal) || results[0].Where != "" {
		t.Errorf("Notion must be refused while local_only is on: %+v", results[0])
	}
	if msg := results[0].Err.Error(); !strings.Contains(msg, "engine.local_only") || !strings.Contains(msg, "brief.deliver") {
		t.Errorf("the message should say why and what to do: %s", msg)
	}
	if results[1].Err != nil {
		t.Errorf("the file is still written: %v", results[1].Err)
	}
}

func TestNotionNeedsAPageAndAToken(t *testing.T) {
	useNotion(t, "https://api.notion.example.com/v1", &http.Client{Transport: refuse{t}})
	c := testConfig(t, config.FormatNotion)
	c.Engine.LocalOnly = false
	t.Setenv(NotionTokenEnv, "made-up-token")
	if r := All(context.Background(), c, testBrief()); r[0].Err == nil || !strings.Contains(r[0].Err.Error(), "sully config set notion.parent_page") {
		t.Errorf("no parent page: %v", r[0].Err)
	}
	c.Notion.ParentPage = parentPage
	t.Setenv(NotionTokenEnv, "")
	if r := All(context.Background(), c, testBrief()); r[0].Err == nil || !strings.Contains(r[0].Err.Error(), NotionTokenEnv) {
		t.Errorf("no token: %v", r[0].Err)
	}
}

func TestNotion(t *testing.T) {
	type call struct {
		method, path string
		body         map[string]any
	}
	var calls []call
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer made-up-token" || r.Header.Get("Notion-Version") != notionVersion {
			t.Errorf("headers = %v", r.Header)
		}
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Errorf("body is not JSON: %v", err)
		}
		calls = append(calls, call{r.Method, r.URL.Path, body})
		_, _ = w.Write([]byte(`{"id":"page-1","url":"https://www.notion.so/page-1"}`))
	}))
	defer srv.Close()
	useNotion(t, srv.URL, srv.Client())
	t.Setenv(NotionTokenEnv, " made-up-token\n")

	c := testConfig(t, config.FormatNotion)
	c.Engine.LocalOnly = false
	c.Notion.ParentPage = parentPage
	b := testBrief()
	var long strings.Builder
	long.WriteString(full + "\n## Newsletters (240)\n")
	for i := range 240 {
		long.WriteString("- headline " + strconv.Itoa(i) + "\n")
	}
	b.Markdown = long.String()
	results := All(context.Background(), c, b)
	if results[0].Err != nil || results[0].Where != "https://www.notion.so/page-1" {
		t.Fatalf("results = %+v", results)
	}
	if len(calls) != 3 || calls[0].method != http.MethodPost || calls[0].path != "/pages" ||
		calls[1].method != http.MethodPatch || calls[1].path != "/blocks/page-1/children" || calls[2].path != "/blocks/page-1/children" {
		t.Fatalf("calls = %+v", calls)
	}
	first := calls[0].body
	if got := first["parent"].(map[string]any)["page_id"]; got != "0123456789abcdef0123456789abcdef" {
		t.Errorf("parent = %v", got)
	}
	title, _ := json.Marshal(first["properties"])
	if !strings.Contains(string(title), `"content":"Mail brief, Saturday 5 December"`) {
		t.Errorf("title = %s", title)
	}
	total := 0
	for _, c := range calls {
		n := len(c.body["children"].([]any))
		if n == 0 || n > notionMax {
			t.Errorf("a request carried %d blocks", n)
		}
		total += n
	}
	if want := len(NotionBlocks(b.Markdown)); total != want {
		t.Errorf("%d blocks sent, want %d", total, want)
	}
	if _, err := os.Stat(c.Brief.OutputDir); !os.IsNotExist(err) {
		t.Error("Notion delivery must not write files")
	}
}

func TestNotionSaysWhenThePageIsNotShared(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"object":"error","status":404,"code":"object_not_found","message":"Could not find page."}`))
	}))
	defer srv.Close()
	useNotion(t, srv.URL, srv.Client())
	t.Setenv(NotionTokenEnv, "made-up-token")
	c := testConfig(t, config.FormatNotion)
	c.Engine.LocalOnly = false
	c.Notion.ParentPage = parentPage
	r := All(context.Background(), c, testBrief())
	if r[0].Err == nil || !strings.Contains(r[0].Err.Error(), "HTTP 404") || !strings.Contains(r[0].Err.Error(), "shared with your sully integration") {
		t.Errorf("err = %v", r[0].Err)
	}
	if strings.Contains(r[0].Err.Error(), "made-up-token") {
		t.Error("the token must never be in a message")
	}
}

// A refusal from Notion ends up in a log. The request held the brief, and Notion's messages quote what
// they object to, so the error holds the HTTP status and sully's own fixed words: never a word of what
// Notion answered, and never a word of the brief.
func TestNotionErrorsNeverCarryTheReplyOrTheBrief(t *testing.T) {
	const reply = "canary-7f3a"
	b := testBrief()
	b.Title = "The heron lands on the frozen pond"
	b.Markdown = "# The heron lands on the frozen pond\n\nDana Reyes wrote about the heron at midnight.\n"
	statuses := []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict,
		http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusServiceUnavailable}
	for _, status := range statuses {
		for _, lateFailure := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d, after the page was made %v", status, lateFailure), func(t *testing.T) {
				calls := 0
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					calls++
					sent, _ := io.ReadAll(r.Body)
					if lateFailure && calls == 1 {
						_, _ = w.Write([]byte(`{"id":"page-1","url":"https://www.notion.so/page-1"}`))
						return
					}
					w.WriteHeader(status)
					_ = json.NewEncoder(w).Encode(map[string]any{"object": "error", "status": status, "code": reply,
						"message": "body failed validation: " + reply + " " + string(sent)})
				}))
				defer srv.Close()
				useNotion(t, srv.URL, srv.Client())
				t.Setenv(NotionTokenEnv, "made-up-token")
				c := testConfig(t, config.FormatNotion)
				c.Engine.LocalOnly = false
				c.Notion.ParentPage = parentPage
				brief := b
				if lateFailure { // more blocks than fit in one request, so a second one is made
					brief.Markdown += strings.Repeat("- the heron again\n", notionMax+5)
				}
				r := All(context.Background(), c, brief)
				if r[0].Err == nil {
					t.Fatal("want an error")
				}
				msg := r[0].Err.Error()
				for _, leak := range []string{reply, "heron", "frozen pond", "Dana", "midnight", "made-up-token"} {
					if strings.Contains(msg, leak) {
						t.Errorf("the error carries %q: %v", leak, r[0].Err)
					}
				}
				if !strings.Contains(msg, fmt.Sprintf("HTTP %d", status)) {
					t.Errorf("the error does not give the status %d: %v", status, r[0].Err)
				}
			})
		}
	}

	t.Run("an answer that cannot be read", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sent, _ := io.ReadAll(r.Body)
			_, _ = w.Write(append([]byte(reply+" "), sent...))
		}))
		defer srv.Close()
		useNotion(t, srv.URL, srv.Client())
		t.Setenv(NotionTokenEnv, "made-up-token")
		c := testConfig(t, config.FormatNotion)
		c.Engine.LocalOnly = false
		c.Notion.ParentPage = parentPage
		r := All(context.Background(), c, b)
		if r[0].Err == nil || strings.Contains(r[0].Err.Error(), reply) || strings.Contains(r[0].Err.Error(), "heron") {
			t.Errorf("err = %v", r[0].Err)
		}
	})
}

func TestNotionBlocks(t *testing.T) {
	md := "# Title\nsummary\n\n## Needs you (2)\n- **Dana**: confirm *soon* `x` [open](https://example.com/a) [open](message://%3Cid@example.org%3E)\n  a second line\n  - nested\n- two\n\n" +
		"| Month | Spent |\n|---|--:|\n| Jan | $1.00 |\n| Feb | |\n"
	got, err := json.Marshal(NotionBlocks(md))
	if err != nil {
		t.Fatal(err)
	}
	text := func(content string, extra string) string {
		return `{"annotations":{"bold":false,"code":false,"italic":false},"text":{"content":"` + content + `"` + extra + `},"type":"text"}`
	}
	styled := func(content, mark string) string {
		a := map[string]bool{"bold": false, "code": false, "italic": false}
		a[mark] = true
		raw, _ := json.Marshal(a)
		return `{"annotations":` + string(raw) + `,"text":{"content":"` + content + `"},"type":"text"}`
	}
	cell := func(content string) string { return "[" + text(content, "") + "]" }
	want := "[" + strings.Join([]string{
		`{"object":"block","paragraph":{"rich_text":[` + text("summary", "") + `]},"type":"paragraph"}`,
		`{"heading_2":{"rich_text":[` + text("Needs you (2)", "") + `]},"object":"block","type":"heading_2"}`,
		`{"bulleted_list_item":{"children":[{"bulleted_list_item":{"rich_text":[` + text("nested", "") + `]},"object":"block","type":"bulleted_list_item"}],"rich_text":[` +
			strings.Join([]string{
				styled("Dana", "bold"), text(": confirm ", ""), styled("soon", "italic"), text(" ", ""), styled("x", "code"), text(" ", ""),
				text("open", `,"link":{"url":"https://example.com/a"}`), text(" ", ""), text("open", ""), text(`\na second line`, ""),
			}, ",") + `]},"object":"block","type":"bulleted_list_item"}`,
		`{"bulleted_list_item":{"rich_text":[` + text("two", "") + `]},"object":"block","type":"bulleted_list_item"}`,
		`{"object":"block","table":{"children":[` +
			`{"object":"block","table_row":{"cells":[` + cell("Month") + "," + cell("Spent") + `]},"type":"table_row"},` +
			`{"object":"block","table_row":{"cells":[` + cell("Jan") + "," + cell("$1.00") + `]},"type":"table_row"},` +
			`{"object":"block","table_row":{"cells":[` + cell("Feb") + `,[]]},"type":"table_row"}` +
			`],"has_column_header":true,"has_row_header":false,"table_width":2},"type":"table"}`,
	}, ",") + "]"
	if string(got) != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestNotionLongTablesAndLongText(t *testing.T) {
	var md strings.Builder
	md.WriteString("| N |\n|---|\n")
	for i := range 250 {
		md.WriteString("| " + strconv.Itoa(i) + " |\n")
	}
	blocks := NotionBlocks(md.String())
	if len(blocks) != 3 {
		t.Fatalf("%d tables, want 3", len(blocks))
	}
	rows := 0
	for _, b := range blocks {
		children := b["table"].(map[string]any)["children"].([]map[string]any)
		if len(children) > notionMax {
			t.Errorf("a table has %d rows", len(children))
		}
		rows += len(children) - 1 // each part repeats the header
	}
	if rows != 250 {
		t.Errorf("%d rows kept, want 250", rows)
	}

	long := strings.Repeat("é", 1899) + "😀" + strings.Repeat("x", 3000)
	runs := richText(long)
	joined := ""
	for _, r := range runs {
		chunk := r["text"].(map[string]any)["content"].(string)
		if n := len(chunks(chunk, 1<<30)); n != 1 || len([]rune(chunk)) > 1900 || strings.ContainsRune(chunk, '�') {
			t.Errorf("a run is too long or cut inside a character (%d characters)", len([]rune(chunk)))
		}
		joined += chunk
	}
	if joined != long || len(runs) != 3 {
		t.Errorf("%d runs, text kept whole: %v", len(runs), joined == long)
	}
	if got := richText(""); got == nil || len(got) != 0 {
		t.Errorf("an empty text is an empty list, not null: %#v", got)
	}
}

// sully sends no mail. The mail-sending package of the standard library must not be imported here, nor
// in any package the brief is made of.
func TestNoMailIsSent(t *testing.T) {
	banned := "net/" + "smtp"
	checked := 0
	for _, dir := range []string{".", "../brief", "../guard", "../recipe", "../render"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range files {
			file, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			checked++
			for _, imp := range file.Imports {
				if strings.Trim(imp.Path.Value, `"`) == banned {
					t.Errorf("%s imports %s", name, imp.Path.Value)
				}
			}
		}
	}
	if checked < 10 {
		t.Errorf("only %d files were checked; the folders must have moved", checked)
	}
}

// A list's "and 12 more" line becomes a toggle holding the rest of the list; a nested item under it
// stands as an item of its own, and the toggle ends with the list.
func TestNotionToggle(t *testing.T) {
	md := "## Needs you (4)\n- one\n- and 2 more\n- two\n  - under two\n- three\n\nAfter the list.\n"
	blocks := NotionBlocks(md)
	types := make([]string, len(blocks))
	for i, b := range blocks {
		types[i], _ = b["type"].(string)
	}
	if want := []string{"heading_2", "bulleted_list_item", "toggle", "paragraph"}; !slices.Equal(types, want) {
		t.Fatalf("types = %v, want %v", types, want)
	}
	children, _ := blocks[2]["toggle"].(map[string]any)["children"].([]map[string]any)
	if len(children) != 3 {
		t.Fatalf("the toggle holds %d items, want 3: %v", len(children), children)
	}
	for _, c := range children {
		if _, nested := c["bulleted_list_item"].(map[string]any)["children"]; nested {
			t.Errorf("an item under a toggle must not hold items of its own: %v", c)
		}
	}
}
