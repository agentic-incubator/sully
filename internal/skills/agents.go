// Package skills copies sully's Agent Skills into the folder each agent reads its skills from. It is what
// `sully skills install --agent claude|codex|opencode|grok|antigravity|hermes|all [--project]` runs.
//
// It only ever writes folders whose names start with "sully-", inside the skills folder it was asked
// for. Anything else in that folder is left exactly as it was.
package skills

import "strings"

// Agent is one agent sully can install its skills for.
type Agent struct {
	Name  string // what --agent takes: "claude"
	Title string // what a person calls it: "Claude Code"

	// UserDir is the agent's skills folder for every project on this computer, written from the home
	// folder ("~/.claude/skills"). ProjectDir is its skills folder inside one project, written from the
	// project's root (".claude/skills").
	UserDir, ProjectDir string

	Note string // something the person should know about these folders, or ""
}

// The folders come from each agent's own documentation, read on 5 December 2026 (see the research notes
// the design links to). Three agents read ~/.agents/skills, so one copy there serves all three.
var agents = []Agent{
	{
		Name: "claude", Title: "Claude Code",
		UserDir: "~/.claude/skills", ProjectDir: ".claude/skills",
	},
	{
		Name: "codex", Title: "Codex and the ChatGPT desktop app",
		UserDir: "~/.agents/skills", ProjectDir: ".agents/skills",
	},
	{
		Name: "opencode", Title: "OpenCode",
		UserDir: "~/.agents/skills", ProjectDir: ".agents/skills",
		Note: "OpenCode also reads ~/.config/opencode/skills and ~/.claude/skills.",
	},
	{
		Name: "grok", Title: "Grok Build",
		UserDir: "~/.agents/skills", ProjectDir: ".agents/skills",
		Note: "Inside a project, only Grok's Agents Window reads .agents/skills. Its terminal reads .grok/skills and .claude/skills there, so for the terminal install without --project, or for claude as well.",
	},
	{
		Name: "antigravity", Title: "Antigravity",
		UserDir: "~/.gemini/config/skills", ProjectDir: ".agents/skills",
	},
	{
		// UNVERIFIED: Hermes's documentation shows its own skills grouped in category folders
		// (~/.hermes/skills/devops/deploy-k8s), and shows a skill folder with no category loading from
		// ~/.agents/skills. That a skill folder placed directly in ~/.hermes/skills loads the same way has
		// not been tried on a real Hermes.
		Name: "hermes", Title: "Hermes Agent",
		UserDir: "~/.hermes/skills", ProjectDir: ".agents/skills",
		Note: "Inside a project, Hermes loads these only after you run `hermes skills trust` there.",
	},
}

// Agents lists the six agents, in the order sully shows them.
func Agents() []Agent { return append([]Agent(nil), agents...) }

// AgentNames lists what --agent accepts besides "all".
func AgentNames() []string {
	out := make([]string, 0, len(agents))
	for _, a := range agents {
		out = append(out, a.Name)
	}
	return out
}

// Find returns the agent with that name. Upper and lower case are the same.
func Find(name string) (Agent, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	for _, a := range agents {
		if a.Name == name {
			return a, true
		}
	}
	return Agent{}, false
}
