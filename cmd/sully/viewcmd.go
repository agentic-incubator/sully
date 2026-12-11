package main

import (
	"context"
	"flag"
	"fmt"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/deliver"
	"github.com/agentic-incubator/sully/internal/query"
	"github.com/agentic-incubator/sully/internal/recipe"
	"github.com/agentic-incubator/sully/internal/render"
	"github.com/agentic-incubator/sully/internal/view"
)

var viewCommand = command{
	name: "view",
	usage: []usageLine{
		{"view list [--json]", "list every view, curated and your own"},
		{"view <name> [--when P] [--group-by G] [--json] [--page]", "show a view's mail"},
		{"view --from X [conditions] [--when P]", "a one-off view, without saving it"},
		{"view show <name>", "print a view's settings, ready to copy"},
	},
	notes: "A view is a saved way of looking at your mail: who it is from, what kind it is, and which period.\n" +
		"You write your own as [[view]] blocks in the settings file (`sully config edit`). Showing a view\n" +
		"reads sully's index on this computer only: it never reads the text of a message, never asks a\n" +
		"model and never changes anything in your mail app.\n\n" +
		"Just this once, a view can be shown another way:\n\n" +
		"  --when P           another period: today, last week, this month, 2026-12, last 7d ...\n" +
		"  --group-by G       year, month, week, day, sender, company, list or none\n" +
		"  --sort S           newest or oldest\n" +
		"  --limit N          the most messages in each group (100 unless the view says otherwise)\n" +
		"  --json             answer in JSON\n" +
		"  --page             also write the view as a page beside your briefs\n\n" +
		"A one-off view takes the same conditions a [[view]] block does, as options:\n\n" +
		"  --from X  --to X  --company X  --subject X  --label X  --list X  --account X  --folder X\n" +
		"  --kind K  --direction D  --unread  --flagged  --answered  --has-attachment\n" +
		"  --attachment-kind K  --attachment-name X  --open O  --sender S\n\n" +
		"An option given twice means either one. Each message shows the date, the sender and the subject,\n" +
		"and its number for `sully open <number>`.\n\n" +
		"  sully view list\n" +
		"  sully view school --when \"last month\"\n" +
		"  sully view --from \"*@fabrikam.example\" --when \"last week\" --group-by day\n" +
		"  sully view show school\n",
	run: runView,
}

// viewListEntry is one view in `sully view list --json`.
type viewListEntry struct {
	Name    string `json:"name"`
	About   string `json:"about"`
	Curated bool   `json:"curated"`
}

// viewListResult is `sully view list --json`.
type viewListResult struct {
	Views    []viewListEntry `json:"views"`
	Problems []string        `json:"problems"` // views that are written wrong and left out
}

// manyFlag is an option that may be given more than once: each one adds a choice.
type manyFlag []string

func (m *manyFlag) String() string { return strings.Join(*m, ", ") }
func (m *manyFlag) Set(v string) error {
	*m = append(*m, v)
	return nil
}

// views reads every view: the curated ones sully ships and the person's own. Problems are said once, on
// standard error, and the views that have none still work.
func (a *app) views() (*view.Set, error) {
	cfg, err := a.config()
	if err != nil {
		return nil, err
	}
	s := viewSet(cfg)
	if !a.viewProblemsSaid {
		a.viewProblemsSaid = true
		for _, p := range viewProblems(cfg, s) {
			a.errf("A view has a problem, so it is left out: %s\n", p)
		}
	}
	return s, nil
}

// viewSet builds the views from the settings: sully's curated views and lists, then the person's own.
// The brief's vip option joins the vip list, so there is one place to name the people who matter.
func viewSet(cfg config.Config) *view.Set {
	curated, shipped := view.Curated()
	lists := map[string][]string{}
	for name, entries := range cfg.Lists {
		lists[name] = []string(entries)
	}
	if vips := briefVIPs(cfg); len(vips) > 0 {
		lists["vip"] = append(lists["vip"], vips...)
	}
	return view.Load(view.Source{
		Curated:      curated,
		ShippedLists: shipped,
		Own:          cfg.View,
		Lists:        lists,
		Skip:         cfg.Views.Skip,
	})
}

// briefVIPs is the vip option of the brief's needs-you section, when the brief has one.
func briefVIPs(cfg config.Config) []string {
	r, err := recipe.FromConfig(cfg.Brief)
	if err != nil {
		return nil
	}
	for _, s := range r.Sections {
		if s.Name == "needs-you" {
			return s.List("vip")
		}
	}
	return nil
}

// viewProblems is every problem with how views are written: how the file writes them, then each view.
func viewProblems(cfg config.Config, s *view.Set) []string {
	return append(append([]string{}, cfg.ViewProblems...), s.Problems...)
}

func runView(ctx context.Context, a *app, args []string) error {
	fs := a.flags()
	var from, to, company, subject, label, list, account, folder, kind, attachmentKind, attachmentName manyFlag
	for name, f := range map[string]*manyFlag{
		"from": &from, "to": &to, "company": &company, "subject": &subject, "label": &label, "list": &list,
		"account": &account, "folder": &folder, "kind": &kind, "attachment-kind": &attachmentKind,
		"attachment-name": &attachmentName,
	} {
		fs.Var(f, name, "")
	}
	direction := fs.String("direction", "", "")
	open := fs.String("open", "", "")
	sender := fs.String("sender", "", "")
	unread := fs.Bool("unread", false, "")
	flagged := fs.Bool("flagged", false, "")
	answered := fs.Bool("answered", false, "")
	hasAttachment := fs.Bool("has-attachment", false, "")
	when := fs.String("when", "", "")
	groupBy := fs.String("group-by", "", "")
	sortBy := fs.String("sort", "", "")
	limit := fs.Int("limit", 0, "")
	asJSON := fs.Bool("json", false, "")
	page := fs.Bool("page", false, "")
	words, err := a.parse(fs, args)
	if err != nil {
		return err
	}
	if *limit < 0 {
		return usagef("--limit takes a number of messages, like 20")
	}
	conditions := view.Conditions{
		From: from, To: to, Company: company, Subject: subject, Label: label, ListID: list,
		Account: account, Folder: folder, Kind: kind, AttachmentKind: attachmentKind, AttachmentName: attachmentName,
		Direction: *direction, Open: *open, Sender: *sender,
	}
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "unread":
			conditions.Unread = boolOf(*unread)
		case "flagged":
			conditions.Flagged = boolOf(*flagged)
		case "answered":
			conditions.Answered = boolOf(*answered)
		case "has-attachment":
			conditions.HasAttachment = boolOf(*hasAttachment)
		}
	})
	oneOff := !conditions.Empty()
	showing := []string{"when", "group-by", "sort", "limit", "json", "page"}

	switch {
	case len(words) == 0 && !oneOff:
		return usagef("say which view: `sully view list` shows them all, or give conditions like --from for a one-off view")
	case len(words) > 0 && oneOff:
		return usagef("give a view's name or conditions for a one-off view, not both")
	case len(words) > 0 && words[0] == "list":
		if len(words) > 1 {
			return usagef("%q is one word too many here", words[1])
		}
		if err := optionsFor(fs, "view list", "json"); err != nil {
			return err
		}
		return viewList(a, *asJSON)
	case len(words) > 0 && words[0] == "show":
		if len(words) != 2 {
			return usagef("say which view to show, like `sully view show school`")
		}
		if err := optionsFor(fs, "view show"); err != nil {
			return err
		}
		return viewShow(a, words[1])
	case len(words) > 1:
		return usagef("%q is one word too many here. A name with spaces goes in quotes: sully view \"%s\"", words[1], strings.Join(words, " "))
	}

	set, err := a.views()
	if err != nil {
		return err
	}
	var r view.Resolved
	if oneOff {
		r, err = set.ResolveOneOff(view.View{Conditions: conditions})
	} else {
		if err := optionsFor(fs, "view <name>", showing...); err != nil {
			return err
		}
		r, err = set.Resolve(words[0])
	}
	if err != nil {
		return err
	}
	l, err := a.lookup()
	if err != nil {
		return err
	}
	res, err := l.q.RunView(ctx, r, query.ViewOptions{When: *when, GroupBy: *groupBy, Sort: *sortBy, Limit: *limit})
	if err != nil {
		return usageError{msg: err.Error()}
	}
	var files []string
	if *page {
		if files, err = writeViewPage(ctx, a, l.cfg, res); err != nil {
			return err
		}
	}
	if *asJSON {
		if *page {
			return a.printJSON(struct {
				query.ViewResult
				Files []string `json:"files"`
			}{res, files})
		}
		return a.printJSON(res)
	}
	printView(a, res)
	if len(files) > 0 {
		a.out("Also written as a page:\n")
		for _, f := range files {
			a.out("  %s\n", f)
		}
	}
	return nil
}

func boolOf(b bool) *bool { return &b }

func viewList(a *app, asJSON bool) error {
	cfg, err := a.config()
	if err != nil {
		return err
	}
	s := viewSet(cfg)
	out := viewListResult{Views: []viewListEntry{}, Problems: viewProblems(cfg, s)}
	for _, v := range s.All() {
		out.Views = append(out.Views, viewListEntry{Name: v.Name, About: viewAbout(v), Curated: v.Curated})
	}
	if asJSON {
		return a.printJSON(out)
	}
	if len(out.Views) == 0 {
		a.out("There are no views yet. Write one as a [[view]] block with `sully config edit`.\n")
	} else {
		t := newTable(a.stdout)
		for _, v := range out.Views {
			mark := ""
			if !v.Curated {
				mark = "  (yours)"
			}
			t.row(v.Name, v.About+mark)
		}
		t.flush()
	}
	for _, p := range out.Problems {
		a.out("\nLeft out, because it has a problem: %s\n", p)
	}
	return nil
}

// viewAbout is a view's line in the list: its own words, or what it looks for.
func viewAbout(v view.View) string {
	if v.About != "" {
		return v.About
	}
	var parts []string
	c := v.Conditions
	add := func(key string, values []string) {
		if len(values) > 0 {
			parts = append(parts, key+" "+strings.Join(values, " or "))
		}
	}
	add("from", c.From)
	add("to", c.To)
	add("company", c.Company)
	add("kind", c.Kind)
	add("folder", c.Folder)
	add("label", c.Label)
	add("subject", c.Subject)
	if len(v.Use) > 0 {
		parts = append(parts, "uses "+strings.Join(v.Use, " and "))
	}
	if v.When != "" {
		parts = append(parts, v.When)
	}
	if len(parts) == 0 {
		return "(no description)"
	}
	return strings.Join(parts, ", ")
}

func viewShow(a *app, name string) error {
	set, err := a.views()
	if err != nil {
		return err
	}
	v, ok := set.Get(name)
	if !ok {
		_, err := set.Resolve(name)
		return err
	}
	a.out("%s", view.Format(v))
	if v.Curated {
		a.out("\n# This is one of sully's curated views. To change it, copy it, give it a new name and\n" +
			"# paste it into the settings file, or add its name to views.skip and keep this one.\n")
	}
	return nil
}

// printView lists a view's mail, group by group.
func printView(a *app, res query.ViewResult) {
	head := res.View
	if res.Period != nil {
		head += ", " + res.Period.Label
	}
	a.out("%s: %s\n", plain(head), count(res.Count, "message"))
	if res.Count == 0 {
		return
	}
	for _, g := range res.Groups {
		if res.GroupBy != view.GroupNone {
			a.out("\n%s (%d)\n", plain(g.Label), g.Count)
		} else {
			a.out("\n")
		}
		printMessages(a, g.Messages)
		if g.More > 0 {
			a.out("  ... and %d more. Show them with --limit, or a shorter period with --when\n", g.More)
		}
	}
	a.out("\nTo open one in your mail app: sully open <id>\n")
}

// writeViewPage writes a view as a Markdown file and a page beside the briefs.
func writeViewPage(ctx context.Context, a *app, cfg config.Config, res query.ViewResult) ([]string, error) {
	now := a.now()
	md := viewPage(res, a.zone)
	name := "view-" + fileWord(res.View) + "-" + now.In(a.zone).Format("2006-01-02")
	page := deliver.Brief{Title: render.Title(md), Markdown: md, Date: now, File: name}
	var files []string
	for _, format := range []string{config.FormatMarkdown, config.FormatHTML} {
		where, err := deliver.One(ctx, cfg, format, page)
		if err != nil {
			return nil, err
		}
		files = append(files, where)
	}
	return files, nil
}

// viewPage is a view as Markdown: a heading, then a section for each group, each message a line with a
// link that opens it in the mail app.
func viewPage(res query.ViewResult, zone *time.Location) string {
	var b strings.Builder
	title := pageText(res.View)
	if res.Period != nil {
		title += ", " + pageText(res.Period.Label)
	}
	fmt.Fprintf(&b, "# %s\n\n", title)
	if res.About != "" {
		fmt.Fprintf(&b, "%s\n\n", pageText(res.About))
	}
	fmt.Fprintf(&b, "%s.\n", count(res.Count, "message"))
	for _, g := range res.Groups {
		if res.GroupBy != view.GroupNone {
			fmt.Fprintf(&b, "\n## %s (%d)\n\n", pageText(g.Label), g.Count)
		} else {
			b.WriteString("\n")
		}
		for _, m := range g.Messages {
			subject := pageText(m.Subject)
			if subject == "" {
				subject = "(no subject)"
			}
			if link := pageLink(m.ClientLink); link != "" {
				subject = "[" + subject + "](" + link + ")"
			} else if link := pageLink(m.WebLink); link != "" {
				subject = "[" + subject + "](" + link + ")"
			}
			fmt.Fprintf(&b, "- %s, %s: %s\n", m.Date.In(zone).Format("2006-01-02"), pageText(senderOf(m.From)), subject)
		}
		if g.More > 0 {
			fmt.Fprintf(&b, "- %s\n", render.MoreLine(g.More))
		}
	}
	return b.String()
}

// fileWord turns a view's name into a part of a file name: letters and numbers, joined by dashes.
func fileWord(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(r)
			dash = false
		} else {
			dash = true
		}
	}
	if b.Len() == 0 {
		return "view"
	}
	return b.String()
}
