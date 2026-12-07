package recipe

import (
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/config"
)

// waiting-on.after is a length of time, or "until answered": then every brief lists every unanswered
// thread until someone answers.
func TestWaitUntilAnswered(t *testing.T) {
	for _, v := range []any{"until answered", "Until  Answered ", "UNTIL ANSWERED"} {
		r, err := FromConfig(brief(func(b *config.Brief) {
			b.Sections = config.Sections{"waiting-on": {"after": v}}
		}))
		if err != nil {
			t.Fatalf("after = %q: %v", v, err)
		}
		s, _ := r.Section(WaitingOn)
		if !s.UntilAnswered("after") || s.Duration("after") != 0 || s.Text("after") != UntilAnswered {
			t.Errorf("after = %q: options %v", v, s.Options)
		}
		_, instruction := r.Prompt()
		if !strings.Contains(instruction, "conversations where the reader wrote last and nobody has answered") || strings.Contains(instruction, "or more ago") {
			t.Errorf("after = %q: the instruction does not say until answered:\n%s", v, instruction)
		}
	}
	r, err := FromConfig(brief(func(b *config.Brief) { b.Sections = config.Sections{"waiting-on": {"after": "10d"}} }))
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := r.Section(WaitingOn); s.UntilAnswered("after") || s.Duration("after") != 10*24*time.Hour {
		t.Errorf("after = 10d: options %v", s.Options)
	}
	for _, bad := range []any{"forever", "until", true, 3} {
		_, err := FromConfig(brief(func(b *config.Brief) { b.Sections = config.Sections{"waiting-on": {"after": bad}} }))
		if err == nil {
			t.Errorf("after = %v was accepted", bad)
		}
	}
	// Other lengths of time do not take it.
	if _, err := FromConfig(brief(func(b *config.Brief) { b.Sections = config.Sections{"deadlines": {"horizon": "until answered"}} })); err == nil {
		t.Error(`deadlines.horizon = "until answered" was accepted`)
	}
}
