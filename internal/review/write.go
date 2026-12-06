package review

import (
	"context"
	_ "embed" // the prompt
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/agent"
	"github.com/agentic-incubator/sully/internal/engine"
)

//go:embed write.md
var writePrompt string

// Writing a review. Go renders every heading, table, list and number. The model is asked for two
// things only: one sentence for the Money section, and a few words per month for the "What drove it"
// column. It is given the computed facts, never a mail. Its words are cleaned to one line of plain
// text, and any amount in them that Go did not print is taken out. Without a model, or when it fails,
// Go writes those words itself and the review is complete all the same.

// Report says how a review was written.
type Report struct {
	Year     int
	Sections []string // the sections written, in the order they appear
	Empty    []string // sections that are on and had nothing to show
	// ModelUsed is true when words the model wrote are in the review.
	ModelUsed bool
	// ModelNote says, in plain words, why the model's words are not in the review when it was asked for
	// them. "" when they are, or when no model was asked.
	ModelNote string
	// Removed are the amounts taken out because Go had not computed them.
	Removed []string
	// Dropped is how many of the model's sentences were left out: empty once cleaned, or reading like an
	// instruction.
	Dropped int
}

// Fixed notes for Report.ModelNote.
const (
	noteModelFailed     = "The model did not answer, so the review was written without its remarks."
	noteModelUnreadable = "The model's answer could not be read, so the review was written without its remarks."
)

// sentences are the words the model may write.
type sentences struct {
	Money  string
	Months [12]string
}

// Write lays a year's totals out as Markdown. model may be nil: the review is then written by Go
// alone. An error is returned only when ctx ends; a model that fails is noted in the report.
func Write(ctx context.Context, model Model, t Totals, r Recipe) (markdown string, rep Report, err error) {
	rep = Report{Year: t.Year}
	var words sentences
	draft := newPage(t, r, words)
	draft.render()
	if model != nil && draft.wantsWords() {
		fence := agent.NewFence()
		instruction := fmt.Sprintf("Write the remarks for the %d review, as JSON.", t.Year)
		answer, callErr := model.Complete(ctx, writePrompt+"\n"+fence.Rule(), instruction, fence.Wrap(draft.facts()))
		switch {
		case ctx.Err() != nil:
			return "", rep, ctx.Err()
		case callErr != nil:
			rep.ModelNote = noteModelFailed
		default:
			raw, parseErr := parseSentences(answer)
			if parseErr != nil {
				rep.ModelNote = noteModelUnreadable
				break
			}
			allowed := draft.allowedList()
			check := func(s string, limit int) string {
				if strings.TrimSpace(s) == "" {
					return ""
				}
				cleaned, removed := checkAmounts(cleanSentence(s, limit), allowed)
				rep.Removed = append(rep.Removed, removed...)
				if cleaned == "" {
					rep.Dropped++
				}
				return cleaned
			}
			words.Money = check(raw.Money, maxMoneySentence)
			for i := range words.Months {
				words.Months[i] = check(raw.Months[i], maxMonthPhrase)
			}
		}
	}
	p := newPage(t, r, words)
	md := p.render()
	rep.Sections, rep.Empty, rep.ModelUsed = p.written, p.empty, p.usedWords
	// The last check runs over the whole page: whatever carries an amount Go did not print, be it a
	// sentence or a merchant's name, loses it.
	md, removed := checkAmounts(md, p.allowedList())
	rep.Removed = append(rep.Removed, removed...)
	return md, rep, nil
}

// parseSentences finds the model's JSON answer and reads the sentences out of it.
func parseSentences(answer string) (sentences, error) {
	var out sentences
	s := engine.StripThinking(answer)
	for tries, from := 0, 0; tries < 20; tries++ {
		i := strings.IndexByte(s[from:], '{')
		if i < 0 {
			break
		}
		from += i
		var v map[string]any
		if err := json.NewDecoder(strings.NewReader(s[from:])).Decode(&v); err != nil {
			from++
			continue
		}
		money, hasMoney := v["money"]
		months, hasMonths := v["months"]
		if !hasMoney && !hasMonths {
			from++
			continue
		}
		out.Money, _ = money.(string)
		if byMonth, ok := months.(map[string]any); ok {
			for key, value := range byMonth {
				text, isText := value.(string)
				if m := monthOf(key); m > 0 && isText {
					out.Months[m-1] = text
				}
			}
		}
		return out, nil
	}
	return out, errNotJSON
}

// monthOf reads a month from a key the model wrote: "Jan", "January", "1", "01" or "2025-01".
func monthOf(key string) time.Month {
	key = strings.ToLower(strings.TrimSpace(key))
	if len(key) == 7 && key[4] == '-' {
		key = key[5:]
	}
	if n, err := strconv.Atoi(key); err == nil {
		if n >= 1 && n <= 12 {
			return time.Month(n)
		}
		return 0
	}
	for m := time.January; m <= time.December; m++ {
		if name := strings.ToLower(m.String()); key == name || key == name[:3] {
			return m
		}
	}
	return 0
}

// wantsWords reports whether the review has a place for the model's words: a Money paragraph or a
// month table, and spending to talk about.
func (p *page) wantsWords() bool {
	if len(p.t.Money) == 0 || p.t.Money[0].Spent == 0 {
		return false
	}
	return p.r.Has(SectionMoney) || p.r.Has(SectionByMonth)
}

// facts is what the model is told: computed numbers, and the names and short descriptions of the
// largest purchases of each month. No mail text is in it.
func (p *page) facts() string {
	t := p.t
	c := t.Money[0]
	var b strings.Builder
	fmt.Fprintf(&b, "Year: %d\n", t.Year)
	fmt.Fprintf(&b, "Spent: %s in %s\n", FormatMoney(c.Spent, c.Currency), plural(c.Purchases, "purchase", "purchases"))
	if c.RefundCount > 0 {
		fmt.Fprintf(&b, "Came back: %s in %s\n", FormatMoney(c.Refunded, c.Currency), plural(c.RefundCount, "refund", "refunds"))
	}
	if len(c.BigMonths) > 0 {
		names := make([]string, len(c.BigMonths))
		for i, m := range c.BigMonths {
			names[i] = m.String()
		}
		fmt.Fprintf(&b, "Big months: %s\n", strings.Join(names, ", "))
	}
	if c.Quietest != 0 {
		fmt.Fprintf(&b, "Quietest month: %s\n", c.Quietest)
	}
	for _, other := range t.Money[1:] {
		if other.Currency != "" && other.Spent > 0 {
			fmt.Fprintf(&b, "Also spent, in another currency: %s\n", FormatMoney(other.Spent, other.Currency))
		}
	}
	b.WriteString("\nEach month, its largest purchases first (who was paid: what for; category):\n")
	for i := 0; i < t.Months && i < len(c.Months); i++ {
		m := c.Months[i]
		if m.Spent == 0 {
			continue
		}
		var tops []string
		for _, r := range m.Top {
			top := safe(r.Merchant)
			if d := what(r.Description); d != "" {
				top += ": " + d
			}
			tops = append(tops, top+"; "+safe(r.Category))
		}
		fmt.Fprintf(&b, "%s: %s spent on %s. %s\n", m.Month.String()[:3], FormatMoney(m.Spent, c.Currency),
			plural(m.Count, "purchase", "purchases"), strings.Join(tops, " | "))
	}
	if len(t.Travel.Trips) > 0 {
		var trips []string
		for _, trip := range t.Travel.Trips {
			if trip.Place != "" && !trip.From.IsZero() {
				trips = append(trips, safe(trip.Place)+" ("+span(trip.From, trip.To)+")")
			}
		}
		if len(trips) > 0 {
			fmt.Fprintf(&b, "\nTrips: %s\n", strings.Join(trips, "; "))
		}
	}
	return b.String()
}

// allowedList is every amount the page printed, the longest first.
func (p *page) allowedList() []string {
	out := make([]string, 0, len(p.allowed))
	for a := range p.allowed {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool {
		if len(out[i]) != len(out[j]) {
			return len(out[i]) > len(out[j])
		}
		return out[i] < out[j]
	})
	return out
}
