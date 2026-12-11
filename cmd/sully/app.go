package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/applemail"
	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/recipe"
	"github.com/agentic-incubator/sully/internal/store"
)

// app is what one run of sully works with. It opens the settings, sully's index and the mail app only
// when a command asks for them, and closes them when the command is done.
type app struct {
	stdin          io.Reader
	stdout, stderr io.Writer
	configPath     string // --config; "" = the usual place (or $SULLY_CONFIG)
	dbPath         string // --db; "" = the usual place (or $SULLY_DB)
	now            func() time.Time
	zone           *time.Location // the computer's time zone, for month folders and dates typed by the person
	cmd            command

	cfg        *config.Config
	db         *store.DB
	readOnly   bool      // db was opened for reading only
	mail       *mailApps // the mail apps in use (clients.go)
	onlyClient string    // --client: work through this one mail app only
	// viewProblemsSaid is set once problems with the views have been said in this run.
	viewProblemsSaid bool
}

// close lets go of the index and the mail app's files.
func (a *app) close() {
	if a.db != nil {
		_ = a.db.Close()
		a.db = nil
	}
	if a.mail != nil {
		a.mail.Close()
		a.mail = nil
	}
}

// configFile returns where the settings file is.
func (a *app) configFile() (string, error) {
	if a.configPath != "" {
		return a.configPath, nil
	}
	return config.Path()
}

// config returns the settings, read once. A missing file gives the defaults.
func (a *app) config() (config.Config, error) {
	if a.cfg != nil {
		return *a.cfg, nil
	}
	path, err := a.configFile()
	if err != nil {
		return config.Config{}, err
	}
	cfg, err := config.LoadFile(path)
	if err != nil {
		return config.Config{}, fmt.Errorf("%w. Fix it with `sully config edit`, which checks the file before it saves", err)
	}
	a.cfg = &cfg
	return cfg, nil
}

// saveConfig writes the settings and keeps them for the rest of this run.
//
// The brief's settings are read the way a brief reads them (recipe.FromConfig) before anything is
// written: a change that would leave sully unable to write a brief is refused, and nothing is saved.
// Settings that were already wrong before this change (the file was edited by hand) do not stand in
// the way of changing something else; one line says that they still need a fix.
func (a *app) saveConfig(cfg config.Config) error {
	if _, err := recipe.FromConfig(cfg.Brief); err != nil {
		wasFine := true
		if a.cfg != nil {
			_, before := recipe.FromConfig(a.cfg.Brief)
			wasFine = before == nil
		}
		if wasFine {
			return fmt.Errorf("with this change sully could not write a brief: %w", err)
		}
		a.errf("The brief's settings still need a fix: %v\n", err)
	}
	path, err := a.configFile()
	if err != nil {
		return err
	}
	if err := config.SaveFile(path, cfg); err != nil {
		return err
	}
	a.cfg = &cfg
	return nil
}

// indexFile returns where sully's index is.
func (a *app) indexFile() (string, error) {
	if a.dbPath != "" {
		return a.dbPath, nil
	}
	return store.DefaultPath()
}

// index opens sully's index for reading and writing, creating it on first use.
func (a *app) index() (*store.DB, error) {
	if a.db != nil && !a.readOnly {
		return a.db, nil
	}
	if a.db != nil {
		_ = a.db.Close()
		a.db = nil
	}
	path, err := a.indexFile()
	if err != nil {
		return nil, err
	}
	db, err := store.Open(path)
	if err != nil {
		return nil, fmt.Errorf("could not open sully's index at %s: %w. Run `sully doctor` to check it", path, err)
	}
	db.SetClock(a.now)
	a.db, a.readOnly = db, false
	return db, nil
}

// existingIndex opens sully's index for reading and writing, and refuses when there is none yet.
// Commands that only make sense after a sync use it, so that they do not create an empty index.
func (a *app) existingIndex() (*store.DB, error) {
	if a.db == nil {
		path, err := a.indexFile()
		if err != nil {
			return nil, err
		}
		if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
			return nil, errNoIndex
		}
	}
	return a.index()
}

// errNoIndex means sully has not read any mail on this computer yet.
var errNoIndex = errors.New("sully has not looked at your mail yet, so there is nothing to show. Run `sully sync` first")

// readIndex opens sully's index for reading only. Commands that only look use it, so that they can
// never change anything, and so that they do not create an empty index as a side effect.
func (a *app) readIndex() (*store.DB, error) {
	if a.db != nil {
		return a.db, nil
	}
	path, err := a.indexFile()
	if err != nil {
		return nil, err
	}
	db, err := store.OpenReadOnly(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, errNoIndex
	}
	if err != nil {
		return nil, fmt.Errorf("could not open sully's index at %s: %w. Run `sully doctor` to check it", path, err)
	}
	db.SetClock(a.now)
	a.db, a.readOnly = db, true
	return db, nil
}

// explain turns an error into what the person reads. The things that go wrong most often with a mail
// app get their own plain explanation, each saying what to do next.
func explain(err error) string {
	switch {
	// These two also count as "can't do it" (bridge.ErrUnsupported), so they are asked about first.
	case errors.Is(err, bridge.ErrRefused):
		return "your mail app's rules don't allow this move, so the mail stays where it is.\n" +
			"  What happened: " + err.Error() + "\n" +
			"  What to do: nothing has to be done. sully will not try this move again, and\n" +
			"  `sully file --dry-run` shows the mail that is held back and why."
	case errors.Is(err, bridge.ErrCopiedNotMoved):
		return "your mail app put this message in the new folder but also left it where it was; sully will not try again.\n" +
			"  What happened: " + err.Error() + "\n" +
			"  What to do: nothing has to be done. On Gmail in Apple Mail this is expected: Mail's scripting can add\n" +
			"  the folder's label but can't take the Inbox label off. To clear it from the Inbox, archive it in your\n" +
			"  mail app. Your mail is easy to find either way: search All Mailboxes, or use `sully find`.\n" +
			"  `sully file --dry-run` shows the mail that is held back and why."
	case errors.Is(err, applemail.ErrNeedsAccessibility), errors.Is(err, applemail.ErrNeedsAutomation):
		// For creating folders on Outlook through Mail's New Mailbox menu. sully doctor does not check
		// these two, so the steps are in the error itself.
		return "sully needs a permission it does not have yet, to create a month folder on an Outlook account.\n" +
			"  What happened: " + err.Error() + "\n" +
			"  What to do: switch it on as the line above says, quit and reopen the app you run sully from, then run\n" +
			"  sully again. Mail you file into folders that are already there does not need it."
	case errors.Is(err, bridge.ErrPermission):
		return "sully needs a permission it does not have yet.\n" +
			"  What happened: " + err.Error() + "\n" +
			"  What to do: run `sully doctor`. It says which permission is missing and how to give it."
	case errors.Is(err, bridge.ErrClientNotRunning):
		return "your mail app is not open, and sully needs it open to create folders and move mail.\n" +
			"  What happened: " + err.Error() + "\n" +
			"  What to do: open your mail app and run the same command again. `sully doctor` checks that it answers."
	case errors.Is(err, bridge.ErrUnsupported):
		return "your mail app can't do what sully asked for, so nothing was changed there.\n" +
			"  What happened: " + err.Error() + "\n" +
			"  What to do: run `sully doctor` to see what sully can work with on this computer. When this was a\n" +
			"  move, the mail stays where it is, and `sully file --dry-run` shows what is held back and why."
	}
	return err.Error()
}

// clientName is how a mail app is called in what the person reads.
func clientName(client string) string {
	switch client {
	case bridge.ClientAppleMail:
		return "Apple Mail"
	case bridge.ClientThunderbird:
		return "Thunderbird"
	}
	return client
}
