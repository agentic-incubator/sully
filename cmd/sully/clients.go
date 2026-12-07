package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/applemail"
	"github.com/agentic-incubator/sully/internal/bridge/thunderbird"
	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/filer"
	"github.com/agentic-incubator/sully/internal/store"
)

// This file is the one place in the command line that knows sully may work through more than one mail
// app. It decides which mail apps are in use, opens the door to each, and sends every request to the
// mail app the account belongs to. No command has a switch of its own on the mail app.

// hostMain is sully started by Thunderbird as the add-on's helper (see thunderbird.IsHostInvocation).
// Thunderbird reads standard output, so nothing but the helper's own frames may ever be written there:
// what a person should know goes to log, which is standard error.
func hostMain(ctx context.Context, in io.Reader, out, log io.Writer) int {
	err := thunderbird.RunHost(ctx, in, out, thunderbird.HostOptions{Log: log})
	if err != nil && ctx.Err() == nil {
		fmt.Fprintf(log, "sully (helper for Thunderbird): %v\n", err)
		return exitFailure
	}
	return exitOK
}

// openMailBridge opens the door to one mail app. Nothing is asked of the mail app yet. It is a variable
// so that a test can stand in for a mail app.
var openMailBridge = func(client string) (bridge.Bridge, error) {
	switch client {
	case config.ClientAppleMail:
		// applemail.New honours SULLY_MAIL_DIR, SULLY_ACCOUNTS_DB and SULLY_OSASCRIPT, which is how the
		// tests run it on Linux against a made-up Mail folder. Anywhere else off a Mac it refuses.
		b, err := applemail.New(applemail.Options{})
		if err != nil {
			return nil, err
		}
		return b, nil
	case config.ClientThunderbird:
		b, err := thunderbird.New(thunderbird.Options{})
		if err != nil {
			return nil, err
		}
		return b, nil
	}
	return nil, fmt.Errorf("sully knows no mail app called %q: it works through applemail or thunderbird", client)
}

// thunderbirdSetUp reports whether Thunderbird was set up for sully on this computer: the add-on's
// helper is running (its socket is there), or the file that lets Thunderbird start the helper was
// installed by `sully bridge install`. It looks at sully's own two files and never at Thunderbird's.
func thunderbirdSetUp() bool {
	if socket, err := thunderbird.DefaultSocket(); err == nil {
		if _, err := os.Stat(socket); err == nil {
			return true
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	manifest, err := thunderbird.NativeManifestPath(runtime.GOOS, home)
	if err != nil {
		return false
	}
	_, err = os.Stat(manifest)
	return err == nil
}

// appleMailFolderThere reports whether Apple Mail keeps mail on this computer: its data folder exists.
func appleMailFolderThere() bool {
	dir := os.Getenv(applemail.EnvMailDir)
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return false
		}
		dir = filepath.Join(home, "Library", "Mail")
	}
	info, err := os.Stat(dir)
	return err == nil && info.IsDir()
}

// clientsInUse decides which mail apps sully works through, in the order they are asked.
//
// The one named with --client wins, then the one named in the settings (accounts.client). With "auto"
// sully works through every mail app that is set up here: Apple Mail when it can run on this computer
// and its folder is there, Thunderbird when `sully bridge install` set it up. When neither shows, it is
// Apple Mail where that can run (a Mac) and Thunderbird everywhere else, so that the checks of
// `sully doctor` say what is missing.
func clientsInUse(cfg config.Config, only string) []string {
	if only != "" {
		return []string{only}
	}
	if cfg.Accounts.Client == config.ClientAppleMail || cfg.Accounts.Client == config.ClientThunderbird {
		return []string{cfg.Accounts.Client}
	}
	appleCanRun := false
	if b, err := openMailBridge(config.ClientAppleMail); err == nil {
		appleCanRun = true
		closeBridge(b)
	}
	thunderbirdHere := thunderbirdSetUp()
	switch {
	case appleCanRun && appleMailFolderThere() && thunderbirdHere:
		return []string{config.ClientAppleMail, config.ClientThunderbird}
	case thunderbirdHere || !appleCanRun:
		return []string{config.ClientThunderbird}
	}
	return []string{config.ClientAppleMail}
}

func closeBridge(b bridge.Bridge) {
	if c, ok := b.(io.Closer); ok {
		_ = c.Close()
	}
}

// useClient is --client: work through this one mail app in this run, whatever the settings say.
func (a *app) useClient(name string) error {
	switch name {
	case "":
	case config.ClientAppleMail, config.ClientThunderbird:
		a.onlyClient = name
	default:
		return usagef("--client takes applemail or thunderbird, not %q", name)
	}
	return nil
}

// mailApps is the mail apps in use, behind one door. It reads a message's text from, and asks for a
// folder or a move in, the mail app the account belongs to.
type mailApps struct {
	a    *app
	open []bridge.Bridge // in the order they are asked

	mu    sync.Mutex
	owner map[string]string // account ref -> the client that has it, from sully's index
}

// bridge returns the door to the mail apps in use, opened once.
func (a *app) bridge() (*mailApps, error) {
	if a.mail != nil {
		return a.mail, nil
	}
	cfg, err := a.config()
	if err != nil {
		return nil, err
	}
	m := &mailApps{a: a}
	for _, client := range clientsInUse(cfg, a.onlyClient) {
		b, err := openMailBridge(client)
		if err != nil {
			m.Close()
			return nil, cantUse(client, cfg, err)
		}
		m.open = append(m.open, b)
	}
	a.mail = m
	return m, nil
}

// cantUse says why a mail app can't be worked through on this computer, and what to do about it.
func cantUse(client string, cfg config.Config, err error) error {
	if !errors.Is(err, bridge.ErrUnsupported) {
		return fmt.Errorf("sully could not get ready to work through %s: %w", clientName(client), err)
	}
	hint := "`sully doctor` says what sully can work with here"
	if cfg.Accounts.Client == client {
		hint = "let sully pick the mail app itself with `sully config set accounts.client auto`"
	}
	return fmt.Errorf("%w; %s", err, hint)
}

// Close lets go of every mail app.
func (m *mailApps) Close() {
	for _, b := range m.open {
		closeBridge(b)
	}
	m.open = nil
}

// clients names the mail apps in use: "applemail", "thunderbird".
func (m *mailApps) clients() []string {
	out := make([]string, 0, len(m.open))
	for _, b := range m.open {
		out = append(out, b.Client())
	}
	return out
}

// Client returns the first mail app in use. It is there for the one-mail-app case, which is nearly
// every computer; code that must be right for two asks clients().
func (m *mailApps) Client() string {
	if len(m.open) == 0 {
		return ""
	}
	return m.open[0].Client()
}

// names is the mail apps in use as a person reads them: "Apple Mail", "Apple Mail and Thunderbird".
func (m *mailApps) names() string { return clientNames(m.clients()) }

func clientNames(clients []string) string {
	names := make([]string, 0, len(clients))
	for _, c := range clients {
		names = append(names, clientName(c))
	}
	if len(names) == 0 {
		return "your mail app"
	}
	return strings.Join(names, " and ")
}

// awayApp is a mail app in use that did not answer this time, and why.
type awayApp struct {
	client string
	err    error
}

// why says in a few plain words why the mail app did not answer.
func (w awayApp) why() string {
	name := clientName(w.client)
	switch {
	case errors.Is(w.err, bridge.ErrClientNotRunning):
		return name + " is not open"
	case errors.Is(w.err, bridge.ErrPermission):
		return name + " is not set up for sully yet, or a permission is missing (`sully doctor` says which)"
	}
	return name + " can't be used on this computer (`sully doctor` says why)"
}

// notAnswering reports whether err means "this mail app is not there right now": closed, not set up or
// not allowed. Those are the mail app's to fix, and they are no reason to stop working with another one.
func notAnswering(err error) bool {
	return errors.Is(err, bridge.ErrClientNotRunning) || errors.Is(err, bridge.ErrPermission) || errors.Is(err, bridge.ErrUnsupported)
}

// each runs do for every mail app in use, except the ones in skip. A mail app that is not answering is
// set aside with its reason, as long as another one did the work: with nobody answering, the first
// reason is the error. Any other error stops at once.
func (m *mailApps) each(skip []awayApp, do func(b bridge.Bridge) error) ([]awayApp, error) {
	away := append([]awayApp{}, skip...)
	answered := 0
	for _, b := range m.open {
		if isAway(skip, b.Client()) {
			continue
		}
		err := do(b)
		switch {
		case err == nil:
			answered++
		case notAnswering(err):
			away = append(away, awayApp{client: b.Client(), err: err})
		default:
			return away, err
		}
	}
	if answered == 0 && len(away) > 0 {
		return away, away[0].err
	}
	return away, nil
}

func isAway(away []awayApp, client string) bool {
	for _, w := range away {
		if w.client == client {
			return true
		}
	}
	return false
}

// accountsKnown lists the accounts in sully's index, through whichever handle this run has open. Before
// the first sync there is no index and no account.
func (a *app) accountsKnown(ctx context.Context) ([]store.Account, error) {
	db := a.db
	if db == nil {
		var err error
		if db, err = a.readIndex(); err != nil {
			if errors.Is(err, errNoIndex) {
				return nil, nil
			}
			return nil, err
		}
	}
	return db.Accounts(ctx)
}

// forAccount returns the mail app an account belongs to. sully's index knows: every account is
// recorded with the mail app it was found in.
func (m *mailApps) forAccount(ctx context.Context, accountRef string) (bridge.Bridge, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	client, known := m.owner[accountRef]
	if !known {
		// Not seen yet: read the accounts again, since one may have been found a moment ago.
		accounts, err := m.a.accountsKnown(ctx)
		if err != nil {
			return nil, fmt.Errorf("read the accounts from sully's index: %w", err)
		}
		m.owner = map[string]string{}
		for _, acct := range accounts {
			m.owner[acct.ClientRef] = acct.Client
		}
		client, known = m.owner[accountRef]
	}
	if !known && len(m.open) == 1 {
		return m.open[0], nil // nothing recorded yet, and there is only one mail app it can be
	}
	for _, b := range m.open {
		if b.Client() == client {
			return b, nil
		}
	}
	if !known {
		return nil, fmt.Errorf("sully does not know which mail app this account belongs to: %w. Run `sully accounts` to look again", bridge.ErrNotFound)
	}
	return nil, fmt.Errorf("this account belongs to %s, which sully is not working through now (see accounts.client in `sully config show`): %w", clientName(client), bridge.ErrUnsupported)
}

// Body reads one message's text from the copy its mail app keeps, into memory only.
func (m *mailApps) Body(ctx context.Context, ref bridge.MessageRef, maxChars int) (bridge.Body, error) {
	b, err := m.forAccount(ctx, ref.AccountRef)
	if err != nil {
		return bridge.Body{}, err
	}
	return b.Body(ctx, ref, maxChars)
}

// LocalBody reads one message's text from what its mail app keeps on this computer, without asking the
// app to fetch it. A mail app that cannot tell the two apart is asked as Body would.
func (m *mailApps) LocalBody(ctx context.Context, ref bridge.MessageRef, maxChars int) (bridge.Body, error) {
	b, err := m.forAccount(ctx, ref.AccountRef)
	if err != nil {
		return bridge.Body{}, err
	}
	if local, ok := b.(bridge.LocalReader); ok {
		return local.LocalBody(ctx, ref, maxChars)
	}
	return b.Body(ctx, ref, maxChars)
}

// TextState says whether a message's text is on this computer, for a mail app that can tell.
func (m *mailApps) TextState(ctx context.Context, ref bridge.MessageRef) (bridge.TextState, error) {
	b, err := m.forAccount(ctx, ref.AccountRef)
	if err != nil {
		return bridge.TextUnknown, err
	}
	if check, ok := b.(bridge.TextChecker); ok {
		return check.TextState(ctx, ref)
	}
	return bridge.TextUnknown, nil
}

// EnsureFolder and Move are the only two changes filing asks a mail app for (the archive pass, in
// archive.go, is the one other). They go to the mail app of the account, and only the filer calls them.
func (m *mailApps) EnsureFolder(ctx context.Context, accountRef, path string) (bridge.Folder, error) {
	b, err := m.forAccount(ctx, accountRef)
	if err != nil {
		return bridge.Folder{}, err
	}
	return b.EnsureFolder(ctx, accountRef, path)
}

func (m *mailApps) Move(ctx context.Context, refs []bridge.MessageRef, to bridge.Folder) ([]bridge.MoveResult, error) {
	b, err := m.forAccount(ctx, to.AccountRef)
	if err != nil {
		return nil, err
	}
	return b.Move(ctx, refs, to)
}

// newMail returns a channel that gets a value when a mail app says mail arrived, or nil when no mail
// app in use can tell (Apple Mail can't; Thunderbird can).
func (m *mailApps) newMail(ctx context.Context) <-chan struct{} {
	var sources []<-chan struct{}
	for _, b := range m.open {
		if n, ok := b.(bridge.Notifier); ok {
			sources = append(sources, n.NewMail(ctx))
		}
	}
	switch len(sources) {
	case 0:
		return nil
	case 1:
		return sources[0]
	}
	merged := make(chan struct{}, 1)
	for _, src := range sources {
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case <-src:
					select {
					case merged <- struct{}{}:
					default: // a look is already asked for
					}
				}
			}
		}()
	}
	return merged
}

// filedBy is what one mail app's share of a filing or unfiling run did.
type filedBy struct {
	client string
	report filer.Report
	err    error
}

// perApp runs a filing or unfiling once per mail app in use, each time for that mail app's accounts
// only, and adds the reports up. A mail app that is closed then holds back its own mail and nobody
// else's. run is given the account numbers to work on; nil means every account, which is what it gets
// when there is one mail app and sully's index knows no account of another.
//
// only narrows the work to these accounts (nil = all). Accounts of a mail app that is not in use are
// left out: there is nobody to ask for the move.
func (m *mailApps) perApp(ctx context.Context, only []int64, run func(accountIDs []int64) (filer.Report, error)) (filer.Report, []filedBy, error) {
	accounts, err := m.a.accountsKnown(ctx)
	if err != nil {
		return filer.Report{}, nil, fmt.Errorf("read the accounts from sully's index: %w", err)
	}
	wanted := func(acct store.Account) bool {
		if !acct.Enabled || !supported(acct) {
			return false
		}
		if len(only) == 0 {
			return true
		}
		for _, id := range only {
			if id == acct.ID {
				return true
			}
		}
		return false
	}
	groups := map[string][]int64{}
	elsewhere := false
	for _, acct := range accounts {
		if !wanted(acct) {
			continue
		}
		groups[acct.Client] = append(groups[acct.Client], acct.ID)
		elsewhere = elsewhere || len(m.open) != 1 || acct.Client != m.open[0].Client()
	}
	if !elsewhere && len(m.open) == 1 {
		report, err := run(only)
		return report, []filedBy{{client: m.open[0].Client(), report: report, err: err}}, err
	}
	var (
		total filer.Report
		parts []filedBy
		first error
	)
	for _, b := range m.open {
		ids := groups[b.Client()]
		if len(ids) == 0 {
			continue
		}
		report, err := run(ids)
		total = addReports(total, report)
		parts = append(parts, filedBy{client: b.Client(), report: report, err: err})
		if err != nil && first == nil {
			first = err
		}
		if ctx.Err() != nil {
			break
		}
	}
	return total, parts, first
}

// addReports adds one mail app's report to the total.
func addReports(a, b filer.Report) filer.Report {
	a.Plan = addPlans(a.Plan, b.Plan)
	a.Moves = append(a.Moves, b.Moves...)
	a.Moved += b.Moved
	a.Failed += b.Failed
	a.Failures = append(a.Failures, b.Failures...)
	a.Remaining += b.Remaining
	a.Paused = a.Paused || b.Paused
	a.ClientDown = a.ClientDown || b.ClientDown
	a.NeedsPermission = a.NeedsPermission || b.NeedsPermission
	return a
}

func addPlans(a, b filer.Plan) filer.Plan {
	a.Accounts = append(a.Accounts, b.Accounts...)
	a.Due += b.Due
	a.KeptCount += b.KeptCount
	a.NotDue += b.NotDue
	a.Unread += b.Unread
	a.Undated += b.Undated
	a.Retrying += b.Retrying
	a.Deferred += b.Deferred
	a.MovedBack += b.MovedBack
	a.Backlog += b.Backlog
	a.CantMove += b.CantMove
	return a
}
