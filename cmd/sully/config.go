package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/recipe"
)

var configCommand = command{
	name: "config",
	usage: []usageLine{
		{"config path", "print where the settings file is"},
		{"config show [--json]", "print every setting"},
		{"config get <key> [--json]", "print one setting, for example brief.at"},
		{"config set <key> <value>", "change one setting"},
		{"config edit", "edit the settings file; it is checked before it is saved"},
	},
	notes: "sully never keeps a password or a key in the settings file.\n",
	run:   runConfig,
}

func runConfig(ctx context.Context, a *app, args []string) error {
	if len(args) > 0 && args[0] == "rule" {
		return usagef("filing rules left sully in 0.2.0: sully no longer moves mail. Views show the same mail without moving it; see `sully view list`")
	}
	fs := a.flags()
	asJSON := fs.Bool("json", false, "")
	words, err := a.parse(fs, args)
	if err != nil {
		return err
	}
	if len(words) == 0 {
		return usagef("say which: path, show, get, set or edit")
	}
	need := func(n int, form string, options ...string) error {
		if len(words)-1 != n {
			return usagef("write it as: sully config %s", form)
		}
		return optionsFor(fs, "config "+words[0], options...)
	}
	switch words[0] {
	case "path":
		if err := need(0, "path"); err != nil {
			return err
		}
		path, err := a.configFile()
		if err != nil {
			return err
		}
		a.out("%s\n", path)
		return nil
	case "show":
		if err := need(0, "show", "json"); err != nil {
			return err
		}
		return configShow(a, *asJSON)
	case "get":
		if err := need(1, "get <key>", "json"); err != nil {
			return err
		}
		cfg, err := a.config()
		if err != nil {
			return err
		}
		value, err := cfg.Get(words[1])
		if err != nil {
			return fmt.Errorf("%w. `sully config show` lists every setting", err)
		}
		if *asJSON {
			return a.printJSON(settingView{Key: words[1], Value: value})
		}
		a.out("%s\n", value)
		return nil
	case "set":
		if err := need(2, "set <key> <value>"); err != nil {
			return err
		}
		return configSet(ctx, a, words[1], words[2])
	case "edit":
		if err := need(0, "edit"); err != nil {
			return err
		}
		return configEdit(ctx, a)
	}
	return usagef("%q is not something `sully config` knows: use path, show, get, set or edit", words[0])
}

// settingView is `sully config get <key> --json`.
type settingView struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// configView is `sully config show --json`.
type configView struct {
	Path     string            `json:"path"`
	Exists   bool              `json:"exists"` // false: no settings file yet, these are the defaults
	Settings map[string]string `json:"settings"`
}

func configShow(a *app, asJSON bool) error {
	path, err := a.configFile()
	if err != nil {
		return err
	}
	cfg, err := a.config()
	if err != nil {
		return err
	}
	_, statErr := os.Stat(path)
	exists := statErr == nil
	if asJSON {
		view := configView{Path: path, Exists: exists, Settings: map[string]string{}}
		for _, key := range cfg.Keys() {
			if value, err := cfg.Get(key); err == nil {
				view.Settings[key] = value
			}
		}
		return a.printJSON(view)
	}
	if exists {
		a.out("Settings file: %s\n\n", path)
	} else {
		a.out("Settings file: %s (not written yet: these are the settings sully starts with)\n\n", path)
	}
	t := newTable(a.stdout)
	for _, key := range cfg.Keys() {
		if value, err := cfg.Get(key); err == nil {
			t.row(key, value)
		}
	}
	t.flush()
	return nil
}

func configSet(ctx context.Context, a *app, key, value string) error {
	cfg, err := a.config()
	if err != nil {
		return err
	}
	if err := cfg.Set(key, value); err != nil {
		return fmt.Errorf("%w. Nothing was changed. `sully config show` lists every setting", err)
	}
	if err := a.saveConfig(cfg); err != nil {
		return fmt.Errorf("the settings were not saved: %w", err)
	}
	now, _ := cfg.Get(key)
	a.out("%s = %s\n", key, now)
	// The brief job's times are written into the job when it is set up, so a job that is there still
	// runs at the old ones.
	if key == "brief.every" || key == "brief.at" {
		if jobs, err := scheduleStatus(ctx); err == nil {
			for _, j := range jobs {
				if j.Job == "brief" && j.Installed {
					a.errf("The brief job still starts at the old times. Run `sully schedule install` again to change them.\n")
				}
			}
		}
	}
	// The same for the nightly job's start. Its end (embed.until) is read each night.
	if key == "embed.at" {
		a.errf("Run `sully schedule install` again for the nightly job to start at %s; until then it starts at the old time.\n", now)
	}
	return nil
}

// runEditor opens a file in the person's editor and waits until they close it. Tests replace it.
var runEditor = func(ctx context.Context, a *app, editor []string, file string) error {
	cmd := exec.CommandContext(ctx, editor[0], append(editor[1:], file)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = a.stdin, a.stdout, a.stderr
	return cmd.Run()
}

// configEdit lets the person edit a copy of the settings file. The copy replaces the real file only
// when sully can read it and every value in it is valid, so a slip never leaves sully without settings.
func configEdit(ctx context.Context, a *app) error {
	editor := strings.Fields(firstSet(os.Getenv("VISUAL"), os.Getenv("EDITOR")))
	if len(editor) == 0 {
		return errors.New("no editor is set. Name one, for example `EDITOR=nano sully config edit`, or change one setting with `sully config set <key> <value>`")
	}
	path, err := a.configFile()
	if err != nil {
		return err
	}
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target // keep a linked settings file linked
	}
	before, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if before, err = config.Marshal(config.Default()); err != nil {
			return err
		}
	case err != nil:
		return fmt.Errorf("could not read the settings file: %w", err)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("could not create the settings folder: %w", err)
	}
	draft, err := os.CreateTemp(dir, ".config-edit-*.toml")
	if err != nil {
		return fmt.Errorf("could not make a copy of the settings to edit: %w", err)
	}
	defer func() { _ = os.Remove(draft.Name()) }() // a no-op once the copy has been moved into place
	_, writeErr := draft.Write(before)
	if err := errors.Join(writeErr, draft.Chmod(0o600), draft.Close()); err != nil {
		return fmt.Errorf("could not make a copy of the settings to edit: %w", err)
	}

	if err := runEditor(ctx, a, editor, draft.Name()); err != nil {
		return fmt.Errorf("the editor %q did not finish cleanly (%w), so nothing was saved and your settings are as they were", editor[0], err)
	}
	after, err := os.ReadFile(draft.Name())
	if err != nil {
		return fmt.Errorf("could not read the edited settings (%w), so nothing was saved and your settings are as they were", err)
	}
	if bytes.Equal(before, after) {
		a.out("Nothing changed.\n")
		return nil
	}
	cfg, err := config.Parse(after)
	if err != nil {
		return fmt.Errorf("the edited settings have a mistake, so nothing was saved and your settings are as they were.\n  The mistake: %w\n  Run `sully config edit` to try again", err)
	}
	// The brief's settings are also read the way a brief reads them: a section or an option that does
	// not exist is a mistake the file's own check does not see.
	if _, err := recipe.FromConfig(cfg.Brief); err != nil {
		return fmt.Errorf("the edited settings have a mistake in the brief's part, so nothing was saved and your settings are as they were.\n  The mistake: %w\n  Run `sully config edit` to try again", err)
	}
	if err := os.Rename(draft.Name(), path); err != nil {
		return fmt.Errorf("could not save the settings (%w); your settings are as they were", err)
	}
	a.cfg = &cfg
	a.out("Saved the settings to %s\n", path)
	sayViewProblems(a, cfg)
	return nil
}

// sayViewProblems says, after the settings are saved, which views have a problem. A broken view does not
// stop the file being saved or sully working: it is left out until it is fixed.
func sayViewProblems(a *app, cfg config.Config) {
	problems := viewProblems(cfg, viewSet(cfg))
	if len(problems) == 0 {
		return
	}
	a.out("These views have a problem, so they are left out until you fix them with `sully config edit`:\n")
	for _, p := range problems {
		a.out("  %s\n", p)
	}
}

func firstSet(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
