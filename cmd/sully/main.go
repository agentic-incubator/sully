// Command sully reads, briefs and organizes your Gmail and Outlook mail through the copy that Apple Mail
// or Thunderbird keeps on your computer. It files mail into Year/Month folders and never sends anything.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
)

// version is set at release time with -ldflags "-X main.version=...".
var version = "dev"

const usage = `sully: reads, briefs and organizes your mail through Apple Mail or Thunderbird. Never sends.

Usage:
  sully version

Setup for novices: ask your agent to "set up sully".
`

// command is one sully subcommand. Each lives in its own file and registers itself in commands.
type command func(ctx context.Context, args []string) error

var commands = map[string]command{}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	name := os.Args[1]
	switch name {
	case "version", "--version", "-v":
		fmt.Println("sully", version)
		return
	case "help", "--help", "-h":
		fmt.Print(usage)
		return
	}
	run, ok := commands[name]
	if !ok {
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", name, usage)
		os.Exit(2)
	}
	if err := run(ctx, os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "sully:", err)
		os.Exit(1)
	}
}
