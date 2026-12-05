// Package skills holds sully's Agent Skills: one folder per skill, each with a SKILL.md that any agent
// able to run a shell command can follow. The folders are built into the sully program, so
// `sully skills install` can copy them into each agent's skills folder without a download.
//
// The skills are written to be portable: only `name` and `description` in the frontmatter, no agent's own
// tool names in the text, and every step a `sully` command or a question for the person. The tests in
// this package hold them to that.
package skills

import (
	"embed"
	"io/fs"
)

// The pattern takes every skill folder and everything in it. The Go files beside them are not matched.
//
//go:embed sully-*
var files embed.FS

// FS returns the skills as a file system with one folder per skill at its root: sully-setup/SKILL.md,
// sully-setup/scripts/detect.sh, sully-brief/SKILL.md and so on. Files in it carry no useful mode, so
// whoever writes them out decides which ones may run.
func FS() fs.FS { return files }
