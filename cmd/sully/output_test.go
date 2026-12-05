package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
)

func TestPrintJSONIsOneObjectAndNothingElse(t *testing.T) {
	var stdout, stderr bytes.Buffer
	a := &app{stdout: &stdout, stderr: &stderr}
	if err := a.printJSON(struct {
		Folder string `json:"folder_name"`
		Moved  int    `json:"moved"`
	}{"2026/12 <new>", 3}); err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"folder_name\": \"2026/12 <new>\",\n  \"moved\": 3\n}\n"
	if stdout.String() != want || stderr.Len() != 0 {
		t.Errorf("printJSON wrote %q to standard output and %q to standard error, want %q and nothing", stdout.String(), stderr.String(), want)
	}
}

func TestTableAndCount(t *testing.T) {
	var out bytes.Buffer
	rows := newTable(&out)
	rows.row("ACCOUNT", "USED BY SULLY")
	rows.row("dana@example.com", "yes")
	rows.row("d@example.org", "no")
	rows.flush()
	want := "ACCOUNT           USED BY SULLY\n" +
		"dana@example.com  yes\n" +
		"d@example.org     no\n"
	if out.String() != want {
		t.Errorf("the table is\n%s\nwant\n%s", out.String(), want)
	}
	if strings.ContainsAny(out.String(), "\t\x1b") {
		t.Errorf("the table holds a tab or a colour code: %q", out.String())
	}

	for n, want := range map[int]string{0: "0 messages", 1: "1 message", 2: "2 messages"} {
		if got := count(n, "message"); got != want {
			t.Errorf("count(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestIsTerminal(t *testing.T) {
	if isTerminal(strings.NewReader("yes\n")) {
		t.Error("text in memory counts as a terminal")
	}
	// A background job's standard input is /dev/null. Nobody is typing there.
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	if isTerminal(null) {
		t.Errorf("%s counts as a terminal", os.DevNull)
	}
	file, err := os.CreateTemp(t.TempDir(), "typed")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if isTerminal(file) {
		t.Error("a file counts as a terminal")
	}
}

// answer makes sully believe a person is, or is not, at the keyboard.
func answer(t *testing.T, atKeyboard bool) {
	t.Helper()
	old := isTerminal
	isTerminal = func(io.Reader) bool { return atKeyboard }
	t.Cleanup(func() { isTerminal = old })
}

func TestMayProceedAsksOnlyAPersonAndTakesOnlyAYes(t *testing.T) {
	ask := func(ctx context.Context, yes bool, typed string) (allowed, string, error) {
		var stderr bytes.Buffer
		a := &app{stdin: strings.NewReader(typed), stdout: &bytes.Buffer{}, stderr: &stderr}
		got, err := a.mayProceed(ctx, yes, "Move 3 messages?")
		return got, stderr.String(), err
	}
	ctx := context.Background()

	// --yes: no question.
	if got, said, err := ask(ctx, true, ""); got != goAhead || said != "" || err != nil {
		t.Errorf("with --yes: %v, %q, %v", got, said, err)
	}
	// Nobody at the keyboard and no --yes: no question, and the answer is not a guess.
	if got, said, err := ask(ctx, false, "yes\n"); got != unattended || said != "" || err != nil {
		t.Errorf("with nobody to ask: %v, %q, %v", got, said, err)
	}
	if !strings.Contains(needsYes, "Nothing was changed") || !strings.Contains(needsYes, "--yes") {
		t.Errorf("what sully says then does not name the way out: %q", needsYes)
	}

	answer(t, true)
	for typed, want := range map[string]allowed{
		"y\n": goAhead, "Y\n": goAhead, "yes\n": goAhead, " YES \n": goAhead,
		"n\n": declined, "no\n": declined, "\n": declined, "": declined, "yep\n": declined, "maybe\n": declined,
	} {
		got, said, err := ask(ctx, false, typed)
		if got != want || err != nil || said != "Move 3 messages? [y/N] " {
			t.Errorf("typed %q: %v, %v, asked %q; want %v", typed, got, err, said, want)
		}
	}

	// Ctrl-C while the question is open is a no, and says so through the context's error.
	stopped, stop := context.WithCancel(ctx)
	stop()
	never, typing := io.Pipe() // a person who never answers
	defer typing.Close()
	var stderr bytes.Buffer
	a := &app{stdin: never, stdout: &bytes.Buffer{}, stderr: &stderr}
	if got, err := a.mayProceed(stopped, false, "Move 3 messages?"); got != declined || !errors.Is(err, context.Canceled) {
		t.Errorf("stopped while asked: %v, %v", got, err)
	}
}
