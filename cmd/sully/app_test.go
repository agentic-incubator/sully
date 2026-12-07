package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/applemail"
	"github.com/agentic-incubator/sully/internal/config"
)

func TestFriendlyErrors(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want []string
	}{
		{fmt.Errorf("move: %w", bridge.ErrPermission), []string{"needs a permission", "What to do: run `sully doctor`"}},
		{fmt.Errorf("folder: %w", applemail.ErrNeedsAccessibility), []string{"to create a month folder on an Outlook account", "switch it on as the line above says"}},
		{fmt.Errorf("move: %w", bridge.ErrClientNotRunning), []string{"your mail app is not open", "open your mail app and run the same command again", "`sully doctor`"}},
		{fmt.Errorf("%w: no Apple Mail here", bridge.ErrUnsupported), []string{"your mail app can't do what sully asked for", "run `sully doctor`", "`sully file --dry-run` shows what is held back"}},
		{fmt.Errorf("move: %w", errors.Join(bridge.ErrRefused, bridge.ErrUnsupported)), []string{"your mail app's rules don't allow this move", "sully will not try this move again"}},
		{fmt.Errorf("move: %w", errors.Join(bridge.ErrCopiedNotMoved, bridge.ErrUnsupported)), []string{"put this message in the new folder but also left it where it was; sully will not try again"}},
	} {
		got := explain(tc.err)
		for _, want := range tc.want {
			if !strings.Contains(got, want) {
				t.Errorf("explain(%v) = %q, want it to say %q", tc.err, got, want)
			}
		}
		if !strings.Contains(got, tc.err.Error()) {
			t.Errorf("explain(%v) hides what happened: %q", tc.err, got)
		}
	}
	if got := explain(errors.New("plain")); got != "plain" {
		t.Errorf("explain(plain) = %q", got)
	}
}

// newApp is what run gives a command in this world: nothing opened yet.
func (w *world) newApp() *app {
	w.t.Helper()
	a := &app{
		stdin: strings.NewReader(""), stdout: io.Discard, stderr: io.Discard,
		configPath: w.config, dbPath: w.db, now: clock, zone: time.UTC,
	}
	w.t.Cleanup(a.close)
	return a
}

func TestSettingsAreReadOnceAndSavedInPlace(t *testing.T) {
	w := newWorld(t)
	a := w.newApp()
	cfg, err := a.config()
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := cfg.Get("file.delay"); got != "0" {
		t.Errorf("file.delay = %q, want the 0 this world's settings file holds", got)
	}
	// Read once: a change on disk during the run is not picked up half way through a command.
	w.settings("[file]\ndelay = \"9h\"\n")
	if again, _ := a.config(); fmt.Sprint(again) != fmt.Sprint(cfg) {
		t.Errorf("the settings changed during one run")
	}

	if err := cfg.Set("file.delay", "4h"); err != nil {
		t.Fatal(err)
	}
	if err := a.saveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	saved, err := w.newApp().config() // the next run of sully
	if err != nil {
		t.Fatal(err)
	}
	if delay, _ := saved.Get("file.delay"); delay != "4h" {
		t.Errorf("after saving, file.delay = %q", delay)
	}
	if kept, _ := a.config(); fmt.Sprint(kept) != fmt.Sprint(cfg) {
		t.Errorf("the run that saved the settings does not use them")
	}

	// No settings file is fine: sully uses its defaults and writes nothing.
	if err := os.Remove(w.config); err != nil {
		t.Fatal(err)
	}
	defaults, err := w.newApp().config()
	if err != nil || fmt.Sprint(defaults) != fmt.Sprint(config.Default()) {
		t.Errorf("with no settings file: %v, %v", defaults, err)
	}
	if _, err := os.Stat(w.config); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("reading the settings created the file: %v", err)
	}

	// A mistake in the file says how to fix it.
	w.settings("[file]\ndelay = \"soon\"\n")
	if _, err := w.newApp().config(); err == nil || !strings.Contains(err.Error(), "sully config edit") {
		t.Errorf("with a mistake in the settings file: %v", err)
	}
}

func TestWhereTheSettingsAndTheIndexAre(t *testing.T) {
	w := newWorld(t)
	a := w.newApp()
	if got, err := a.configFile(); err != nil || got != w.config {
		t.Errorf("with --config, the settings file is %q, %v", got, err)
	}
	if got, err := a.indexFile(); err != nil || got != w.db {
		t.Errorf("with --db, the index is %q, %v", got, err)
	}
	// Without the options, the environment decides. In these tests it points into the tests' own folder.
	a.configPath, a.dbPath = "", ""
	if got, err := a.configFile(); err != nil || got != os.Getenv("SULLY_CONFIG") {
		t.Errorf("without --config, the settings file is %q, %v", got, err)
	}
	if got, err := a.indexFile(); err != nil || got != os.Getenv("SULLY_DB") {
		t.Errorf("without --db, the index is %q, %v", got, err)
	}
}

func TestTheIndexIsCreatedOnlyByCommandsThatWrite(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	missing := func(when string) {
		t.Helper()
		if _, err := os.Stat(w.db); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s there is an index: %v", when, err)
		}
	}

	// Before the first sync, commands that only look, and commands that need a sync first, find nothing
	// and leave nothing behind.
	if _, err := w.newApp().readIndex(); !errors.Is(err, errNoIndex) {
		t.Errorf("reading an index that is not there: %v", err)
	}
	missing("after trying to read,")
	if _, err := w.newApp().existingIndex(); !errors.Is(err, errNoIndex) {
		t.Errorf("opening an index that is not there: %v", err)
	}
	missing("after a command that needs a sync first,")
	if !strings.Contains(errNoIndex.Error(), "Run `sully sync` first") {
		t.Errorf("the error does not say what to do: %v", errNoIndex)
	}

	// A command that writes creates it, and keeps the one handle for the rest of the run.
	a := w.newApp()
	db, err := a.index()
	if err != nil {
		t.Fatal(err)
	}
	if again, err := a.index(); err != nil || again != db {
		t.Errorf("a second ask opened the index again: %v", err)
	}
	if existing, err := a.existingIndex(); err != nil || existing != db {
		t.Errorf("the index that now exists: %v", err)
	}
	if err := db.SetMeta(ctx, "made_up_key", "one"); err != nil {
		t.Fatal(err)
	}
	a.close()

	// A command that only looks cannot change it.
	b := w.newApp()
	reading, err := b.readIndex()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := reading.Meta(ctx, "made_up_key"); err != nil || got != "one" {
		t.Errorf("reading the index: %q, %v", got, err)
	}
	if err := reading.SetMeta(ctx, "made_up_key", "two"); err == nil {
		t.Error("the handle for reading only accepted a change")
	}
	// Asking to write afterwards opens it again, for writing.
	writing, err := b.index()
	if err != nil {
		t.Fatal(err)
	}
	if err := writing.SetMeta(ctx, "made_up_key", "three"); err != nil {
		t.Errorf("after asking to write: %v", err)
	}
}

func TestTheMailAppIsChosenByTheSettings(t *testing.T) {
	w := newWorld(t)
	a := w.newApp()
	mail, err := a.bridge()
	if err != nil {
		t.Fatal(err)
	}
	if mail.Client() != bridge.ClientAppleMail || clientName(mail.Client()) != "Apple Mail" {
		t.Errorf("with accounts.client = auto, sully works through %q", mail.Client())
	}
	if again, err := a.bridge(); err != nil || again != mail {
		t.Errorf("a second ask opened the mail app again: %v", err)
	}
	if n := len(w.mailApp().Calls); n != 0 {
		t.Errorf("opening the door to the mail app ran %d scripts", n)
	}

	// Thunderbird chosen in the settings: that one and no other. Opening the door asks it nothing, so
	// it works while Thunderbird is closed.
	w.settings("[accounts]\nclient = \"thunderbird\"\n")
	chosen, err := w.newApp().bridge()
	if err != nil || fmt.Sprint(chosen.clients()) != "[thunderbird]" || chosen.names() != "Thunderbird" {
		t.Errorf("with Thunderbird chosen: %v, %v", chosen, err)
	}
	// --client wins over the settings, for one run.
	one := w.newApp()
	if err := one.useClient(config.ClientAppleMail); err != nil {
		t.Fatal(err)
	}
	if only, err := one.bridge(); err != nil || fmt.Sprint(only.clients()) != "[applemail]" {
		t.Errorf("with --client applemail: %v, %v", only, err)
	}
	var usage usageError
	if err := w.newApp().useClient("pigeon"); !errors.As(err, &usage) {
		t.Errorf("--client pigeon: %v, want a usage error", err)
	}
	// A mail app that can't run here says so, and points at the setting that lets sully pick.
	old := openMailBridge
	openMailBridge = func(string) (bridge.Bridge, error) {
		return nil, fmt.Errorf("%w: made-up reason", bridge.ErrUnsupported)
	}
	t.Cleanup(func() { openMailBridge = old })
	_, err = w.newApp().bridge()
	if !errors.Is(err, bridge.ErrUnsupported) || !strings.Contains(err.Error(), "sully config set accounts.client auto") {
		t.Errorf("with a mail app that can't run here: %v", err)
	}
	if got := explain(err); !strings.Contains(got, "sully doctor") {
		t.Errorf("what the person reads does not point at doctor: %q", got)
	}
	openMailBridge = old

	for client, want := range map[string]string{bridge.ClientThunderbird: "Thunderbird", "pigeon": "pigeon"} {
		if got := clientName(client); got != want {
			t.Errorf("clientName(%q) = %q, want %q", client, got, want)
		}
	}
}
