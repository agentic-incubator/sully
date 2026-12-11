package config

import (
	"fmt"
	"strings"

	"github.com/BurntSushi/toml"
)

// Views holds the settings about the curated views.
type Views struct {
	Skip []string `toml:"skip"` // curated views to hide, by name
}

// decodeViews reads the [[view]] blocks as they are written, without checking them: package view
// checks each one and says what is wrong in plain words, and a broken view must never stop sully from
// starting. A [view] table written with one bracket is a problem to say, not a failure.
func decodeViews(data []byte) (views []map[string]any, problems []string, err error) {
	var raw struct {
		View any `toml:"view"`
	}
	if _, err := toml.Decode(string(data), &raw); err != nil {
		return nil, nil, err
	}
	switch v := raw.View.(type) {
	case nil:
	case []map[string]any:
		views = v
	default:
		problems = append(problems, "Views are written [[view]], with two brackets on each side, one block per view. Change [view] to [[view]] in the settings file.")
	}
	return views, problems, nil
}

func (v Views) validate() error {
	for _, name := range v.Skip {
		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("views.skip has an empty name")
		}
	}
	return nil
}

func validateLists(lists map[string]Patterns) error {
	for name, entries := range lists {
		if !plainName.MatchString(name) {
			return fmt.Errorf("the list name %q in [lists] must be lowercase letters, digits and dashes, like vip", name)
		}
		for _, e := range entries {
			if strings.TrimSpace(e) == "" {
				return fmt.Errorf("lists.%s has an empty entry", name)
			}
		}
	}
	return nil
}
