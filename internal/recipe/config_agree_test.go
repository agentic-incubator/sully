package recipe

import (
	"sort"
	"strings"
	"testing"

	"github.com/agentic-incubator/sully/internal/config"
)

// The settings file and the catalog each list the options a section takes. They must list the same
// ones: an option the settings accept but the catalog does not know is only refused when a brief is
// written, long after the person typed it.
func TestCatalogAndSettingsNameTheSameOptions(t *testing.T) {
	inCatalog := map[string]bool{}
	for _, s := range Sections() {
		for _, o := range s.Options {
			inCatalog["brief."+s.Name+"."+o.Name] = true
		}
	}
	sectionNames := map[string]bool{}
	for _, n := range Names() {
		sectionNames[n] = true
	}
	inSettings := map[string]bool{}
	for _, key := range config.Default().Keys() {
		parts := strings.Split(key, ".")
		if len(parts) == 3 && parts[0] == "brief" && sectionNames[parts[1]] {
			inSettings[key] = true
		}
	}
	var missing []string
	for key := range inSettings {
		if !inCatalog[key] {
			missing = append(missing, key+" (settings accept it, the catalog does not know it)")
		}
	}
	for key := range inCatalog {
		if !inSettings[key] {
			missing = append(missing, key+" (in the catalog, not offered by the settings)")
		}
	}
	sort.Strings(missing)
	for _, m := range missing {
		t.Error(m)
	}
}
