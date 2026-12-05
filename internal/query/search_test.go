package query

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestSearchByWords(t *testing.T) {
	mb := newMailbox(t)
	e := mb.engine(Options{})

	t.Run("subject words", func(t *testing.T) {
		got, err := e.Search(ctx, SearchRequest{Query: "kitchen remodel", Limit: 5})
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 5 {
			t.Fatalf("got %d results, want the 5 messages of the kitchen thread: %q", len(got), subjects(got))
		}
		for _, m := range got {
			if !strings.Contains(m.Subject, "Kitchen remodel quote") {
				t.Errorf("unexpected result %q", m.Subject)
			}
			if m.Score <= 0 {
				t.Errorf("%q has no score", m.Subject)
			}
		}
		for i := 1; i < len(got); i++ {
			if got[i].Score > got[i-1].Score {
				t.Errorf("results are not best first: %v then %v", got[i-1].Score, got[i].Score)
			}
		}
		assertMetadataOnly(t, "Search", got)
	})
	t.Run("a longer word is found from its start", func(t *testing.T) {
		got, err := e.Search(ctx, SearchRequest{Query: "invoic", Limit: 50})
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 8 {
			t.Fatalf("got %d, want the 8 Northwind Internet invoices: %q", len(got), subjects(got))
		}
	})
	t.Run("sender name", func(t *testing.T) {
		got, err := e.Search(ctx, SearchRequest{Query: "Riley", Limit: 5})
		if err != nil || len(got) != 1 || got[0].From.Email != riley.Email {
			t.Fatalf("got %v, %v; want Riley's one message", subjects(got), err)
		}
	})
	t.Run("attachment name", func(t *testing.T) {
		got, err := e.Search(ctx, SearchRequest{Query: "vat-return-q3.pdf", Limit: 5})
		if err != nil || len(got) == 0 || got[0].ID != mb.id("v1@fabrikam.example") {
			t.Fatalf("got %v, %v; want the mail carrying vat-return-q3.pdf first", subjects(got), err)
		}
	})
	t.Run("accents do not matter", func(t *testing.T) {
		plain, err := e.Search(ctx, SearchRequest{Query: "tomas", Limit: 100})
		if err != nil {
			t.Fatal(err)
		}
		accented, err := e.Search(ctx, SearchRequest{Query: "Tomás", Limit: 100})
		if err != nil {
			t.Fatal(err)
		}
		if len(plain) != 20 || len(accented) != 20 {
			t.Fatalf("tomas found %d and Tomás found %d; want the 20 messages from Tomás Silva both times", len(plain), len(accented))
		}
	})
	t.Run("every word first, then any word", func(t *testing.T) {
		// No subject holds both words. The sentence still finds mail about either.
		got, err := e.Search(ctx, SearchRequest{Query: "venue lease", Limit: 5})
		if err != nil {
			t.Fatal(err)
		}
		found := subjects(got)
		if !slices.Contains(found, "Venue deposit") || !slices.Contains(found, "Signed lease attached") {
			t.Fatalf("got %q", found)
		}
	})
	t.Run("an account that is turned off is never searched", func(t *testing.T) {
		for _, q := range []string{"pension", "Hidden pension statement", "pension-hidden.pdf", "accountant"} {
			got, err := e.Search(ctx, SearchRequest{Query: q, Limit: 100})
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range got {
				if m.ID == mb.id("x1@litware.example") {
					t.Errorf("%q found mail of an account that is turned off", q)
				}
			}
		}
		got, err := e.Search(ctx, SearchRequest{Limit: 1000})
		if err != nil || len(got) != mb.total {
			t.Fatalf("listing everything gave %d messages (%v), want %d", len(got), err, mb.total)
		}
	})
	t.Run("limits", func(t *testing.T) {
		got, _ := e.Search(ctx, SearchRequest{Query: "status update"})
		if len(got) != DefaultResultLimit {
			t.Errorf("default limit: %d results, want %d", len(got), DefaultResultLimit)
		}
		got, _ = e.Search(ctx, SearchRequest{Query: "status update", Limit: 3})
		if len(got) != 3 {
			t.Errorf("limit 3: %d results", len(got))
		}
		got, _ = e.Search(ctx, SearchRequest{Query: "nothing-matches-this-zzz"})
		if got == nil || len(got) != 0 {
			t.Errorf("no match should give an empty list, not nil: %v", got)
		}
	})
}

func TestSearchByMeaning(t *testing.T) {
	mb := newMailbox(t)
	e := mb.engine(Options{})

	t.Run("no word matches, the vectors do", func(t *testing.T) {
		got, err := e.Search(ctx, SearchRequest{Query: "renovation contractor", Limit: 5})
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 5 {
			t.Fatalf("got %d results: %q", len(got), subjects(got))
		}
		for _, m := range got {
			if !strings.Contains(m.Subject, "Kitchen remodel quote") {
				t.Errorf("unexpected result %q", m.Subject)
			}
		}
	})
	t.Run("words and meaning agree: those come first", func(t *testing.T) {
		// "VAT" is in four subjects; "accountant" is in none but means the same mail to the model.
		got, err := e.Search(ctx, SearchRequest{Query: "what did the accountant say about VAT?", Limit: 4})
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 4 {
			t.Fatalf("got %d results", len(got))
		}
		for _, m := range got {
			if !strings.Contains(m.Subject, "Q3 VAT return") {
				t.Errorf("unexpected result %q", m.Subject)
			}
		}
		// In both rankings: more than either ranking alone can give.
		if got[0].Score <= 1.0/(rrfK+1) {
			t.Errorf("top score %v is not a fused score", got[0].Score)
		}
	})
	t.Run("filters apply to the meaning ranking too", func(t *testing.T) {
		got, err := e.Search(ctx, SearchRequest{Query: "renovation", Filters: Filters{From: priya.Email}, Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		if len(got) == 0 {
			t.Fatal("no results")
		}
		for _, m := range got {
			if m.From.Email != priya.Email {
				t.Errorf("%q is from %s", m.Subject, m.From.Email)
			}
		}
		// The three kitchen mails Priya wrote come before her other mail.
		for _, m := range got[:3] {
			if !strings.Contains(m.Subject, "Kitchen remodel quote") {
				t.Errorf("unexpected early result %q", m.Subject)
			}
		}
	})
	t.Run("the embedding model is down: keywords still answer", func(t *testing.T) {
		var logged []string
		down := &topicEmbedder{err: errors.New("the embedding server did not answer")}
		e := mb.engine(Options{Embedder: down, Log: func(f string, a ...any) { logged = append(logged, fmt.Sprintf(f, a...)) }})
		got, err := e.Search(ctx, SearchRequest{Query: "kitchen remodel", Limit: 5})
		if err != nil || len(got) != 5 {
			t.Fatalf("got %d results, %v", len(got), err)
		}
		if down.calls != 1 || len(logged) != 1 || !strings.Contains(logged[0], "keywords only") {
			t.Errorf("calls=%d logged=%q", down.calls, logged)
		}
	})
	t.Run("no embedder: keyword-only", func(t *testing.T) {
		e, err := New(mb.db.Reader(), Options{Now: func() time.Time { return fixedNow }})
		if err != nil {
			t.Fatal(err)
		}
		got, err := e.Search(ctx, SearchRequest{Query: "renovation contractor"})
		if err != nil || len(got) != 0 {
			t.Fatalf("without vectors these words match nothing; got %q, %v", subjects(got), err)
		}
		got, err = e.Search(ctx, SearchRequest{Query: "kitchen", Limit: 5})
		if err != nil || len(got) != 5 {
			t.Fatalf("got %d, %v", len(got), err)
		}
	})
}

func TestSearchFilters(t *testing.T) {
	mb := newMailbox(t)
	e := mb.engine(Options{})
	since := ago(24 * time.Hour)
	tests := []struct {
		name    string
		filters Filters
		want    int // -1 = only check that every result passes
		check   func(m MessageSummary) bool
	}{
		{"account by provider", Filters{Account: "outlook"}, 132, func(m MessageSummary) bool { return m.Provider == "outlook" && m.Account == meWork }},
		{"account by address", Filters{Account: "Dana@Example.com"}, mb.total - 132, func(m MessageSummary) bool { return m.Provider == "gmail" }},
		{"from an address", Filters{From: "Sam@Acme.example"}, 5, func(m MessageSummary) bool { return m.From.Email == sam.Email }},
		{"from a domain", Filters{From: "*@acme.example"}, 7, func(m MessageSummary) bool { return strings.HasSuffix(m.From.Email, "@acme.example") }},
		{"from part of a name", Filters{From: "okafor"}, 5, func(m MessageSummary) bool { return m.From.Name == sam.Name }},
		{"to an address", Filters{To: lee.Email}, 2, func(m MessageSummary) bool { return m.To[0].Email == lee.Email }},
		{"copied to", Filters{To: meWork, From: morgan.Email}, 2, func(m MessageSummary) bool { return m.From.Email == morgan.Email }},
		{"folder by path", Filters{Folder: "2026/12"}, 4, func(m MessageSummary) bool { return m.Folder == "2026/12" }},
		{"folder by pattern", Filters{Folder: "2026/*"}, 6, func(m MessageSummary) bool { return strings.HasPrefix(m.Folder, "2026/") }},
		{"folder by kind", Filters{Folder: "sent"}, 7, func(m MessageSummary) bool { return m.Folder == "[Gmail]/Sent Mail" || m.Folder == "Sent Items" }},
		{"label", Filters{Label: "clients"}, 3, func(m MessageSummary) bool { return slices.Contains(m.Labels, "Clients") }},
		{"outlook category", Filters{Label: "Blue"}, 1, func(m MessageSummary) bool { return m.Subject == "Venue deposit" }},
		{"since", Filters{Since: since}, -1, func(m MessageSummary) bool { return !m.Date.Before(since) }},
		{"until", Filters{Until: since}, -1, func(m MessageSummary) bool { return m.Date.Before(since) }},
		{"with attachments", Filters{HasAttachment: boolPtr(true)}, 15, func(m MessageSummary) bool { return len(m.Attachments) > 0 }},
		{"without attachments", Filters{HasAttachment: boolPtr(false)}, mb.total - 15, func(m MessageSummary) bool { return len(m.Attachments) == 0 }},
		{"unread", Filters{Unread: boolPtr(true)}, -1, func(m MessageSummary) bool { return !m.Seen }},
		{"read", Filters{Unread: boolPtr(false)}, -1, func(m MessageSummary) bool { return m.Seen }},
		{"flagged", Filters{Flagged: boolPtr(true)}, 1, func(m MessageSummary) bool { return m.Flagged && m.Subject == "Q3 VAT return" }},
		{"list mail only", Filters{ListOnly: boolPtr(true)}, 73, func(m MessageSummary) bool { return m.Bulk }},
		{"no list mail", Filters{NotList: boolPtr(true)}, mb.total - 73, func(m MessageSummary) bool { return !m.Bulk }},
		{"false means no filter", Filters{ListOnly: boolPtr(false), NotList: boolPtr(false)}, mb.total, func(MessageSummary) bool { return true }},
		{"several at once", Filters{From: "*@northwind.example", HasAttachment: boolPtr(true), Label: "Clients"}, 1,
			func(m MessageSummary) bool { return m.ID == mb.id("k3@northwind.example") }},
	}
	total := 0
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := e.Search(ctx, SearchRequest{Filters: tt.filters, Limit: 1000})
			if err != nil {
				t.Fatal(err)
			}
			if tt.want >= 0 && len(got) != tt.want {
				t.Errorf("got %d messages, want %d", len(got), tt.want)
			}
			if len(got) == 0 {
				t.Fatal("no messages: the filter was not exercised")
			}
			for _, m := range got {
				if !tt.check(m) {
					t.Errorf("message %d %q should not pass this filter", m.ID, m.Subject)
				}
			}
			// With no query the newest comes first.
			if !slices.IsSortedFunc(got, func(a, b MessageSummary) int { return b.Date.Compare(a.Date) }) {
				t.Error("results are not newest first")
			}
			total += len(got)
		})
	}
	// since + until split the mailbox in two.
	a, _ := e.Search(ctx, SearchRequest{Filters: Filters{Since: since}, Limit: 1000})
	b, _ := e.Search(ctx, SearchRequest{Filters: Filters{Until: since}, Limit: 1000})
	if len(a)+len(b) != mb.total || len(a) == 0 || len(b) == 0 {
		t.Errorf("since (%d) + until (%d) should be every message (%d)", len(a), len(b), mb.total)
	}
	// unread + read too.
	a, _ = e.Search(ctx, SearchRequest{Filters: Filters{Unread: boolPtr(true)}, Limit: 1000})
	b, _ = e.Search(ctx, SearchRequest{Filters: Filters{Unread: boolPtr(false)}, Limit: 1000})
	if len(a)+len(b) != mb.total {
		t.Errorf("unread (%d) + read (%d) should be every message (%d)", len(a), len(b), mb.total)
	}
	// A query and filters together.
	got, err := e.Search(ctx, SearchRequest{Query: "kitchen", Filters: Filters{Folder: "sent"}, Limit: 50})
	if err != nil || len(got) != 2 {
		t.Fatalf("kitchen in sent: %q, %v; want Dana's two replies", subjects(got), err)
	}
}

// What a person or a model types must never be read as search syntax, and never be an error.
func TestSearchTakesAnyInput(t *testing.T) {
	mb := newMailbox(t)
	hybrid := mb.engine(Options{})
	keywordOnly, err := New(mb.db.Reader(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	inputs := []string{
		`"`, `""`, `"""`, `"kitchen`, `kitchen"`, `*`, `kitchen*`, `*kitchen`, `AND OR`, `AND`, `NOT`, `kitchen AND`, `kitchen OR remodel`,
		`NOT kitchen`, `col:x`, `subject:kitchen`, `from_email:priya`, `subject : kitchen`, `{subject from_name}: kitchen`,
		`NEAR(kitchen remodel, 5)`, `-kitchen`, `^kitchen`, `(kitchen`, `kitchen)`, `kitchen + remodel`, `"kitchen" OR 1=1 --`,
		`'; DROP TABLE message; --`, `🎉`, `🎉 kitchen`, `café`, `Tomás`, `naïve résumé`, `日本語`, `kitchen` + "\x00" + `remodel`,
		"kitchen\nremodel\ttab", `\`, `%`, `_`, `?`, strings.Repeat("kitchen ", 5000), strings.Repeat("x", 20000), `   `,
	}
	for _, in := range inputs {
		for name, e := range map[string]*Engine{"hybrid": hybrid, "keyword-only": keywordOnly} {
			got, err := e.Search(ctx, SearchRequest{Query: in, Limit: 10})
			if err != nil {
				t.Errorf("%s search for %.40q failed: %v", name, in, err)
			}
			if got == nil {
				t.Errorf("%s search for %.40q returned nil", name, in)
			}
		}
	}
	// Syntax is read as plain words. "subject:kitchen" is the two words, not a column filter, and
	// a leading "-" does not mean "without".
	for _, q := range []string{`🎉 kitchen`, `-kitchen`, `^kitchen`, `(kitchen`, `kitchen*`, `"kitchen`, `kitchen AND`} {
		got, err := keywordOnly.Search(ctx, SearchRequest{Query: q, Limit: 5})
		if err != nil || len(got) != 5 {
			t.Errorf("%q should find the kitchen thread like the plain word does; got %d, %v", q, len(got), err)
		}
	}
	got, _ := keywordOnly.Search(ctx, SearchRequest{Query: `from_email:priya`, Limit: 50})
	for _, m := range got {
		if m.From.Email != priya.Email && (len(m.To) == 0 || m.To[0].Email != priya.Email) {
			t.Errorf("from_email:priya found %q, which has nothing to do with Priya", m.Subject)
		}
	}
	// The index is still whole.
	var n int
	if err := mb.db.Reader().QueryRow(`SELECT count(*) FROM message`).Scan(&n); err != nil || n != mb.total+1 {
		t.Fatalf("message table has %d rows (%v), want %d", n, err, mb.total+1)
	}
}

func TestFTSQuery(t *testing.T) {
	tests := []struct {
		in, all, anyOf string
	}{
		{"kitchen", `"kitchen"*`, `"kitchen"*`},
		{"Kitchen remodel", `"Kitchen"* "remodel"*`, `"Kitchen"* OR "remodel"*`},
		{"Q3 VAT", `"Q3" "VAT"`, `"Q3" OR "VAT"`},
		{`say "hello"`, `"say" """hello"""*`, `"say" OR """hello"""*`},
		{`"`, "", ""},
		{`*`, "", ""},
		{`AND OR`, `"AND" "OR"`, `"AND" OR "OR"`},
		{`col:x`, `"col:x"*`, `"col:x"*`},
		{`subject:kitchen`, `"subject:kitchen"*`, `"subject:kitchen"*`},
		{`🎉`, "", ""},
		{`🎉 party`, `"party"*`, `"party"*`},
		{`café`, `"café"*`, `"café"*`},
		{`-kitchen`, `"-kitchen"*`, `"-kitchen"*`},
		{`NEAR(a b)`, `"NEAR(a"* "b)"`, `"NEAR(a"* OR "b)"`},
		{"kitchen\x00remodel\tquote\nnow", `"kitchen"* "remodel"* "quote"* "now"`, `"kitchen"* OR "remodel"* OR "quote"* OR "now"`},
		{"  ", "", ""},
		{"", "", ""},
	}
	for _, tt := range tests {
		all, anyOf := ftsQuery(tt.in)
		if all != tt.all || anyOf != tt.anyOf {
			t.Errorf("ftsQuery(%q) = %q, %q; want %q, %q", tt.in, all, anyOf, tt.all, tt.anyOf)
		}
	}
	all, _ := ftsQuery(strings.Repeat("word ", 500))
	if n := strings.Count(all, `"word"*`); n != maxQueryWords {
		t.Errorf("a very long query keeps %d words, want %d", n, maxQueryWords)
	}
}

func TestRRF(t *testing.T) {
	k := float64(rrfK)
	tests := []struct {
		name     string
		rankings [][]int64
		want     []ranked
	}{
		{"none", nil, []ranked{}},
		{"empty lists", [][]int64{nil, {}}, []ranked{}},
		{"one list keeps its order", [][]int64{{7, 3, 9}}, []ranked{{7, 1 / (k + 1)}, {3, 1 / (k + 2)}, {9, 1 / (k + 3)}}},
		{
			"two lists: being in both beats being first in one",
			[][]int64{{1, 2, 3}, {3, 1, 4}},
			[]ranked{
				{1, 1/(k+1) + 1/(k+2)},
				{3, 1/(k+3) + 1/(k+1)},
				{2, 1 / (k + 2)},
				{4, 1 / (k + 3)},
			},
		},
		{"a tie goes to the newer message", [][]int64{{5}, {6}}, []ranked{{6, 1 / (k + 1)}, {5, 1 / (k + 1)}}},
		{"an id listed twice counts once, at its first rank", [][]int64{{7, 7, 8}}, []ranked{{7, 1 / (k + 1)}, {8, 1 / (k + 2)}}},
		{"missing from one list costs nothing but its share", [][]int64{{1, 2}, {2}, {2, 1}}, []ranked{{2, 1/(k+2) + 1/(k+1) + 1/(k+1)}, {1, 1/(k+1) + 1/(k+2)}}},
	}
	for _, tt := range tests {
		got := rrf(tt.rankings...)
		if len(got) != len(tt.want) {
			t.Errorf("%s: got %v, want %v", tt.name, got, tt.want)
			continue
		}
		for i := range got {
			if got[i].id != tt.want[i].id || math.Abs(got[i].score-tt.want[i].score) > 1e-15 {
				t.Errorf("%s: position %d = %+v, want %+v", tt.name, i, got[i], tt.want[i])
			}
		}
	}
	if rrfK != 60 {
		t.Errorf("k = %d; the paper and the design use 60", rrfK)
	}
}

func TestSearchWorksOnAReadOnlyIndex(t *testing.T) {
	mb := newMailbox(t)
	ro := mb.reopenReadOnly()
	e, err := New(ro.Reader(), Options{Embedder: mb.embedder, EmbedModel: testModel, Now: func() time.Time { return fixedNow }})
	if err != nil {
		t.Fatal(err)
	}
	got, err := e.Search(ctx, SearchRequest{Query: "renovation kitchen", Limit: 5})
	if err != nil || len(got) != 5 {
		t.Fatalf("got %d results, %v", len(got), err)
	}
}
