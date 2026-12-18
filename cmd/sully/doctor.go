package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/filer"
	"github.com/agentic-incubator/sully/internal/recipe"
	"github.com/agentic-incubator/sully/internal/schedule"
	"github.com/agentic-incubator/sully/internal/store"
)

var doctorCommand = command{
	name: "doctor",
	usage: []usageLine{
		{"doctor [--json]", "check every part of sully and say what to fix"},
	},
	notes: "It checks the settings file, each mail app sully works with (Apple Mail, Thunderbird, or both) and\n" +
		"what it needs there, sully's index, which accounts are in use, since when sully files new mail, mail\n" +
		"that is held where it is, the background service, the engine that answers questions, the model for\n" +
		"search by meaning, what an agent may read through `sully mcp`, and the brief's settings. With a Gmail\n" +
		"account in Apple Mail, or the archive pass scheduled, it checks that macOS lets sully use Mail's\n" +
		"Archive command: it asks System Events whether Mail's Message menu has an Archive item, and clicks\n" +
		"nothing. The first time, macOS may ask you to allow that.\n\n" +
		"Every line is ok, a note or a PROBLEM, and every problem says what to do. A note is something worth\n" +
		"knowing that stops nothing, like \"no engine is chosen yet\". doctor changes nothing, never opens your\n" +
		"mail app, reads no mail, and exits with 1 when there is a problem.\n\n" +
		"The only thing it asks a model server is which models it has, and only a server on this computer.\n" +
		"`sully engine test` goes further and tries the engine.\n",
	run: runDoctor,
}

func runDoctor(ctx context.Context, a *app, args []string) error {
	fs := a.flags()
	asJSON := fs.Bool("json", false, "")
	if err := noWords(a.parse(fs, args)); err != nil {
		return err
	}
	var checks []checkView
	cfg, settings := checkSettings(a)
	checks = append(checks, settings)
	checks = append(checks, checkMailApp(ctx, cfg)...)
	checks = append(checks, checkIndex(ctx, a, cfg)...)
	checks = append(checks, checkArchive(ctx, a, cfg)...)
	checks = append(checks, checkBackground(ctx, a, cfg)...)
	checks = append(checks, checkModels(ctx, cfg)...)
	checks = append(checks, checkBriefSettings(cfg))
	return reportChecks(a, checks, *asJSON)
}

// engineChosen reports whether the person has picked an engine yet. sully starts out pointing at Ollama
// with no model named; until a model is named (or Claude Code is chosen) nothing was picked, and a
// model server that is not there is something to know about, not a problem.
func engineChosen(e config.Engine) bool { return e.IsClaudeCode() || e.Model != "" }

// checkModels reports on the engine that answers questions, on the model for search by meaning, and on
// what an agent may read through `sully mcp`. The only thing it ever sends is the question "which
// models do you have?", and only to a server on this computer: an engine somewhere else is not
// contacted here (`sully engine test` does that). No mail is read.
func checkModels(ctx context.Context, cfg config.Config) []checkView {
	return []checkView{checkEngine(ctx, cfg), checkSearchModel(ctx, cfg), checkAgents(cfg)}
}

func checkEngine(ctx context.Context, cfg config.Config) checkView {
	e := cfg.Engine
	c := checkView{Name: "Engine", OK: true}
	switch {
	case !engineChosen(e):
		c.Warning = true
		c.Detail = "No engine is chosen yet, so `sully ask` can't answer. Finding and filing mail work without one."
		c.Fix = "Pick one: `sully engine list` shows the choices, and `sully engine use ollama <model>` picks a model on this computer."
	case e.IsClaudeCode():
		c.Detail = "Claude Code, the `claude` program on this computer. `sully engine test` tries it."
	case !e.IsLocal():
		if e.APIKeyEnv != "" && e.APIKey() == "" {
			c.OK = false
			c.Detail = fmt.Sprintf("%s at %s needs an API key, and the environment variable %s is not set.", e.Model, e.BaseURL, e.APIKeyEnv)
			c.Fix = fmt.Sprintf("Set %s where you start sully (sully never stores the key), or pick another engine with `sully engine use`.", e.APIKeyEnv)
			break
		}
		c.Detail = fmt.Sprintf("%s at %s. It is not on this computer, so doctor does not contact it; `sully engine test` does.", e.Model, e.BaseURL)
	default:
		names, err := modelsAt(ctx, e.BaseURL, e.LocalOnly, e.APIKeyEnv)
		switch {
		case err != nil && (isDialError(err) || errors.Is(err, context.DeadlineExceeded)):
			c.OK = false
			c.Detail = fmt.Sprintf("Nothing is answering at %s, so `sully ask` can't answer.", e.BaseURL)
			c.Fix = startHint(e.Preset)
		case err != nil:
			c.Warning = true
			c.Detail = fmt.Sprintf("The server at %s answers, but did not list its models: %s", e.BaseURL, oneLineOf(err))
			c.Fix = "Run `sully engine test` to see whether it answers a question."
		case !hasModel(names, e.Model):
			c.Warning = true
			c.Detail = fmt.Sprintf("The server at %s answers, but does not list a model called %s.", e.BaseURL, e.Model)
			c.Fix = "Run `sully engine test` to see whether it answers anyway."
			if e.Preset == config.PresetOllama {
				c.Fix += fmt.Sprintf(" To download the model: ollama pull %s", e.Model)
			}
		default:
			c.Detail = fmt.Sprintf("%s at %s, on this computer. `sully engine test` tries it.", e.Model, e.BaseURL)
		}
	}
	return c
}

func checkSearchModel(ctx context.Context, cfg config.Config) checkView {
	c := checkView{Name: "Search by meaning", OK: true}
	m := cfg.Embed
	off := "Or switch search by meaning off: sully config set embed.enabled false"
	if !m.Enabled {
		c.Detail = "Switched off: sully finds mail by its words, senders and dates."
		return c
	}
	if !config.IsLocalURL(m.BaseURL) {
		c.Detail = fmt.Sprintf("%s at %s. It is not on this computer, so doctor does not contact it; `sully engine test` does.", m.Model, m.BaseURL)
		return c
	}
	names, err := modelsAt(ctx, m.BaseURL, cfg.Engine.LocalOnly, keyEnvFor(cfg))
	switch {
	case err != nil && (isDialError(err) || errors.Is(err, context.DeadlineExceeded)):
		c.Detail = fmt.Sprintf("The model for it is not answering at %s, so sully finds mail by its words only.", m.BaseURL)
		c.Fix = fmt.Sprintf("Start the model server there (for Ollama: open the Ollama app, then `ollama pull %s`). %s", m.Model, off)
	case err != nil:
		c.Warning = true
		c.Detail = fmt.Sprintf("The server at %s answers, but did not list its models: %s", m.BaseURL, oneLineOf(err))
		c.Fix = "Run `sully engine test` to see whether search by meaning works."
		return c
	case !hasModel(names, m.Model):
		c.Detail = fmt.Sprintf("The server at %s answers, but does not have the model %s, so sully finds mail by its words only.", m.BaseURL, m.Model)
		c.Fix = fmt.Sprintf("Get the model (with Ollama: ollama pull %s). %s", m.Model, off)
	default:
		c.Detail = fmt.Sprintf("%s at %s, on this computer. `sully embed` prepares the mail that is still waiting.", m.Model, m.BaseURL)
		return c
	}
	// Not ready. Before an engine is chosen that is a note: nothing was set up yet, and search by
	// words works. After, it is a problem: the person asked for this and is not getting it.
	if engineChosen(cfg.Engine) {
		c.OK = false
	} else {
		c.Warning = true
	}
	return c
}

// checkAgents says what an agent connected through `sully mcp` may read.
func checkAgents(cfg config.Config) checkView {
	c := checkView{Name: "Agents (sully mcp)", OK: true}
	if mcpMayReadBodies(cfg.Engine) {
		c.Detail = "An agent you connect can search your mail and read the text of messages (read_message is on). It can't change anything. `sully help mcp` says how to turn reading off."
	} else {
		c.Detail = "An agent you connect can search your mail, but not read the text of messages (read_message is off). It can't change anything. `sully help mcp` says how to turn reading on."
	}
	return c
}

// checkSettings reads the settings file. When it has a mistake the other checks go on with the
// settings sully starts with, so one slip does not hide everything else.
func checkSettings(a *app) (config.Config, checkView) {
	c := checkView{Name: "Settings file"}
	path, err := a.configFile()
	if err != nil {
		c.Detail, c.Fix = "sully could not work out where its settings file is: "+err.Error(), "Say where it is with --config FILE."
		return config.Default(), c
	}
	cfg, err := config.LoadFile(path)
	if err != nil {
		c.Detail = fmt.Sprintf("%s has a mistake: %v", path, err)
		c.Fix = "Run `sully config edit` and correct it. Until then sully's commands stop here."
		return config.Default(), c
	}
	c.OK = true
	if _, err := os.Stat(path); err != nil {
		c.Detail = fmt.Sprintf("Not written yet, so sully uses the settings it starts with. It will be at %s", path)
	} else {
		c.Detail = path
	}
	return cfg, c
}

// checkBriefSettings reads the brief's settings the way a brief does, so that a section or an option
// that does not exist is found here and not on the morning the brief is due.
func checkBriefSettings(cfg config.Config) checkView {
	c := checkView{Name: "Brief settings"}
	r, err := recipe.FromConfig(cfg.Brief)
	if err != nil {
		c.Detail = "sully can't write a brief with these settings: " + err.Error()
		c.Fix = "Run `sully brief sections` to see every section and its options, then `sully config edit` to correct the settings."
		return c
	}
	c.OK = true
	c.Detail = fmt.Sprintf("%s, %s, delivered as %s. `sully brief preview` tries them on a made-up mailbox.",
		count(len(r.Sections), "section"), cfg.Brief.Length, strings.Join(cfg.Brief.Deliver, ", "))
	return c
}

// checkMailApp says which mail apps sully works through and runs the checks of each.
func checkMailApp(ctx context.Context, cfg config.Config) []checkView {
	clients := clientsInUse(cfg, "")
	which := checkView{Name: "Mail apps in use", OK: true, Detail: clientNames(clients)}
	if cfg.Accounts.Client == config.ClientAuto || cfg.Accounts.Client == "" {
		which.Detail += " (sully picked: accounts.client is auto. Apple Mail counts when its folder is on this computer, Thunderbird once `sully bridge install` has run)"
	} else {
		which.Detail += " (accounts.client says so)"
	}
	return append([]checkView{which}, checkMailApps(ctx, cfg, "")...)
}

// inTwoMailApps lists the addresses that are in use in more than one mail app. sully keeps them apart:
// an account belongs to the mail app it was found in.
func inTwoMailApps(all []store.Account) []string {
	clients := map[string]map[string]bool{}
	var twice []string
	for _, acct := range all {
		if !acct.Enabled || !supported(acct) {
			continue
		}
		email := strings.ToLower(acct.Email)
		if clients[email] == nil {
			clients[email] = map[string]bool{}
		}
		clients[email][acct.Client] = true
		if len(clients[email]) == 2 {
			twice = append(twice, acct.Email)
		}
	}
	return twice
}

// checkHeld says how much mail is held where it is because the mail app can't move it. It is a note:
// nothing is wrong, and nothing is to be done.
func checkHeld(ctx context.Context, a *app, db *store.DB, cfg config.Config) []checkView {
	f, err := a.newFiler(ctx, db, cfg.File)
	if err != nil {
		return nil
	}
	plan, err := f.Plan(ctx, filer.Options{Backfill: true}) // held mail is held whether it is new or backlog
	if err != nil || plan.CantMove == 0 {
		return nil
	}
	return []checkView{{
		Name: "Mail held where it is", OK: true, Warning: true, Detail: heldLine(plan.CantMove),
		Fix: "Nothing: it stays where it is. `sully file --dry-run` shows how much is held in each account, and `sully help file` says more.",
	}}
}

// checkIndex looks at sully's own index without ever creating or changing it: does it open, which
// accounts are in use, since when is new mail filed, and when did sully last read the mail app.
func checkIndex(ctx context.Context, a *app, cfg config.Config) []checkView {
	index := checkView{Name: "sully's index"}
	path, err := a.indexFile()
	if err != nil {
		index.Detail, index.Fix = "sully could not work out where its index is: "+err.Error(), "Say where it is with --db FILE."
		return []checkView{index}
	}
	db, err := store.OpenReadOnly(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		index.Detail, index.Fix = "Not there yet: sully has not looked at your mail. It will be at "+path, "Run `sully sync`."
		return []checkView{index}
	case err != nil:
		index.Detail = fmt.Sprintf("%s could not be opened: %v", path, err)
		index.Fix = "If another sully is busy with it, wait and try again. If this stays, move the file away and run `sully sync` to build a new one."
		return []checkView{index}
	}
	defer db.Close()
	var schema int
	if err := db.Reader().QueryRowContext(ctx, "PRAGMA user_version").Scan(&schema); err != nil {
		index.Detail = fmt.Sprintf("%s opened but could not be read: %v", path, err)
		index.Fix = "Move the file away and run `sully sync` to build a new one."
		return []checkView{index}
	}
	switch {
	case schema > store.SchemaVersion:
		index.Detail = fmt.Sprintf("%s was written by a newer sully (layout %d; this sully knows layout %d).", path, schema, store.SchemaVersion)
		index.Fix = "Update sully, or point this one at another index with --db FILE."
	default:
		index.OK = true
		index.Detail = fmt.Sprintf("%s (layout %d)", path, schema)
	}
	checks := []checkView{index}
	if !index.OK {
		return checks
	}

	accounts := checkView{Name: "Accounts in use"}
	all, err := db.Accounts(ctx)
	var on []string
	for _, acct := range all {
		if acct.Enabled && supported(acct) {
			on = append(on, acct.Email)
		}
	}
	switch {
	case err != nil:
		accounts.Detail, accounts.Fix = "The accounts could not be read from the index: "+err.Error(), "Run `sully sync`."
	case len(on) == 0:
		accounts.Detail = "None. sully works with the Gmail and Outlook accounts of your mail app."
		accounts.Fix = "Run `sully accounts` to see what your mail app has, then `sully accounts use <email>` or `sully accounts use --all`."
	default:
		accounts.OK = true
		accounts.Detail = fmt.Sprintf("%d: %s", len(on), strings.Join(on, ", "))
		if len(cfg.Accounts.Use) == 0 {
			accounts.Detail += " (every Gmail and Outlook account found)"
		}
	}
	checks = append(checks, accounts)
	if twice := inTwoMailApps(all); len(twice) > 0 {
		checks = append(checks, checkView{
			Name: "Same account in two mail apps", OK: true, Warning: true,
			Detail: fmt.Sprintf("%s: sully reads it in both mail apps and counts its mail twice. Each mail app's own copy is filed by that mail app, so nothing is moved twice.", strings.Join(twice, ", ")),
			Fix:    "To count it once, name one mail app: `sully config set accounts.client applemail` (or thunderbird).",
		})
	}

	since := checkView{Name: "Files new mail since"}
	switch when, err := filingSince(ctx, db); {
	case errors.Is(err, errNeverSynced):
		since.Detail, since.Fix = "Not decided yet: sully has not looked at your mail.", "Run `sully sync`."
	case err != nil:
		since.Detail, since.Fix = err.Error(), "Please report this. sully files nothing until it is fixed."
	default:
		since.OK = true
		since.Detail = fmt.Sprintf("%s. Mail that arrived before then is the backlog: only `sully file --backfill` files it.", a.when(when))
	}
	checks = append(checks, since)
	checks = append(checks, checkHeld(ctx, a, db, cfg)...)

	last := checkView{Name: "Last look at your mail"}
	switch value, err := db.Meta(ctx, metaLastSync); {
	case err != nil:
		last.Detail, last.Fix = "Could not be read from the index: "+err.Error(), "Run `sully sync`."
	case value == "":
		last.Detail, last.Fix = "sully has not finished a look at your mail yet.", "Run `sully sync`."
	default:
		last.OK = true
		last.Detail = value
		if when, err := time.Parse(time.RFC3339, value); err == nil {
			last.Detail = a.when(when)
		}
	}
	checks = append(checks, last)
	checks = append(checks, checkInbox(ctx, db, cfg, a.now())...)
	return append(checks, checkDownloaded(ctx, db)...)
}

// when writes a moment in the computer's time zone.
func (a *app) when(t time.Time) string {
	return t.In(a.zone).Format("2006-01-02 15:04 MST")
}

// checkBackground reports on the background service and on the watcher itself.
func checkBackground(ctx context.Context, a *app, cfg config.Config) []checkView {
	state := watcherState{}
	lockErr := error(nil)
	if indexFile, err := a.indexFile(); err == nil {
		state, lockErr = inspectWatchLock(watchLockPath(indexFile))
	}

	service := checkView{Name: "Background service"}
	jobs, err := scheduleStatus(ctx)
	var job schedule.JobStatus
	for _, j := range jobs {
		if j.Job == "watch" {
			job = j
		}
	}
	setUp := job.Installed && job.Loaded
	switch {
	case err != nil:
		service.Detail = "sully could not ask the computer about it: " + err.Error()
		service.Fix = "Run `sully schedule show` to see more."
	case setUp:
		service.OK = true
		service.Detail = "Set up: `sully watch` runs whenever you are signed in."
	case state.Running:
		service.OK = true
		service.Detail = "Not set up, but `sully watch` is running by hand. `sully schedule install` makes it start by itself."
	case job.Installed:
		service.Detail = "Set up, but the computer has not started it."
		service.Fix = "Run `sully schedule install` again."
	default:
		service.Detail = "Not set up, so new mail is not filed by itself."
		service.Fix = "Run `sully schedule install`."
	}

	watcher := checkView{Name: "Watcher", OK: true}
	switch {
	case lockErr != nil:
		watcher.OK = false
		watcher.Detail, watcher.Fix = "sully could not read its lock file: "+lockErr.Error(), "Please report this, with the text above."
	case state.Running:
		watcher.Detail = "Running"
		if !state.Note.Started.IsZero() {
			watcher.Detail += " since " + a.when(state.Note.Started)
		}
	case setUp:
		watcher.OK = false
		watcher.Detail = "The background service is set up, but no watcher is running." + lastRun(a, state)
		watcher.Fix = "Run `sully watch --once` to see what stops it, fix that, then run `sully schedule install` again."
	default:
		watcher.Detail = "Not running." + lastRun(a, state)
	}
	checks := []checkView{service, watcher, checkBriefJob(jobs, err)}
	if cfg.Rhythms.Any() {
		checks = append(checks, checkRhythms(ctx, a, cfg, jobs, err))
	}
	return append(checks, checkEmbedJob(ctx, a, cfg, jobs, err))
}

// checkRhythms reports on the weekly and monthly briefs and the yearly review that are on: when each is
// next due, and any that is due now and not written. It reads the settings and the index, and writes
// nothing. A brief due now is a note, not a problem: the brief job may simply not have started yet.
func checkRhythms(ctx context.Context, a *app, cfg config.Config, jobs []schedule.JobStatus, statusErr error) checkView {
	c := checkView{Name: "Weekly, monthly and yearly briefs", OK: true}
	db, err := a.readIndex()
	if err != nil {
		c.Warning = true
		c.Detail, c.Fix = "sully could not read its index: "+err.Error(), "Run `sully sync` first."
		return c
	}
	rows, err := nextRows(ctx, db, cfg, a.now().In(a.zone))
	if err != nil {
		c.Warning = true
		c.Detail, c.Fix = "sully could not work out when they are due: "+err.Error(), "Run `sully brief --next --json` to see more."
		return c
	}
	var parts, due, problems []string
	for _, r := range rows[1:] {
		if !r.On {
			continue
		}
		name := "the " + r.Rhythm + " brief"
		if r.Rhythm == config.RhythmYearly {
			name = "the yearly review"
		}
		switch next, perr := time.Parse(time.RFC3339, r.Next); {
		case r.Problem != "":
			problems = append(problems, fmt.Sprintf("%s: %s", name, r.Problem))
		case r.DueNow:
			due = append(due, fmt.Sprintf("%s is due now (%s)", name, r.Covers))
		case perr == nil:
			parts = append(parts, fmt.Sprintf("%s runs %s; next on %s.", capitalize(name), r.When, a.when(next)))
		}
	}
	job := false
	for _, j := range jobs {
		if j.Job == "brief" && j.Installed && j.Loaded {
			job = true
		}
	}
	c.Detail = strings.Join(parts, " ")
	switch {
	case len(problems) > 0:
		c.OK = false
		c.Detail = strings.TrimSpace("The settings need a fix: " + strings.Join(problems, "; ") + ". " + c.Detail)
		c.Fix = "Run `sully config edit` and correct the [rhythms] settings."
	case statusErr != nil:
		c.Warning = true
		c.Detail = strings.TrimSpace("sully could not ask the computer whether the brief job is set up. " + c.Detail)
		c.Fix = "Run `sully schedule show` to see more."
	case !job:
		c.Warning = true
		c.Detail = strings.TrimSpace("On in the settings, but the brief job is not set up, so none is written by itself. " + c.Detail)
		c.Fix = "Run `sully schedule install`. It adds their days and times to the brief job."
	case len(due) > 0:
		c.Warning = true
		c.Detail = strings.TrimSpace(capitalize(strings.Join(due, "; ")) + ". " + c.Detail)
		c.Fix = "The brief job writes it at its next start. `sully brief --scheduled` writes it now."
	}
	return c
}

// checkEmbedJob reports on the nightly job that prepares mail for search by meaning, and on how much
// waits for it. It reads sully's index only and never asks the model. Not having the job is a choice,
// so it is a note, and only when mail waits; a last run that failed is a problem.
func checkEmbedJob(ctx context.Context, a *app, cfg config.Config, jobs []schedule.JobStatus, err error) checkView {
	c := checkView{Name: "Nightly search preparation", OK: true}
	if !cfg.Embed.Enabled {
		c.Detail = "Not needed: search by meaning is switched off (embed.enabled)."
		return c
	}
	var job schedule.JobStatus
	for _, j := range jobs {
		if j.Job == "embed" {
			job = j
		}
	}
	waiting, backlog := -1, ""
	if db, dbErr := a.readIndex(); dbErr == nil {
		if n, startOver, countErr := searchBacklog(ctx, db, cfg); countErr == nil {
			waiting = n
			switch {
			case startOver:
				backlog = fmt.Sprintf(" The model or its settings changed, so all %s wait to be prepared again.", count(n, "message"))
			case n == 0:
				backlog = " Nothing is waiting."
			default:
				backlog = fmt.Sprintf(" %s waiting.", countAre(n, "message"))
			}
			if !startOver {
				if bare, bareErr := db.SubjectOnlyCount(ctx, cfg.Embed.Model); bareErr == nil && bare > 0 {
					backlog += fmt.Sprintf(" %s had no text on this computer, so %s prepared from the subject alone; `sully embed --check` shows which accounts.", count(bare, "message"), wasOrWere(bare))
				}
			}
		}
	}
	night := fmt.Sprintf("each night from %s to %s", cfg.Embed.At, cfg.Embed.Until)
	switch {
	case err != nil:
		c.Warning = true
		c.Detail, c.Fix = "sully could not ask the computer about it."+backlog, "Run `sully schedule show` to see more."
	case job.Installed && job.Loaded && job.Exited && job.LastExit != 0:
		c.OK = false
		c.Detail = fmt.Sprintf("Set up, but its last run stopped with a problem (code %d).%s", job.LastExit, backlog)
		c.Fix = "Run `sully embed` to see what stops it."
	case job.Installed && job.Loaded:
		c.Detail = "Set up: mail waiting for search by meaning is prepared " + night + "." + backlog
	case job.Installed:
		c.OK = false
		c.Detail, c.Fix = "Set up, but the computer has not started it."+backlog, "Run `sully schedule install` again."
	case waiting > 0:
		c.Warning = true
		c.Detail = "Not set up, so only `sully watch` (new mail) and `sully embed` prepare mail for search by meaning." + backlog
		c.Fix = "Run `sully schedule install` to have it done " + night + ", or `sully embed` to do it now."
	default:
		c.Detail = "Not set up." + backlog + " `sully schedule install` sets it up."
	}
	return c
}

// checkBriefJob reports on the job that writes the scheduled brief. Not having one is a choice, so it
// is a note; a last run that failed is a problem.
func checkBriefJob(jobs []schedule.JobStatus, err error) checkView {
	c := checkView{Name: "Scheduled brief", OK: true}
	var job schedule.JobStatus
	for _, j := range jobs {
		if j.Job == "brief" {
			job = j
		}
	}
	switch {
	case err != nil:
		c.Warning = true
		c.Detail, c.Fix = "sully could not ask the computer about it.", "Run `sully schedule show` to see more."
	case job.Installed && job.Loaded && job.Exited && job.LastExit != 0:
		c.OK = false
		c.Detail = fmt.Sprintf("Set up, but its last run stopped with a problem (code %d).", job.LastExit)
		c.Fix = "Run `sully brief --scheduled` to see what stops it. `sully schedule show` says when the next one is due."
	case job.Installed && job.Loaded:
		c.Detail = "Set up: a brief is written by itself when one is due. `sully schedule show` says when."
	case job.Installed:
		c.OK = false
		c.Detail, c.Fix = "Set up, but the computer has not started it.", "Run `sully schedule install` again."
	default:
		c.Warning = true
		c.Detail = "Not set up, so no brief is written by itself. `sully brief` writes one whenever you ask."
		c.Fix = "Run `sully schedule install` to have one written on a schedule."
	}
	return c
}

// capitalize puts a capital on the first letter of an English sentence.
func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// lastRun says when the watcher last ran, from what its lock file notes.
func lastRun(a *app, s watcherState) string {
	switch {
	case !s.Known || s.Note.Started.IsZero():
		return " It has not run here yet."
	case s.Note.Stopped.IsZero():
		return " It last started " + a.when(s.Note.Started) + " and did not stop cleanly."
	}
	return " It last ran from " + a.when(s.Note.Started) + " to " + a.when(s.Note.Stopped) + "."
}
