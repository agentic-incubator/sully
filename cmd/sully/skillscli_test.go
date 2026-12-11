package main

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/skills"
)

// The skills tell an agent which sully commands to run. What they say is checked against the program
// itself, not against a list kept by hand: every `sully ...` line in every skill file is run here, on a
// made-up computer, and none may be turned away as a command, a word or an option sully does not have.
// A skill can therefore not promise something this version of sully does not do.

// skillLine is one command line found in a skill: the words after "sully".
type skillLine struct {
	file string
	text string // the line as the skill has it
	args []string
}

var inlineSpan = regexp.MustCompile("`([^`\n]+)`")

// skillLines finds every sully command in a skill file: in a `code span`, or on a line of a fenced
// block. Several commands on one line (joined by &&, ; or |) each count.
func skillLines(file, body string) []skillLine {
	var code []string
	fenced := false
	for _, line := range strings.Split(body, "\n") {
		switch {
		case strings.HasPrefix(strings.TrimSpace(line), "```"):
			fenced = !fenced
		case fenced:
			code = append(code, strings.TrimSpace(line))
		default:
			for _, m := range inlineSpan.FindAllStringSubmatch(line, -1) {
				code = append(code, m[1])
			}
		}
	}
	var out []skillLine
	for _, snippet := range code {
		var cmd []string
		flush := func() {
			if len(cmd) > 1 && cmd[0] == "sully" {
				out = append(out, skillLine{file: file, text: snippet, args: cmd[1:]})
			}
			cmd = nil
		}
		for _, word := range shellWords(snippet) {
			if word.plain && (word.text == "&&" || word.text == ";" || word.text == "|" || word.text == "||") {
				flush()
				continue
			}
			cmd = append(cmd, word.text)
		}
		flush()
	}
	return out
}

type shellWord struct {
	text  string
	plain bool // not quoted
}

// shellWords splits a command line the way a shell does, as far as the skills need: spaces separate
// words, and single or double quotes keep a word together.
func shellWords(line string) []shellWord {
	var words []shellWord
	var cur strings.Builder
	in, quote, quoted := false, rune(0), false
	end := func() {
		if in {
			words = append(words, shellWord{text: cur.String(), plain: !quoted})
		}
		cur.Reset()
		in, quoted = false, false
	}
	for _, r := range line {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			cur.WriteRune(r)
		case r == '"' || r == '\'':
			quote, in, quoted = r, true, true
		case r == ' ' || r == '\t':
			end()
		default:
			cur.WriteRune(r)
			in = true
		}
	}
	end()
	return words
}

// skillRun is what happened when a skill's line was run.
type skillRun struct {
	problem  string // "" when sully took the line as a command it has
	needsYes bool   // nothing was changed, because nobody could be asked
}

// runSkillLine runs one line on a made-up computer of its own: three old messages in Mail, already
// read into sully's index, one filing rule, no model server, no background jobs, and a home folder that
// is thrown away. Whether the command then does well is not the question here. The question is whether
// sully knows the command, its second word, its options and their values, which is exit code 2 when it
// does not; and, for `sully config`, whether the setting exists and takes the value.
func runSkillLine(t *testing.T, args []string) skillRun {
	t.Helper()
	w := newWorld(t)
	t.Setenv("HOME", t.TempDir())
	w.showsMail = true // find and open print senders and subjects; that is their job
	w.threeMessages()
	w.ok("sync")
	w.ok("config", "rule", "add", "--from", "list@northwind.example", "--delay", "7d") // rule 1, for the lines that take one away
	// A file named without a folder lands in a folder that is thrown away. The next made-up computer is
	// built from the package's folder again, so this one is left as soon as the line has run.
	here, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second) // `sully watch` runs until it is stopped
	defer cancel()
	res := w.sullyWith(ctx, "", args...)
	if err := os.Chdir(here); err != nil {
		t.Fatal(err)
	}
	out := skillRun{needsYes: strings.Contains(res.stdout+res.stderr, needsYes) || strings.Contains(res.stdout, `"needs_yes": true`)}
	said, _, _ := strings.Cut(strings.TrimSpace(res.stderr), "\n")
	switch {
	case res.code == exitUsage:
		out.problem = said
	case res.code != exitOK && args[0] == "config" && !out.needsYes:
		// Reading or changing a setting needs nothing but the settings file, so here any failure is the
		// skill's: a setting that does not exist, or a value sully refuses.
		out.problem = said
	}
	return out
}

func TestSkillsUseRealCommands(t *testing.T) {
	var files []string
	err := fs.WalkDir(skills.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && (strings.HasSuffix(path, ".md") || strings.HasSuffix(path, ".yaml")) {
			files = append(files, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(files)
	seen := map[string]skillRun{}
	total, bySkill := 0, map[string]int{}
	for _, file := range files {
		raw, err := fs.ReadFile(skills.FS(), file)
		if err != nil {
			t.Fatal(err)
		}
		skill, _, _ := strings.Cut(file, "/")
		lines := skillLines(file, string(raw))
		confirmed := map[string]bool{} // commands this skill shows with --yes
		for _, line := range lines {
			for _, arg := range line.args {
				if arg == "--yes" {
					confirmed[line.args[0]] = true
				}
			}
		}
		for _, line := range lines {
			total++
			bySkill[skill]++
			key := strings.Join(line.args, "\x00")
			got, ok := seen[key]
			if !ok {
				got = runSkillLine(t, line.args)
				seen[key] = got
			}
			if got.problem != "" {
				t.Errorf("%s: `%s` is not something sully does: %s", file, line.text, got.problem)
			}
			switch {
			case !got.needsYes:
			case line.args[0] == "engine":
				// Choosing an engine that is not on this computer sends mail text to a company. The skill
				// says so, waits for a yes, and only then runs the line, which must carry that yes.
				t.Errorf("%s: `%s` changes nothing without --yes: say where mail text will go, wait for a yes, then run it with --yes", file, line.text)
			case !confirmed[line.args[0]]:
				t.Errorf("%s: `%s` changes nothing when an agent runs it (nobody can be asked), and the skill never shows `sully %s ... --yes`", file, line.text, line.args[0])
			}
		}
	}
	for _, skill := range []string{"sully-brief", "sully-config", "sully-doctor", "sully-file", "sully-find", "sully-setup", "sully-subs", "sully-views"} {
		if bySkill[skill] < 3 {
			t.Errorf("only %d sully commands were found in %s, so this test proves little about it", bySkill[skill], skill)
		}
	}
	if total < 80 {
		t.Errorf("only %d sully commands were found in the skills", total)
	}
}

// The check above can fail: each of these lines is one a skill once had, or might get by mistake.
func TestSkillLinesThatSullyTurnsAway(t *testing.T) {
	for line, want := range map[string]string{
		"sully tidy":                         "no command",
		"sully file --force":                 "no option",
		"sully unfile":                       "--since",
		"sully config get --json":            "",
		"sully config":                       "",
		"sully schedule uninstall":           "",
		"sully brief yesterday":              "",
		"sully review":                       "--year",
		"sully review --year":                "needs a value",
		"sully extract --year lastyear":      "",
		"sully find \"lease\" --newest":      "no option",
		"sully skills install":               "",
		"sully forget":                       "",
		"sully bridge install --client lynx": "",
		"sully engine use":                   "",
		"sully accounts list":                "",
		// A setting that does not exist, a value sully refuses, a rule that is not there.
		"sully config set brief.lenght short":           "",
		"sully config get no.such.setting":              "",
		"sully config set brief.length huge":            "",
		"sully config set brief.deliver markdown,email": "",
		"sully config set brief.skip heads-up":          "",
		"sully config rule remove 7":                    "",
	} {
		lines := skillLines("made-up", "Run `"+line+"`.")
		if len(lines) != 1 {
			t.Fatalf("%q was read as %d commands", line, len(lines))
		}
		got := runSkillLine(t, lines[0].args)
		if got.problem == "" || !strings.Contains(got.problem, want) {
			t.Errorf("`%s` should be turned away (saying %q), got %q", line, want, got.problem)
		}
	}
	// Reading the lines: quotes keep words together, and two commands on one line are two.
	lines := skillLines("made-up", "```sh\nsully sync && sully config set \"review.merchants.Northwind Market\" Groceries\n```\nThen `sully config set brief.skip \"\"` and `bash detect.sh`.")
	var got []string
	for _, l := range lines {
		got = append(got, fmt.Sprintf("%q", l.args))
	}
	if want := `["sync"] ["config" "set" "review.merchants.Northwind Market" "Groceries"] ["config" "set" "brief.skip" ""]`; strings.Join(got, " ") != want {
		t.Errorf("the lines were read as %s, want %s", strings.Join(got, " "), want)
	}
	// A line that needs a yes says so.
	if got := runSkillLine(t, []string{"engine", "use", "openai"}); !got.needsYes || got.problem != "" {
		t.Errorf("`sully engine use openai` with nobody to ask: %+v", got)
	}
	if got := runSkillLine(t, []string{"engine", "use", "openai", "--yes"}); got.needsYes || got.problem != "" {
		t.Errorf("`sully engine use openai --yes`: %+v", got)
	}
}
