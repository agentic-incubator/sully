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
	"github.com/agentic-incubator/sully/internal/filer"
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
	// filing commands may ask it for a change, and only the reading commands for the text of a message
	// (see sullyWith). And whatever the test does, sully asks it for nothing outside the eight requests.
	w.tb = tb
	w.t.Cleanup(func() { onlyKnownRequests(w.t, tb) })
	return tb
}

// changes counts what Thunderbird was asked to change: the only two requests that change anything.
func changes(tb *thunderbirdtest.FakeAddon) int {
	return tb.Count(wire.OpEnsureFolder) + tb.Count(wire.OpMove)
}

// onlyKnownRequests fails the test when the stand-in was asked for anything outside the eight fixed
// requests, of which only ensure_folder and move change anything.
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
	w.settings("[accounts]\nclient = \"thunderbird\"\n\n[file]\ndelay = \"0\"\n")

	// run runs sully and checks that only a filing command changed anything in Thunderbird.
	run := func(wantCode int, args ...string) result {
		t.Helper()
		before := changes(tb)
		res := w.sully(args...)
		if res.code != wantCode {
			t.Fatalf("sully %s: exit %d, want %d\nstdout:\n%s\nstderr:\n%s", strings.Join(args, " "), res.code, wantCode, res.stdout, res.stderr)
		}
		files := args[0] == "file" || args[0] == "unfile" || args[0] == "watch"
		if n := changes(tb) - before; n != 0 && !files {
			t.Errorf("sully %s asked Thunderbird for %d changes", strings.Join(args, " "), n)
		}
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
	// Everything in the made-up mailbox was there before sully: it is the backlog, and a normal run
	// leaves it alone.
	run(exitOK, "file")
	if got := tb.Where(tbGmail, tbInvoice); fmt.Sprint(got) != "[INBOX [Gmail]/All Mail]" && fmt.Sprint(got) != "[[Gmail]/All Mail INBOX]" {
		t.Errorf("before a backfill the invoice is in %v", got)
	}
	plan := w.parse("file --dry-run", run(exitOK, "file", "--dry-run", "--backfill", "--json").stdout)
	if path(t, plan, "plan", "due").(float64) < 4 || path(t, plan, "ran") != false {
		t.Errorf("the backfill plan through Thunderbird: %v", plan)
	}
	if n := changes(tb); n != 0 {
		t.Fatalf("before the first filing, Thunderbird was asked for %d changes", n)
	}
	// The backfill files everything but one message: Gmail keeps sent mail in Sent whatever is asked,
	// so that one ends up in both folders. sully says so, exits with 1 this once, and holds it for good.
	first := run(exitFailure, "file", "--backfill", "--yes")
	if !strings.Contains(first.stdout, "Filed 6 messages.") || !strings.Contains(first.stdout, "1 message could not be moved") || !strings.Contains(first.stdout, "copied instead of moved") {
		t.Errorf("the backfill through Thunderbird said:\n%s", first.stdout)
	}
	if got := fmt.Sprint(tb.Where(tbGmail, tbInvoice)); !strings.Contains(got, "2026/11") || strings.Contains(got, "INBOX") {
		t.Errorf("after the backfill the invoice is in %s, want 2026/11", got)
	}
	if got := fmt.Sprint(tb.Where(tbOutlook, tbMeeting)); got != "[2026/12]" {
		t.Errorf("after the backfill the meeting note is in %s, want 2026/12", got)
	}
	if tb.Count(wire.OpEnsureFolder) == 0 || tb.Count(wire.OpMove) == 0 {
		t.Fatalf("the backfill asked for %d folders and %d moves", tb.Count(wire.OpEnsureFolder), tb.Count(wire.OpMove))
	}
	// From now on the held message is counted, said in one plain line, and never asked for again.
	moves := tb.Count(wire.OpMove)
	held := "1 message is held where it is: your mail app said it can't move it, or copied it instead of moving. sully asked once and does not ask again."
	for _, args := range [][]string{{"file", "--backfill", "--yes"}, {"file", "--dry-run", "--backfill"}} {
		if res := run(exitOK, args...); !strings.Contains(res.stdout, held) {
			t.Errorf("sully %v does not say what is held:\n%s", args, res.stdout)
		}
	}
	if v := w.parse("file --dry-run --json", run(exitOK, "file", "--dry-run", "--backfill", "--json").stdout); path(t, v, "plan", "cant_move") != float64(1) || path(t, v, "plan", "accounts", 0, "cant_move") != float64(1) {
		t.Errorf("the plan does not count the held message: %v", v)
	}
	if n := tb.Count(wire.OpMove) - moves; n != 0 {
		t.Errorf("sully asked Thunderbird %d more times for a move it can't make", n)
	}
	if doctor := w.sully("doctor"); !strings.Contains(doctor.stdout, "Mail held where it is") || !strings.Contains(doctor.stdout, held) {
		t.Errorf("doctor does not mention the held message:\n%s", doctor.stdout)
	}

	// New mail arrives; Thunderbird says so, and the watcher files it.
	w.now = start.Add(10 * time.Minute)
	tb.Deliver(tbOutlook, "Inbox", tbMessage("n1.note@contoso.example", start.Add(5*time.Minute)))
	once := run(exitOK, "watch", "--once")
	if got := fmt.Sprint(tb.Where(tbOutlook, "n1.note@contoso.example")); got != "[2026/12]" || !strings.Contains(once.stderr, "filed 1 message: Inbox -> 2026/12") {
		t.Errorf("the new note is in %s; the watcher said:\n%s", got, once.stderr)
	}

	// Moving back, later (within ten minutes of its own move sully does not believe an old listing).
	w.now = start.Add(30 * time.Minute)
	run(exitOK, "unfile", "--folder", "2026/11", "--yes")
	if got := fmt.Sprint(tb.Where(tbGmail, tbInvoice)); !strings.Contains(got, "INBOX") || strings.Contains(got, "2026/11") {
		t.Errorf("after moving back the invoice is in %s", got)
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
	onlyKnownRequests(t, tb)
	if n := len(w.mailApp().Calls); n != 0 {
		t.Errorf("with Thunderbird chosen, sully ran %d Apple Mail scripts", n)
	}
}

// Apple Mail and Thunderbird together. Each one's mail goes through it; a closed Thunderbird holds
// back its own mail only, and the watcher says so once.
func TestTwoMailAppsAtOnce(t *testing.T) {
	w := newWorld(t)
	tb := w.thunderbird()
	w.settings("[file]\ndelay = \"1h\"\n")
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

	// New mail in both, recorded now and due in an hour.
	apple := w.deliver(mail{subject: "new", received: start.Add(5 * time.Minute)})
	tb.Deliver(tbOutlook, "Inbox", tbMessage("n1.note@contoso.example", start.Add(5*time.Minute)))
	w.now = start.Add(10 * time.Minute)
	w.ok("watch", "--once")
	w.mailSyncs()

	// Thunderbird is closed when the hour has passed. Apple Mail's mail is filed; Thunderbird's waits.
	tb.Stop()
	w.now = start.Add(2 * time.Hour)
	res := w.ok("watch", "--once")
	w.places("with Thunderbird closed", map[int64]string{apple: "2026/12"})
	for _, want := range []string{"Thunderbird is not open, so its mail is not read or filed for now", "Thunderbird is not open, so its mail that is due waits to be filed until it is", "filed 1 message: INBOX -> 2026/12"} {
		if strings.Count(res.stderr, want) != 1 {
			t.Errorf("the watcher with Thunderbird closed should say once %q:\n%s", want, res.stderr)
		}
	}
	if got := fmt.Sprint(tb.Where(tbOutlook, "n1.note@contoso.example")); got != "[Inbox]" {
		t.Errorf("with Thunderbird closed its note is in %s", got)
	}
	w.mailSyncs()
	// A sync and a filing by hand say the same in one line each, and still do Apple Mail's share.
	synced := w.sully("sync", "--json")
	if v := w.parse("sync --json", synced.stdout); synced.code != exitOK || fmt.Sprint(path(t, v, "not_read")) != "[thunderbird]" || !strings.Contains(synced.stderr, "Thunderbird is not open, so its mail was not read this time") {
		t.Errorf("sync with Thunderbird closed: exit %d, %v\n%s", synced.code, v, synced.stderr)
	}
	byHand := w.sully("file")
	if byHand.code != exitFailure || !strings.Contains(byHand.stderr, "your mail app is not open") || !strings.Contains(byHand.stdout, "Still to file: 1 message") {
		t.Errorf("file with Thunderbird closed: exit %d\n%s\n%s", byHand.code, byHand.stdout, byHand.stderr)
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
	wt := &watcher{a: a, db: db, mail: apps, cfg: cfg, pace: refreshPace{atLeast: refreshEvery}}
	wt.filer = &filer.Filer{Client: apps, Store: db, Config: cfg.File, Zone: a.zone, Now: a.now, Since: since}
	check := func() {
		t.Helper()
		if _, err := wt.sync(context.Background()); err != nil {
			t.Fatalf("a check with one mail app closed failed: %v\n%s", err, log.String())
		}
		if err := wt.file(context.Background()); err != nil {
			t.Fatalf("filing with one mail app closed failed: %v\n%s", err, log.String())
		}
	}
	for range 3 {
		check()
		w.now = w.now.Add(20 * time.Second)
	}
	if strings.Count(log.String(), "Thunderbird is not open, so its mail is not read") != 1 || strings.Count(log.String(), "waits to be filed until it is") != 1 {
		t.Errorf("three checks with Thunderbird closed said:\n%s", log.String())
	}

	// Thunderbird is opened again. (A request first: the stand-in is only ready once it answers.)
	tb.Start()
	w.sully("bridge", "status", "--client", "thunderbird", "--json")
	check()
	if got := fmt.Sprint(tb.Where(tbOutlook, "n1.note@contoso.example")); got != "[2026/12]" {
		t.Errorf("after Thunderbird came back its note is in %s, want 2026/12", got)
	}
	if !strings.Contains(log.String(), "Thunderbird answers again") || !strings.Contains(log.String(), "filed 1 message: Inbox -> 2026/12") {
		t.Errorf("when Thunderbird came back the watcher said:\n%s", log.String())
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

	err = wt.afterFiling(ctx)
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
	if err := wt.afterFiling(ctx); err != nil || !strings.Contains(log.String(), "prepared 2 messages for search by meaning; 1 more message is waiting") {
		t.Errorf("the first round: %v\n%s", err, log.String())
	}
	if err := wt.afterFiling(ctx); err != nil || !strings.HasSuffix(strings.TrimSpace(log.String()), "prepared 1 message for search by meaning") {
		t.Errorf("the second round: %v\n%s", err, log.String())
	}
	before := log.Len()
	if err := wt.afterFiling(ctx); err != nil || log.Len() != before {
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
