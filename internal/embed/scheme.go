package embed

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/agentic-incubator/sully/internal/store"
)

// Vectors can only be compared with vectors made the same way: by the same model, with the same number
// of numbers, from text that carried the same labels. The index remembers how its vectors were made, in
// one small row of its meta table (store.MetaEmbedScheme). The Indexer writes that row with its first
// vector and checks it on every run; when the settings name another model, another size or other labels,
// it drops the old vectors and embeds the mail again. Search reads the row and, when it does not fit the
// model in the settings, answers from keywords alone instead of comparing vectors that mean nothing to
// each other.

// PrefixVersion is the version of the label table in prefix.go. Raise it whenever a label of a model
// changes there, so that every index made with the old labels is embedded again.
const PrefixVersion = 1

// Scheme says how the vectors in an index were made.
type Scheme struct {
	Model string `json:"model"` // the embedding model's name, as in the settings
	Dims  int    `json:"dims"`  // how many numbers each stored vector has
	// Cut is the "dims" setting the vectors were made under: how many numbers of the model's vector were
	// kept. 0 means all of them (the model's own size).
	Cut int `json:"cut"`
	// Text names the labels put in front of each text and their version ("nomic/1"): see TextScheme.
	Text string `json:"text"`
}

// TextScheme names the labels a model's texts get and the version of the label table: "nomic/1",
// "none/1". Vectors made under different text schemes cannot be compared.
func TextScheme(model string) string {
	return PrefixScheme(model) + "/" + strconv.Itoa(PrefixVersion)
}

// String returns the scheme the way it is kept in the index: a short line of JSON.
func (s Scheme) String() string {
	b, err := json.Marshal(s)
	if err != nil {
		return "" // cannot happen: two strings and two numbers
	}
	return string(b)
}

// ParseScheme reads what String wrote. It reports false for anything else.
func ParseScheme(value string) (Scheme, bool) {
	var s Scheme
	dec := json.NewDecoder(strings.NewReader(value))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil || s.Model == "" || s.Dims <= 0 || s.Cut < 0 || s.Text == "" {
		return Scheme{}, false
	}
	return s, true
}

// MadeFor reports whether the index's vectors were made the way the settings now ask: by this model,
// with the labels sully gives that model today, keeping cut numbers of each vector (the "dims" setting,
// 0 for all of them).
func (s Scheme) MadeFor(model string, cut int) bool {
	return s.Model == model && s.Text == TextScheme(model) && s.Cut == cut
}

// Comparable reports whether a query vector of dims numbers, made by model with today's labels, can be
// compared with the index's vectors.
func (s Scheme) Comparable(model string, dims int) bool {
	return s.Model == model && s.Text == TextScheme(model) && s.Dims == dims
}

// ReadScheme returns how the vectors in an index were made, read on any handle to it (the read-only
// one will do). recorded is false while no vector was ever stored. A row that cannot be read back
// (written by hand, or by a later sully) comes back as recorded with an empty Scheme, which nothing is
// comparable with.
func ReadScheme(ctx context.Context, db *sql.DB) (s Scheme, recorded bool, err error) {
	var value string
	err = db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = ?`, store.MetaEmbedScheme).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return Scheme{}, false, nil
	}
	if err != nil {
		return Scheme{}, false, err
	}
	return parseRecorded(value)
}

func parseRecorded(value string) (Scheme, bool, error) {
	if value == "" {
		return Scheme{}, false, nil
	}
	s, _ := ParseScheme(value) // not readable: recorded, and comparable with nothing
	return s, true, nil
}

// SchemeStore is the part of the index that remembers how its vectors were made. *store.DB satisfies
// it. An Indexer whose Store is also a SchemeStore records the scheme and keeps the index to it.
type SchemeStore interface {
	Meta(ctx context.Context, key string) (string, error)
	ResetEmbeddings(ctx context.Context, scheme string) (dropped int64, err error)
}

var _ SchemeStore = (*store.DB)(nil)

// cut returns the "dims" setting the client was given, when the client is sully's own.
func (ix *Indexer) cut() int {
	if c, ok := ix.Client.(*Client); ok && c != nil {
		return c.Dims
	}
	return 0
}

// checkScheme runs before a run lists what is waiting. When the index's vectors were made by another
// model, with other labels or under another "dims" setting than now, it drops them all, so that the
// queue lists every message again. The new scheme is written with the first new vector (keepScheme),
// when the size of the vectors is known.
//
// Before anything is dropped the new model is asked for one vector, of a fixed word that is no mail's.
// A model name that was mistyped, or a server that is not running, then stops the run with the old
// vectors still in place: making them took a long time, and putting the setting back makes them
// useful again.
func (ix *Indexer) checkScheme(ctx context.Context) error {
	st, ok := ix.Store.(SchemeStore)
	if !ok {
		return nil
	}
	value, err := st.Meta(ctx, store.MetaEmbedScheme)
	if err != nil {
		return fmt.Errorf("read how the index's vectors were made: %w", err)
	}
	was, recorded, _ := parseRecorded(value)
	if !recorded {
		return nil
	}
	if was.MadeFor(ix.Model, ix.cut()) {
		ix.scheme = was
		return nil
	}
	if _, err := ix.Client.Embed(ctx, []string{DocumentText(ix.Model, "sully", "")}); err != nil {
		return fmt.Errorf("the embedding settings changed, but the model they name could not be used, so the index was left as it is: %w", err)
	}
	dropped, err := st.ResetEmbeddings(ctx, "")
	if err != nil {
		return fmt.Errorf("drop the vectors made with the earlier embedding settings: %w", err)
	}
	ix.scheme = Scheme{}
	ix.logf("the embedding model or its settings changed, so the text of %d messages will be indexed again", dropped)
	return nil
}

// keepScheme runs when a batch's vectors are back from the model and before any of them is stored. It
// makes sure the index says how its vectors are made, and that every vector in it was made that way:
// the first vector ever writes the scheme, and vectors of another size than the index holds (the model
// was replaced under the same name) replace the index's instead of joining them.
func (ix *Indexer) keepScheme(ctx context.Context, vecs [][]float32) error {
	st, ok := ix.Store.(SchemeStore)
	if !ok || len(vecs) == 0 {
		return nil
	}
	dims := len(vecs[0])
	for _, v := range vecs {
		if len(v) != dims {
			return fmt.Errorf("the embedding model returned vectors of different sizes (%d and %d numbers)", dims, len(v))
		}
	}
	if dims == 0 {
		return errors.New("the embedding model returned an empty vector")
	}
	now := Scheme{Model: ix.Model, Dims: dims, Cut: ix.cut(), Text: TextScheme(ix.Model)}
	if ix.scheme == now {
		return nil
	}
	value, err := st.Meta(ctx, store.MetaEmbedScheme)
	if err != nil {
		return fmt.Errorf("read how the index's vectors were made: %w", err)
	}
	if was, recorded, _ := parseRecorded(value); recorded && was == now {
		ix.scheme = now
		return nil
	}
	// Nothing recorded yet, or vectors of another kind: whatever the index holds was not made this way.
	dropped, err := st.ResetEmbeddings(ctx, now.String())
	if err != nil {
		return fmt.Errorf("record how the index's vectors are made: %w", err)
	}
	if dropped > 0 {
		ix.logf("the embedding model now returns vectors of another kind, so the text of %d messages will be indexed again", dropped)
	}
	ix.scheme = now
	return nil
}
