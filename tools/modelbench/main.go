// Command modelbench runs sully's briefs, yearly review and receipt reading with several models on
// the same frozen mail, and scores each against a reference run. See PLAN.md.
//
//	modelbench -plan plan.json run [-only A,B]   run the plan (each run's folder is replaced), then score
//	modelbench -plan plan.json score             score what is in the results folder
//
// Everything it writes stays in the plan's results folder: briefs written from real mail are never
// meant for this repository.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

func main() {
	planPath := flag.String("plan", "", "the plan file")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, *planPath, flag.Args()); err != nil {
		fmt.Fprintln(os.Stderr, "modelbench:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, planPath string, args []string) error {
	if planPath == "" || len(args) == 0 {
		return errors.New("usage: modelbench -plan plan.json run [-only A,B] | score")
	}
	p, err := loadPlan(planPath)
	if err != nil {
		return err
	}
	switch args[0] {
	case "run":
		fs := flag.NewFlagSet("run", flag.ContinueOnError)
		only := fs.String("only", "", "the runs to do, by name, comma-separated")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if err := runAll(ctx, p, *only); err != nil {
			return err
		}
		return scoreAll(ctx, p)
	case "score":
		return scoreAll(ctx, p)
	}
	return fmt.Errorf("unknown command %q", args[0])
}

// stepRecord is one step of one run, as steps.json keeps it.
type stepRecord struct {
	Step    string  `json:"step"`
	Started int64   `json:"started"` // Unix seconds
	Secs    float64 `json:"secs"`
	PeakMB  int     `json:"peak_mb"`
	Exit    int     `json:"exit"`
	Problem string  `json:"problem,omitempty"`
}

type bench struct {
	plan    Plan
	proxy   *proxy
	mem     *memWatch
	timeout time.Duration
}

func runAll(ctx context.Context, p Plan, only string) error {
	todo := p.Runs
	if only != "" {
		todo = nil
		for name := range strings.SplitSeq(only, ",") {
			r, ok := p.run(strings.TrimSpace(name))
			if !ok {
				return fmt.Errorf("-only: no run named %q", name)
			}
			todo = append(todo, r)
		}
	}
	if err := os.MkdirAll(p.Out, 0o700); err != nil {
		return err
	}
	sum, err := fileSHA256(p.Master)
	if err != nil {
		return fmt.Errorf("the frozen index: %w", err)
	}
	if err := checkMaster(p.Out, sum); err != nil {
		return err
	}
	timeout, _ := p.timeout()
	b := &bench{plan: p, timeout: timeout, mem: &memWatch{match: p.MemMatch},
		proxy: &proxy{upstream: p.Upstream, client: &http.Client{Timeout: timeout}, log: io.Discard}}
	ln, err := net.Listen("tcp", p.Listen)
	if err != nil {
		return fmt.Errorf("the proxy: %w", err)
	}
	srv := &http.Server{Handler: b.proxy, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()
	mctx, mstop := context.WithCancel(ctx)
	defer mstop()
	go b.mem.watch(mctx, 2*time.Second)
	for _, r := range todo {
		if err := b.runOne(ctx, r); err != nil {
			return fmt.Errorf("run %s: %w", r.Name, err)
		}
	}
	return nil
}

// checkMaster notes the frozen index's checksum in the results folder, and refuses a different index
// for results that came from another one: their scores could not be compared.
func checkMaster(out, sum string) error {
	path := filepath.Join(out, "master.sha256")
	old, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return os.WriteFile(path, []byte(sum+"\n"), 0o600)
	case err != nil:
		return err
	case strings.TrimSpace(string(old)) != sum:
		return fmt.Errorf("%s holds results from another frozen index; use a new results folder", out)
	}
	return nil
}

func (b *bench) runOne(ctx context.Context, r Run) error {
	p := b.plan
	dir := filepath.Join(p.Out, r.Name)
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := cloneFile(p.Master, filepath.Join(dir, "index.db")); err != nil {
		return fmt.Errorf("copying the frozen index: %w", err)
	}
	logf, err := os.Create(filepath.Join(dir, "calls.jsonl"))
	if err != nil {
		return err
	}
	b.proxy.logTo(logf)
	defer func() {
		b.proxy.logTo(io.Discard)
		_ = logf.Close()
	}()
	if err := cloneFile(p.BaseConfig, filepath.Join(dir, "config.toml")); err != nil {
		return fmt.Errorf("copying the settings: %w", err)
	}
	reports := filepath.Join(dir, "briefs")
	if p.Reports != "" {
		reports = filepath.Join(p.Reports, r.Name)
	}
	if err := os.MkdirAll(reports, 0o700); err != nil {
		return err
	}
	set := map[string]string{
		"engine.base_url":  "http://" + p.Listen + "/v1",
		"engine.model":     r.Model,
		"brief.output_dir": reports,
	}
	for k, v := range r.Set {
		set[k] = v
	}
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if out, err := b.sully(ctx, dir, "config", "set", k, set[k]).CombinedOutput(); err != nil {
			return fmt.Errorf("sully config set %s: %v: %s", k, err, out)
		}
	}
	b.unload(ctx, r.Model)
	defer b.unload(context.WithoutCancel(ctx), r.Model)

	var steps []stepRecord
	for _, w := range p.Windows {
		args := append(slices.Clone(w.Args), "--dry-run", "--no-sync", "--json")
		steps = append(steps, b.step(ctx, r, dir, w.Name, args))
	}
	for _, s := range p.Steps {
		steps = append(steps, b.step(ctx, r, dir, s.Name, s.Args))
	}
	if p.ReviewYear > 0 {
		y := strconv.Itoa(p.ReviewYear)
		steps = append(steps, b.step(ctx, r, dir, "review", []string{"review", "--year", y, "--out", reports, "--json"}))
		if p.Receipts > 0 {
			steps = append(steps, b.step(ctx, r, dir, "receipts", []string{"extract", "--year", y, "--again", "--limit", strconv.Itoa(p.Receipts), "--json"}))
		}
	}
	data, err := json.MarshalIndent(steps, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "steps.json"), data, 0o600)
}

func (b *bench) sully(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, b.plan.Sully, args...)
	cmd.Env = append(os.Environ(), "SULLY_CONFIG="+filepath.Join(dir, "config.toml"), "SULLY_DB="+filepath.Join(dir, "index.db"))
	return cmd
}

// step runs one sully command, keeping its answer in <step>.json and its messages in <step>.err.
func (b *bench) step(ctx context.Context, r Run, dir, name string, args []string) stepRecord {
	rec := stepRecord{Step: name}
	fmt.Fprintf(os.Stderr, "%s %s: %s\n", time.Now().Format("15:04:05"), r.Name, name)
	sctx, cancel := context.WithTimeout(ctx, b.timeout)
	defer cancel()
	b.proxy.set(callTag{Run: r.Name, Step: name}, r.Override)
	b.mem.reset()
	cmd := b.sully(sctx, dir, args...)
	out, oerr := os.Create(filepath.Join(dir, name+".json"))
	if oerr != nil {
		rec.Exit, rec.Problem = -1, oerr.Error()
		return rec
	}
	defer func() { _ = out.Close() }()
	errf, eerr := os.Create(filepath.Join(dir, name+".err"))
	if eerr != nil {
		rec.Exit, rec.Problem = -1, eerr.Error()
		return rec
	}
	defer func() { _ = errf.Close() }()
	cmd.Stdout, cmd.Stderr = out, errf
	// Started is a second early, so that receipt rows written in the same second count.
	rec.Started = time.Now().Unix() - 1
	start := time.Now()
	err := cmd.Run()
	rec.Secs, rec.PeakMB = time.Since(start).Seconds(), b.mem.peakMB()
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		rec.Exit = exit.ExitCode()
	case err != nil:
		rec.Exit, rec.Problem = -1, err.Error()
	}
	switch {
	case ctx.Err() != nil:
		rec.Problem = "the bench was stopped"
	case sctx.Err() != nil:
		rec.Problem = "stopped after " + b.timeout.String()
	}
	b.proxy.set(callTag{Run: r.Name, Step: "between"}, r.Override)
	return rec
}

// unload asks the model server to let go of a model, so the next run starts with its memory free.
func (b *bench) unload(ctx context.Context, model string) {
	if len(b.plan.Unload) == 0 {
		return
	}
	args := make([]string, len(b.plan.Unload))
	for i, a := range b.plan.Unload {
		args[i] = strings.ReplaceAll(a, "{model}", model)
	}
	_ = exec.CommandContext(ctx, args[0], args[1:]...).Run()
	time.Sleep(2 * time.Second)
}

// cloneFile copies a file; on a Mac, as a clone that shares its blocks until either copy changes.
func cloneFile(from, to string) error {
	if runtime.GOOS == "darwin" {
		if exec.Command("cp", "-c", from, to).Run() == nil {
			return os.Chmod(to, 0o600)
		}
	}
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
