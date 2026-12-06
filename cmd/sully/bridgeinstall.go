package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"

	"github.com/agentic-incubator/sully/internal/bridge/thunderbird"
	"github.com/agentic-incubator/sully/internal/config"
)

// appleMailNeeds is what `sully bridge install` says about Apple Mail: there is nothing to install.
const appleMailNeeds = "Apple Mail: there is nothing to install. It needs two permissions instead:\n" +
	"  - Full Disk Access for the app you run sully from, so that sully can read Mail's copy of your mail\n" +
	"  - permission to control Mail, which macOS asks for the first time sully files something\n" +
	"`sully bridge status` checks both and says where to switch them on.\n"

// bridgeInstall sets a mail app up for sully. Only Thunderbird needs something installed: a small file
// that lets Thunderbird start sully as the add-on's helper, and the add-on itself, which the person
// adds in Thunderbird by hand. Nothing is sent anywhere and no mail app is opened.
func bridgeInstall(a *app, dryRun bool) error {
	cfg, err := a.config()
	if err != nil {
		return err
	}
	clients := clientsInUse(cfg, a.onlyClient)
	for i, client := range clients {
		if i > 0 {
			a.out("\n")
		}
		if client == config.ClientAppleMail {
			a.out(appleMailNeeds)
			continue
		}
		if err := installThunderbird(a, dryRun); err != nil {
			return err
		}
	}
	if !slices.Contains(clients, config.ClientThunderbird) {
		a.out("\nDo you read your mail in Thunderbird? `sully bridge install --client thunderbird` sets that up.\n")
	}
	return nil
}

// addonFolder is where the add-on file is saved: the Downloads folder when there is one, otherwise
// the home folder. Both are places a person finds in Thunderbird's file picker.
func addonFolder() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("could not find your home folder (%w), so sully has nowhere to save the add-on", err)
	}
	downloads := filepath.Join(home, "Downloads")
	if info, err := os.Stat(downloads); err == nil && info.IsDir() {
		return downloads, nil
	}
	return home, nil
}

func installThunderbird(a *app, dryRun bool) error {
	sully, err := sullyProgram()
	if err != nil {
		return err
	}
	folder, err := addonFolder()
	if err != nil {
		return err
	}
	xpi := filepath.Join(folder, thunderbird.XPIName())
	if dryRun {
		home, err := os.UserHomeDir()
		if err != nil {
			return fmt.Errorf("could not find your home folder: %w", err)
		}
		manifest, err := thunderbird.NativeManifestPath(runtime.GOOS, home)
		if err != nil {
			return err
		}
		a.out("Thunderbird: this would write two things, and change nothing else.\n"+
			"  1. The helper file, which lets Thunderbird start sully: %s\n"+
			"     (on a Mac, a second copy in the folder other Mozilla programs use). It names this program: %s\n"+
			"  2. The add-on (version %s) for you to add to Thunderbird: %s\n"+
			"Nothing was written. Run it without --dry-run to set Thunderbird up.\n",
			manifest, sully, thunderbird.AddonVersion(), xpi)
		return nil
	}
	manifest, err := thunderbird.InstallHost(sully)
	if err != nil {
		return fmt.Errorf("could not set up Thunderbird's helper file: %w", err)
	}
	if err := writeAddon(xpi); err != nil {
		return err
	}
	a.out("Thunderbird: wrote the helper file, which lets Thunderbird start sully:\n  %s\n"+
		"and saved the add-on (version %s) here:\n  %s\n\n%s",
		manifest, thunderbird.AddonVersion(), xpi, thunderbird.InstallSteps(xpi))
	return nil
}

// writeAddon saves the add-on file, replacing one from an earlier run.
func writeAddon(path string) (err error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600) // #nosec G304 -- the Downloads or home folder plus a fixed name
	if err != nil {
		return fmt.Errorf("could not save the add-on to %s: %w", path, err)
	}
	defer func() {
		if cerr := f.Close(); err == nil && cerr != nil {
			err = fmt.Errorf("could not save the add-on to %s: %w", path, cerr)
		}
	}()
	if err := thunderbird.WriteXPI(f); err != nil {
		return fmt.Errorf("could not save the add-on to %s: %w", path, err)
	}
	return nil
}

// bridgeUninstall takes away what `sully bridge install` wrote for Thunderbird: the helper file, and
// the saved add-on file when it is still where sully put it. The add-on inside Thunderbird is the
// person's to remove; sully never changes Thunderbird's own files.
func bridgeUninstall(a *app, dryRun bool) error {
	if a.onlyClient == config.ClientAppleMail {
		a.out("Apple Mail: sully installed nothing for it, so there is nothing to remove.\n" +
			"To take its permissions back, open System Settings > Privacy & Security.\n")
		return nil
	}
	folder, err := addonFolder()
	if err != nil {
		return err
	}
	xpi := filepath.Join(folder, thunderbird.XPIName())
	_, statErr := os.Stat(xpi)
	saved := statErr == nil
	if dryRun {
		a.out("Thunderbird: this would remove the helper file that lets Thunderbird start sully")
		if saved {
			a.out(", and the saved add-on file %s", xpi)
		}
		a.out(".\nNothing was removed. Run it without --dry-run to remove them.\n")
		return nil
	}
	if err := thunderbird.UninstallHost(); err != nil {
		return fmt.Errorf("could not remove Thunderbird's helper file: %w", err)
	}
	a.out("Thunderbird: removed the helper file, so Thunderbird can no longer start sully.\n")
	if saved {
		if err := os.Remove(xpi); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("could not remove the saved add-on file %s: %w", xpi, err)
		}
		a.out("Removed the saved add-on file %s\n", xpi)
	}
	a.out("\nThe add-on is still in Thunderbird until you remove it there: open the menu, choose\n" +
		"\"Add-ons and Themes\", find sully, and choose Remove. Your mail and its month folders stay as they are.\n")
	return nil
}
