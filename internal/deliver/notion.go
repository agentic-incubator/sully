package deliver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/render"
)

// NotionTokenEnv names the environment variable that holds the Notion integration's secret. sully
// reads it when a brief is delivered and never stores it.
const NotionTokenEnv = "NOTION_TOKEN"

const notionVersion = "2022-06-28"

// Tests point these at a local server.
var (
	notionAPI    = "https://api.notion.com/v1"
	notionClient = http.DefaultClient
)

var notionIDRE = regexp.MustCompile(`([0-9a-f]{32}|[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})`)

// Notion takes at most 100 blocks in one request, and at most 100 rows in a table it is given whole.
const notionMax = 100

// sendNotion creates a page for the brief under the page named in notion.parent_page.
func sendNotion(ctx context.Context, n config.Notion, b Brief) (string, error) {
	parent := notionIDRE.FindString(strings.ToLower(n.ParentPage))
	if parent == "" {
		return "", errors.New("notion.parent_page must be a Notion page link or ID; set it with: sully config set notion.parent_page <link>")
	}
	token := strings.TrimSpace(os.Getenv(NotionTokenEnv))
	if token == "" {
		return "", errors.New("the " + NotionTokenEnv + " environment variable is not set; put your Notion integration's secret in it " +
			"before sully runs (sully never stores it)")
	}
	title := b.Title
	if title == "" {
		title = render.Title(b.Markdown)
	}
	blocks := NotionBlocks(b.Markdown)
	first := blocks[:min(len(blocks), notionMax)]
	body := map[string]any{
		"parent":     map[string]string{"page_id": parent},
		"properties": map[string]any{"title": map[string]any{"title": richText(title)}},
		"children":   first,
	}
	var created struct {
		ID  string `json:"id"`
		URL string `json:"url"`
	}
	if err := notionCall(ctx, token, http.MethodPost, "/pages", body, &created); err != nil {
		return "", err
	}
	for i := notionMax; i < len(blocks); i += notionMax {
		more := map[string]any{"children": blocks[i:min(i+notionMax, len(blocks))]}
		if err := notionCall(ctx, token, http.MethodPatch, "/blocks/"+created.ID+"/children", more, nil); err != nil {
			return created.URL, err
		}
	}
	return created.URL, nil
}

func notionCall(ctx context.Context, token, method, path string, body, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, notionAPI+path, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Notion-Version", notionVersion)
	req.Header.Set("Content-Type", "application/json")
	resp, err := notionClient.Do(req)
	if err != nil {
		return fmt.Errorf("could not reach Notion: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return notionRefusal(resp.StatusCode)
	}
	if out != nil && json.Unmarshal(data, out) != nil {
		return fmt.Errorf("could not read Notion's answer (HTTP %d) after it took the page, so sully does not know the page's address", resp.StatusCode)
	}
	return nil
}

// notionRefusal words a refusal from Notion: the HTTP status and a fixed sentence. Notion's own
// message is never put in the error, not even shortened: the request held the brief, Notion's messages
// quote what they object to, and an error ends up in a log.
func notionRefusal(status int) error {
	switch {
	case status == http.StatusUnauthorized:
		return fmt.Errorf("could not write the page in Notion (HTTP %d): Notion refused the secret in %s; check that it is the secret of your sully integration", status, NotionTokenEnv)
	case status == http.StatusForbidden || status == http.StatusNotFound:
		return fmt.Errorf("could not write the page in Notion (HTTP %d): Notion cannot see the parent page; check that the page in notion.parent_page is shared with your sully integration", status)
	case status == http.StatusTooManyRequests:
		return fmt.Errorf("could not write the page in Notion (HTTP %d): Notion asked sully to slow down; try again in a minute", status)
	case status >= 500:
		return fmt.Errorf("could not write the page in Notion (HTTP %d): Notion had a problem of its own; try again later", status)
	case status == http.StatusBadRequest:
		return fmt.Errorf("could not write the page in Notion (HTTP %d): Notion did not accept the page as sully wrote it; the brief's other copies are not affected", status)
	}
	return fmt.Errorf("could not write the page in Notion (HTTP %d); check that the parent page is shared with your sully integration", status)
}

var notionTypes = map[string]string{
	render.KindH2: "heading_2", render.KindH3: "heading_3", render.KindBullet: "bulleted_list_item",
	render.KindNumber: "numbered_list_item", render.KindPara: "paragraph",
}

// NotionBlocks converts Markdown to Notion blocks: headings, paragraphs, lists (a nested item goes
// under the item above it) and tables. A list's "and 12 more" line becomes a toggle that holds the rest
// of the list, the way the page folds it; under the toggle a nested item stands as an item of its own,
// since Notion takes only two levels in one call. The rows of a folded table stay outside it.
//
// UNVERIFIED: the shape of the table and nested-list blocks follows Notion's published API reference
// (version 2022-06-28) and is checked here only against a local stand-in, never against Notion itself.
func NotionBlocks(md string) []map[string]any {
	var out []map[string]any
	var item map[string]any   // the last top-level list item, for nested items to go under
	var toggle map[string]any // the "and 12 more" toggle the rest of a list goes under
	for _, bl := range render.Parse(md) {
		if bl.Kind != render.KindBullet && bl.Kind != render.KindNumber {
			toggle = nil
		}
		switch bl.Kind {
		case render.KindH1:
			item = nil // the page title already says it
		case render.KindTable:
			item = nil
			out = append(out, notionTables(bl)...)
		case render.KindBullet, render.KindNumber:
			t := notionTypes[bl.Kind]
			text := bl.Text
			if len(bl.Detail) > 0 {
				text += "\n" + strings.Join(bl.Detail, "\n")
			}
			inner := map[string]any{"rich_text": richText(text)}
			block := map[string]any{"object": "block", "type": t, t: inner}
			if _, more := render.More(bl.Text); more && bl.Level == 0 {
				item, toggle = nil, map[string]any{"rich_text": richText(bl.Text)}
				out = append(out, map[string]any{"object": "block", "type": "toggle", "toggle": toggle})
				continue
			}
			if toggle != nil {
				children, _ := toggle["children"].([]map[string]any)
				toggle["children"] = append(children, block)
				continue
			}
			if bl.Level > 0 && item != nil {
				children, _ := item["children"].([]map[string]any)
				item["children"] = append(children, block)
				continue
			}
			item = inner
			out = append(out, block)
		default:
			item = nil
			t := notionTypes[bl.Kind]
			out = append(out, map[string]any{"object": "block", "type": t, t: map[string]any{"rich_text": richText(bl.Text)}})
		}
	}
	return out
}

// notionTables turns one Markdown table into Notion tables: one, unless it has more rows than Notion
// takes at once, in which case the header is repeated above each further part.
func notionTables(t render.Block) []map[string]any {
	row := func(cells []string) map[string]any {
		out := make([][]map[string]any, len(cells))
		for i, c := range cells {
			out[i] = richText(c)
		}
		return map[string]any{"object": "block", "type": "table_row", "table_row": map[string]any{"cells": out}}
	}
	var tables []map[string]any
	rows := t.Rows
	for first := true; first || len(rows) > 0; first = false {
		part := rows[:min(len(rows), notionMax-1)]
		rows = rows[len(part):]
		children := []map[string]any{row(t.Header)}
		for _, r := range part {
			children = append(children, row(r))
		}
		tables = append(tables, map[string]any{"object": "block", "type": "table", "table": map[string]any{
			"table_width": len(t.Header), "has_column_header": true, "has_row_header": false, "children": children,
		}})
	}
	return tables
}

// Links, bold, italics and code, in the order they are tried.
var inlineRE = regexp.MustCompile("\\[([^\\]]+)\\]\\(([^)\\s]+)\\)|\\*\\*([^*]+)\\*\\*|\\*([^*\\s](?:[^*]*[^*\\s])?)\\*|`([^`]+)`")

// Only web addresses become links in Notion; any other link is sent as its words.
//
// UNVERIFIED: whether Notion would take a "message:" or "mid:" address as a link is not known, so the
// links that open a message in the mail program are left out of the Notion page.
var notionLinkRE = regexp.MustCompile(`(?i)^https?://[^\s<>"]+$`)

// richText converts inline Markdown to Notion rich text.
func richText(s string) []map[string]any {
	runs := []map[string]any{}
	add := func(text, link string, bold, italic, code bool) {
		for _, chunk := range chunks(text, 1900) {
			t := map[string]any{"content": chunk}
			if link != "" {
				t["link"] = map[string]string{"url": link}
			}
			runs = append(runs, map[string]any{"type": "text", "text": t, "annotations": map[string]bool{"bold": bold, "italic": italic, "code": code}})
		}
	}
	last := 0
	for _, m := range inlineRE.FindAllStringSubmatchIndex(s, -1) {
		add(s[last:m[0]], "", false, false, false)
		switch {
		case m[2] >= 0:
			words, address := render.Plain(s[m[2]:m[3]]), s[m[4]:m[5]]
			if !notionLinkRE.MatchString(address) {
				address = ""
			}
			add(words, address, false, false, false)
		case m[6] >= 0:
			add(s[m[6]:m[7]], "", true, false, false)
		case m[8] >= 0:
			add(s[m[8]:m[9]], "", false, true, false)
		case m[10] >= 0:
			add(s[m[10]:m[11]], "", false, false, true)
		}
		last = m[1]
	}
	add(s[last:], "", false, false, false)
	return runs
}

// chunks cuts a text into pieces Notion accepts in one run. Notion counts the way JavaScript does, in
// UTF-16 units, and a piece never ends in the middle of a character.
func chunks(text string, limit int) []string {
	var out []string
	start, units := 0, 0
	for i, r := range text {
		n := utf16.RuneLen(r)
		if n < 0 {
			n = 1
		}
		if units+n > limit {
			out = append(out, text[start:i])
			start, units = i, 0
		}
		units += n
	}
	if start < len(text) {
		out = append(out, text[start:])
	}
	return out
}
