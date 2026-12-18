package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/thunderbird"
	"github.com/agentic-incubator/sully/internal/bridge/thunderbird/thunderbirdtest"
	"github.com/agentic-incubator/sully/internal/bridge/thunderbird/wire"
	"github.com/agentic-incubator/sully/internal/config"
)

// Every name, address and subject in these tests is made up. Thunderbird is a stand-in that answers
// like sully's add-on, over a made-up mailbox (testdata/thunderbird); no real Thunderbird is involved.

// The made-up Thunderbird's accounts and a few of its messages.
const (
	tbGmail   = "account1" // dana.reyes@example.com, a Gmail-style account
	tbOutlook = "account2" // dana@contoso.example
	tbInvoice = "g1.invoice@mail.acme.example"
	tbMeeting = "o1.meeting@contoso.example"
)

// thunderbird adds a made-up Thunderbird to this world: the stand-in add-on, reached through the
// helper's socket the way the real one is. The home folder becomes a temporary one that holds the
// helper file `sully bridge install` writes, so that sully counts Thunderbird as set up here even
// while it is closed.
func (w *world) thunderbird() *thunderbirdtest.FakeAddon {
	w.t.Helper()
	tb := thunderbirdtest.NewFakeAddon(w.t)
	w.t.Setenv(thunderbird.SocketEnv, tb.Socket())
	w.t.Setenv("HOME", w.t.TempDir())
	if _, err := thunderbird.InstallHost(fakeOsascript); err != nil { // any program file will do for the made-up helper file
		w.t.Fatal(err)
	}
	// From here on every run of sully in this world is checked against this Thunderbird too: only the
	// reading commands may ask it for the text of a message (see sullyWith). And whatever the test does,
	// sully asks it for nothing outside the six requests, all of them reads.
	w.tb = tb
	w.t.Cleanup(func() { onlyKnownRequests(w.t, tb) })
	return tb
}

// onlyKnownRequests fails the test when the stand-in was asked for anything outside the six fixed
// requests. Each of them only reads.
func onlyKnownRequests(t *testing.T, tb *thunderbirdtest.FakeAddon) {
	t.Helper()
	for _, op := range tb.Requests() {
		if !wire.KnownOp(op) {
			t.Errorf("sully asked Thunderbird for %q", op)
		}
	}
}

func tbMessage(id string, at time.Time) thunderbirdtest.Message {
	return thunderbirdtest.Message{
		ID: id, Date: at, Author: "Sam Okafor <sam@contoso.example>", To: []string{"dana@contoso.example"},
		Subject: "A made-up note", Plain: "Hello,\n" + bodySentinel + " made-up text.\n",
	}
}

func TestWhichMailAppsAreInUse(t *testing.T) {
	w := newWorld(t)
	auto := config.Default()
	// Nothing of Thunderbird's is set up here: Apple Mail, whose made-up folder is there.
	if got := fmt.Sprint(clientsInUse(auto, "")); got != "[applemail]" {
		t.Errorf("with only Apple Mail here, sully works through %s", got)
	}
	// Thunderbird set up as well: both, Apple Mail first.
	tb := w.thunderbird()
	if got := fmt.Sprint(clientsInUse(auto, "")); got != "[applemail thunderbird]" {
		t.Errorf("with both set up, sully works through %s", got)
	}
	// Closed, Thunderbird still counts: its helper file is installed.
	tb.Stop()
	if got := fmt.Sprint(clientsInUse(auto, "")); got != "[applemail thunderbird]" {
		t.Errorf("with Thunderbird closed, sully works through %s", got)
	}
	// No Apple Mail folder on this computer: Thunderbird alone.
	t.Setenv("SULLY_MAIL_DIR", filepath.Join(t.TempDir(), "no-mail-here"))
	if got := fmt.Sprint(clientsInUse(auto, "")); got != "[thunderbird]" {
		t.Errorf("with no Apple Mail folder, sully works through %s", got)
	}
	// The settings and --client each name one, and --client wins.
	named := auto
	named.Accounts.Client = config.ClientAppleMail
	if got := fmt.Sprint(clientsInUse(named, ""), clientsInUse(named, config.ClientThunderbird)); got != "[applemail] [thunderbird]" {
		t.Errorf("named in the settings, then with --client: %s", got)
	}
	// A computer where Apple Mail can't run and nothing is set up (Linux, fresh): Thunderbird is the
	// one mail app on offer, and Apple Mail is not asked for anything.
	t.Setenv("HOME", t.TempDir())
	old := openMailBridge
	t.Cleanup(func() { openMailBridge = old })
	openMailBridge = func(client string) (bridge.Bridge, error) {
		if client == config.ClientAppleMail {
			return nil, fmt.Errorf("%w: Apple Mail only runs on a Mac", bridge.ErrUnsupported)
		}
		return old(client)
	}
	if got := fmt.Sprint(clientsInUse(auto, "")); got != "[thunderbird]" {
		t.Errorf("where Apple Mail can't run, sully works through %s", got)
	}
	a := w.newApp()
	a.configPath = filepath.Join(t.TempDir(), "none.toml")
	if apps, err := a.bridge(); err != nil || fmt.Sprint(apps.clients()) != "[thunderbird]" {
		t.Errorf("the door where Apple Mail can't run: %v, %v", apps, err)
	}
	if n := len(w.mailApp().Calls); n != 0 {
		t.Errorf("deciding which mail apps are in use ran %d Apple Mail scripts", n)
	}
}

// sully through Thunderbird alone: the same commands, and the only changes Thunderbird is ever asked
// for are "make sure this folder exists" and "move these messages", by the filing commands only.
func TestThunderbirdThroughTheCommandLine(t *testing.T) {
	w := newWorld(t)
	tb := w.thunderbird()
	w.settings("[accounts]\nclient = \"thunderbird\"\n")

	run := func(wantCode int, args ...string) result {
		t.Helper()
		res := w.sully(args...)
		if res.code != wantCode {
			t.Fatalf("sully %s: exit %d, want %d\nstdout:\n%s\nstderr:\n%s", strings.Join(args, " "), res.code, wantCode, res.stdout, res.stderr)
		}
		onlyKnownRequests(t, tb)
		return res
	}

	accounts := w.parse("accounts --json", run(exitOK, "accounts", "--json").stdout)
	if got := fmt.Sprint(path(t, accounts, "clients")); got != "[thunderbird]" || path(t, accounts, "client") != "thunderbird" {
		t.Errorf("accounts --json names the mail apps %s", got)
	}
	on := map[string]bool{}
	for _, acct := range path(t, accounts, "accounts").([]any) {
		if path(t, acct, "client") != "thunderbird" {
			t.Errorf("an account of %v was listed", path(t, acct, "client"))
		}
		on[path(t, acct, "email").(string)] = path(t, acct, "on").(bool)
	}
	if !on["dana.reyes@example.com"] || !on["dana@contoso.example"] || on["dana@fabrikam.example"] {
		t.Errorf("the accounts in use: %v", on)
	}

	synced := w.parse("sync --json", run(exitOK, "sync", "--json").stdout)
	if path(t, synced, "first_sync") != true || path(t, synced, "new").(float64) < 5 || len(path(t, synced, "not_read").([]any)) != 0 {
		t.Errorf("the first sync through Thunderbird: %v", synced)
	}

	// New mail arrives; the watcher records it and leaves it where it is.
	w.now = start.Add(10 * time.Minute)
	tb.Deliver(tbOutlook, "Inbox", tbMessage("n1.note@contoso.example", start.Add(5*time.Minute)))
	once := run(exitOK, "watch", "--once")
	if got := fmt.Sprint(tb.Where(tbOutlook, "n1.note@contoso.example")); got != "[Inbox]" || !strings.Contains(once.stderr, "recorded 1 new message") {
		t.Errorf("the new note is in %s; the watcher said:\n%s", got, once.stderr)
	}
	run(exitOK, "find", "--since", "400d", "--json")
	run(exitOK, "subs", "--json")

	// Thunderbird is closed: reading fails in plain words, and nothing is asked of Apple Mail instead.
	tb.Stop()
	closed := run(exitFailure, "sync")
	if !strings.Contains(closed.stderr, "your mail app is not open") {
		t.Errorf("sync with Thunderbird closed said:\n%s", closed.stderr)
	}
	status := w.sully("bridge", "status", "--json")
	names := map[string]bool{}
	for _, c := range path(t, w.parse("bridge status --json", status.stdout), "checks").([]any) {
		names[path(t, c, "name").(string)] = true
	}
	if status.code != exitFailure || !names[thunderbird.CheckAddon] || !names[thunderbird.CheckHelper] {
		t.Errorf("bridge status with Thunderbird closed: exit %d, checks %v", status.code, names)
	}
	if n := len(w.mailApp().Calls); n != 0 {
		t.Errorf("with Thunderbird chosen, sully ran %d Apple Mail scripts", n)
	}
}

// Apple Mail and Thunderbird together. Each one's mail is read through it; a closed Thunderbird holds
// back its own mail only, and the watcher says so once.
func TestTwoMailAppsAtOnce(t *testing.T) {
	w := newWorld(t)
	tb := w.thunderbird()
	w.deliver(mail{subject: "old", received: lastNovember})

	accounts := w.object(exitOK, "accounts", "--json")
	if got := fmt.Sprint(path(t, accounts, "clients")); got != "[applemail thunderbird]" {
		t.Fatalf("the mail apps in use: %s", got)
	}
	byClient := map[string]int{}
	for _, acct := range path(t, accounts, "accounts").([]any) {
		byClient[path(t, acct, "client").(string)]++
	}
	if byClient["applemail"] < 2 || byClient["thunderbird"] < 2 {
		t.Errorf("accounts per mail app: %v", byClient)
	}
	w.ok("sync")
	// The made-up Mail and the made-up Thunderbird hold the same two addresses: doctor says so.
	if doctor := w.sully("doctor"); !strings.Contains(doctor.stdout, "Same account in two mail apps") || !strings.Contains(doctor.stdout, "accounts.client") {
		t.Errorf("doctor does not say that an account is in two mail apps:\n%s", doctor.stdout)
	}

	// New mail in both, recorded now.
	w.deliver(mail{subject: "new", received: start.Add(5 * time.Minute)})
	tb.Deliver(tbOutlook, "Inbox", tbMessage("n1.note@contoso.example", start.Add(5*time.Minute)))
	w.now = start.Add(10 * time.Minute)
	w.ok("watch", "--once")

	// Thunderbird is closed. Apple Mail's mail is still read; the watcher says once that Thunderbird's waits.
	tb.Stop()
	w.now = start.Add(2 * time.Hour)
	res := w.ok("watch", "--once")
	if want := "Thunderbird is not open, so its mail is not read for now"; strings.Count(res.stderr, want) != 1 {
		t.Errorf("the watcher with Thunderbird closed should say once %q:\n%s", want, res.stderr)
	}
	synced := w.sully("sync", "--json")
	if v := w.parse("sync --json", synced.stdout); synced.code != exitOK || fmt.Sprint(path(t, v, "not_read")) != "[thunderbird]" || !strings.Contains(synced.stderr, "Thunderbird is not open, so its mail was not read this time") {
		t.Errorf("sync with Thunderbird closed: exit %d, %v\n%s", synced.code, v, synced.stderr)
	}

	// The watcher that keeps running says each thing once, however many checks pass.
	a := w.newApp()
	var log bytes.Buffer
	a.stderr = &log
	cfg, err := a.config()
	if err != nil {
		t.Fatal(err)
	}
	db, err := a.index()
	if err != nil {
		t.Fatal(err)
	}
	apps, err := a.bridge()
	if err != nil {
		t.Fatal(err)
	}
	since, err := filingSince(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	wt := &watcher{a: a, db: db, mail: apps, cfg: cfg, pace: refreshPace{atLeast: refreshEvery}, since: since}
	check := func() {
		t.Helper()
		if _, err := wt.sync(context.Background()); err != nil {
			t.Fatalf("a check with one mail app closed failed: %v\n%s", err, log.String())
		}
	}
	for range 3 {
		check()
		w.now = w.now.Add(20 * time.Second)
	}
	if strings.Count(log.String(), "Thunderbird is not open, so its mail is not read") != 1 {
		t.Errorf("three checks with Thunderbird closed said:\n%s", log.String())
	}

	// Thunderbird is opened again. (A request first: the stand-in is only ready once it answers.)
	tb.Start()
	w.sully("bridge", "status", "--client", "thunderbird", "--json")
	check()
	if !strings.Contains(log.String(), "Thunderbird answers again") {
		t.Errorf("when Thunderbird came back the watcher said:\n%s", log.String())
	}
	if got := fmt.Sprint(tb.Where(tbOutlook, "n1.note@contoso.example")); got != "[Inbox]" {
		t.Errorf("the note moved to %s: sully only reads", got)
	}
	w.noMailText("watch", log.String())
	onlyKnownRequests(t, tb)
}

// The watcher hands the step that needs a model to the watch loop as its own step, and no longer
// paces it itself: a model that is down is an error in sully's own words, and no message is read for it.
func TestTheWatchersModelStep(t *testing.T) {
	w := newWorld(t)
	w.settings(searchAt(nowhereServer))
	w.threeMessages()
	w.ok("sync")
	a := w.newApp()
	var log bytes.Buffer
	a.stderr = &log
	cfg, err := a.config()
	if err != nil {
		t.Fatal(err)
	}
	db, err := a.index()
	if err != nil {
		t.Fatal(err)
	}
	mailApp, err := a.bridge()
	if err != nil {
		t.Fatal(err)
	}
	wt := &watcher{a: a, db: db, mail: mailApp, cfg: cfg}
	ctx := context.Background()
	guard.askedElsewhere()

	err = wt.afterSync(ctx)
	if err == nil || !strings.Contains(err.Error(), "not answering at "+nowhereServer) || strings.Contains(err.Error(), "\n") {
		t.Errorf("with the model down the step returned %v", err)
	}
	if n := len(guard.askedElsewhere()); n != 1 {
		t.Errorf("one try asked the model server %d times, want 1 (which models do you have?)", n)
	}
	if n := w.requests()[scripts.Body]; n != 0 {
		t.Errorf("%d messages were read for a server that is not there", n)
	}
	if log.Len() != 0 {
		t.Errorf("the step logged for itself; the watch loop says it once:\n%s", log.String())
	}

	// The model is back: one bounded round at a time, newest first, so filing is never kept waiting.
	old := watchEmbedRound
	watchEmbedRound = 2
	t.Cleanup(func() { watchEmbedRound = old })
	m := newModels(t)
	cfg.Embed.BaseURL = m.url
	wt.cfg = cfg
	if err := wt.afterSync(ctx); err != nil || !strings.Contains(log.String(), "prepared 2 messages for search by meaning; 1 more message is waiting") {
		t.Errorf("the first round: %v\n%s", err, log.String())
	}
	if err := wt.afterSync(ctx); err != nil || !strings.HasSuffix(strings.TrimSpace(log.String()), "prepared 1 message for search by meaning") {
		t.Errorf("the second round: %v\n%s", err, log.String())
	}
	before := log.Len()
	if err := wt.afterSync(ctx); err != nil || log.Len() != before {
		t.Errorf("with nothing waiting: %v\n%s", err, log.String()[before:])
	}
	if embedded, _ := m.sent(); len(embedded) != 3 {
		t.Errorf("the model was sent %d texts, want 3", len(embedded))
	}
	w.noMailText("watch", log.String())
}

// Thunderbird starts sully as its add-on's helper. In that mode standard output belongs to
// Thunderbird: whatever happens, it may hold nothing but the helper's own frames.
func TestTheHelperThunderbirdStarts(t *testing.T) {
	program := sullyProgramForTest(t)
	dir, err := os.MkdirTemp("", "sully-helper-") // short, because a socket's path must be
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "tb.sock")
	// Thunderbird's two arguments: the helper file, and the add-on's id.
	cmd := exec.Command(program, filepath.Join(dir, "sully.json"), thunderbird.AddonID())
	cmd.Env = append(os.Environ(), thunderbird.SocketEnv+"="+socket)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr lockedBuffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	waitFor(t, "the helper's socket", func() bool {
		_, err := os.Stat(socket)
		return err == nil
	})

	// sully asks something; the helper passes it on to Thunderbird as one frame on standard output.
	client, err := thunderbird.New(thunderbird.Options{Socket: socket, Timeout: 20 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	asked := make(chan error, 1)
	go func() {
		_, err := client.Accounts(context.Background())
		asked <- err
	}()
	frame, err := wire.ReadFrame(stdout)
	if err != nil {
		t.Fatalf("the helper wrote no frame: %v\n%s", err, stderr.String())
	}
	var request struct {
		Op string `json:"op"`
	}
	if err := json.Unmarshal(frame, &request); err != nil || !wire.KnownOp(request.Op) {
		t.Errorf("the helper's first frame is %q (%v), want one of sully's eight requests", frame, err)
	}

	// Thunderbird closes: the helper ends, and what is left on standard output is frames or nothing.
	_ = stdin.Close()
	rest, err := io.ReadAll(stdout)
	if err != nil {
		t.Fatal(err)
	}
	for r := bytes.NewReader(rest); r.Len() > 0; {
		if _, err := wire.ReadFrame(r); err != nil {
			t.Fatalf("standard output holds something that is not a frame (%v): %q", err, rest)
		}
	}
	if err := cmd.Wait(); err != nil {
		t.Errorf("the helper ended with %v\n%s", err, stderr.String())
	}
	if err := <-asked; err == nil {
		t.Error("a request with nobody to answer it came back without an error")
	} else if errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("the request waited out its time instead of ending when Thunderbird closed: %v", err)
	}
	_ = client.Close()
	for _, word := range []string{"Usage:", "sully watch"} {
		if bytes.Contains(rest, []byte(word)) || strings.Contains(stderr.String(), word) {
			t.Errorf("the helper printed sully's own help:\n%s\n%s", rest, stderr.String())
		}
	}
}
