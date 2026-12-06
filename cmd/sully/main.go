// Command sully reads, briefs and organizes your Gmail and Outlook mail through the copy that Apple Mail
// or Thunderbird keeps on your computer. It files mail into Year/Month folders and never sends anything.
//
// The layout of this package: main.go starts a command, commands.go lists them, app.go opens what a
// command needs (settings, sully's index, the mail app), and every command lives in a file of its own.
// To add a command, write its file and add one line to registry.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge/thunderbird"
)

// version is set at release time with -ldflags "-X main.version=...".
var version = "dev"

// Exit codes.
const (
	exitOK      = 0
	exitFailure = 1 // the command could not do what was asked
	exitUsage   = 2 // the command line was not understood
)

// clock tells the time. Tests replace it so that nothing depends on the day they run.
var clock = time.Now

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	// Thunderbird starts this same program as its add-on's helper. That is checked before anything else
	// reads the command line, because in that mode standard output belongs to Thunderbird: nothing but
	// the helper's own messages may be written there.
	if thunderbird.IsHostInvocation(os.Args[1:]) {
		code := hostMain(ctx, os.Stdin, os.Stdout, os.Stderr)
		stop()
		os.Exit(code)
	}
	code := run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// run is the whole program: it reads the command line, runs one command and returns the exit code.
// Tests call it directly.
func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	a := &app{stdin: stdin, stdout: stdout, stderr: stderr, now: clock, zone: time.Local}
	defer a.close()

	global := flag.NewFlagSet("sully", flag.ContinueOnError)
	global.SetOutput(io.Discard)
	global.StringVar(&a.configPath, "config", "", "")
	global.StringVar(&a.dbPath, "db", "", "")
	var showVersion bool
	global.BoolVar(&showVersion, "version", false, "")
	global.BoolVar(&showVersion, "v", false, "")
	if err := global.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			a.out("%s", usageText())
			return exitOK
		}
		a.errf("sully: %s\n\n%s", plainFlagError(err), usageText())
		return exitUsage
	}
	rest := global.Args()
	if showVersion {
		rest = []string{"version"}
	}
	if len(rest) == 0 {
		a.errf("%s", usageText())
		return exitUsage
	}
	name, rest := rest[0], rest[1:]
	if name == "help" {
		if len(rest) == 0 {
			a.out("%s", usageText())
			return exitOK
		}
		name, rest = rest[0], []string{"--help"}
	}
	cmd, ok := commandNamed(name)
	if !ok {
		a.errf("sully: there is no command %q.\n\n%s", name, usageText())
		return exitUsage
	}
	a.cmd = cmd
	if wantsHelp(rest) {
		a.out("%s", commandHelp(cmd))
		return exitOK
	}
	return a.finish(ctx, cmd.run(ctx, a, rest))
}

// wantsHelp reports whether the words after a command ask for its help.
func wantsHelp(args []string) bool {
	for _, arg := range args {
		switch arg {
		case "--":
			return false
		case "-h", "-help", "--help":
			return true
		}
	}
	return false
}

// finish turns what a command returned into words on stderr and an exit code.
func (a *app) finish(ctx context.Context, err error) int {
	var usage usageError
	switch {
	case err == nil:
		return exitOK
	case errors.Is(err, errReported):
		return exitFailure
	case errors.As(err, &usage):
		a.errf("sully %s: %s\n\n%s", a.cmd.name, usage.msg, commandHelp(a.cmd))
		return exitUsage
	case ctx.Err() != nil && errors.Is(err, ctx.Err()):
		a.errf("sully: stopped.\n")
		return exitFailure
	}
	a.errf("sully: %s\n", explain(err))
	return exitFailure
}

// runVersion prints the version.
func runVersion(_ context.Context, a *app, args []string) error {
	if err := noWords(a.parse(a.flags(), args)); err != nil {
		return err
	}
	a.out("sully %s\n", version)
	return nil
}

// usageColumn is how wide the column of commands is in the usage text.
const usageColumn = 31

// usageText is the help for the whole program, built from the commands.
func usageText() string {
	text := "sully: reads, briefs and organizes your mail through Apple Mail or Thunderbird. Never sends.\n\nUsage:\n"
	for _, c := range registry() {
		for _, l := range c.usage {
			if len(l.form) > usageColumn { // too long for the column: what it does goes on the next line
				text += fmt.Sprintf("  sully %s\n  %-*s  %s\n", l.form, usageColumn+len("sully "), "", l.what)
				continue
			}
			text += fmt.Sprintf("  sully %-*s  %s\n", usageColumn, l.form, l.what)
		}
	}
	text += "\nBefore the command you may add --config FILE (the settings file) and --db FILE (sully's index).\n" +
		"For more about one command: sully help <command>.\n" +
		"Setup for novices: ask your agent to \"set up sully\".\n"
	return text
}

// commandHelp is the help for one command: its lines of the usage text, then its notes.
func commandHelp(c command) string {
	text := "Usage:\n"
	for _, l := range c.usage {
		text += fmt.Sprintf("  sully %s\n      %s\n", l.form, l.what)
	}
	if c.notes != "" {
		text += "\n" + c.notes
	}
	return text
}
