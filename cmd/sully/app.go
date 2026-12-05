package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"runtime"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/applemail"
	"github.com/agentic-incubator/sully/internal/config"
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

	cfg      *config.Config
	db       *store.DB
	readOnly bool // db was opened for reading only
	mail     bridge.Bridge
}

// close lets go of the index and the mail app's files.
func (a *app) close() {
	if a.db != nil {
		_ = a.db.Close()
		a.db = nil
	}
	if c, ok := a.mail.(io.Closer); ok {
		_ = c.Close()
	}
	a.mail = nil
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
func (a *app) saveConfig(cfg config.Config) error {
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

// openMailBridge picks the bridge to the mail app named in the settings. It is a variable so that the
// Thunderbird bridge can be added in one place when it arrives.
var openMailBridge = func(client string) (bridge.Bridge, error) {
	if client == config.ClientThunderbird {
		return nil, fmt.Errorf("%w: sully's Thunderbird support arrives in version 0.3. Until then sully works through Apple Mail on a Mac (`sully config set accounts.client auto`)", bridge.ErrUnsupported)
	}
	// "auto" means Apple Mail on a Mac. applemail.New honours SULLY_MAIL_DIR, SULLY_ACCOUNTS_DB and
	// SULLY_OSASCRIPT, which is how the tests run it on Linux against a made-up Mail folder.
	b, err := applemail.New(applemail.Options{})
	if err != nil {
		if errors.Is(err, bridge.ErrUnsupported) && runtime.GOOS != "darwin" {
			return nil, fmt.Errorf("%w: on Linux sully works through Thunderbird, and that arrives in version 0.3. Today sully works through Apple Mail on a Mac", bridge.ErrUnsupported)
		}
		return nil, err
	}
	return b, nil
}

// bridge returns the door to the mail app, opened once.
func (a *app) bridge() (bridge.Bridge, error) {
	if a.mail != nil {
		return a.mail, nil
	}
	cfg, err := a.config()
	if err != nil {
		return nil, err
	}
	b, err := openMailBridge(cfg.Accounts.Client)
	if err != nil {
		return nil, err
	}
	a.mail = b
	return b, nil
}

// explain turns an error into what the person reads. The three things that go wrong most often with a
// mail app get their own plain explanation, each pointing at `sully doctor`.
func explain(err error) string {
	switch {
	case errors.Is(err, bridge.ErrPermission):
		return "sully needs a permission it does not have yet.\n" +
			"  What happened: " + err.Error() + "\n" +
			"  What to do: run `sully doctor`. It says which permission is missing and how to give it."
	case errors.Is(err, bridge.ErrClientNotRunning):
		return "your mail app is not open, and sully needs it open to create folders and move mail.\n" +
			"  What happened: " + err.Error() + "\n" +
			"  What to do: open your mail app and run the same command again. `sully doctor` checks that it answers."
	case errors.Is(err, bridge.ErrUnsupported):
		return "sully can't do this on this computer yet.\n" +
			"  What happened: " + err.Error() + "\n" +
			"  What to do: run `sully doctor` to see what sully can work with here."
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
