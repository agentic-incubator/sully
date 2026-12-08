package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"
)

// Plan is one bench: the sully to test, the frozen mail, the windows, and the runs to compare. The real
// plan names real paths and dates, so it lives outside the repository; example-plan.json shows the shape.
type Plan struct {
	Sully      string   `json:"sully"`       // the sully binary under test
	Master     string   `json:"master"`      // the frozen index: copied for each run, never opened by sully
	BaseConfig string   `json:"base_config"` // the settings every run starts from
	Out        string   `json:"out"`         // where results go; one folder per run
	Upstream   string   `json:"upstream"`    // the model server, like http://127.0.0.1:11434
	Listen     string   `json:"listen"`      // where the bench's proxy listens, like 127.0.0.1:11555
	Unload     []string `json:"unload"`      // a command that unloads a model; "{model}" is replaced
	MemMatch   []string `json:"mem_match"`   // processes whose memory is the model server's, by command line
	Timeout    string   `json:"timeout"`     // the longest one step may take, like "90m"
	Windows    []Window `json:"windows"`
	// Steps are other sully commands each run does as given, such as ["subs", "--page", "--json"].
	Steps []Window `json:"steps"`
	// Reports is a folder for the readable reports (briefs, review, pages), one folder per run inside
	// it. "" keeps them in each run's results folder.
	Reports    string `json:"reports"`
	ReviewYear int    `json:"review_year"` // 0 skips the yearly review
	Receipts   int    `json:"receipts"`    // how many receipt mails to read again; 0 skips it
	// Reference is the run, or the group of repeated runs, the others are scored against. For a group,
	// the reference lists what most of its runs listed.
	Reference string `json:"reference"`
	Runs      []Run  `json:"runs"`
}

// Window is one brief, by the arguments that pick its mail: ["brief", "--since", "2026-12-01"].
// The bench adds --dry-run --no-sync --json.
type Window struct {
	Name string   `json:"name"`
	Args []string `json:"args"`
}

// Run is one model with its settings.
type Run struct {
	Name string `json:"name"`
	// Group names the model and settings a run repeats, such as "A" for A1, A2 and A3. "" = Name.
	Group string `json:"group"`
	Model string `json:"model"`
	Note  string `json:"note"`
	// Set are sully settings for this run, set with `sully config set`.
	Set map[string]string `json:"set"`
	// Override replaces fields in every request the proxy forwards: temperature, top_p, top_k,
	// reasoning_effort, max_tokens, chat_template_kwargs. A null removes the field.
	Override map[string]any `json:"override"`
}

func loadPlan(path string) (Plan, error) {
	var p Plan
	b, err := os.ReadFile(path)
	if err != nil {
		return p, err
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return p, fmt.Errorf("%s: %w", path, err)
	}
	return p, p.check()
}

func (p Plan) check() error {
	var errs []error
	need := func(ok bool, what string) {
		if !ok {
			errs = append(errs, errors.New(what))
		}
	}
	need(p.Sully != "", "sully: the binary to test")
	need(p.Master != "", "master: the frozen index")
	need(p.BaseConfig != "", "base_config: the settings to start from")
	need(p.Out != "", "out: where results go")
	need(p.Upstream != "", "upstream: the model server")
	need(p.Listen != "", "listen: where the proxy listens")
	need(len(p.Runs) > 0, "runs: at least one")
	if _, err := p.timeout(); err != nil {
		errs = append(errs, fmt.Errorf("timeout: %w", err))
	}
	names, groups := map[string]bool{}, map[string]bool{}
	for _, r := range p.Runs {
		need(r.Name != "" && !names[r.Name], "runs: each needs a name of its own")
		need(r.Model != "", "runs: each needs a model")
		names[r.Name], groups[r.group()] = true, true
	}
	need(p.Reference == "" || names[p.Reference] || groups[p.Reference], "reference: must name a run or a group")
	steps := map[string]bool{"review": true, "receipts": true}
	for _, w := range append(slices.Clone(p.Windows), p.Steps...) {
		need(w.Name != "" && len(w.Args) > 0, "windows and steps: each needs a name and arguments")
		need(!steps[w.Name], "windows and steps: each needs a name of its own (review and receipts are taken)")
		steps[w.Name] = true
	}
	return errors.Join(errs...)
}

func (r Run) group() string {
	if r.Group != "" {
		return r.Group
	}
	return r.Name
}

func (p Plan) timeout() (time.Duration, error) {
	if p.Timeout == "" {
		return 2 * time.Hour, nil
	}
	return time.ParseDuration(p.Timeout)
}

func (p Plan) run(name string) (Run, bool) {
	for _, r := range p.Runs {
		if r.Name == name {
			return r, true
		}
	}
	return Run{}, false
}
