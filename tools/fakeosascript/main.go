// Command fakeosascript stands in for macOS's osascript in sully's tests and CI.
//
// sully's Apple Mail bridge runs:  osascript -l JavaScript - '<json>'  with a script on standard
// input (-l AppleScript for the new_mailbox script and the archive pass's two). This program accepts exactly that call, works out which of sully's embedded scripts it was
// given, and plays it against a small made-up Mail kept in a JSON file (see package fakemail). It
// never runs JavaScript, never talks to Mail, and refuses any script that is not sully's own.
//
// It is a test tool only and is never shipped.
//
//	FAKE_MAIL_STATE          path to the state JSON file (required); ensure_mailbox and move update it,
//	                         and every run is recorded in its "calls" list
//	FAKE_MAIL_ERROR          an Apple error number such as -1743: fail like osascript does when Mail
//	                         or macOS refuses, without touching the state
//	FAKE_MAIL_ERROR_SCRIPTS  comma-separated script names FAKE_MAIL_ERROR applies to (default: all)
//	FAKE_MAIL_DELAY          a duration such as 2s to wait before answering (to test timeouts)
package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
	"github.com/agentic-incubator/sully/tools/fakeosascript/fakemail"
)

// What osascript says for the Apple errors sully handles.
//
// UNVERIFIED: the exact wording and layout of osascript's error line for JavaScript on macOS 27.
var errorText = map[string]string{
	"-600":   "Application isn't running.",
	"-1712":  "AppleEvent timed out.",
	"-1728":  "Can't get object.",
	"-1743":  "Not authorized to send Apple events to Mail.",
	"-1744":  "User consent would be required to send Apple events to Mail.",
	"-10000": "AppleEvent handler failed.",
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) != 4 || args[0] != "-l" || (args[1] != scripts.JavaScript && args[1] != scripts.AppleScript) || args[2] != "-" {
		fmt.Fprintln(os.Stderr, "fakeosascript: expected: -l JavaScript - <json> (or -l AppleScript), with the script on standard input")
		return 2
	}
	source, err := io.ReadAll(os.Stdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, "fakeosascript:", err)
		return 2
	}
	name := scripts.NameOf(string(source))
	if lang := scripts.LanguageOf(string(source)); lang != args[1] {
		fmt.Fprintf(os.Stderr, "fakeosascript: the %q script is %s but was run as %s\n", name, lang, args[1])
		return 2
	}

	if d := os.Getenv("FAKE_MAIL_DELAY"); d != "" {
		if wait, err := time.ParseDuration(d); err == nil {
			time.Sleep(wait)
		}
	}
	if code := os.Getenv("FAKE_MAIL_ERROR"); code != "" && applies(name, os.Getenv("FAKE_MAIL_ERROR_SCRIPTS")) {
		text := errorText[code]
		if text == "" {
			text = "An error occurred."
		}
		fmt.Fprintf(os.Stderr, "execution error: Error: %s (%s)\n", text, code)
		return 1
	}

	statePath := os.Getenv("FAKE_MAIL_STATE")
	if statePath == "" {
		fmt.Fprintln(os.Stderr, "fakeosascript: set FAKE_MAIL_STATE to the state file")
		return 2
	}
	state, err := fakemail.Load(statePath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "fakeosascript:", err)
		return 2
	}
	out, err := fakemail.Run(state, string(source), args[3])
	if err != nil {
		fmt.Fprintln(os.Stderr, "fakeosascript:", err)
		return 2
	}
	if err := state.Save(statePath); err != nil {
		fmt.Fprintln(os.Stderr, "fakeosascript:", err)
		return 2
	}
	fmt.Println(out)
	return 0
}

func applies(name, only string) bool {
	if strings.TrimSpace(only) == "" {
		return true
	}
	for _, s := range strings.Split(only, ",") {
		if strings.TrimSpace(s) == name {
			return true
		}
	}
	return false
}
