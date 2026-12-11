package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/period"
	"github.com/agentic-incubator/sully/internal/query"
	"github.com/agentic-incubator/sully/internal/textcut"
)

var findCmd = command{
	name: "find",
	usage: []usageLine{
		{`find "words" [filters] [--limit N] [--json]`, "search your mail by words and by meaning"},
		{"find --similar ID [--limit N] [--json]", "mail that says much the same as one message"},
		{"find --thread ID [--json]", "the whole conversation a message belongs to"},
	},
	notes: "sully searches its own index on this computer: who wrote, the subject, the folder and the names of\n" +
		"attached files, and, once mail is prepared for it (`sully embed`), what the mail is about. Nothing is\n" +
		"changed and nothing is sent anywhere, unless you chose a search model that is not on this computer.\n\n" +
		"Filters narrow the search. With filters and no words, the newest matching mail is listed.\n\n" +
		"  --from X           who wrote it: an address, part of a name, or a pattern like *@shop.example\n" +
		"  --to X             who it was sent to\n" +
		"  --since D          mail received since then: 7d, 24h, or a date like 2026-12-01\n" +
		"  --until D          mail received up to then; a date includes that whole day\n" +
		"  --when P           mail received in a period: today, last week, this month, 2026-12, last 7d ...\n" +
		"  --folder F         one folder, for example 2026/12 or inbox\n" +
		"  --account EMAIL    one account, by its address (or gmail, outlook)\n" +
		"  --has-attachment   only mail with a file attached\n" +
		"  --limit N          how many to show (20 unless you say otherwise)\n\n" +
		"Each result shows the date, the sender and the subject, and under it the folder and the message's\n" +
		"number. `sully open <number>` opens that message in your mail app.\n\n" +
		"  sully find \"venue deposit\" --since 30d\n" +
		"  sully find --from \"*@fabrikam.example\" --when \"last week\"\n" +
		"  sully find --from \"*@northwind.example\" --has-attachment\n" +
		"  sully find --similar 1204\n",
	run: runFind,
}

// findView is `sully find --json`.
type findView struct {
	Query     string `json:"query,omitempty"`
	SimilarTo int64  `json:"similar_to,omitempty"` // --similar: the message the others resemble
	ThreadOf  int64  `json:"thread_of,omitempty"`  // --thread: the message whose conversation this is
	Count     int    `json:"count"`
	// WordsOnly is true when a search with words did not use search by meaning: it is switched off, or
	// its model did not answer.
	WordsOnly bool                   `json:"words_only"`
	Messages  []query.MessageSummary `json:"messages"`
}

func runFind(ctx context.Context, a *app, args []string) error {
	fs := a.flags()
	from := fs.String("from", "", "")
	to := fs.String("to", "", "")
	sinceText := fs.String("since", "", "")
	untilText := fs.String("until", "", "")
	whenText := fs.String("when", "", "")
	folder := fs.String("folder", "", "")
	account := fs.String("account", "", "")
	hasAttachment := fs.Bool("has-attachment", false, "")
	limit := fs.Int("limit", 0, "")
	similar := fs.String("similar", "", "")
	thread := fs.String("thread", "", "")
	asJSON := fs.Bool("json", false, "")
	words, err := a.parse(fs, args)
	if err != nil {
		return err
	}
	req := query.SearchRequest{
		Query:   strings.TrimSpace(strings.Join(words, " ")),
		Filters: query.Filters{From: *from, To: *to, Folder: *folder, Account: *account},
		Limit:   *limit,
	}
	if *limit < 0 {
		return usagef("--limit takes a number of messages, like 20")
	}
	if *hasAttachment {
		req.Filters.HasAttachment = hasAttachment
	}
	if *sinceText != "" {
		if req.Filters.Since, err = config.ParseSince(*sinceText, a.now(), a.zone); err != nil {
			return usagef("--since: %v", err)
		}
	}
	if *untilText != "" {
		if req.Filters.Until, err = parseUntil(*untilText, a.now(), a.zone); err != nil {
			return usageError{msg: err.Error()}
		}
	}
	if *whenText != "" {
		if *sinceText != "" || *untilText != "" {
			return usagef("--when is a whole period, so it does not go with --since or --until: use one or the other")
		}
		cfg, err := a.config()
		if err != nil {
			return err
		}
		p, err := period.Parse(*whenText, a.now().In(a.zone), calendarOf(cfg))
		if err != nil {
			return usagef("--when: %v", err)
		}
		req.Filters.Since, req.Filters.Until = p.Start, p.End
	}
	narrowed := req.Query != "" || *from != "" || *to != "" || *folder != "" || *account != "" || *hasAttachment ||
		*sinceText != "" || *untilText != "" || *whenText != ""
	switch {
	case *similar != "" && *thread != "":
		return usagef("--similar and --thread are two different questions: ask one at a time")
	case (*similar != "" || *thread != "") && narrowed:
		return usagef("--similar and --thread take a message's number and nothing else to search for")
	case *similar == "" && *thread == "" && !narrowed:
		return usagef("say what to look for: some words, or a filter like --from or --since")
	}

	l, err := a.lookup()
	if err != nil {
		return err
	}
	view := findView{Query: req.Query}
	switch {
	case *similar != "":
		if view.SimilarTo, err = messageNumber(*similar); err != nil {
			return err
		}
		view.Messages, err = l.q.Similar(ctx, view.SimilarTo, *limit)
	case *thread != "":
		if view.ThreadOf, err = messageNumber(*thread); err != nil {
			return err
		}
		view.Messages, err = conversationOf(ctx, l.q, view.ThreadOf)
	default:
		view.Messages, err = l.q.Search(ctx, req)
		view.WordsOnly = req.Query != "" && (l.search == nil || l.wordsOnly())
	}
	if err != nil {
		return lookupProblem(err)
	}
	if view.Messages == nil {
		view.Messages = []query.MessageSummary{}
	}
	view.Count = len(view.Messages)
	if *asJSON {
		return a.printJSON(view)
	}
	if view.Count == 0 {
		a.out("No mail matches.\n")
		return nil
	}
	printMessages(a, view.Messages)
	a.out("\n%s. To open one in your mail app: sully open <id>\n", count(view.Count, "message"))
	return nil
}

// conversationOf returns the conversation a message belongs to, oldest first. A message that belongs
// to no conversation is a conversation of one.
func conversationOf(ctx context.Context, q *query.Engine, id int64) ([]query.MessageSummary, error) {
	m, err := q.Message(ctx, id)
	if err != nil {
		return nil, err
	}
	if m.ThreadID == 0 {
		return []query.MessageSummary{m}, nil
	}
	return q.Thread(ctx, m.ThreadID)
}

// messageNumber reads the number sully gives a message, as `sully find` shows it.
func messageNumber(text string) (int64, error) {
	id, err := strconv.ParseInt(strings.TrimSpace(text), 10, 64)
	if err != nil || id <= 0 {
		return 0, usagef("%q is not a message's number. `sully find` shows the number of each message it lists", text)
	}
	return id, nil
}

// lookupProblem rewords what the read API says when a message is not there or not ready.
func lookupProblem(err error) error {
	switch {
	case errors.Is(err, query.ErrNotFound):
		return errors.New("sully's index has no message with that number. `sully find` shows the number of each message it lists")
	case errors.Is(err, query.ErrNoEmbedding):
		return errors.New("this message is not prepared for search by meaning yet. Run `sully embed`, then ask again")
	}
	return err
}

// parseUntil reads what the person typed after --until. A day means up to its last minute; anything
// else is read the way --since reads it.
func parseUntil(text string, now time.Time, zone *time.Location) (time.Time, error) {
	if day, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(text), zone); err == nil {
		return day.AddDate(0, 0, 1), nil
	}
	moment, err := config.ParseSince(text, now, zone)
	if err != nil {
		return time.Time{}, fmt.Errorf("--until takes a date like 2026-12-01, or a length of time like 7d (that long ago); got %q", strings.TrimSpace(text))
	}
	return moment, nil
}

// senderWidth is how wide the column of senders may get in a list of messages.
const senderWidth = 28

// printMessages lists messages two lines each: the date, the sender and the subject, and under them
// the folder and the number `sully open` takes.
func printMessages(a *app, messages []query.MessageSummary) {
	width := 0
	for _, m := range messages {
		width = max(width, len([]rune(clip(senderOf(m.From), senderWidth))))
	}
	for _, m := range messages {
		a.out("%s  %-*s  %s\n", m.Date.In(a.zone).Format("2006-01-02"), width, clip(senderOf(m.From), senderWidth), plain(m.Subject))
		a.out("%10s  %s, id %d\n", "", plain(m.Folder), m.ID)
	}
}

// senderOf is how a sender is shown: by name, or by address when the mail gave no name.
func senderOf(from query.Address) string {
	if name := plain(from.Name); name != "" {
		return name
	}
	return plain(from.Email)
}

// plain makes text from a message safe to print on a terminal: a subject is written by a stranger, and
// may hold line breaks, the control codes that recolour or rewrite a screen, or the marks that make
// text read backwards. They become spaces.
func plain(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == 0x2028 || r == 0x2029 || (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// clip shortens text to at most n characters, ending in "..." when something was cut.
func clip(s string, n int) string {
	if _, long := textcut.Runes(s, n); !long {
		return s
	}
	head, _ := textcut.Runes(s, n-3)
	return head + "..."
}
