// Package thunderbirdtest is a stand-in for Thunderbird and sully's add-on, for tests.
//
// NewFakeAddon starts the real native-messaging host (thunderbird.RunHost) on a socket in a
// temporary folder and plays the add-on's side of it in Go, over a made-up mailbox
// (testdata/thunderbird/mailbox.json): a Gmail-style account, an Outlook account, one other IMAP
// account and Local Folders. Nothing here touches a real Thunderbird, a real mailbox or the
// network.
//
// The stand-in answers like the real add-on (bridges/thunderbird/core.js). That is not taken on
// trust: both are played the same recorded conversation (testdata/thunderbird/transcript.json)
// and must give the same answers.
package thunderbirdtest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	addon "github.com/agentic-incubator/sully/bridges/thunderbird"
	"github.com/agentic-incubator/sully/internal/bridge/thunderbird"
	"github.com/agentic-incubator/sully/internal/bridge/thunderbird/wire"
)

// Message is one made-up message in the stand-in's mailbox.
type Message struct {
	Account    string              `json:"account"`
	Paths      []string            `json:"paths,omitempty"` // every folder the message is in (mailbox.json)
	ID         string              `json:"id"`
	Date       time.Time           `json:"date"`
	Author     string              `json:"author"`
	To         []string            `json:"to"`
	Cc         []string            `json:"cc"`
	Subject    string              `json:"subject"`
	Read       bool                `json:"read"`
	Flagged    bool                `json:"flagged"`
	Size       int64               `json:"size"`
	Headers    map[string][]string `json:"headers"`
	Offline    *bool               `json:"offline,omitempty"` // false: Thunderbird has not downloaded it
	Plain      string              `json:"plain"`
	HTML       string              `json:"html"`
	Attachment *struct {
		Name string `json:"name"`
		Body string `json:"body"`
	} `json:"attachment,omitempty"`
}

type fakeFolder struct {
	Account string   `json:"-"`
	Path    string   `json:"path"`
	Name    string   `json:"name"`
	Special []string `json:"special"`
	Keeps   bool     `json:"keeps"`   // the server will not let mail leave: a move becomes a copy
	Virtual bool     `json:"virtual"` // a saved search
}

type fakeAccount struct {
	ID      string       `json:"id"`
	Name    string       `json:"name"`
	Type    string       `json:"type"`
	Emails  []string     `json:"emails"`
	Folders []fakeFolder `json:"folders"`
}

type mailbox struct {
	App struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	} `json:"app"`
	Accounts []fakeAccount `json:"accounts"`
	Messages []Message     `json:"messages"`
}

type stored struct {
	Message
	path string
	live int
}

type snapshot struct {
	token string
	key   string
	items []item
}

type item struct {
	id   string
	date int64
	live int
	path string
	rank int
}

// FakeAddon is the stand-in. Its methods may be called from the test while requests are served.
type FakeAddon struct {
	tb     testing.TB
	socket string

	mu        sync.Mutex
	app       wire.PingResult
	accounts  []fakeAccount
	folders   []fakeFolder
	messages  []*stored
	nextLive  int
	snapshots []*snapshot
	counter   int
	requests  []string

	run *running
}

// running is one run of the host with the stand-in connected to it.
type running struct {
	toHost *io.PipeWriter
	stop   context.CancelFunc
	done   chan struct{}
	write  sync.Mutex
}

// mailboxFile is where the made-up mailbox is, from the top folder of the repository.
var mailboxFile = filepath.Join("testdata", "thunderbird", "mailbox.json")

// Root returns the top folder of the repository: the nearest folder at or above the one the test
// runs in that holds go.mod and the made-up mailbox. `go test` runs a test in its package's
// folder, so this finds the repository wherever it is, also when the test program was built
// somewhere else. Failing that, it is worked out from where this file was when it was compiled.
func Root(tb testing.TB) string {
	tb.Helper()
	if dir, err := os.Getwd(); err == nil {
		if root, ok := rootAbove(dir); ok {
			return root
		}
	}
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		tb.Fatal("thunderbirdtest: cannot find the repository: no go.mod above the folder the test runs in, and no source file")
	}
	return filepath.Join(filepath.Dir(file), "..", "..", "..", "..")
}

// rootAbove walks up from dir to the first folder that holds both go.mod and the made-up mailbox.
func rootAbove(dir string) (string, bool) {
	for {
		if isFile(filepath.Join(dir, "go.mod")) && isFile(filepath.Join(dir, mailboxFile)) {
			return dir, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

func isFile(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular()
}

// NewFakeAddon loads the made-up mailbox, starts the host and connects the stand-in to it.
// Everything is stopped and removed when the test ends.
func NewFakeAddon(tb testing.TB) *FakeAddon {
	tb.Helper()
	raw, err := os.ReadFile(filepath.Join(Root(tb), mailboxFile))
	if err != nil {
		tb.Fatalf("thunderbirdtest: %v", err)
	}
	var box mailbox
	if err := json.Unmarshal(raw, &box); err != nil {
		tb.Fatalf("thunderbirdtest: mailbox.json: %v", err)
	}
	a := &FakeAddon{tb: tb, socket: filepath.Join(shortDir(tb), "sully", "tb.sock"), nextLive: 1}
	a.app = wire.PingResult{Protocol: wire.Protocol, Addon: addon.Version(), App: box.App.Name, AppVersion: box.App.Version}
	for _, acct := range box.Accounts {
		for _, f := range acct.Folders {
			f.Account = acct.ID
			a.folders = append(a.folders, f)
		}
		acct.Folders = nil
		a.accounts = append(a.accounts, acct)
	}
	for _, m := range box.Messages {
		for _, path := range m.Paths {
			a.add(m, path)
		}
	}
	a.Start()
	tb.Cleanup(a.Stop)
	return a
}

// shortDir returns a temporary folder with a short path: a unix socket's path may not be longer
// than about 100 characters, and t.TempDir() is often longer than that on macOS.
func shortDir(tb testing.TB) string {
	tb.Helper()
	dir, err := os.MkdirTemp("", "stb")
	if err != nil || len(dir) > 60 {
		if err == nil {
			_ = os.RemoveAll(dir)
		}
		if dir, err = os.MkdirTemp("/tmp", "stb"); err != nil {
			tb.Fatal(err)
		}
	}
	tb.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// Options returns the options for thunderbird.New that reach this stand-in.
func (a *FakeAddon) Options() thunderbird.Options {
	return thunderbird.Options{Socket: a.socket, Timeout: 20 * time.Second}
}

// Socket is the path of the host's socket.
func (a *FakeAddon) Socket() string { return a.socket }

type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// Start connects the stand-in again after Stop, as when Thunderbird is opened again. A new host
// is started, as Thunderbird would.
func (a *FakeAddon) Start() {
	a.tb.Helper()
	a.mu.Lock()
	already := a.run != nil
	a.mu.Unlock()
	if already {
		return
	}
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	run := &running{toHost: inW, stop: cancel, done: make(chan struct{})}
	log := &logBuffer{}
	hostDone := make(chan error, 1)
	hostEnded := make(chan struct{})
	go func() {
		err := thunderbird.RunHost(ctx, inR, outW, thunderbird.HostOptions{Socket: a.socket, Log: log})
		_ = outW.Close()
		_ = inR.Close()
		hostDone <- err
		close(hostEnded)
	}()
	go func() {
		defer close(run.done)
		for {
			payload, err := wire.ReadFrame(outR)
			if err != nil {
				<-hostEnded
				return
			}
			var req wire.Envelope
			if json.Unmarshal(payload, &req) != nil || req.ID == nil {
				continue // like the add-on: a frame without a numeric id gets no answer
			}
			reply := a.Answer(req.Op, req.Args)
			reply.ID = *req.ID
			a.post(run, reply)
		}
	}()
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(log.String(), "listening on") {
		select {
		case err := <-hostDone:
			a.tb.Fatalf("thunderbirdtest: the host stopped at once: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			a.tb.Fatal("thunderbirdtest: the host did not start listening")
		}
		time.Sleep(2 * time.Millisecond)
	}
	a.mu.Lock()
	a.run = run
	a.mu.Unlock()
}

// Stop disconnects the stand-in, as when Thunderbird is closed: the host stops and every
// connected sully loses its connection.
func (a *FakeAddon) Stop() {
	a.mu.Lock()
	run := a.run
	a.run = nil
	a.mu.Unlock()
	if run == nil {
		return
	}
	_ = run.toHost.Close()
	select {
	case <-run.done:
	case <-time.After(10 * time.Second):
		run.stop()
		<-run.done
	}
	run.stop()
}

func (a *FakeAddon) post(run *running, v any) {
	payload, err := json.Marshal(v)
	if err != nil {
		return
	}
	run.write.Lock()
	defer run.write.Unlock()
	_ = wire.WriteFrame(run.toHost, payload)
}

// emit sends an event to the host. The caller holds a.mu.
func (a *FakeAddon) emit(event string, data any) {
	run := a.run
	if run == nil {
		return
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return
	}
	go a.post(run, wire.Event{Event: event, Data: raw})
}

// ---- what a test can look at and change ----

// SetVersion changes the add-on version the stand-in reports, as an older add-on would.
func (a *FakeAddon) SetVersion(version string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.app.Addon = version
}

// MoveByHand moves a message from one folder into another and announces it, as Thunderbird does
// when the person drags mail. The add-on itself has no way to move mail since 0.2.0. It reports
// whether the message was in the first folder.
func (a *FakeAddon) MoveByHand(account, from, to, id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i, m := range a.messages {
		if m.Account == account && m.path == from && m.ID == id {
			a.messages = append(a.messages[:i], a.messages[i+1:]...)
			a.add(m.Message, to)
			a.emit(wire.EventMoved, wire.MovedData{Account: account, To: to, Count: 1})
			return true
		}
	}
	return false
}

// Requests returns the names of the requests answered so far, in order.
func (a *FakeAddon) Requests() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.requests...)
}

// Count returns how many requests with this name were answered so far.
func (a *FakeAddon) Count(op string) int {
	n := 0
	for _, r := range a.Requests() {
		if r == op {
			n++
		}
	}
	return n
}

// Where returns the folders a Message-ID is in, sorted.
func (a *FakeAddon) Where(account, id string) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []string
	for _, m := range a.messages {
		if m.Account == account && m.ID == id {
			out = append(out, m.path)
		}
	}
	sortStrings(out)
	return out
}

// FolderPaths returns the paths of an account's folders, sorted.
func (a *FakeAddon) FolderPaths(account string) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []string
	for _, f := range a.folders {
		if f.Account == account {
			out = append(out, f.Path)
		}
	}
	sortStrings(out)
	return out
}

// Deliver puts a new message into a folder and announces it, as Thunderbird does when mail
// arrives.
func (a *FakeAddon) Deliver(account, path string, m Message) {
	a.mu.Lock()
	m.Account = account
	if m.Size == 0 {
		m.Size = 1000
	}
	a.add(m, path)
	a.emit(wire.EventNewMail, wire.NewMailData{Account: account, Path: path, Count: 1})
	a.mu.Unlock()
}

// Put adds a message without announcing it, as when mail was already there.
func (a *FakeAddon) Put(account, path string, m Message) {
	a.mu.Lock()
	defer a.mu.Unlock()
	m.Account = account
	if m.Size == 0 {
		m.Size = 1000
	}
	a.add(m, path)
}

// Remove takes a message out of a folder without a word, as when it was deleted in Thunderbird.
func (a *FakeAddon) Remove(account, path, id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	kept := a.messages[:0]
	for _, m := range a.messages {
		if m.Account != account || m.path != path || m.ID != id {
			kept = append(kept, m)
		}
	}
	a.messages = kept
}

func (a *FakeAddon) add(m Message, path string) *stored {
	m.Paths = nil
	s := &stored{Message: m, path: path, live: a.nextLive}
	a.nextLive++
	a.messages = append(a.messages, s)
	return s
}

func sortStrings(list []string) {
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && list[j] < list[j-1]; j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
}

// errCode is an error that carries one of the add-on's error codes.
type errCode struct{ code, message string }

func (e *errCode) Error() string { return e.message }

func fail(code, message string) error { return &errCode{code, message} }

// Answer answers one request the way the add-on does. Tests may call it directly, without the
// host in between.
func (a *FakeAddon) Answer(op string, rawArgs json.RawMessage) wire.Reply {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.requests = append(a.requests, op)
	var args map[string]any
	if json.Unmarshal(rawArgs, &args) != nil || args == nil {
		args = map[string]any{}
	}
	result, err := a.dispatch(op, args)
	if err != nil {
		var coded *errCode
		if !errors.As(err, &coded) {
			coded = &errCode{wire.CodeFailed, err.Error()}
		}
		return wire.Reply{Error: &wire.Error{Code: coded.code, Message: coded.message}}
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return wire.Reply{Error: &wire.Error{Code: wire.CodeFailed, Message: err.Error()}}
	}
	if len(raw) > wire.FrameLimit-100 {
		return wire.Reply{Error: &wire.Error{Code: wire.CodeTooLarge, Message: "The answer was too big to send in one piece."}}
	}
	return wire.Reply{OK: true, Result: raw}
}

func (a *FakeAddon) dispatch(op string, args map[string]any) (any, error) {
	switch op {
	case wire.OpPing:
		return a.app, nil
	case wire.OpAccounts:
		return a.opAccounts(), nil
	case wire.OpFolders:
		return a.opFolders(args)
	case wire.OpList:
		return a.opList(args)
	case wire.OpGet:
		return a.opGet(args)
	case wire.OpBody:
		return a.opBody(args)
	}
	return nil, fail(wire.CodeUnknownOp, "The stand-in add-on does not know this request.")
}
