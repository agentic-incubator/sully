package config

import (
	"errors"
	"strings"
)

// The sections a settings file from sully 0.1.1 may hold that do nothing since 0.2.0, when sully
// stopped filing and archiving mail. A file that has them still loads; sully names them once per
// command, on standard error, so the person can delete them.
var retiredSections = []string{"archive", "file"}

func isRetiredSection(name string) bool {
	for _, s := range retiredSections {
		if name == s {
			return true
		}
	}
	return false
}

// isRetiredKey reports whether a key belongs to one of the retired sections, such as file.delay.
func isRetiredKey(key string) bool {
	section, _, _ := strings.Cut(key, ".")
	return isRetiredSection(section)
}

var errRetired = errors.New("this setting left sully in 0.2.0: sully no longer files or archives mail. " +
	"Views show the same mail without moving it; see `sully view list`")

// RetiredNotice is the line sully prints, on standard error, when the settings file still has
// sections from before 0.2.0. It is "" when there are none, as on a fresh install.
func (c Config) RetiredNotice() string {
	if len(c.Retired) == 0 {
		return ""
	}
	names := make([]string, len(c.Retired))
	for i, s := range c.Retired {
		names[i] = "[" + s + "]"
	}
	return "Your settings file still has " + strings.Join(names, " and ") + " from an older sully. " +
		"They do nothing since 0.2.0, when sully stopped moving mail: you can delete them " +
		"(run `sully config path` to find the file)."
}
