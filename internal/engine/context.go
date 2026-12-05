package engine

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/agentic-incubator/sully/internal/config"
)

// MinToolContext is the smallest context window, in tokens, in which a question, the tool list, a few
// tool results and an answer fit. Ollama gives a model 4,096 on a computer with less than 24 GB of
// graphics memory unless told otherwise, which is too small.
const MinToolContext = 8000

// GoodToolContext is the size sully suggests when the window is too small.
const GoodToolContext = 16384

// ContextReport says how much room the server really gave the model.
type ContextReport struct {
	Known   bool   // false: sully could not tell (not Ollama, or the model is not loaded right now)
	Tokens  int    // the context window in tokens, when Known
	OK      bool   // big enough for `sully ask`; true when not Known, because there is nothing to warn about
	Message string // one plain sentence
	Fix     string // what to do about it; empty when OK
}

// ContextCheck reads the context window Ollama gave the loaded model. Ollama has no way to set or
// read this through the OpenAI-style address, so this asks its own "what is running" list
// (GET /api/ps, the same numbers `ollama ps` shows under CONTEXT). A model is only on that list
// while it is loaded, so call this just after the model has answered something.
func (a API) ContextCheck(ctx context.Context) ContextReport {
	unknown := func(why string) ContextReport { return ContextReport{OK: true, Message: why} }
	if a.Preset != config.PresetOllama && a.Preset != config.PresetCustom && a.Preset != "" {
		return unknown("sully can only read the context size from Ollama; check it in " + a.program() + " itself.")
	}
	var r struct {
		Models []struct {
			Name          string `json:"name"`
			Model         string `json:"model"`
			ContextLength int    `json:"context_length"`
		} `json:"models"`
	}
	root := strings.TrimSuffix(strings.TrimRight(a.BaseURL, "/"), "/v1")
	if err := a.do(ctx, http.MethodGet, root+"/api/ps", nil, &r); err != nil {
		return unknown("sully could not read the context size (this works with Ollama only): " + err.Error())
	}
	want := trimLatest(a.Model)
	for _, m := range r.Models {
		if trimLatest(m.Name) != want && trimLatest(m.Model) != want {
			continue
		}
		if m.ContextLength <= 0 {
			break
		}
		rep := ContextReport{Known: true, Tokens: m.ContextLength, OK: true,
			Message: fmt.Sprintf("Ollama gave %s room for %d tokens.", a.Model, m.ContextLength)}
		switch {
		case m.ContextLength < MinToolContext:
			rep.OK = false
			rep.Message = fmt.Sprintf("Ollama gave %s room for only %d tokens, which is too small for `sully ask`: the question, the tools and a few results will not fit, and the model will forget its instructions.", a.Model, m.ContextLength)
			rep.Fix = fmt.Sprintf("Give it at least %d: in the Ollama app's settings, move the context length slider; or quit Ollama and start it with `OLLAMA_CONTEXT_LENGTH=%d ollama serve`. Then run `sully engine test` again.", GoodToolContext, GoodToolContext)
		case a.ContextTokens > m.ContextLength:
			rep.OK = false
			rep.Message = fmt.Sprintf("sully is set to send up to %d tokens at a time (engine.context_tokens), but Ollama gave %s room for only %d, so long briefs would be cut off.", a.ContextTokens, a.Model, m.ContextLength)
			rep.Fix = fmt.Sprintf("Run `sully config set engine.context_tokens %d`, or give the model more room in Ollama's settings.", m.ContextLength)
		}
		return rep
	}
	return unknown(fmt.Sprintf("%s is not loaded in Ollama right now, so its context size can't be read yet. Ask it something first (`sully engine test` does).", a.Model))
}

func trimLatest(name string) string { return strings.TrimSuffix(name, ":latest") }
