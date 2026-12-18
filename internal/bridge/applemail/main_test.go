package applemail

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
	"github.com/agentic-incubator/sully/internal/bridge/applemail/applemailtest"
	"github.com/agentic-incubator/sully/tools/fakeosascript/fakemail"
)

// TestMain makes the tests fail closed: whatever a test forgets to override, it can never reach the
// real Mail folder, the real accounts file, the real osascript or the real Mail.
func TestMain(m *testing.M) {
	dead, err := os.MkdirTemp("", "sully-applemail-nowhere-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for key, value := range map[string]string{
		EnvMailDir:    filepath.Join(dead, "no-mail-here"),
		EnvAccountsDB: filepath.Join(dead, "no-accounts-here.sqlite"),
		EnvOsascript:  filepath.Join(dead, "no-osascript-here"),
	} {
		if err := os.Setenv(key, value); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	userHomeDir = func() (string, error) { return filepath.Join(dead, "no-home-here"), nil }
	code := m.Run()
	_ = os.RemoveAll(dead)
	for _, dir := range leftovers {
		_ = os.RemoveAll(dir)
	}
	os.Exit(code)
}

// leftovers are folders made once for the whole run (not by one test), removed at the end.
var leftovers []string

// unchanged remembers the bytes and the modification time of files, and returns a check that fails
// the test if any of them is different afterwards.
func unchanged(t *testing.T, paths ...string) func() {
	t.Helper()
	type snapshot struct {
		data  []byte
		mtime time.Time
	}
	snap := func(path string) snapshot {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return snapshot{data, info.ModTime()}
	}
	before := map[string]snapshot{}
	for _, p := range paths {
		before[p] = snap(p)
	}
	return func() {
		t.Helper()
		for _, p := range paths {
			after := snap(p)
			if !bytes.Equal(before[p].data, after.data) {
				t.Errorf("%s changed on disk", filepath.Base(p))
			}
			if !before[p].mtime.Equal(after.mtime) {
				t.Errorf("%s was touched: modified %s, was %s", filepath.Base(p), after.mtime, before[p].mtime)
			}
		}
	}
}

// stateRunner plays sully's scripts against a made-up Mail in memory, in place of osascript.
type stateRunner struct {
	state *fakemail.State
	// before is called ahead of every run with the script's name; an error is returned as if
	// osascript had failed.
	before func(script string) error
}

func (r *stateRunner) Run(_ context.Context, script, argJSON string) ([]byte, error) {
	if r.before != nil {
		if err := r.before(scripts.NameOf(script)); err != nil {
			return nil, err
		}
	}
	out, err := fakemail.Run(r.state, script, argJSON)
	if err != nil {
		return nil, err
	}
	return []byte(out + "\n"), nil
}

// calls returns how many times a script ran.
func (r *stateRunner) calls(script string) int { return len(r.state.CallsOf(script)) }

// fixture is a made-up Mail folder with a bridge reading it and a made-up Mail behind the scripts.
type fixture struct {
	md     *applemailtest.MailDir
	b      *Bridge
	runner *stateRunner
}

// newFixture builds the folder, lets fill add messages, then opens a bridge on it.
func newFixture(t *testing.T, variant string, fill func(md *applemailtest.MailDir)) *fixture {
	t.Helper()
	md := applemailtest.NewMailDir(t, variant)
	if fill != nil {
		fill(md)
	}
	runner := &stateRunner{state: md.FakeMail()}
	b, err := New(Options{MailDir: md.Dir, AccountsDB: md.AccountsDB, Runner: runner, ScriptTimeout: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	b.osVersion = func(context.Context) (string, error) { return "27.2", nil }
	t.Cleanup(func() { _ = b.Close() })
	return &fixture{md: md, b: b, runner: runner}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	out, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

const gmail = applemailtest.GmailAccount

// osascriptFailure mimics what the real runner returns when osascript exits with an Apple error.
func osascriptFailure(code, text string) error {
	return &RunError{Stderr: fmt.Sprintf("execution error: Error: %s (%s)", text, code), Err: errors.New("exit status 1")}
}
