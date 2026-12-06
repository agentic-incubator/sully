package query

import (
	"fmt"
	"strings"
	"testing"

	"github.com/agentic-incubator/sully/internal/embed"
	"github.com/agentic-incubator/sully/internal/store"
)

// The index says how its vectors were made. When that is not how the settings' model makes the query's
// vector, comparing the two would give nonsense: the search answers from keywords alone and says why,
// once.
func TestSearchIsByKeywordsWhenTheIndexWasMadeAnotherWay(t *testing.T) {
	dims := topicCount + 1 // what the fixture's vectors and its made-up embedder use
	fits := embed.Scheme{Model: testModel, Dims: dims, Text: embed.TextScheme(testModel)}
	for _, tc := range []struct {
		name      string
		recorded  string
		byMeaning bool // the search may use the vectors
		asksModel bool // the query is sent to the embedding model
	}{
		{name: "nothing recorded", recorded: "", byMeaning: true, asksModel: true},
		{name: "made the same way", recorded: fits.String(), byMeaning: true, asksModel: true},
		{name: "a shorter cut of the same vectors was asked for when they were made", byMeaning: true, asksModel: true,
			recorded: embed.Scheme{Model: testModel, Dims: dims, Cut: dims, Text: embed.TextScheme(testModel)}.String()},
		{name: "another model", recorded: embed.Scheme{Model: "another-model", Dims: dims, Text: embed.TextScheme("another-model")}.String()},
		{name: "other labels", recorded: embed.Scheme{Model: testModel, Dims: dims, Text: "none/0"}.String()},
		{name: "another size", recorded: embed.Scheme{Model: testModel, Dims: dims * 2, Text: embed.TextScheme(testModel)}.String(), asksModel: true},
		{name: "a note that cannot be read", recorded: "test-embed, probably"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mb := newMailbox(t)
			if tc.recorded != "" {
				if err := mb.db.SetMeta(ctx, store.MetaEmbedScheme, tc.recorded); err != nil {
					t.Fatal(err)
				}
			}
			var notes []string
			e := mb.engine(Options{Log: func(format string, args ...any) { notes = append(notes, fmt.Sprintf(format, args...)) }})

			// "contractor" is in no subject: only the vectors can find the kitchen conversation.
			for range 3 {
				got, err := e.Search(ctx, SearchRequest{Query: "contractor", Filters: Filters{Account: "gmail"}})
				if err != nil {
					t.Fatal(err)
				}
				if found := len(got) > 0; found != tc.byMeaning {
					t.Fatalf("a search by meaning found %v, want found = %v", subjects(got), tc.byMeaning)
				}
			}
			if asked := mb.embedder.calls > 0; asked != tc.asksModel {
				t.Errorf("the embedding model was asked %d times, want asked = %v", mb.embedder.calls, tc.asksModel)
			}
			// Keywords work either way.
			got, err := e.Search(ctx, SearchRequest{Query: "kitchen remodel"})
			if err != nil || len(got) == 0 || !strings.Contains(got[0].Subject, "Kitchen remodel") {
				t.Errorf("a keyword search found %v, %v", subjects(got), err)
			}
			switch {
			case tc.byMeaning && len(notes) != 0:
				t.Errorf("nothing is wrong, yet the search said %q", notes)
			case !tc.byMeaning && (len(notes) != 1 || !strings.Contains(notes[0], "keywords only") || !strings.Contains(notes[0], "sully sync")):
				t.Errorf("four searches said %q, want one plain note that searches are by keywords only until `sully sync` ran", notes)
			}
		})
	}
}
