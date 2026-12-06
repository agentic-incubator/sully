package brief

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/deliver"
	"github.com/agentic-incubator/sully/internal/query"
)

// longMail is a made-up busy day: sixty mails from people, each with 3000 characters of text.
func longMail() (*fakeIndex, *fakeMail) {
	idx, mail := testMail()
	idx.needs, idx.waiting = nil, nil
	var personal []query.MessageSummary
	for i := range 60 {
		id := int64(200 + i)
		from := query.Address{Name: fmt.Sprintf("Person %d", i), Email: fmt.Sprintf("person%d@example.com", i)}
		personal = append(personal, msg(id, 10+i*20, me, from, fmt.Sprintf("Plans, part %d", i), false))
		mail.bodies[id] = bridge.Body{Text: strings.Repeat(fmt.Sprintf("Line %d of a long made-up mail. ", i), 200)[:3000]}
	}
	idx.data.Personal = list(personal...)
	idx.data.Total = len(personal) + idx.data.Bulk.Count
	return idx, mail
}

type budgetRun struct {
	res   Result
	calls []call
	limit int // the most bytes one call may hold, its instructions and input together
}

func runWithBudget(t *testing.T, budget int) budgetRun {
	t.Helper()
	idx, mail := longMail()
	model := &fakeModel{}
	cfg := config.Default()
	cfg.Engine.ContextTokens = budget
	deps := Deps{Config: cfg, Index: idx, Mail: mail, Model: model,
		Deliver: func(context.Context, config.Config, deliver.Brief) []deliver.Result {
			return []deliver.Result{{Format: config.FormatMarkdown, Where: "brief.md"}}
		}}
	res, err := Run(context.Background(), deps, Options{Now: testEnd, Since: testStart})
	if err != nil {
		t.Fatal(err)
	}
	// A call's instructions and input together fit in six tenths of the budget, at three bytes a token.
	return budgetRun{res: res, calls: model.calls, limit: budget * bytesPerToken * 6 / 10}
}

// How much text a brief reads grows with what the model can take in (engine.context_tokens): a large
// context reads more mail whole and in one call, and a small one still gets every call within its size.
func TestReadingGrowsWithTheBudget(t *testing.T) {
	small, large := runWithBudget(t, 8192), runWithBudget(t, 131072)
	whole := func(r Result) int { return r.Read - r.Cut }
	for name, b := range map[string]budgetRun{"8192": small, "131072": large} {
		t.Logf("%s tokens: %d texts read, %d whole, %d calls", name, b.res.Read, whole(b.res), len(b.calls))
	}

	// A small context: the default 2000 characters of a mail and 60000 in all, in several calls that
	// each fit. Every 3000-character text is cut; only the short list mail from Sam is read whole.
	if whole(small.res) != 1 || small.res.Cut < 30 {
		t.Errorf("8192 tokens: %d texts read, %d cut; want every long one cut", small.res.Read, small.res.Cut)
	}
	// Several calls, but no more than it takes: each call carries the instructions for its own sections
	// only (16 calls when every call carried all of them).
	if len(small.calls) < 2 || len(small.calls) > 9 {
		t.Errorf("8192 tokens: %d calls, want the window split into 2 to 9", len(small.calls))
	}
	for i, c := range small.calls {
		if len(c.system)+len(c.instruction)+len(c.input) > small.limit {
			t.Errorf("8192 tokens: call %d holds %d bytes with its instructions, over the %d that fit", i+1, len(c.system)+len(c.instruction)+len(c.input), small.limit)
		}
	}

	// A large context: more mail is read, and read whole, and all of it goes in one call.
	if whole(large.res) <= whole(small.res) || large.res.Read <= small.res.Read {
		t.Errorf("131072 tokens: %d read, %d whole; 8192 tokens: %d read, %d whole. A larger context must read more",
			large.res.Read, whole(large.res), small.res.Read, whole(small.res))
	}
	if whole(large.res) < 35 {
		t.Errorf("131072 tokens: %d texts read whole, want at least 35", whole(large.res))
	}
	if len(large.calls) != 1 || len(large.calls[0].system)+len(large.calls[0].instruction)+len(large.calls[0].input) > large.limit {
		t.Errorf("131072 tokens: %d calls, want one that fits", len(large.calls))
	}
}

func TestWriterLimits(t *testing.T) {
	r := testRecipe(t, nil)
	for _, tc := range []struct {
		budget      int
		body, total int
	}{
		{0, 0, 0}, // the defaults
		{8192, 0, 0},
		{32768, 0, 0},
	} {
		l := Writer{Budget: tc.budget}.Limits(r)
		if l.BodyChars != tc.body || l.TotalChars != tc.total {
			t.Errorf("budget %d: limits %+v, want %d and %d", tc.budget, l, tc.body, tc.total)
		}
	}
	big := Writer{Budget: 131072}.Limits(r)
	if big.TotalChars <= 100000 || big.BodyChars <= defaultBodyChars || big.BodyChars > maxBodyChars {
		t.Errorf("budget 131072: limits %+v", big)
	}
	huge := Writer{Budget: 1 << 20}.Limits(r)
	if huge.TotalChars <= big.TotalChars || huge.BodyChars != maxBodyChars {
		t.Errorf("budget 1048576: limits %+v", huge)
	}
}
