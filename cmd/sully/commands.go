package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"slices"
	"strings"
)

// command is one sully command. Each lives in a file of its own.
type command struct {
	name  string
	usage []usageLine // its lines in the usage text
	notes string      // more help, shown by `sully help <command>`
	run   func(ctx context.Context, a *app, args []string) error
}

// usageLine is one line of the usage text: how to write the command, and what it does.
type usageLine struct{ form, what string }

// registry lists every command, in the order the usage text shows them.
func registry() []command {
	return []command{
		accountsCommand,
		bridgeCommand,
		syncCommand,
		watchCommand,
		fileCommand,
		unfileCommand,
		archiveCommand,
		findCmd,
		viewCommand,
		askCommand,
		subsCommand,
		openCommand,
		briefCommand,
		reviewCommand,
		extractCommand,
		embedCommand,
		engineCommand,
		scheduleCommand,
		configCommand,
		skillsCommand,
		mcpCommand,
		forgetCommand,
		doctorCommand,
		{
			name:  "version",
			usage: []usageLine{{"version", "print sully's version"}},
			run:   runVersion,
		},
	}
}

// commandNamed looks a command up by its name.
func commandNamed(name string) (command, bool) {
	for _, c := range registry() {
		if c.name == name {
			return c, true
		}
	}
	return command{}, false
}

// usageError means the command line was not understood. sully prints it with the command's help and
// exits with code 2.
type usageError struct{ msg string }

func (e usageError) Error() string { return e.msg }

func usagef(format string, args ...any) error {
	return usageError{msg: sprintf(format, args...)}
}

// errReported means the command failed and has already said why. Nothing more is printed.
var errReported = errors.New("already reported")

// flags returns an empty set of options for the running command.
func (a *app) flags() *flag.FlagSet {
	fs := flag.NewFlagSet(a.cmd.name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

// parse reads the options from args and returns the plain words among them. Unlike the flag package
// on its own, it accepts options before, between and after the words.
func (a *app) parse(fs *flag.FlagSet, args []string) ([]string, error) {
	var words []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, usageError{msg: plainFlagError(err)}
		}
		args = fs.Args()
		if len(args) == 0 {
			return words, nil
		}
		words = append(words, args[0])
		args = args[1:]
	}
}

// noWords is for commands that take options only: noWords(a.parse(fs, args)).
func noWords(words []string, err error) error {
	if err != nil {
		return err
	}
	if len(words) > 0 {
		return usagef("%q is one word too many here", words[0])
	}
	return nil
}

// optionsFor turns away an option that belongs to another form of the same command: --json on `sully
// bridge install`, say, where only `sully bridge status` answers in JSON. An option that is taken and
// then ignored misleads: an agent that asked for JSON would get plain text back. form is the command
// with its second word, and allowed names the options that form takes.
func optionsFor(fs *flag.FlagSet, form string, allowed ...string) error {
	extra := ""
	fs.Visit(func(f *flag.Flag) {
		if extra == "" && !slices.Contains(allowed, f.Name) {
			extra = f.Name
		}
	})
	if extra != "" {
		return usagef("there is no option --%s for `sully %s`", extra, form)
	}
	return nil
}

// plainFlagError rewords the flag package's errors.
func plainFlagError(err error) string {
	text := err.Error()
	if rest, ok := strings.CutPrefix(text, "flag provided but not defined: "); ok {
		return "there is no option " + rest + " here"
	}
	if rest, ok := strings.CutPrefix(text, "flag needs an argument: "); ok {
		return "the option " + rest + " needs a value after it"
	}
	return text
}
