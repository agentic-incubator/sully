package brief_test

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/brief"
	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/deliver"
)

// cannedModel stands in for an engine: it answers every request with the same two sections.
type cannedModel struct{}

func (cannedModel) Complete(_ context.Context, _, _, _ string) (string, error) {
	return `## Needs you
- **Dana Reyes** (Gmail, VIP): confirm the venue deposit of $450.00 by Monday. [open](#m2)
- **Sam Okafor** (Gmail): which logo, A or B? See [the mock-ups](https://logos.example.net/made-up). [open](#m3)

## Security
- **CloudBox**: your password was changed. [open](#m26)
`, nil
}

// Run writes one brief from start to end. In sully the parts of Deps are the real things:
//
//	brief.Deps{
//		Config:    cfg,                  // config.Load
//		Index:     queryEngine,          // *query.Engine
//		Mail:      source,               // a bridge.Source: Apple Mail or Thunderbird
//		Model:     eng,                  // an engine.Engine
//		Records:   db,                   // *store.DB
//		LastBrief: lastWindowEnd,        // where the newest recorded brief's window ended
//		LastScheduled: lastTimerEnd,     // the same for the newest brief the timer wrote
//		Kept:      keptByRule,           // from the filing log
//		Purchases: purchasesIn,          // from the purchases sully has worked out
//	}
//
// This example asks for a preview, which is written from the made-up mailbox that ships with sully and
// needs only settings and a model. The page and the Markdown are handed to Deliver; here they are
// kept in memory.
func ExampleRun() {
	cfg := config.Default()
	cfg.Engine.ContextTokens = 0 // the model takes the whole day in one call

	var files []string
	deps := brief.Deps{
		Config: cfg,
		Model:  cannedModel{},
		Deliver: func(_ context.Context, c config.Config, b deliver.Brief) []deliver.Result {
			var out []deliver.Result
			for _, format := range c.Brief.Deliver {
				files = append(files, b.File+" as "+format)
				out = append(out, deliver.Result{Format: format, Where: b.File + ".md"})
			}
			return out
		},
	}
	now := time.Date(2026, 12, 5, 6, 0, 0, 0, time.FixedZone("PST", -8*3600))

	res, err := brief.Run(context.Background(), deps, brief.Options{Now: now, Preview: true})
	if err != nil {
		fmt.Println("no brief:", err)
		return
	}
	fmt.Println(res.Title)
	fmt.Printf("%d messages, %d read; %d invented link removed; %d under Heads-up\n", res.Messages, res.Read, res.Guard.LinksRemoved, res.Guard.Flagged)
	fmt.Println("delivered:", strings.Join(files, ", "))
	fmt.Println()
	fmt.Println(section(res.Markdown, "## Needs you"))

	// Output:
	// Mail brief, Saturday 5 December
	// 29 messages, 18 read; 1 invented link removed; 2 under Heads-up
	// delivered: preview-2026-12-05-0600 as markdown
	//
	// ## Needs you (2)
	//
	// | Who | What | Link |
	// | --- | --- | --- |
	// | **Dana Reyes** (Gmail, VIP) | confirm the venue deposit of $450.00 by Monday. | [open](https://example.com/sample-mail/1) |
	// | **Sam Okafor** (Gmail) | which logo, A or B? See the mock-ups. | [open](https://example.com/sample-mail/2) |
}

// A scheduled run asks Due whether it is time, and WindowFor what the brief covers.
func ExampleDue() {
	la := time.FixedZone("PST", -8*3600)
	settings := config.Default().Brief // every 24h, at 06:00, every day

	last := time.Date(2026, 12, 5, 6, 0, 4, 0, la) // where yesterday's brief ended
	for _, now := range []time.Time{
		time.Date(2026, 12, 5, 19, 30, 0, 0, la),
		time.Date(2026, 12, 6, 6, 0, 0, 0, la),
		time.Date(2026, 12, 6, 9, 30, 0, 0, la), // the computer was asleep at 06:00
	} {
		due, why := brief.Due(now, last, settings)
		fmt.Printf("%s: %v (%s)\n", now.Format("Mon 15:04"), due, why)
	}
	start, end := brief.WindowFor(time.Date(2026, 12, 6, 9, 30, 0, 0, la), last, settings)
	fmt.Printf("covers %s to %s\n", start.Format("Mon 15:04"), end.Format("Mon 15:04"))

	// Output:
	// Sat 19:30: false (the last brief covered up to Sat 5 Dec 06:00; the next one is due on Sun 6 Dec at 06:00)
	// Sun 06:00: true (the last brief covered up to Sat 5 Dec 06:00, and one is due every day at 06:00)
	// Sun 09:30: true (the last brief covered up to Sat 5 Dec 06:00, and one is due every day at 06:00)
	// covers Sat 06:00 to Sun 09:30
}

// section cuts one section out of a brief.
func section(md, heading string) string {
	_, rest, found := strings.Cut(md, heading)
	if !found {
		return ""
	}
	if i := strings.Index(rest, "\n## "); i >= 0 {
		rest = rest[:i]
	}
	return strings.TrimSpace(heading + rest)
}
