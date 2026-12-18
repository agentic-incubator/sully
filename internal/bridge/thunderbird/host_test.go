package thunderbird

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	addon "github.com/agentic-incubator/sully/bridges/thunderbird"
	"github.com/agentic-incubator/sully/internal/bridge/thunderbird/wire"
)

// shortDir returns a temporary folder with a short path: a unix socket's path may not be longer
// than about 100 characters, and t.TempDir() is often longer than that on macOS.
func shortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "stb")
	if err != nil || len(dir) > 60 {
		if err == nil {
			_ = os.RemoveAll(dir)
		}
		if dir, err = os.MkdirTemp("/tmp", "stb"); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// testHost is a running host with the test playing Thunderbird's side of stdin and stdout.
type testHost struct {
	t      *testing.T
	socket string
	toHost *io.PipeWriter // what the add-on sends
	from   *io.PipeReader // what the add-on receives
	cancel context.CancelFunc
	done   chan error
	log    *lockedBuffer
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func startHostAt(t *testing.T, socket string) *testHost {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	h := &testHost{t: t, socket: socket, toHost: inW, from: outR, cancel: cancel, done: make(chan error, 1), log: &lockedBuffer{}}
	ready := make(chan struct{})
	go func() {
		close(ready)
		err := RunHost(ctx, inR, outW, HostOptions{Socket: socket, Log: h.log})
		_ = outW.Close()
		h.done <- err
	}()
	<-ready
	t.Cleanup(func() {
		cancel()
		_ = inW.Close()
		_ = outR.Close()
	})
	// Wait until this host (not one that had the socket before) is listening.
	deadline := time.Now().Add(5 * time.Second)
	for {
		if strings.Contains(h.log.String(), "listening on") {
			return h
		}
		select {
		case err := <-h.done:
			h.done <- err
			return h
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the host did not start listening")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func startHost(t *testing.T) *testHost {
	t.Helper()
	return startHostAt(t, filepath.Join(shortDir(t), "sully", "tb.sock"))
}

// wait returns what RunHost returned.
func (h *testHost) wait() error {
	h.t.Helper()
	select {
	case err := <-h.done:
		return err
	case <-time.After(5 * time.Second):
		h.t.Fatal("the host did not stop")
		return nil
	}
}

// addonReads returns the next request the host passed to the add-on.
func (h *testHost) addonReads() wire.Request {
	h.t.Helper()
	type result struct {
		req wire.Request
		err error
	}
	got := make(chan result, 1)
	go func() {
		payload, err := wire.ReadFrame(h.from)
		var req wire.Request
		if err == nil {
			err = json.Unmarshal(payload, &req)
		}
		got <- result{req, err}
	}()
	select {
	case r := <-got:
		if r.err != nil {
			h.t.Fatalf("the add-on could not read a request: %v", r.err)
		}
		return r.req
	case <-time.After(5 * time.Second):
		h.t.Fatal("no request reached the add-on")
		return wire.Request{}
	}
}

func (h *testHost) addonWrites(v any) {
	h.t.Helper()
	payload, err := json.Marshal(v)
	if err != nil {
		h.t.Fatal(err)
	}
	if err := wire.WriteFrame(h.toHost, payload); err != nil {
		h.t.Fatalf("the add-on could not write: %v", err)
	}
}

// testClient is one sully connected to the host's socket.
type testClient struct {
	t    *testing.T
	conn net.Conn
}

func (h *testHost) dial() *testClient {
	h.t.Helper()
	conn, err := net.Dial("unix", h.socket)
	if err != nil {
		h.t.Fatalf("connect to the host: %v", err)
	}
	h.t.Cleanup(func() { _ = conn.Close() })
	return &testClient{t: h.t, conn: conn}
}

func (c *testClient) send(v any) {
	c.t.Helper()
	payload, err := json.Marshal(v)
	if err != nil {
		c.t.Fatal(err)
	}
	if err := wire.WriteFrame(c.conn, payload); err != nil {
		c.t.Fatalf("send: %v", err)
	}
}

func (c *testClient) read() (wire.Envelope, error) {
	_ = c.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	payload, err := wire.ReadFrame(c.conn)
	if err != nil {
		return wire.Envelope{}, err
	}
	var env wire.Envelope
	return env, json.Unmarshal(payload, &env)
}

func (c *testClient) mustRead() wire.Envelope {
	c.t.Helper()
	env, err := c.read()
	if err != nil {
		c.t.Fatalf("read: %v", err)
	}
	return env
}

// quiet fails the test if anything arrives within a short while.
func (c *testClient) quiet() {
	c.t.Helper()
	_ = c.conn.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
	if payload, err := wire.ReadFrame(c.conn); err == nil {
		c.t.Fatalf("got a message that should not have been passed on: %s", payload)
	}
}

func okReply(id uint64, result string) wire.Reply {
	return wire.Reply{ID: id, OK: true, Result: json.RawMessage(result)}
}

func TestHostRelaysEachAnswerToTheSullyThatAsked(t *testing.T) {
	h := startHost(t)
	first, second := h.dial(), h.dial()

	// Both use the same id, as two separate programs would.
	first.send(wire.Request{ID: 1, Op: wire.OpFolders, Args: json.RawMessage(`{"account":"account1"}`)})
	a := h.addonReads()
	second.send(wire.Request{ID: 1, Op: wire.OpAccounts})
	b := h.addonReads()
	if a.ID == b.ID {
		t.Fatalf("both requests reached the add-on with id %d", a.ID)
	}
	if a.Op != wire.OpFolders || string(a.Args) != `{"account":"account1"}` || b.Op != wire.OpAccounts {
		t.Errorf("requests were changed on the way: %+v, %+v", a, b)
	}

	// Answer in the other order.
	h.addonWrites(okReply(b.ID, `{"who":"second"}`))
	h.addonWrites(okReply(a.ID, `{"who":"first"}`))
	if got := first.mustRead(); got.ID == nil || *got.ID != 1 || !got.OK || string(got.Result) != `{"who":"first"}` {
		t.Errorf("the first sully got %+v", got)
	}
	if got := second.mustRead(); got.ID == nil || *got.ID != 1 || !got.OK || string(got.Result) != `{"who":"second"}` {
		t.Errorf("the second sully got %+v", got)
	}

	// An error answer comes back as one.
	first.send(wire.Request{ID: 7, Op: wire.OpGet, Args: json.RawMessage(`{"account":"account1","path":"INBOX","id":"x@example.com"}`)})
	c := h.addonReads()
	h.addonWrites(wire.Reply{ID: c.ID, Error: &wire.Error{Code: wire.CodeNotFound, Message: "gone"}})
	got := first.mustRead()
	if got.ID == nil || *got.ID != 7 || got.OK || got.Error == nil || got.Error.Code != wire.CodeNotFound {
		t.Errorf("got %+v", got)
	}
}

func TestHostTellsEverySullyAboutNewMail(t *testing.T) {
	h := startHost(t)
	clients := []*testClient{h.dial(), h.dial(), h.dial()}
	// Make sure all three are known to the host before the event is sent.
	for i, c := range clients {
		c.send(wire.Request{ID: uint64(i), Op: wire.OpPing})
		h.addonWrites(okReply(h.addonReads().ID, `{}`))
		c.mustRead()
	}
	h.addonWrites(wire.Event{Event: wire.EventNewMail, Data: json.RawMessage(`{"account":"account1","path":"INBOX","count":2}`)})
	for i, c := range clients {
		got := c.mustRead()
		if got.Event != wire.EventNewMail || got.ID != nil {
			t.Errorf("client %d got %+v", i, got)
		}
		var data wire.NewMailData
		if err := json.Unmarshal(got.Data, &data); err != nil || data.Account != "account1" || data.Path != "INBOX" || data.Count != 2 {
			t.Errorf("client %d got data %s", i, got.Data)
		}
	}
	h.addonWrites(wire.Event{Event: wire.EventMoved, Data: json.RawMessage(`{"account":"account1","to":"2026/12","count":1}`)})
	for i, c := range clients {
		if got := c.mustRead(); got.Event != wire.EventMoved {
			t.Errorf("client %d got %+v", i, got)
		}
	}
	// An event sully does not know is not passed on: the next thing to arrive is the one after it.
	h.addonWrites(wire.Event{Event: "deleted", Data: json.RawMessage(`{}`)})
	h.addonWrites(wire.Event{Event: wire.EventNewMail, Data: json.RawMessage(`{"count":1}`)})
	for i, c := range clients {
		if got := c.mustRead(); got.Event != wire.EventNewMail {
			t.Errorf("client %d got %+v", i, got)
		}
	}
	clients[1].quiet()
}

func TestHostRefusesRequestsThatAreNotOnTheList(t *testing.T) {
	h := startHost(t)
	c := h.dial()
	refused := []struct {
		req  wire.Request
		code string
	}{
		{wire.Request{ID: 1, Op: "delete", Args: json.RawMessage(`{"ids":["a@example.com"]}`)}, wire.CodeUnknownOp},
		{wire.Request{ID: 2, Op: "send"}, wire.CodeUnknownOp},
		{wire.Request{ID: 3, Op: "archive"}, wire.CodeUnknownOp},
		{wire.Request{ID: 4, Op: "update"}, wire.CodeUnknownOp},
		{wire.Request{ID: 5, Op: ""}, wire.CodeUnknownOp},
		{wire.Request{ID: 6, Op: "MOVE"}, wire.CodeUnknownOp},
		// The two requests that changed mail until 0.2.0, refused even when well formed, so an add-on
		// from 0.1.1, which could still obey them, never gets one.
		{wire.Request{ID: 7, Op: "move", Args: json.RawMessage(`{"account":"account1","from":"INBOX","to":"2026/12","ids":["a@example.com"]}`)}, wire.CodeUnknownOp},
		{wire.Request{ID: 8, Op: "move", Args: json.RawMessage(`{"account":"account1","from":"2026/12","to":"INBOX","ids":["a@example.com"],"restore":true}`)}, wire.CodeUnknownOp},
		{wire.Request{ID: 9, Op: "ensure_folder", Args: json.RawMessage(`{"account":"account1","path":"2026/12"}`)}, wire.CodeUnknownOp},
		{wire.Request{ID: 10, Op: wire.OpList, Args: json.RawMessage(`[1]`)}, wire.CodeBadRequest},
	}
	for _, r := range refused {
		c.send(r.req)
		got := c.mustRead()
		if got.ID == nil || *got.ID != r.req.ID || got.OK || got.Error == nil || got.Error.Code != r.code {
			t.Errorf("%q: got %+v, want the error %s", r.req.Op, got, r.code)
		}
	}
	// None of them reached Thunderbird: the next thing the add-on sees is this ping.
	c.send(wire.Request{ID: 99, Op: wire.OpPing})
	if got := h.addonReads(); got.Op != wire.OpPing {
		t.Errorf("the add-on received %q; a refused request got through", got.Op)
	}
}

func TestHostSurvivesAClientThatLeaves(t *testing.T) {
	h := startHost(t)
	leaving, staying := h.dial(), h.dial()
	leaving.send(wire.Request{ID: 1, Op: wire.OpAccounts})
	asked := h.addonReads()
	_ = leaving.conn.Close()

	staying.send(wire.Request{ID: 2, Op: wire.OpPing})
	ping := h.addonReads()
	// The answer for the client that left goes nowhere and harms nothing.
	h.addonWrites(okReply(asked.ID, `{"accounts":[]}`))
	h.addonWrites(okReply(ping.ID, `{"protocol":1}`))
	if got := staying.mustRead(); got.ID == nil || *got.ID != 2 || string(got.Result) != `{"protocol":1}` {
		t.Errorf("got %+v", got)
	}
	// Neither does an answer nobody asked for, or something that is not JSON.
	h.addonWrites(okReply(424242, `{}`))
	if err := wire.WriteFrame(h.toHost, []byte(`not json`)); err != nil {
		t.Fatal(err)
	}
	if err := wire.WriteFrame(h.toHost, []byte(`{"neither":"reply nor event"}`)); err != nil {
		t.Fatal(err)
	}
	staying.quiet()
	staying.send(wire.Request{ID: 3, Op: wire.OpPing})
	h.addonWrites(okReply(h.addonReads().ID, `{}`))
	if got := staying.mustRead(); got.ID == nil || *got.ID != 3 {
		t.Errorf("got %+v", got)
	}
}

func rawHeader(size uint32) []byte {
	var head [4]byte
	binary.NativeEndian.PutUint32(head[:], size)
	return head[:]
}

func TestHostRefusesOversizedFrames(t *testing.T) {
	h := startHost(t)

	t.Run("from sully: the connection is closed", func(t *testing.T) {
		c := h.dial()
		if _, err := c.conn.Write(rawHeader(wire.FrameLimit + 1)); err != nil {
			t.Fatal(err)
		}
		if _, err := c.read(); err == nil {
			t.Error("the connection stayed open after an oversized message")
		}
	})

	t.Run("from sully: not a request", func(t *testing.T) {
		c := h.dial()
		if err := wire.WriteFrame(c.conn, []byte(`[1,2,3]`)); err != nil {
			t.Fatal(err)
		}
		if _, err := c.read(); err == nil {
			t.Error("the connection stayed open after something that was not a request")
		}
	})

	t.Run("from the add-on: skipped, and the host carries on", func(t *testing.T) {
		c := h.dial()
		c.send(wire.Request{ID: 1, Op: wire.OpPing})
		first := h.addonReads()
		go func() {
			_, _ = h.toHost.Write(rawHeader(wire.FrameLimit + 5))
			_, _ = h.toHost.Write(make([]byte, wire.FrameLimit+5))
			payload, _ := json.Marshal(okReply(first.ID, `{"protocol":1}`))
			_ = wire.WriteFrame(h.toHost, payload)
		}()
		if got := c.mustRead(); got.ID == nil || *got.ID != 1 || !got.OK {
			t.Errorf("got %+v", got)
		}
		if !strings.Contains(h.log.String(), "over the limit") {
			t.Errorf("the log does not mention the dropped message:\n%s", h.log.String())
		}
	})
}

func TestHostStopsWhenThunderbirdClosesIt(t *testing.T) {
	h := startHost(t)
	c := h.dial()
	c.send(wire.Request{ID: 1, Op: wire.OpPing})
	h.addonReads()

	_ = h.toHost.Close() // Thunderbird closed the add-on's port, or quit
	if err := h.wait(); err != nil {
		t.Errorf("RunHost returned %v, want nil", err)
	}
	if _, err := c.read(); err == nil {
		t.Error("a connected sully was not told the host stopped")
	}
	if _, err := os.Lstat(h.socket); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the socket was left behind: %v", err)
	}
	if _, err := net.Dial("unix", h.socket); err == nil {
		t.Error("the stopped host still accepts connections")
	}
}

func TestHostStopsWhenAsked(t *testing.T) {
	h := startHost(t)
	c := h.dial()
	h.cancel()
	if err := h.wait(); !errors.Is(err, context.Canceled) {
		t.Errorf("RunHost returned %v, want context.Canceled", err)
	}
	if _, err := c.read(); err == nil {
		t.Error("a connected sully was not disconnected")
	}
}

func TestHostReportsABrokenPipeFromThunderbird(t *testing.T) {
	h := startHost(t)
	_ = h.toHost.CloseWithError(errors.New("the pipe broke"))
	if err := h.wait(); err == nil || !strings.Contains(err.Error(), "read from Thunderbird") {
		t.Errorf("RunHost returned %v", err)
	}
}

func TestHostSocketIsPrivate(t *testing.T) {
	h := startHost(t)
	dir, err := os.Stat(filepath.Dir(h.socket))
	if err != nil {
		t.Fatal(err)
	}
	if dir.Mode().Perm() != 0o700 {
		t.Errorf("the socket's folder has mode %v, want 0700", dir.Mode().Perm())
	}
	sock, err := os.Lstat(h.socket)
	if err != nil {
		t.Fatal(err)
	}
	if sock.Mode().Perm() != 0o600 {
		t.Errorf("the socket has mode %v, want 0600", sock.Mode().Perm())
	}
}

func TestHostTightensItsOwnFolder(t *testing.T) {
	dir := filepath.Join(shortDir(t), "sully")
	if err := os.MkdirAll(dir, 0o755); err != nil { // #nosec G301 -- deliberately too open, to see it tightened
		t.Fatal(err)
	}
	h := startHostAt(t, filepath.Join(dir, "tb.sock"))
	fi, err := os.Stat(filepath.Dir(h.socket))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o700 {
		t.Errorf("mode %v, want 0700", fi.Mode().Perm())
	}
}

func TestNewestHostWins(t *testing.T) {
	old := startHost(t)
	stale := old.dial()
	newer := startHostAt(t, old.socket)

	c := newer.dial()
	c.send(wire.Request{ID: 1, Op: wire.OpPing})
	newer.addonWrites(okReply(newer.addonReads().ID, `{"protocol":1}`))
	if got := c.mustRead(); !got.OK {
		t.Errorf("the newer host did not answer: %+v", got)
	}
	// The connection made before still reaches the old host.
	stale.send(wire.Request{ID: 5, Op: wire.OpPing})
	old.addonWrites(okReply(old.addonReads().ID, `{}`))
	if got := stale.mustRead(); got.ID == nil || *got.ID != 5 {
		t.Errorf("got %+v", got)
	}

	// When the old host stops it must leave the newer host's socket alone.
	_ = old.toHost.Close()
	if err := old.wait(); err != nil {
		t.Fatal(err)
	}
	again := newer.dial()
	again.send(wire.Request{ID: 2, Op: wire.OpPing})
	if got := newer.addonReads(); got.Op != wire.OpPing {
		t.Errorf("got %+v", got)
	}
}

func TestHostRefusesABadSocketPath(t *testing.T) {
	dir := shortDir(t)
	inTheWay := filepath.Join(dir, "tb.sock")
	if err := os.WriteFile(inTheWay, []byte("not a socket"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct{ socket, want string }{
		"a file in the way": {inTheWay, "not a socket"},
		"too long":          {filepath.Join(dir, strings.Repeat("x", 120), "tb.sock"), "too long"},
		"not a full path":   {"tb.sock", "full path"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := RunHost(context.Background(), strings.NewReader(""), io.Discard, HostOptions{Socket: tc.socket})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want one that says %q", err, tc.want)
			}
		})
	}
	if got, err := os.ReadFile(inTheWay); err != nil || string(got) != "not a socket" {
		t.Errorf("the file in the way was touched: %q, %v", got, err)
	}
}

func TestHostWritesNothingButFramesToThunderbird(t *testing.T) {
	// Whatever the host puts on stdout must be a frame: Thunderbird closes the port otherwise.
	h := startHost(t)
	c := h.dial()
	c.send(wire.Request{ID: 1, Op: "delete"}) // refused: must write nothing
	c.mustRead()
	c.send(wire.Request{ID: 2, Op: wire.OpAccounts})
	got := h.addonReads()
	if got.Op != wire.OpAccounts || got.Args != nil {
		t.Errorf("got %+v", got)
	}
}

func TestIsHostInvocation(t *testing.T) {
	id := addon.ID()
	cases := []struct {
		args []string
		want bool
	}{
		{[]string{"/home/dana/.mozilla/native-messaging-hosts/sully.json", id}, true},
		{[]string{"/Users/dana/Library/Mozilla/NativeMessagingHosts/sully.json", id}, true},
		{nil, false},
		{[]string{"sync"}, false},
		{[]string{"watch", "--once"}, false},
		{[]string{"/home/dana/.mozilla/native-messaging-hosts/sully.json"}, false},
		{[]string{"/home/dana/.mozilla/native-messaging-hosts/sully.json", "someone-else@example.org"}, false},
		{[]string{"/home/dana/.mozilla/native-messaging-hosts/other.json", id}, false},
		{[]string{"/home/dana/.mozilla/native-messaging-hosts/sully.json", id, "extra"}, false},
		{[]string{"find", id}, false},
	}
	for _, tc := range cases {
		if got := IsHostInvocation(tc.args); got != tc.want {
			t.Errorf("IsHostInvocation(%q) = %v, want %v", tc.args, got, tc.want)
		}
	}
}

type fakeDir struct{ os.FileInfo }

func (fakeDir) IsDir() bool { return true }

func TestSocketPlaces(t *testing.T) {
	env := func(pairs ...string) func(string) string {
		return func(key string) string {
			for i := 0; i+1 < len(pairs); i += 2 {
				if pairs[i] == key {
					return pairs[i+1]
				}
			}
			return ""
		}
	}
	noRun := func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }
	hasRun := func(path string) (os.FileInfo, error) {
		if path == "/run/user/1000" {
			return fakeDir{}, nil
		}
		return nil, os.ErrNotExist
	}
	cases := []struct {
		name string
		p    places
		want []string
	}{
		{"mac", places{goos: "darwin", home: "/Users/dana", getenv: env(), stat: noRun},
			[]string{"/Users/dana/Library/Application Support/sully/tb.sock"}},
		{"mac ignores XDG_RUNTIME_DIR", places{goos: "darwin", home: "/Users/dana", getenv: env("XDG_RUNTIME_DIR", "/run/user/501"), stat: noRun},
			[]string{"/Users/dana/Library/Application Support/sully/tb.sock"}},
		{"linux with a runtime folder", places{goos: "linux", home: "/home/dana", uid: 1000, getenv: env("XDG_RUNTIME_DIR", "/run/user/1000"), stat: hasRun},
			[]string{"/run/user/1000/sully/tb.sock", "/home/dana/.local/state/sully/tb.sock"}},
		{"linux without one", places{goos: "linux", home: "/home/dana", uid: 1000, getenv: env(), stat: noRun},
			[]string{"/home/dana/.local/state/sully/tb.sock"}},
		{"linux without the variable, but the folder is there", places{goos: "linux", home: "/home/dana", uid: 1000, getenv: env(), stat: hasRun},
			[]string{"/home/dana/.local/state/sully/tb.sock", "/run/user/1000/sully/tb.sock"}},
		{"linux with XDG_STATE_HOME", places{goos: "linux", home: "/home/dana", uid: 1000, getenv: env("XDG_STATE_HOME", "/state"), stat: noRun},
			[]string{"/state/sully/tb.sock"}},
		{"the override wins", places{goos: "linux", home: "/home/dana", uid: 1000, getenv: env(SocketEnv, "/tmp/x.sock", "XDG_RUNTIME_DIR", "/run/user/1000"), stat: hasRun},
			[]string{"/tmp/x.sock"}},
	}
	for _, tc := range cases {
		if got := tc.p.sockets(); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}

	t.Setenv(SocketEnv, "/tmp/sully-test/tb.sock")
	if got, err := DefaultSocket(); err != nil || got != "/tmp/sully-test/tb.sock" {
		t.Errorf("DefaultSocket() = %q, %v", got, err)
	}
}
