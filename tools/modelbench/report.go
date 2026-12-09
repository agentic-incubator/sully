package main

import (
	"bufio"
	"context"
	"debug/buildinfo"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/agentic-incubator/sully/internal/recipe"
)

// briefOut is the part of `sully brief --json` the scorer reads.
type briefOut struct {
	Path         string `json:"path"`
	WindowStart  string `json:"window_start"`
	WindowEnd    string `json:"window_end"`
	Messages     int    `json:"messages"`
	MessagesRead int    `json:"messages_read"`
	MessagesCut  int    `json:"messages_cut"`
	Candidates   []struct {
		Section string `json:"section"`
		Count   int    `json:"count"`
	} `json:"candidates"`
}

// markdownPath is the Markdown copy of a brief, whichever copy sully named first.
func markdownPath(path string) string {
	return strings.TrimSuffix(path, filepath.Ext(path)) + ".md"
}

func (b briefOut) cands() map[string]int {
	out := map[string]int{}
	for _, c := range b.Candidates {
		out[c.Section] = c.Count
	}
	return out
}

// sameInputs says whether two runs of a window were handed the same mail. When they were not (the day
// moved on, or a mail was downloaded in between), their scores are not comparable. The window's end is
// left out: a window given by --since runs up to the moment it is written, and the frozen index gains
// no mail after that.
func sameInputs(a, b briefOut) bool {
	return a.WindowStart == b.WindowStart && a.Messages == b.Messages &&
		a.MessagesRead == b.MessagesRead && maps.Equal(a.cands(), b.cands())
}

// buildOf names the commit a Go binary was built from, from the build information Go keeps in it.
func buildOf(path string) string {
	info, err := buildinfo.ReadFile(path)
	if err != nil {
		return "unknown (" + err.Error() + ")"
	}
	rev, dirty := "", false
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	if rev == "" {
		return "a build with no commit recorded"
	}
	if len(rev) > 12 {
		rev = rev[:12]
	}
	if dirty {
		rev += " with changes not yet committed"
	}
	return "commit " + rev
}

// closeTokens says whether two prompts were about the same size. They are never quite equal: each
// request wraps mail text in a fresh random fence, and a window given by --since ends at a new time.
// More than 1% apart means the mail sent was not the same.
func closeTokens(a, b int) bool {
	if a == 0 || b == 0 {
		return true // no call noted, as when the model was not asked
	}
	d := a - b
	if d < 0 {
		d = -d
	}
	return d*100 <= max(a, b)
}

// reviewOut is the part of `sully review --json` the scorer reads.
type reviewOut struct {
	Receipts       int      `json:"receipts"`
	ModelUsed      bool     `json:"model_used"`
	ModelNote      string   `json:"model_note"`
	AmountsRemoved int      `json:"amounts_removed"`
	Sections       []string `json:"sections"`
	EmptySections  []string `json:"empty_sections"`
}

// extractOut is the part of `sully extract --json` the scorer reads.
type extractOut struct {
	Read       int   `json:"read"`
	Purchases  int   `json:"purchases"`
	Rejected   []any `json:"rejected"`
	Unreadable int   `json:"unreadable"`
}

// callSum adds up the proxy's notes for one step.
type callSum struct {
	Calls, Prompt, Completion, Cut, Failed int
}

func readCalls(path string) (map[callTag]callSum, error) {
	out := map[callTag]callSum{}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var c call
		if json.Unmarshal(sc.Bytes(), &c) != nil {
			continue
		}
		s := out[c.callTag]
		s.Calls++
		s.Prompt += c.PromptTokens
		s.Completion += c.CompletionTokens
		if c.Finish == "length" {
			s.Cut++
		}
		if c.Code != 200 {
			s.Failed++
		}
		out[c.callTag] = s
	}
	return out, sc.Err()
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// runData is what one run left in its folder.
type runData struct {
	run      Run
	steps    map[string]stepRecord
	briefs   map[string]briefOut
	sections map[string]map[string]*section // by window
	review   *reviewOut
	extract  *extractOut
	receipts map[int64][]receiptRow
	problems []string
}

func loadRun(ctx context.Context, p Plan, r Run) (*runData, error) {
	dir := filepath.Join(p.Out, r.Name)
	d := &runData{run: r, steps: map[string]stepRecord{}, briefs: map[string]briefOut{}, sections: map[string]map[string]*section{}}
	var steps []stepRecord
	if err := readJSON(filepath.Join(dir, "steps.json"), &steps); err != nil {
		return nil, err
	}
	for _, s := range steps {
		d.steps[s.Step] = s
	}
	for _, w := range p.Windows {
		var b briefOut
		if err := readJSON(filepath.Join(dir, w.Name+".json"), &b); err != nil {
			d.problems = append(d.problems, fmt.Sprintf("%s: no answer from sully", w.Name))
			continue
		}
		d.briefs[w.Name] = b
		md, err := os.ReadFile(markdownPath(b.Path))
		if err != nil {
			d.problems = append(d.problems, fmt.Sprintf("%s: the brief could not be read", w.Name))
			continue
		}
		d.sections[w.Name] = parseBrief(string(md))
	}
	if s, ok := d.steps["review"]; ok && s.Exit == 0 {
		var rv reviewOut
		if readJSON(filepath.Join(dir, "review.json"), &rv) == nil {
			d.review = &rv
		}
	}
	if s, ok := d.steps["receipts"]; ok {
		var ex extractOut
		if readJSON(filepath.Join(dir, "receipts.json"), &ex) == nil {
			d.extract = &ex
		}
		rows, err := readReceipts(ctx, filepath.Join(dir, "index.db"), s.Started)
		if err != nil {
			d.problems = append(d.problems, "receipts: "+err.Error())
		} else {
			d.receipts = rows
		}
	}
	return d, nil
}

func scoreAll(ctx context.Context, p Plan) error {
	calls := map[callTag]callSum{}
	var runs []*runData
	for _, r := range p.Runs {
		d, err := loadRun(ctx, p, r)
		if errors.Is(err, os.ErrNotExist) {
			continue // not run yet
		}
		if err != nil {
			return fmt.Errorf("run %s: %w", r.Name, err)
		}
		runs = append(runs, d)
		c, err := readCalls(filepath.Join(p.Out, r.Name, "calls.jsonl"))
		if err != nil {
			return fmt.Errorf("run %s: %w", r.Name, err)
		}
		maps.Copy(calls, c)
	}
	if len(runs) == 0 {
		return errors.New("no run has results yet")
	}
	ref := reference(p, runs)
	if err := writeSections(filepath.Join(p.Out, "sections.csv"), p, runs, ref); err != nil {
		return err
	}
	if err := writeSteps(filepath.Join(p.Out, "steps.csv"), runs, calls); err != nil {
		return err
	}
	sum := summary(p, runs, ref, calls)
	if err := os.WriteFile(filepath.Join(p.Out, "summary.md"), []byte(sum), 0o600); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "wrote", filepath.Join(p.Out, "summary.md"))
	return nil
}

// sectionNames lists, in the catalog's order, every section a window's runs handed messages to or listed.
func sectionNames(window string, runs []*runData) []string {
	seen := map[string]bool{}
	for _, d := range runs {
		for name, n := range d.briefs[window].cands() {
			if n > 0 {
				seen[name] = true
			}
		}
		for name := range d.sections[window] {
			seen[name] = true
		}
	}
	var out []string
	for _, name := range recipe.Names() {
		if seen[name] {
			out = append(out, name)
			delete(seen, name)
		}
	}
	return append(out, slices.Sorted(maps.Keys(seen))...)
}

func pct(f float64) string {
	if f < 0 {
		return ""
	}
	return strconv.FormatFloat(f*100, 'f', 0, 64)
}

func writeSections(path string, p Plan, runs []*runData, ref *runData) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	w := csv.NewWriter(f)
	_ = w.Write([]string{"run", "window", "section", "written_by", "candidates", "rows", "heading_count", "ref_rows", "both", "recall_pct", "precision_pct", "left_out", "inputs_match"})
	for _, win := range p.Windows {
		for _, d := range runs {
			b := d.briefs[win.Name]
			cands := b.cands()
			secs := d.sections[win.Name]
			var refSecs map[string]*section
			if ref != nil {
				refSecs = ref.sections[win.Name]
			}
			out := leftOut(cands, secs, refSecs)
			match := ""
			if ref != nil {
				match = strconv.FormatBool(sameInputs(b, ref.briefs[win.Name]))
			}
			for _, name := range sectionNames(win.Name, runs) {
				s := secs[name]
				got := map[string]bool{}
				shown := 0
				if s != nil {
					got, shown = s.Links, s.Shown
				}
				refLinks := map[string]bool{}
				if ref != nil {
					if rs := ref.sections[win.Name][name]; rs != nil {
						refLinks = rs.Links
					}
				}
				a := agree(refLinks, got)
				_ = w.Write([]string{d.run.Name, win.Name, name, writtenBy(name), strconv.Itoa(cands[name]), strconv.Itoa(len(got)),
					strconv.Itoa(shown), strconv.Itoa(a.Ref), strconv.Itoa(a.Both), pct(a.recall()), pct(a.precision()),
					strconv.FormatBool(slices.Contains(out, name)), match})
			}
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func writeSteps(path string, runs []*runData, calls map[callTag]callSum) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	w := csv.NewWriter(f)
	_ = w.Write([]string{"run", "step", "secs", "peak_mb", "exit", "calls", "prompt_tokens", "completion_tokens", "cut_at_limit", "failed"})
	for _, d := range runs {
		for _, name := range slices.Sorted(maps.Keys(d.steps)) {
			s := d.steps[name]
			c := calls[callTag{Run: d.run.Name, Step: name}]
			_ = w.Write([]string{d.run.Name, name, strconv.FormatFloat(s.Secs, 'f', 1, 64), strconv.Itoa(s.PeakMB), strconv.Itoa(s.Exit),
				strconv.Itoa(c.Calls), strconv.Itoa(c.Prompt), strconv.Itoa(c.Completion), strconv.Itoa(c.Cut), strconv.Itoa(c.Failed)})
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func dur(secs float64) string {
	if secs < 90 {
		return fmt.Sprintf("%.0f s", secs)
	}
	return fmt.Sprintf("%.1f min", secs/60)
}

func gb(mb int) string {
	if mb == 0 {
		return ""
	}
	return fmt.Sprintf("%.1f GB", float64(mb)/1024)
}

// summary is the short Markdown report: one table per window, then the review and the receipts.
func summary(p Plan, runs []*runData, ref *runData, calls map[callTag]callSum) string {
	var sb strings.Builder
	sb.WriteString("# Model bench results\n\n")
	fmt.Fprintf(&sb, "sully under test: %s.\n\n", buildOf(p.Sully))
	if ref != nil {
		fmt.Fprintf(&sb, "Reference: %s. Recall is the share of the reference's linked messages a run also listed, in the sections the model writes; precision the share of a run's that the reference also listed.\n\n", ref.run.Name)
	}
	sb.WriteString("| Run | Model | Note |\n|---|---|---|\n")
	for _, d := range runs {
		fmt.Fprintf(&sb, "| %s | %s | %s |\n", d.run.Name, d.run.Model, d.run.Note)
	}
	for _, win := range p.Windows {
		fmt.Fprintf(&sb, "\n## %s\n", win.Name)
		groupTables(&sb, win.Name, runs, ref)
		sb.WriteString("| Run | Time | Peak memory | Calls | Cut at limit | Rows (model) | Recall | Precision | Left out | Same mail as ref |\n|---|---|---|---|---|---|---|---|---|---|\n")
		for _, d := range runs {
			s := d.steps[win.Name]
			c := calls[callTag{Run: d.run.Name, Step: win.Name}]
			b := d.briefs[win.Name]
			got := modelLinks(d.sections[win.Name])
			recall, precision, match := "", "", ""
			if ref != nil {
				a := agree(modelLinks(ref.sections[win.Name]), got)
				recall, precision = pct(a.recall()), pct(a.precision())
				if recall != "" {
					recall += "%"
				}
				if precision != "" {
					precision += "%"
				}
				match = "yes"
				rc := calls[callTag{Run: ref.run.Name, Step: win.Name}]
				rs := ref.steps[win.Name]
				switch {
				case rs.Exit != 0 || rs.Problem != "":
					match = "the reference failed"
				case !sameInputs(b, ref.briefs[win.Name]):
					match = "**no**"
				case !closeTokens(c.Prompt, rc.Prompt):
					match = fmt.Sprintf("**no**: %d prompt tokens, ref %d", c.Prompt, rc.Prompt)
				}
			}
			var refSecs map[string]*section
			if ref != nil {
				refSecs = ref.sections[win.Name]
			}
			out := strings.Join(leftOut(b.cands(), d.sections[win.Name], refSecs), ", ")
			if s.Exit != 0 || s.Problem != "" {
				out = strings.TrimSpace(fmt.Sprintf("failed (exit %d) %s", s.Exit, s.Problem))
			}
			fmt.Fprintf(&sb, "| %s | %s | %s | %d | %d | %d | %s | %s | %s | %s |\n", d.run.Name, dur(s.Secs), gb(s.PeakMB), c.Calls, c.Cut,
				len(got), recall, precision, out, match)
		}
	}
	if p.ReviewYear > 0 {
		fmt.Fprintf(&sb, "\n## Review %d\n\n| Run | Time | Model's words used | Amounts taken out | Empty sections |\n|---|---|---|---|---|\n", p.ReviewYear)
		for _, d := range runs {
			s := d.steps["review"]
			if d.review == nil {
				fmt.Fprintf(&sb, "| %s | %s | failed (exit %d) | | |\n", d.run.Name, dur(s.Secs), s.Exit)
				continue
			}
			used := "yes"
			if !d.review.ModelUsed {
				used = "no: " + d.review.ModelNote
			}
			fmt.Fprintf(&sb, "| %s | %s | %s | %d | %d |\n", d.run.Name, dur(s.Secs), used, d.review.AmountsRemoved, len(d.review.EmptySections))
		}
	}
	if p.Receipts > 0 {
		sb.WriteString("\n## Receipts read\n\nOn the mails the reference read. A row matches when kind, amount and currency agree.\n\n| Run | Time | Mails read | Not read | Rows matched | Missed | Extra | Rejected by sully |\n|---|---|---|---|---|---|---|---|\n")
		for _, d := range runs {
			s := d.steps["receipts"]
			rejected := 0
			if d.extract != nil {
				rejected = len(d.extract.Rejected)
			}
			if ref == nil || ref.receipts == nil || d.receipts == nil {
				fmt.Fprintf(&sb, "| %s | %s | %d | | | | | %d |\n", d.run.Name, dur(s.Secs), len(d.receipts), rejected)
				continue
			}
			c := compareReceipts(ref.receipts, d.receipts)
			fmt.Fprintf(&sb, "| %s | %s | %d | %d | %d of %d | %d | %d | %d |\n", d.run.Name, dur(s.Secs), c.Sample-c.Unread, c.Unread, c.Matched, c.RefRows, c.Missed, c.Extra, rejected)
		}
	}
	var problems []string
	for _, d := range runs {
		for _, pr := range d.problems {
			problems = append(problems, d.run.Name+": "+pr)
		}
	}
	if len(problems) > 0 {
		sb.WriteString("\n## Problems\n\n")
		for _, pr := range problems {
			sb.WriteString("- " + pr + "\n")
		}
	}
	return sb.String()
}

// reference is the run the plan names, or, for a group of repeated runs, a run made of what most of
// them listed: a message counts when more than half the runs listed it in that section, and a receipt
// row when more than half the runs that read its mail wrote it.
func reference(p Plan, runs []*runData) *runData {
	var members []*runData
	for _, d := range runs {
		if d.run.Name == p.Reference {
			return d
		}
		if d.run.group() == p.Reference {
			members = append(members, d)
		}
	}
	switch len(members) {
	case 0:
		return nil
	case 1:
		return members[0]
	}
	first := members[0]
	c := &runData{run: Run{Name: fmt.Sprintf("%s (what most of its %d runs listed)", p.Reference, len(members)), Group: p.Reference, Model: first.run.Model},
		steps: map[string]stepRecord{}, briefs: first.briefs, sections: map[string]map[string]*section{}}
	half := len(members) / 2
	for name, st := range first.steps {
		ok := 0
		for _, m := range members {
			if ms := m.steps[name]; ms.Exit == 0 && ms.Problem == "" {
				ok++
			}
		}
		st.Exit, st.Problem = 0, ""
		if ok <= half {
			st.Exit, st.Problem = 1, "most of the reference's runs failed"
		}
		c.steps[name] = st
	}
	for win := range first.briefs {
		votes := map[string]map[string]int{}
		for _, m := range members {
			for name, sec := range m.sections[win] {
				if votes[name] == nil {
					votes[name] = map[string]int{}
				}
				for l := range sec.Links {
					votes[name][l]++
				}
			}
		}
		secs := map[string]*section{}
		for name, v := range votes {
			sec := &section{Name: name, Links: map[string]bool{}}
			for l, n := range v {
				if n > half {
					sec.Links[l] = true
				}
			}
			secs[name] = sec
		}
		c.sections[win] = secs
	}
	var rcpts []map[int64][]receiptRow
	for _, m := range members {
		if m.receipts != nil {
			rcpts = append(rcpts, m.receipts)
		}
	}
	if len(rcpts) > 0 {
		c.receipts = majorityReceipts(rcpts)
	}
	return c
}

// majorityReceipts keeps the mails more than half the runs read, and for each the rows more than half
// of those runs wrote (a row written twice in a mail counts twice).
func majorityReceipts(runs []map[int64][]receiptRow) map[int64][]receiptRow {
	read := map[int64]int{}
	for _, r := range runs {
		for id := range r {
			read[id]++
		}
	}
	out := map[int64][]receiptRow{}
	for id, n := range read {
		if n*2 <= len(runs) {
			continue
		}
		// For each row, how many times each run wrote it; keep the median count.
		counts := map[receiptRow][]int{}
		for _, r := range runs {
			rows, ok := r[id]
			if !ok {
				continue
			}
			per := map[receiptRow]int{}
			for _, row := range rows {
				per[row]++
			}
			for row, k := range per {
				counts[row] = append(counts[row], k)
			}
		}
		out[id] = []receiptRow{}
		for row, ks := range counts {
			for len(ks) < n {
				ks = append(ks, 0)
			}
			slices.Sort(ks)
			for range ks[len(ks)/2] {
				out[id] = append(out[id], row)
			}
		}
	}
	return out
}

// groups lists the runs by group, in the plan's order.
func groups(runs []*runData) (names []string, by map[string][]*runData) {
	by = map[string][]*runData{}
	for _, d := range runs {
		g := d.run.group()
		if by[g] == nil {
			names = append(names, g)
		}
		by[g] = append(by[g], d)
	}
	return names, by
}

// spread writes the middle value of a list, and the lowest and highest when there are several.
func spread(vals []float64, format func(float64) string) string {
	if len(vals) == 0 {
		return ""
	}
	v := slices.Clone(vals)
	slices.Sort(v)
	mid := v[len(v)/2]
	if len(v)%2 == 0 {
		mid = (v[len(v)/2-1] + v[len(v)/2]) / 2
	}
	if len(v) == 1 || v[0] == v[len(v)-1] {
		return format(mid)
	}
	return fmt.Sprintf("%s (%s to %s)", format(mid), format(v[0]), format(v[len(v)-1]))
}

func pctOf(f float64) string { return strconv.FormatFloat(f*100, 'f', 0, 64) + "%" }
func whole(f float64) string { return strconv.FormatFloat(f, 'f', 0, 64) }

// groupTables writes, for one window, a line per model (its repeats together) and a table of the
// sections the model writes: the middle of each model's repeats, with the lowest and highest.
func groupTables(sb *strings.Builder, win string, runs []*runData, ref *runData) {
	names, by := groups(runs)
	fmt.Fprintf(sb, "\nBy model, the middle of its runs (lowest to highest):\n\n| Model | Runs | Time | Rows (model) | Recall | Precision | Left out (runs) |\n|---|---|---|---|---|---|---|\n")
	for _, g := range names {
		var secs, rows, recall, precision []float64
		leftCount := map[string]int{}
		for _, d := range by[g] {
			st := d.steps[win]
			if st.Exit != 0 || st.Problem != "" {
				leftCount["failed"]++
				continue
			}
			secs = append(secs, st.Secs)
			got := modelLinks(d.sections[win])
			rows = append(rows, float64(len(got)))
			var refSecs map[string]*section
			if ref != nil {
				refSecs = ref.sections[win]
				a := agree(modelLinks(refSecs), got)
				if r := a.recall(); r >= 0 {
					recall = append(recall, r)
				}
				if p := a.precision(); p >= 0 {
					precision = append(precision, p)
				}
			}
			for _, n := range leftOut(d.briefs[win].cands(), d.sections[win], refSecs) {
				leftCount[n]++
			}
		}
		var left []string
		for _, n := range slices.Sorted(maps.Keys(leftCount)) {
			left = append(left, fmt.Sprintf("%s (%d)", n, leftCount[n]))
		}
		fmt.Fprintf(sb, "| %s | %d | %s | %s | %s | %s | %s |\n", g, len(by[g]), spread(secs, func(f float64) string { return dur(f) }),
			spread(rows, whole), spread(recall, pctOf), spread(precision, pctOf), strings.Join(left, ", "))
	}
	var model []string
	for _, n := range sectionNames(win, runs) {
		if writtenBy(n) == recipe.ByModel {
			model = append(model, n)
		}
	}
	if len(model) == 0 {
		return
	}
	sb.WriteString("\nRows each section listed, the middle of each model's runs (recall against the reference). \"Handed\" is how many messages sully gave that section; – means it has none of its own, and the model picks from all the mail.\n\n| Section | Handed |")
	for _, g := range names {
		sb.WriteString(" " + g + " |")
	}
	sb.WriteString("\n|---|---|" + strings.Repeat("---|", len(names)) + "\n")
	for _, n := range model {
		handed := "–"
		if c, ok := runs[0].briefs[win].cands()[n]; ok {
			handed = strconv.Itoa(c)
		}
		fmt.Fprintf(sb, "| %s | %s |", n, handed)
		for _, g := range names {
			var rows, recall []float64
			for _, d := range by[g] {
				got := map[string]bool{}
				if s := d.sections[win][n]; s != nil {
					got = s.Links
				}
				rows = append(rows, float64(len(got)))
				if ref != nil {
					refLinks := map[string]bool{}
					if rs := ref.sections[win][n]; rs != nil {
						refLinks = rs.Links
					}
					if r := agree(refLinks, got).recall(); r >= 0 {
						recall = append(recall, r)
					}
				}
			}
			cell := spread(rows, whole)
			if len(recall) > 0 {
				cell += " (" + spread(recall, pctOf) + ")"
			}
			sb.WriteString(" " + cell + " |")
		}
		sb.WriteString("\n")
	}
	sb.WriteString("\nEach run:\n\n")
}
