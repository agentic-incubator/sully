package brief

import (
	"context"
	"errors"
	"fmt"
	"slices"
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
	// PerSection sends each section's mail in a request of its own, even when the whole window would fit
	// in one (brief.requests = "section"). A small model loses its place in a long request and may
	// repeat itself until its answer is cut off; a request per section keeps each one short.
	PerSection bool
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
	// Each call is told only about the sections whose mail it holds, and the ones written from all of
	// it. The instructions are a large part of a call to a model with a small context: what they do not
	// take is room for mail, so the window goes in fewer calls.
	p := w.planner(r, fence)
	inputs := b.inputs(fence, p.limit, now, p.extra, w.PerSection)
	texts := make([]string, 0, len(inputs))
	var missed []string // the sections of calls whose answers were cut off twice
	var cutErr error
	for i, in := range inputs {
		input := in.text
		// The line on top is written once, from the first and most urgent part of the mail.
		part := p.recipe(in.sections, i == 0)
		if len(part.ModelSections()) == 0 {
			continue // mail only the line on top was to be written from, after the part that wrote it
		}
		system, instruction := w.prompt(part, fence)
		st.call(system, instruction, input)
		out, err := w.Model.Complete(ctx, system, instruction, input)
		if errors.Is(err, engine.ErrCutOff) && ctx.Err() == nil {
			// The answer went on until it was cut off: the model was most likely repeating itself. It
			// often does not the second time.
			w.logf("brief: the model's answer to part %d of %d was cut off; asking once more", i+1, len(inputs))
			st.call(system, instruction, input)
			out, err = w.Model.Complete(ctx, system, instruction, input)
			if errors.Is(err, engine.ErrCutOff) && len(inputs) > 1 {
				// The other parts can still make a brief: this part's sections say they are missing.
				w.logf("brief: the model's answer to part %d of %d was cut off again; its sections say so", i+1, len(inputs))
				missed = append(missed, in.sections...)
				cutErr = err
				continue
			}
		}
		if err != nil {
			if len(inputs) > 1 {
				return "", fmt.Errorf("the model could not write part %d of %d of the brief: %w", i+1, len(inputs), err)
			}
			return "", fmt.Errorf("the model could not write the brief: %w", err)
		}
		st.AnswerBytes += len(out)
		out = clean(engine.StripThinking(out))
		// An amount of money may be copied from the input and never made up or added up.
		out, removed := guard.Amounts(out, guard.AmountsIn(input))
		if len(removed) > 0 && w.Logf != nil {
			w.Logf("brief: %d amounts that were not in the mail were taken out of the model's text", len(removed))
		}
		texts = append(texts, out)
	}
	if len(texts) == 0 && cutErr != nil {
		return "", fmt.Errorf("the model could not write the brief: %w", cutErr) // no part came back
	}
	return stitch(b, r, texts, now, missed...), nil
}

// logf passes a line to Logf, when there is one.
func (w Writer) logf(format string, args ...any) {
	if w.Logf != nil {
		w.Logf(format, args...)
	}
}

// planner says how the window is split into calls: how many bytes of input and instructions one call
// may hold, and how much each section's instructions add to a call that has its mail.
type planner struct {
	r     recipe.Recipe
	every []string // the sections written from all of the mail, in every call: the line on top, the dates
	limit int      // the bytes of input, and of the instructions for the sections in it, that fit; 0: no limit
	cost  map[string]int
}

func (w Writer) planner(r recipe.Recipe, fence agent.Fence) planner {
	p := planner{r: r, cost: map[string]int{}}
	for _, name := range []string{recipe.AtAGlance, recipe.Deadlines} {
		if r.Has(name) {
			p.every = append(p.every, name)
		}
	}
	size := func(names ...string) int {
		system, instruction := w.prompt(r.Only(names...), fence)
		return len(system) + len(instruction)
	}
	base := size(p.every...)
	p.limit = w.limit(base)
	for _, s := range r.ModelSections() {
		if !slices.Contains(p.every, s.Name) {
			p.cost[s.Name] = max(size(append(slices.Clone(p.every), s.Name)...)-base, 0)
		}
	}
	return p
}

// extra is how many bytes the instructions for a section add to a call.
func (p planner) extra(section string) int { return p.cost[section] }

// recipe is the part of the recipe one call writes: the sections whose mail it holds, the dates, and
// in the first call the line on top.
func (p planner) recipe(sections []string, first bool) recipe.Recipe {
	names := slices.Clone(sections)
	for _, name := range p.every {
		if first || name != recipe.AtAGlance {
			names = append(names, name)
		}
	}
	return p.r.Only(names...)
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
	total := w.limit(len(system)+len(instruction)) / 2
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
// instructions, which take prompt bytes. Zero means no limit.
func (w Writer) limit(prompt int) int {
	if w.Budget <= 0 {
		return 0
	}
	return max(w.Budget*bytesPerToken*6/10-prompt, 1000)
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
