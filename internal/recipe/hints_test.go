package recipe

import "testing"

func TestHintsCoverEverySection(t *testing.T) {
	h := Hints()
	for _, s := range Sections() {
		if h[s.Heading] == "" || h[s.Heading] != s.Shows {
			t.Errorf("%s has no hover line", s.Heading)
		}
	}
}
