package main

import (
	"context"
	"os"
	"strings"

	"github.com/agentic-incubator/sully/internal/skills"
)

var skillsCommand = command{
	name: "skills",
	usage: []usageLine{
		{"skills install --agent NAME|all [--project] [--dry-run] [--json]", "give your agent sully's skills"},
		{"skills uninstall --agent NAME|all [--project] [--dry-run] [--json]", "take them away again"},
		{"skills list [--project] [--json]", "which agents have sully's skills"},
	},
	notes: "A skill teaches an agent how to use sully: to set it up, find mail, write the brief, and so on.\n" +
		"Installing copies sully's skills into the folder your agent reads its skills from.\n\n" +
		"  --agent NAME   claude, codex, opencode, grok, antigravity or hermes; several with commas\n" +
		"                 (claude,codex), or all\n" +
		"  --project      put them in the folder you are in now (one project) instead of your home folder\n" +
		"  --dry-run      say what would be written or removed, and change nothing\n\n" +
		"Only folders whose names start with sully- are written, and only folders that `sully skills install`\n" +
		"wrote are removed. Everything else in your agent's skills folder is left alone. Installing again\n" +
		"replaces the skills with the ones of this version of sully.\n\n" +
		"After installing, start a new session in your agent and ask it to \"set up sully\".\n",
	run: runSkills,
}

// projectRoot tells which folder --project means: the one sully was started in. Tests point it at a
// temporary folder.
var projectRoot = os.Getwd

// skillsView is `sully skills install`, `uninstall` and `list` with --json.
type skillsView struct {
	DryRun  bool             `json:"dry_run"`
	Project bool             `json:"project"`
	Agents  []agentSkillView `json:"agents"`
}

// agentSkillView is what happened, or what is there, for one agent.
type agentSkillView struct {
	Agent   string   `json:"agent"`
	Title   string   `json:"title"`
	Folder  string   `json:"folder"`
	Skills  []string `json:"skills"`  // the skills written, removed or found
	Skipped string   `json:"skipped"` // why nothing was written or removed, when that is the case
	Note    string   `json:"note"`    // something to know about this agent's folders
}

func runSkills(_ context.Context, a *app, args []string) error {
	if len(args) == 0 {
		return usagef("say what to do: install, uninstall or list")
	}
	sub, rest := args[0], args[1:]
	if sub != "install" && sub != "uninstall" && sub != "list" {
		return usagef("there is no `sully skills %s`: use install, uninstall or list", sub)
	}
	fs := a.flags()
	agent := fs.String("agent", "", "")
	project := fs.Bool("project", false, "")
	dryRun := fs.Bool("dry-run", false, "")
	asJSON := fs.Bool("json", false, "")
	if err := noWords(a.parse(fs, rest)); err != nil {
		return err
	}
	opts := skills.Options{Agents: strings.Split(*agent, ","), Project: *project, DryRun: *dryRun}
	switch {
	case sub == "list" && *agent != "":
		return usagef("`sully skills list` shows every agent: leave out --agent")
	case sub == "list" && *dryRun:
		return usagef("`sully skills list` changes nothing: leave out --dry-run")
	case sub == "list":
		// What is installed is what uninstalling would remove, so a dry run of that is the list.
		opts.Agents, opts.DryRun = []string{skills.All}, true
	case strings.TrimSpace(*agent) == "":
		return usagef("say which agent: --agent %s, or --agent all", strings.Join(skills.AgentNames(), ", "))
	}
	for _, name := range opts.Agents {
		name = strings.ToLower(strings.TrimSpace(name))
		if _, ok := skills.Find(name); !ok && name != skills.All && name != "" {
			return usagef("sully does not know the agent %q. The agents are: %s, or all", name, strings.Join(skills.AgentNames(), ", "))
		}
	}
	if *project {
		root, err := projectRoot()
		if err != nil {
			return err
		}
		opts.ProjectRoot = root
	}

	var (
		results []skills.Result
		err     error
	)
	if sub == "install" {
		results, err = skills.Install(opts)
	} else {
		results, err = skills.Uninstall(opts)
	}
	if err != nil && len(results) == 0 {
		return err
	}
	view := skillsView{DryRun: *dryRun, Project: *project, Agents: []agentSkillView{}}
	for _, r := range results {
		v := agentSkillView{Agent: r.Agent, Title: r.Agent, Folder: r.Dir, Skills: r.Skills, Skipped: r.Skipped}
		if v.Skills == nil {
			v.Skills = []string{}
		}
		if known, ok := skills.Find(r.Agent); ok {
			v.Title, v.Note = known.Title, known.Note
		}
		if sub == "list" {
			v.Skipped = "" // nothing was asked to change
		}
		view.Agents = append(view.Agents, v)
	}
	if *asJSON {
		if jsonErr := a.printJSON(view); jsonErr != nil {
			return jsonErr
		}
		return err
	}
	for _, v := range view.Agents {
		a.out("%s\n", skillsLine(sub, *dryRun, v))
		if sub == "install" && v.Note != "" {
			a.out("    Note: %s\n", v.Note)
		}
	}
	if err != nil {
		return err
	}
	switch {
	case sub == "install" && *dryRun:
		a.out("\nNothing was written. Run it without --dry-run to install.\n")
	case sub == "install":
		a.out("\nStart a new session in your agent, then ask it to \"set up sully\".\n")
	case sub == "uninstall" && *dryRun:
		a.out("\nNothing was removed. Run it without --dry-run to remove them.\n")
	case sub == "list":
		a.out("\nInstall with: sully skills install --agent <name>\n")
	}
	return nil
}

// skillsLine says in one line what happened, or what is there, for one agent.
func skillsLine(sub string, dryRun bool, v agentSkillView) string {
	n := count(len(v.Skills), "skill")
	switch {
	case sub == "list" && len(v.Skills) == 0:
		return sprintf("%s (%s): not installed in %s", v.Title, v.Agent, v.Folder)
	case sub == "list":
		return sprintf("%s (%s): %s in %s", v.Title, v.Agent, n, v.Folder)
	case sub == "install" && dryRun:
		return sprintf("%s: would write %s to %s", v.Title, n, v.Folder)
	case sub == "install":
		return sprintf("%s: wrote %s to %s", v.Title, n, v.Folder)
	case len(v.Skills) == 0:
		return sprintf("%s: nothing to remove, sully installed no skills in %s", v.Title, v.Folder)
	case dryRun:
		return sprintf("%s: would remove %s from %s", v.Title, n, v.Folder)
	}
	return sprintf("%s: removed %s from %s", v.Title, n, v.Folder)
}
