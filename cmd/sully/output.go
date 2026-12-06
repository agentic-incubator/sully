package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"text/tabwriter"
	"unsafe"
)

func sprintf(format string, args ...any) string { return fmt.Sprintf(format, args...) }

// out writes to standard output: what the person asked for.
func (a *app) out(format string, args ...any) { fmt.Fprintf(a.stdout, format, args...) }

// errf writes to standard error: progress, questions and problems. With --json, standard output
// carries nothing but the JSON, and everything else goes here.
func (a *app) errf(format string, args ...any) { fmt.Fprintf(a.stderr, format, args...) }

// printJSON writes v as the command's whole output. v is always an object with snake_case keys, never
// a bare list, so that a field can be added later without breaking a script.
func (a *app) printJSON(v any) error {
	enc := json.NewEncoder(a.stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

// table writes rows in aligned columns: no colour, no lines.
type table struct{ w *tabwriter.Writer }

func newTable(w io.Writer) *table {
	return &table{w: tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)}
}

func (t *table) row(cells ...string) {
	fmt.Fprintln(t.w, strings.Join(cells, "\t"))
}

func (t *table) flush() { _ = t.w.Flush() }

// count writes a number with its noun: "1 message", "3 messages".
func count(n int, noun string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", noun)
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// countAre is count with its verb: "1 message is", "3 messages are".
func countAre(n int, noun string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s is", noun)
	}
	return fmt.Sprintf("%d %ss are", n, noun)
}

// isTerminal reports whether a person is typing at r. A file, a pipe or nothing at all (/dev/null, as
// a background job has it) is not a terminal. It asks the system for the terminal's settings, which
// only a terminal has. Tests replace it.
var isTerminal = func(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	var settings syscall.Termios
	//nolint:gosec // G103: the system call needs the address of the struct it fills in; nothing else is done with it
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), uintptr(ioctlGetTermios), uintptr(unsafe.Pointer(&settings)))
	return errno == 0
}

// allowed says whether a command may go ahead with a change that touches many messages.
type allowed int

const (
	goAhead    allowed = iota // --yes, or the person answered yes
	declined                  // the person answered no
	unattended                // nobody is there to ask and --yes was not given
)

// mayProceed asks the person before a big change, unless --yes was given. With nobody at the keyboard
// it does not guess: the answer is no.
func (a *app) mayProceed(ctx context.Context, yes bool, question string) (allowed, error) {
	if yes {
		return goAhead, nil
	}
	if !isTerminal(a.stdin) {
		return unattended, nil
	}
	a.errf("%s [y/N] ", question)
	answer := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(a.stdin).ReadString('\n') // no answer at all (end of input) reads as no
		answer <- line
	}()
	select {
	case <-ctx.Done():
		a.errf("\n")
		return declined, ctx.Err()
	case line := <-answer:
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "y", "yes":
			return goAhead, nil
		}
		return declined, nil
	}
}

// needsYes is what sully says when a change was not made because nobody could be asked.
const needsYes = "Nothing was changed: this needs your yes. Run the same command in a terminal to be asked, or add --yes."
