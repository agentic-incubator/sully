package brief

import (
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/guard"
	"github.com/agentic-incubator/sully/internal/query"
	"github.com/agentic-incubator/sully/internal/recipe"
	"github.com/agentic-incubator/sully/internal/store"
)

// Bundle is everything one brief is written from: the window's counts, the lists each section of the
// recipe needs, and, in memory only, the text of the messages worth reading.
//
// A Bundle is never written anywhere. The message text sits in fields nothing outside this package can
// reach, a Bundle refuses to be turned into JSON, and printing or logging one shows counts only. The
// one place the text goes is the model's input, built by Writer.
type Bundle struct {
	Start, End time.Time
	Recipe     recipe.Recipe
	// Data is the window's metadata.
	Data query.WindowData
	// Inbox is the person's choice for each account: whose bulk mail a rule keeps out of the Inbox.
	Inbox config.Inbox
	// Purchases are the amounts sully has already worked out for the window's receipts, when the caller
	// has them. They are derived rows, not message text.
	Purchases []store.Purchase
	// Flagged lists the messages that looked like instructions to an AI.
	Flagged []guard.Flag

	blocks   []block                // the model's input, a block for each section that needs one
	messages []*message             // every message the brief can link to; message n is messages[n-1]
	unsubs   []string               // unsubscribe links; link n is unsubs[n-1]
	links    []string               // every address found in the window's mail
	own      map[string]*ownSection // the sections sully writes itself, by name; views by viewKey
	views    []viewSection          // the person's views in the brief, in order
	pointers map[string]string      // the command that opens a section's view, by section
	read     int                    // how many messages had their text read
	cut      int                    // how many of those texts were cut at the limit
}

// message is one message of the input.
type message struct {
	n        int // its number in the input: "#m12"
	sum      query.MessageSummary
	subject  string // one clean line; "" when it was withheld
	withheld bool   // the subject looked like instructions to an AI
	flagged  bool   // the subject or the text looked like instructions to an AI
	link     string // opens the message: in the mail program when it can, else in the browser
	// own marks a message only the sections sully writes link to: it is not read and not shown to
	// the model.
	own bool
	// earlier marks a message that came in before the last main brief's window ended.
	earlier bool

	// The text is here and nowhere else.
	body string
	cut  bool // the text was cut at the limit
}

// block is one part of the input: the mail a section is written from.
type block struct {
	section string // the recipe section it serves; "" for the mail no section claimed
	title   string
	note    string  // one line under the title: a count, a hint
	entries []entry // in the order the section should weigh them
	// whole marks a block that is written from as one thing (a count, a list of headlines): it is never
	// divided between two calls to the model.
	whole bool
}

// entry is one line of a block: a message, with what the section knows about it, or a plain fact.
type entry struct {
	msg  *message // nil for a plain fact
	note string   // "VIP; 3 messages in the conversation", or the fact itself
}

// Facts is what the guard checks the written brief against: every address that really was in the mail
// or that sully built, and the messages that looked like instructions.
func (b Bundle) Facts() guard.Facts {
	return guard.Facts{Links: append([]string(nil), b.links...), Flagged: append([]guard.Flag(nil), b.Flagged...)}
}

// Stats says how much a brief sent to the model, in counts only: never message text. It is there so
// that a slow brief can be measured, and a test can check how many calls a brief takes.
type Stats struct {
	// Calls is how many times the model was asked to write. CallBytes is the size of each request's
	// text (instructions and input), and CallTokens an estimate of its tokens, at three bytes a token:
	// the rule Writer.Budget is measured by.
	Calls      int
	CallBytes  []int
	CallTokens []int
	// Texts is how many message texts went to the model, TextChars their characters in all, and
	// LongestText the characters of the longest one.
	Texts, TextChars, LongestText int
	// AnswerBytes is the size of everything the model wrote back, before any of it was taken out.
	AnswerBytes int
}

// AnswerTokens is an estimate of the tokens the model wrote, at three bytes a token.
func (s Stats) AnswerTokens() int { return (s.AnswerBytes + bytesPerToken - 1) / bytesPerToken }

// PromptTokens is the estimated tokens of all the calls together.
func (s Stats) PromptTokens() int {
	n := 0
	for _, t := range s.CallTokens {
		n += t
	}
	return n
}

func (s *Stats) call(system, instruction, input string) {
	n := len(system) + len(instruction) + len(input)
	s.Calls++
	s.CallBytes = append(s.CallBytes, n)
	s.CallTokens = append(s.CallTokens, (n+bytesPerToken-1)/bytesPerToken)
}

// textStats counts the message text the bundle holds.
func (b Bundle) textStats() Stats {
	var s Stats
	for _, m := range b.messages {
		if n := len([]rune(m.body)); n > 0 {
			s.Texts++
			s.TextChars += n
			s.LongestText = max(s.LongestText, n)
		}
	}
	return s
}

// Messages is how many messages the input holds, and how many of them had their text read. Both are
// a part of the window's mail, b.Data.Total, which the brief's summary line counts: every message
// received and sent in the window. Most bulk mail and the person's own sent mail are counted there and
// not listed one by one.
func (b Bundle) Messages() (listed, read int) {
	for _, m := range b.messages {
		if !m.own {
			listed++
		}
	}
	return listed, b.read
}

// Cut is how many of the texts read were cut at the limit, so that the model saw only their start.
func (b Bundle) Cut() int { return b.cut }

// Candidates counts, for each section the model writes, the messages sully handed it for that section;
// "other" is the mail no section claimed. Counts only: a model that lists fewer left some out.
func (b Bundle) Candidates() map[string]int {
	out := map[string]int{}
	for _, bl := range b.blocks {
		name := bl.section
		if name == "" {
			name = "other"
		}
		for _, e := range bl.entries {
			if e.msg != nil {
				out[name]++
			}
		}
	}
	return out
}

// Empty reports whether nothing arrived and nothing was sent in the window.
func (b Bundle) Empty() bool { return b.Data.Total == 0 }

// errNeverWritten is why a Bundle cannot be turned into JSON.
var errNeverWritten = errors.New("a brief's bundle holds message text and is never written out")

// MarshalJSON refuses: a Bundle holds message text and must not end up in a file, a log or a request.
func (b Bundle) MarshalJSON() ([]byte, error) { return nil, errNeverWritten }

// MarshalText refuses, for the same reason.
func (b Bundle) MarshalText() ([]byte, error) { return nil, errNeverWritten }

// String shows counts only, so that a Bundle printed or logged by mistake gives nothing away.
func (b Bundle) String() string {
	return fmt.Sprintf("brief.Bundle{%d messages, %d read, %d blocks; text withheld}", len(b.messages), b.read, len(b.blocks))
}

// GoString is String: %#v must not show the text either.
func (b Bundle) GoString() string { return b.String() }

// LogValue is what a structured log records for a Bundle.
func (b Bundle) LogValue() slog.Value { return slog.StringValue(b.String()) }

func (m *message) String() string {
	if m == nil {
		return "message(nil)"
	}
	return fmt.Sprintf("message #m%d (text withheld)", m.n)
}

func (m *message) GoString() string { return m.String() }
