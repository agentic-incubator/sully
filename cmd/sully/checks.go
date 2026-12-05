package main

import (
	"github.com/agentic-incubator/sully/internal/bridge"
)

// checkView is one line of `sully doctor` and `sully bridge status`.
type checkView struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"` // what was found
	Fix    string `json:"fix"`    // what to do, when ok is false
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
		out = append(out, checkView(c))
	}
	return out
}

// reportChecks prints the checks and returns errReported when any of them found a problem, so the
// command exits with 1.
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
			mark := "ok"
			if !c.OK {
				mark = "PROBLEM"
			}
			t.row(mark, c.Name, c.Detail)
			if !c.OK && c.Fix != "" {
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
