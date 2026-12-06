package brief

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/agent"
	"github.com/agentic-incubator/sully/internal/engine"
	"github.com/agentic-incubator/sully/internal/guard"
	"github.com/agentic-incubator/sully/internal/recipe"
)

// Model is all the brief asks of an engine: plain writing. It has no way to offer the model a tool, so
// whatever a mail says, the model can only write. Every engine.Engine implements it.
type Model interface {
	Complete(ctx context.Context, system, instruction, input string) (string, error)
}

// Writer writes a brief from a Bundle.
type Writer struct {
	Model  Model
	Recipe recipe.Recipe
	// Budget is how many tokens the model can take in at once (engine.context_tokens). A window too
	// large for it is written in several calls and joined. Zero means no limit: one call.
	Budget int
	// Now is when the brief is written. It dates the title, and the model works out real dates from it.
	// The zero value means the end of the bundle's window.
	Now time.Time
	// Fence marks message text as data. The zero value means a fresh one, with a random id.
	Fence agent.Fence
	// Logf gets a line when Go took something out of the model's text. Never message text. Optional.
	Logf func(format string, args ...any)
}

// Write returns the brief as Markdown: the title and the summary line, the sections the model wrote
// with their counts and their folds, and the line about filing. Links that open a message are put in
// by Go from the model's short references, and an amount of money that was not in the input is taken
// out. The Heads-up section is not here yet: guard.Apply writes it, with the bundle's Facts.
//
// The text holds every item the model wrote. In a section with more items than the recipe shows, the
// extra ones stand after an "and 12 more" line: render.Page folds them away, and render.Short cuts them.
//
// When nothing arrived the brief says so in one line, and the model is not called.
func (w Writer) Write(ctx context.Context, b Bundle) (string, error) {
	md, _, err := w.WriteStats(ctx, b)
	return md, err
}

// WriteStats is Write, and says how much was sent to the model: Stats.Texts and the counts with it
// come from the bundle, the calls from this writing.
func (w Writer) WriteStats(ctx context.Context, b Bundle) (string, Stats, error) {
	st := b.textStats()
	md, err := w.write(ctx, b, &st)
	return md, st, err
}

func (w Writer) write(ctx context.Context, b Bundle, st *Stats) (string, error) {
	now := w.Now
	if now.IsZero() {
		now = b.End
	}
	r := w.Recipe
	if len(r.Sections) == 0 {
		r = b.Recipe
	}
	if b.Empty() {
		return stitch(b, r, nil, now), nil
	}
	if len(b.blocks) == 0 || len(r.ModelSections()) == 0 {
		return stitch(b, r, nil, now), nil // nothing for a model to write: the counts are the brief
	}
	if w.Model == nil {
		return "", errors.New("brief: no model to write with")
	}
	fence := w.Fence
	if fence.ID() == "" {
		fence = agent.NewFence()
	}
	system, instruction := w.prompt(r, fence)
	inputs := b.inputs(fence, w.limit(system, instruction), now)
	texts := make([]string, 0, len(inputs))
	for i, input := range inputs {
		if i == 1 {
			// The line on top is written once, from the first and most urgent part of the mail.
			system, instruction = w.prompt(without(r, recipe.AtAGlance), fence)
		}
		st.call(system, instruction, input)
		out, err := w.Model.Complete(ctx, system, instruction, input)
		if err != nil {
			if len(inputs) > 1 {
				return "", fmt.Errorf("the model could not write part %d of %d of the brief: %w", i+1, len(inputs), err)
			}
			return "", fmt.Errorf("the model could not write the brief: %w", err)
		}
		out = clean(engine.StripThinking(out))
		// An amount of money may be copied from the input and never made up or added up.
		out, removed := guard.Amounts(out, guard.AmountsIn(input))
		if len(removed) > 0 && w.Logf != nil {
			w.Logf("brief: %d amounts that were not in the mail were taken out of the model's text", len(removed))
		}
		texts = append(texts, out)
	}
	return stitch(b, r, texts, now), nil
}

// prompt is the recipe's instructions, with the rule that explains the fence added to the system part.
func (w Writer) prompt(r recipe.Recipe, fence agent.Fence) (system, instruction string) {
	system, instruction = r.Prompt()
	return strings.TrimRight(system, "\n") + "\n\n" + fence.Rule() + "\n", instruction
}

// Limits is how much message text a brief written by w reads, for the recipe r: more for a model that
// can take in more.
//
// With no budget, or a small one, it is the default (2000 characters of a message, 60000 in all): a
// model with a small context then reads the window in several calls. With a large budget, half of what
// one call can take is for message text, so that the window still goes in one call with room for the
// list of messages around it. One message gets a fifteenth of that, at least the default 2000 characters
// and at most 8000, so that more messages are read whole.
func (w Writer) Limits(r recipe.Recipe) Limits {
	if w.Budget <= 0 {
		return Limits{}
	}
	if len(w.Recipe.Sections) > 0 {
		r = w.Recipe
	}
	system, instruction := w.prompt(r, agent.FenceWithID("limit"))
	total := w.limit(system, instruction) / 2
	if total <= defaultTotalChars {
		return Limits{}
	}
	return Limits{TotalChars: total, BodyChars: min(max(total/15, defaultBodyChars), maxBodyChars)}
}

// bytesPerToken is how many bytes of text the writer counts for one token. Real text runs to about
// four; three leaves room.
const bytesPerToken = 3

// limit is how many bytes of input fit in one call: the budget in tokens, at about three bytes a token,
// six tenths of it for the input (the rest is for the instructions' overhead and the answer), less the
// instructions themselves. Zero means no limit.
func (w Writer) limit(system, instruction string) int {
	if w.Budget <= 0 {
		return 0
	}
	return max(w.Budget*bytesPerToken*6/10-len(system)-len(instruction), 1000)
}

func without(r recipe.Recipe, name string) recipe.Recipe {
	var names []string
	for _, s := range r.Sections {
		if s.Name != name {
			names = append(names, s.Name)
		}
	}
	return r.Only(names...)
}

// clean takes off what a model may put around its answer: a code fence around the whole text.
func clean(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		if i := strings.Index(s, "\n"); i >= 0 {
			s = s[i+1:]
		} else {
			s = ""
		}
		s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "```"))
	}
	return s
}
