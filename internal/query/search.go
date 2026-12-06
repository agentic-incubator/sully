package query

import (
	"context"
	"sort"
	"strings"
	"unicode"

	"github.com/agentic-incubator/sully/internal/embed"
	"github.com/agentic-incubator/sully/internal/store/schema"
)

// SearchRequest asks for messages. An empty Query with filters lists the newest matching mail.
type SearchRequest struct {
	Query   string  `json:"query"`
	Filters Filters `json:"filters"`
	Limit   int     `json:"limit"` // 0 = the engine's ResultLimit
}

// Search finds messages by words and by meaning, best first.
//
// Two rankings are made and merged. The keyword ranking is SQLite FTS5 (BM25) over metadata only:
// subject, sender, recipients, attachment names and list id, with subject and sender weighted most. The
// meaning ranking, when an Embedder is set, is cosine similarity between the query's vector and each
// message's. They are merged with Reciprocal Rank Fusion (Cormack, Clarke and Büttcher, SIGIR 2009,
// k = 60), which uses only each message's rank in each list, so the two kinds of score never have to
// be put on one scale. Hybrid BM25 + vector ranking fused with RRF is msgvault's approach
// (https://github.com/kenn-io/msgvault, MIT); the code here is sully's own.
//
// Filters apply to both rankings. If the embedding model cannot be reached the search still answers,
// from keywords alone. It does the same, and says so once, when the index's vectors were made by another
// model, in another size or with other labels than the settings now name (embed.Scheme): such vectors
// cannot be compared with the query's. `sully sync` or the watcher then embeds the mail again.
func (e *Engine) Search(ctx context.Context, req SearchRequest) ([]MessageSummary, error) {
	limit := e.limit(req.Limit)
	query := strings.TrimSpace(req.Query)
	w := req.Filters.where()
	if query == "" {
		ids, err := e.ids(ctx, schema.Lines(`SELECT m.id`, messageFrom, `WHERE`, w.sql(),
			`ORDER BY m.received_at DESC, m.id DESC LIMIT ?`), w.bind(limit)...)
		if err != nil {
			return nil, err
		}
		return e.summaries(ctx, ids)
	}

	// Each ranking brings more candidates than will be returned, so a message that is fifth in one list
	// and thirtieth in the other can still come out on top.
	candidates := max(limit*5, 50)
	keyword, err := e.keywordRanking(ctx, query, w, candidates)
	if err != nil {
		return nil, err
	}
	var vector []int64
	if e.opts.Embedder != nil && e.opts.EmbedModel != "" {
		if vector, err = e.vectorRanking(ctx, query, req.Filters, w, candidates); err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			e.logf("the embedding model could not be used, so this search is by keywords only: %v", err)
			vector = nil
		}
	}
	fused := rrf(keyword, vector)
	if len(fused) > limit {
		fused = fused[:limit]
	}
	ids := make([]int64, len(fused))
	scores := make(map[int64]float64, len(fused))
	for i, r := range fused {
		ids[i] = r.id
		scores[r.id] = r.score
	}
	out, err := e.summaries(ctx, ids)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Score = scores[out[i].ID]
	}
	return out, nil
}

// bm25Weights follow the columns of message_fts in order: subject, from_name, from_email, recipients,
// attachment_names, list_id. A word in the subject or the sender counts most.
const bm25Weights = `bm25(message_fts, 10.0, 6.0, 6.0, 1.0, 3.0, 2.0)`

// keywordRanking returns message ids by BM25, best first. Messages holding every word come first; if
// they do not fill the list, messages holding any of the words follow. Metadata is short, so a
// question written as a sentence rarely has all its words in one subject line.
func (e *Engine) keywordRanking(ctx context.Context, query string, w *where, n int) ([]int64, error) {
	all, anyOf := ftsQuery(query)
	if all == "" {
		return nil, nil
	}
	stmt := schema.Lines(`SELECT m.id FROM message_fts`,
		`JOIN message m ON m.id = message_fts.rowid`,
		`JOIN account ac ON ac.id = m.account_id`,
		`JOIN folder f ON f.id = m.folder_id`,
		`LEFT JOIN address fa ON fa.id = m.from_address_id`,
		`WHERE message_fts MATCH ? AND`, w.sql(),
		`ORDER BY`, bm25Weights, `, m.received_at DESC, m.id DESC LIMIT ?`)
	args := func(match string) []any {
		return append([]any{match}, w.bind(n)...)
	}
	out, err := e.ids(ctx, stmt, args(all)...)
	if err != nil || len(out) >= n || anyOf == all {
		return out, err
	}
	more, err := e.ids(ctx, stmt, args(anyOf)...)
	if err != nil {
		return nil, err
	}
	seen := make(map[int64]bool, len(out))
	for _, id := range out {
		seen[id] = true
	}
	for _, id := range more {
		if len(out) >= n {
			break
		}
		if !seen[id] {
			out = append(out, id)
		}
	}
	return out, nil
}

// vectorRanking returns message ids by similarity of meaning, best first. It returns none when the
// index's vectors were not made the way the query's is.
func (e *Engine) vectorRanking(ctx context.Context, query string, f Filters, w *where, n int) ([]int64, error) {
	model := e.opts.EmbedModel
	made, recorded, err := embed.ReadScheme(ctx, e.ro)
	if err != nil {
		return nil, err
	}
	if recorded && (made.Model != model || made.Text != embed.TextScheme(model)) {
		e.noteOtherScheme(made)
		return nil, nil // before asking the model for anything
	}
	q, norm, err := e.opts.Embedder.EmbedQuery(ctx, query)
	if err != nil {
		return nil, err
	}
	if recorded && !made.Comparable(model, len(q)) {
		e.noteOtherScheme(made)
		return nil, nil
	}
	var allow func(int64) bool
	if !f.empty() {
		ids, err := e.ids(ctx, schema.Lines(`SELECT m.id`, messageFrom, `WHERE`, w.sql()), w.bind()...)
		if err != nil {
			return nil, err
		}
		set := make(map[int64]struct{}, len(ids))
		for _, id := range ids {
			set[id] = struct{}{}
		}
		allow = func(id int64) bool { _, ok := set[id]; return ok }
	}
	hits, err := embed.Search(ctx, e.ro, e.opts.EmbedModel, q, norm, n, allow)
	if err != nil {
		return nil, err
	}
	out := make([]int64, 0, len(hits))
	for _, h := range hits {
		if h.Score > 0 { // a cosine of zero or less means "nothing in common": not a match at all
			out = append(out, h.MessageID)
		}
	}
	return out, nil
}

// noteOtherScheme says, once, why searches are by keywords only. made is how the index's vectors were made.
func (e *Engine) noteOtherScheme(made embed.Scheme) {
	e.schemeNote.Do(func() {
		if made.Model == "" {
			e.logf("sully cannot tell how the mail in its index was prepared for searching by meaning, so searches are by keywords only until `sully sync` has indexed the mail again")
			return
		}
		e.logf("the mail in sully's index was prepared for searching by meaning with the model %q (%d numbers per mail), and the settings now name %q or another size. Searches are by keywords only until `sully sync` has indexed the mail again",
			made.Model, made.Dims, e.opts.EmbedModel)
	})
}

// maxQueryWords caps how many words of a query are searched for.
const maxQueryWords = 32

// ftsQuery turns what a person typed into two FTS5 MATCH strings: one that needs every word, one that
// needs any of them. Both are "" when the text holds nothing searchable.
//
// Each word is wrapped in double quotes, with any double quote inside it doubled. FTS5 then reads it as
// plain text, never as syntax: AND, OR, NOT, NEAR, "-", "^", "(", ")" and "column:" filters lose their
// meaning (https://sqlite.org/fts5.html, section 3.1). Words with nothing the tokenizer would keep (no
// letter or digit, such as an emoji) are dropped. Words of four characters or more also match longer
// words that start the same way ("invoice" finds "invoices"); the index has no stemmer.
func ftsQuery(text string) (all, anyOf string) {
	var words []string
	// A control character (a NUL above all) would cut the MATCH string short, so it separates words too.
	separator := func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }
	for _, word := range strings.FieldsFunc(text, separator) {
		letters := 0
		for _, r := range word {
			if unicode.IsLetter(r) || unicode.IsNumber(r) {
				letters++
			}
		}
		if letters == 0 {
			continue
		}
		quoted := `"` + strings.ReplaceAll(word, `"`, `""`) + `"`
		if letters >= 4 {
			quoted += `*`
		}
		words = append(words, quoted)
		if len(words) == maxQueryWords {
			break
		}
	}
	if len(words) == 0 {
		return "", ""
	}
	return strings.Join(words, " "), strings.Join(words, " OR ")
}

// rrfK is the constant of Reciprocal Rank Fusion. The paper fixed it at 60.
const rrfK = 60

type ranked struct {
	id    int64
	score float64
}

// rrf merges rankings (each a list of ids, best first) with Reciprocal Rank Fusion: an id scores
// 1/(k + rank) in every list it appears in, with ranks starting at 1, and the scores are added. An id
// missing from a list simply gets nothing from it. Equal scores go to the newer message (higher id).
func rrf(rankings ...[]int64) []ranked {
	scores := map[int64]float64{}
	for _, ranking := range rankings {
		seen := map[int64]bool{}
		rank := 0
		for _, id := range ranking {
			if seen[id] {
				continue
			}
			seen[id] = true
			rank++
			scores[id] += 1 / float64(rrfK+rank)
		}
	}
	out := make([]ranked, 0, len(scores))
	for id, score := range scores {
		out = append(out, ranked{id: id, score: score})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].score != out[j].score {
			return out[i].score > out[j].score
		}
		return out[i].id > out[j].id
	})
	return out
}
