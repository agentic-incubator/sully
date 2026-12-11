package view

import (
	_ "embed"
	"fmt"

	"github.com/BurntSushi/toml"
)

// curatedFile is sully's curated views and the lists they use, written as a settings file writes them.
//
//go:embed curated.toml
var curatedFile string

// Curated returns the curated views, as raw [[view]] blocks, and the lists sully ships (dev, vip).
func Curated() ([]map[string]any, map[string][]string) {
	var file struct {
		View  []map[string]any    `toml:"view"`
		Lists map[string][]string `toml:"lists"`
	}
	if _, err := toml.Decode(curatedFile, &file); err != nil {
		panic(fmt.Sprintf("sully's curated views do not read: %v", err)) // a test reads them on every build
	}
	return file.View, file.Lists
}
