package brief

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/deliver"
	"github.com/agentic-incubator/sully/internal/engine"
)

// standIn is an OpenAI-compatible server on this computer that answers every request with an empty
// brief, and notes the size of what it was sent. No real model is asked anything.
type standIn struct {
	mu    sync.Mutex
	sizes []int // the bytes of the messages' text in each request
	srv   *httptest.Server
}

func newStandIn(t *testing.T) *standIn {
	t.Helper()
	s := &standIn{}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var req struct {
			Messages []struct{ Content string } `json:"messages"`
		}
		if err := json.Unmarshal(raw, &req); err != nil {
			http.Error(w, "not JSON", http.StatusBadRequest)
			return
		}
		n := 0
		for _, m := range req.Messages {
			n += len(m.Content)
		}
		s.mu.Lock()
		s.sizes = append(s.sizes, n)
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"## Needs you\n- **Dana Reyes**: the deposit [open](#m2)"},"finish_reason":"stop"}]}`))
	}))
	t.Cleanup(s.srv.Close)
	return s
}

// previewWith writes the preview through sully's real engine client, pointed at a stand-in server.
func previewWith(t *testing.T, budget int) (Result, []int) {
	t.Helper()
	s := newStandIn(t)
	cfg := config.Default()
	cfg.Engine.ContextTokens = budget
	api := engine.API{BaseURL: s.srv.URL + "/v1", Model: "tiny-model", HTTP: s.srv.Client()}
	deps := Deps{Config: cfg, Model: api, Deliver: func(context.Context, config.Config, deliver.Brief) []deliver.Result {
		return []deliver.Result{{Format: config.FormatMarkdown, Where: "preview.md"}}
	}}
	res, err := Preview(context.Background(), deps, Options{Now: testEnd})
	if err != nil {
		t.Fatal(err)
	}
	return res, s.sizes
}

// Stats counts what the brief sent: the same calls, and the same sizes, the server saw. It holds
// numbers only, never message text.
func TestStatsCountWhatWasSent(t *testing.T) {
	for _, budget := range []int{0, 8192, 32768, 131072} {
		res, seen := previewWith(t, budget)
		st := res.Stats
		t.Logf("budget %6d: %d calls, bytes %v, estimated tokens %v (%d in all); %d texts, %d characters, longest %d",
			budget, st.Calls, st.CallBytes, st.CallTokens, st.PromptTokens(), st.Texts, st.TextChars, st.LongestText)
		if st.Calls != len(seen) || len(st.CallBytes) != len(seen) || len(st.CallTokens) != len(seen) {
			t.Fatalf("budget %d: Stats counts %d calls, the server saw %d", budget, st.Calls, len(seen))
		}
		// The sample day goes in one call whenever the budget allows, and in two for 8192 tokens.
		if want := map[int]int{8192: 2}[budget]; st.Calls != max(want, 1) {
			t.Errorf("budget %d: %d calls, want %d", budget, st.Calls, max(want, 1))
		}
		for i, n := range seen {
			// The engine joins the instruction and the input with a blank line.
			if st.CallBytes[i]+2 != n {
				t.Errorf("budget %d, call %d: Stats says %d bytes, the server got %d", budget, i+1, st.CallBytes[i], n)
			}
			if st.CallTokens[i]*bytesPerToken < st.CallBytes[i] {
				t.Errorf("budget %d, call %d: %d tokens is too few for %d bytes", budget, i+1, st.CallTokens[i], st.CallBytes[i])
			}
			if budget > 0 && st.CallTokens[i] > budget {
				t.Errorf("budget %d, call %d: about %d tokens, more than the model takes in", budget, i+1, st.CallTokens[i])
			}
		}
		if st.Texts != res.Read || st.TextChars == 0 || st.LongestText == 0 || st.LongestText > st.TextChars {
			t.Errorf("budget %d: texts %d (read %d), %d characters, longest %d", budget, st.Texts, res.Read, st.TextChars, st.LongestText)
		}
		if b, err := json.Marshal(st); err != nil || strings.Contains(string(b), "Dana") {
			t.Errorf("budget %d: the stats hold more than numbers: %s", budget, b)
		}
	}
}
