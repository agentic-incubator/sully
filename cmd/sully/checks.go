package main

import (
	"github.com/agentic-incubator/sully/internal/bridge"
)

// checkView is one line of `sully doctor`, `sully bridge status` and `sully engine test`.
type checkView struct {
	Name string `json:"name"`
	OK   bool   `json:"ok"`
	// Warning marks a line that is not a problem but is worth reading: something not set up yet, or a
	// check that was not run. ok stays true, and the command does not fail because of it.
	Warning bool   `json:"warning"`
	Detail  string `json:"detail"` // what was found
	Fix     string `json:"fix"`    // what to do, when ok is false or warning is true
}

// checksView is `sully doctor --json` and `sully bridge status --json`.
type checksView struct {
	OK       bool        `json:"ok"`
	Problems int         `json:"problems"`
	Checks   []checkView `json:"checks"`
}

func viewOf(checks []bridge.Check) []checkView {
	out := make([]checkView, 0, len(checks))
	for _, c := range checks {
		out = append(out, checkView{Name: c.Name, OK: c.OK, Detail: c.Detail, Fix: c.Fix})
	}
	return out
}

// mark is the word in front of a check's line.
func (c checkView) mark() string {
	switch {
	case !c.OK:
		return "PROBLEM"
	case c.Warning:
		return "note"
	}
	return "ok"
}

// reportChecks prints the checks and returns errReported when any of them found a problem, so the
// command exits with 1. A warning is not a problem.
func reportChecks(a *app, checks []checkView, asJSON bool) error {
	problems := 0
	for _, c := range checks {
		if !c.OK {
			problems++
		}
	}
	if asJSON {
		if checks == nil {
			checks = []checkView{}
		}
		if err := a.printJSON(checksView{OK: problems == 0, Problems: problems, Checks: checks}); err != nil {
			return err
		}
	} else {
		t := newTable(a.stdout)
		for _, c := range checks {
			t.row(c.mark(), c.Name, c.Detail)
			if (!c.OK || c.Warning) && c.Fix != "" {
				t.row("", "", "What to do: "+c.Fix)
			}
		}
		t.flush()
		if problems == 0 {
			a.out("\nEverything looks good.\n")
		} else {
			a.out("\n%s to fix. Each one says what to do above.\n", count(problems, "thing"))
		}
	}
	if problems > 0 {
		return errReported
	}
	return nil
}
