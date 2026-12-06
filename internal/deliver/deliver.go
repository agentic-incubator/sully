// Package deliver puts a finished brief where the person asked for it: a Markdown file, an HTML page,
// a note in an Obsidian vault, a page in Notion.
//
// There is no email delivery: sully sends no mail. Three of the four formats are files on this
// computer. Notion is the one place on the internet, so it is refused while engine.local_only is on.
//
// Adapted from willy's deliver package (MIT, same owner).
package deliver

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/render"
)

// Result says where one delivery went, or why it did not.
type Result struct {
	Format string
	Where  string // a file's path, or a page's address
	Err    error
}

// Brief is one finished text to deliver: a brief, or an annual review.
type Brief struct {
	Title    string    // "Mail brief, Saturday 5 December"
	Markdown string    // the text for the Markdown file, Obsidian and Notion
	HTML     string    // the whole page, as render.Page wrote it; made from Markdown when empty
	Date     time.Time // when it was written; files are named after its date and time
	// File names the files, without an ending, when Name(Date) is not what is wanted: a preview is
	// kept apart from the real briefs this way. Only letters, digits, "-", "_" and "." are used from it.
	File string
}

// name is the file name a brief is written under, without its ending.
func (b Brief) name() string {
	var clean strings.Builder
	for _, r := range b.File {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			clean.WriteRune(r)
		case r == '.' && clean.Len() > 0:
			clean.WriteRune(r)
		}
	}
	if clean.Len() == 0 {
		return Name(b.Date)
	}
	return clean.String()
}

// All delivers to every format in brief.deliver, in that order, and keeps going past a failure.
func All(ctx context.Context, c config.Config, b Brief) []Result {
	var results []Result
	for _, f := range c.Brief.Deliver {
		where, err := One(ctx, c, f, b)
		results = append(results, Result{Format: f, Where: where, Err: err})
	}
	return results
}

// Name is the file name of a brief written at t, without its ending: "2026-12-05-0600". The time is
// part of it so that a second brief on the same day does not replace the first.
func Name(t time.Time) string { return t.Format("2006-01-02-1504") }

// One delivers to a single format and returns where the brief went.
func One(ctx context.Context, c config.Config, format string, b Brief) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	name := b.name()
	switch format {
	case config.FormatMarkdown:
		dir, err := outputDir(c)
		if err != nil {
			return "", err
		}
		md := b.Markdown
		if delivers(c, config.FormatHTML) {
			// The page keeps what a long list folds away; the file points at it.
			md = linkFolds(md, name+".html")
		}
		return writeFile(filepath.Join(dir, name+".md"), md)
	case config.FormatHTML:
		dir, err := outputDir(c)
		if err != nil {
			return "", err
		}
		page := b.HTML
		if page == "" {
			if page, err = render.Page(b.Markdown); err != nil {
				return "", err
			}
		}
		return writeFile(filepath.Join(dir, name+".html"), page)
	case config.FormatObsidian:
		return writeObsidian(c.Obsidian, name, b)
	case config.FormatNotion:
		if c.Engine.LocalOnly {
			return "", ErrNotionNotLocal
		}
		return sendNotion(ctx, c.Notion, b)
	default:
		return "", fmt.Errorf("sully can't deliver a brief as %q; use markdown, html, obsidian or notion", format)
	}
}

// ErrNotionNotLocal is why a brief was not sent to Notion while engine.local_only is on.
var ErrNotionNotLocal = errors.New("the brief was not sent to Notion: Notion is on the internet and engine.local_only is on; " +
	"take notion out of brief.deliver, or turn engine.local_only off")

func delivers(c config.Config, format string) bool {
	for _, f := range c.Brief.Deliver {
		if f == format {
			return true
		}
	}
	return false
}

func outputDir(c config.Config) (string, error) {
	dir := config.Expand(strings.TrimSpace(c.Brief.OutputDir))
	if dir == "" {
		return "", errors.New("brief.output_dir is not set; choose a folder with: sully config set brief.output_dir ~/Documents/sully")
	}
	return dir, nil
}

// writeFile writes a file only its owner can read, in a folder only its owner can open when sully is
// the one to create it. The file appears whole or not at all.
func writeFile(path, content string) (string, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("could not create the folder %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".sully-*.tmp") // created with mode 0600
	if err != nil {
		return "", fmt.Errorf("could not write in the folder %s: %w", dir, err)
	}
	_, err = tmp.WriteString(content)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		return "", fmt.Errorf("could not write %s: %w", path, err)
	}
	return path, nil
}

// writeObsidian saves the brief as a note in the vault. The vault must be there already: a folder made
// in the wrong place would be a note no one finds.
func writeObsidian(o config.Obsidian, name string, b Brief) (string, error) {
	vault := config.Expand(strings.TrimSpace(o.Vault))
	if vault == "" {
		return "", errors.New("obsidian.vault is not set; point it at your vault with: sully config set obsidian.vault <folder>")
	}
	if info, err := os.Stat(vault); err != nil || !info.IsDir() {
		return "", fmt.Errorf("the Obsidian vault %s was not found; check obsidian.vault with: sully config get obsidian.vault", vault)
	}
	return writeFile(filepath.Join(vault, filepath.FromSlash(o.Folder), name+".md"), obsidianNote(b))
}

// obsidianNote puts front matter above the brief, so that the vault can list and filter its briefs.
func obsidianNote(b Brief) string {
	var fm strings.Builder
	fm.WriteString("---\n")
	fm.WriteString("date: " + b.Date.Format("2006-01-02") + "\n")
	fm.WriteString("time: \"" + b.Date.Format("15:04") + "\"\n")
	fm.WriteString("tags: [mail, mail-brief]\n")
	fm.WriteString("source: sully\n---\n\n")
	return fm.String() + b.Markdown
}

// linkFolds points every "and 12 more" line of a section at that section of the HTML page, where the
// rest of the list is.
func linkFolds(md, page string) string {
	lines := strings.Split(md, "\n")
	section := ""
	for i, line := range lines {
		if heading, ok := strings.CutPrefix(line, "## "); ok {
			section = render.Anchor(heading)
			continue
		}
		item, ok := strings.CutPrefix(line, "- ")
		if !ok || section == "" || strings.Contains(item, "](") {
			continue
		}
		if n, more := render.More(item); more {
			lines[i] = "- [" + render.MoreLine(n) + "](" + page + "#" + section + ")"
		}
	}
	return strings.Join(lines, "\n")
}
