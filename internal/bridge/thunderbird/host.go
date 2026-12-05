package thunderbird

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	addon "github.com/agentic-incubator/sully/bridges/thunderbird"
	"github.com/agentic-incubator/sully/internal/bridge/thunderbird/wire"
)

// The host is the middle of three parts:
//
//	Thunderbird add-on  <-- stdin/stdout -->  host (this file)  <-- unix socket -->  sully
//
// Thunderbird starts the host when the add-on connects, and stops it by closing its stdin. The
// host passes requests from sully to the add-on and answers back, and tells every connected sully
// about new mail. It keeps nothing: no mail text is logged or written anywhere.
//
// The host checks every request against the same fixed list the add-on uses (wire.Check), so a
// request for anything but the eight operations never reaches Thunderbird.

// HostOptions configures RunHost.
type HostOptions struct {
	// Socket is where the host listens. "" means DefaultSocket().
	Socket string
	// Log receives one line per notable event (a client that was dropped, a frame that was
	// refused). It never receives mail text. nil means no log. It must not be the host's stdout:
	// Thunderbird reads that.
	Log io.Writer
}

const (
	hostMaxClients   = 32
	hostClientQueue  = 256
	hostWriteTimeout = 10 * time.Second
)

// IsHostInvocation reports whether sully was started by Thunderbird as the native-messaging host.
// Thunderbird runs the program named in the host's manifest with two arguments: the path of that
// manifest and the id of the add-on that connected. args is os.Args[1:].
//
// The command line must check this before anything else and then call RunHost with os.Stdin and
// os.Stdout, printing nothing else to stdout.
func IsHostInvocation(args []string) bool {
	return len(args) == 2 && filepath.Base(args[0]) == addon.HostName+".json" && args[1] == addon.ID()
}

type hostPending struct {
	client *hostClient
	id     uint64 // the id the client used
}

type hostClient struct {
	conn net.Conn
	send chan []byte
	done chan struct{}
	once sync.Once
}

func (c *hostClient) close() {
	c.once.Do(func() {
		close(c.done)
		_ = c.conn.Close()
	})
}

// enqueue hands a frame to the client's writer. A client that does not read is dropped rather
// than allowed to hold everyone else up.
func (c *hostClient) enqueue(frame []byte) {
	select {
	case c.send <- frame:
	case <-c.done:
	default:
		c.close()
	}
}

func (c *hostClient) reply(r wire.Reply) {
	if frame, err := json.Marshal(r); err == nil && len(frame) <= wire.FrameLimit {
		c.enqueue(frame)
	}
}

type host struct {
	out   io.Writer
	outMu sync.Mutex
	log   io.Writer
	logMu sync.Mutex

	mu      sync.Mutex
	nextID  uint64
	pending map[uint64]hostPending
	clients map[*hostClient]struct{}
	closing bool
	wg      sync.WaitGroup
}

func (h *host) logf(format string, args ...any) {
	if h.log == nil {
		return
	}
	h.logMu.Lock()
	defer h.logMu.Unlock()
	_, _ = fmt.Fprintf(h.log, "sully host: "+format+"\n", args...)
}

// RunHost runs the native-messaging host until Thunderbird closes in (returns nil), ctx ends
// (returns its error) or the connection to Thunderbird breaks.
func RunHost(ctx context.Context, in io.Reader, out io.Writer, o HostOptions) error {
	path := o.Socket
	if path == "" {
		var err error
		if path, err = DefaultSocket(); err != nil {
			return err
		}
	}
	ln, cleanup, err := listenPrivate(ctx, path)
	if err != nil {
		return err
	}
	h := &host{out: out, log: o.Log, pending: map[uint64]hostPending{}, clients: map[*hostClient]struct{}{}}
	h.logf("listening on %s", path)

	fromAddon := make(chan error, 1)
	go func() { fromAddon <- h.readAddon(in) }()
	h.wg.Add(1)
	go h.accept(ln)

	select {
	case err = <-fromAddon:
	case <-ctx.Done():
		err = ctx.Err()
	}
	_ = ln.Close()
	h.mu.Lock()
	h.closing = true
	for c := range h.clients {
		c.close()
	}
	h.mu.Unlock()
	h.wg.Wait()
	cleanup()
	return err
}

// listenPrivate opens the socket in a folder only this person can enter. A socket left by an
// earlier host is replaced: the newest host is the one Thunderbird is talking to.
func listenPrivate(ctx context.Context, path string) (net.Listener, func(), error) {
	if err := checkSocketPath(path); err != nil {
		return nil, nil, err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, nil, fmt.Errorf("create the folder for sully's Thunderbird socket: %w", err)
	}
	if filepath.Base(dir) == "sully" {
		// sully's own folder: close it to everyone else even if it was made more open before.
		if err := os.Chmod(dir, 0o700); err != nil { // #nosec G302 -- a folder needs the x bit; 0700 is owner-only
			return nil, nil, fmt.Errorf("make %s private: %w", dir, err)
		}
	}
	if fi, err := os.Lstat(path); err == nil {
		if fi.Mode()&os.ModeSocket == 0 {
			return nil, nil, fmt.Errorf("%s is in the way and is not a socket; move it away or set %s to another path", path, SocketEnv)
		}
		if err := os.Remove(path); err != nil {
			return nil, nil, fmt.Errorf("replace the old socket %s: %w", path, err)
		}
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "unix", path)
	if err != nil {
		return nil, nil, fmt.Errorf("listen on %s: %w", path, err)
	}
	if ul, ok := ln.(*net.UnixListener); ok {
		ul.SetUnlinkOnClose(false) // removed below, and only if it is still ours
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		return nil, nil, fmt.Errorf("make %s private: %w", path, err)
	}
	mine, err := os.Lstat(path)
	if err != nil {
		_ = ln.Close()
		return nil, nil, err
	}
	cleanup := func() {
		if now, err := os.Lstat(path); err == nil && os.SameFile(mine, now) {
			_ = os.Remove(path)
		}
	}
	return ln, cleanup, nil
}

// readAddon reads what Thunderbird sends: answers, which go back to the sully that asked, and
// events, which go to every connected sully.
func (h *host) readAddon(in io.Reader) error {
	for {
		payload, err := wire.ReadFrameSkipping(in)
		var tooLarge *wire.TooLargeError
		switch {
		case errors.As(err, &tooLarge) && tooLarge.Skipped:
			h.logf("dropped a message of %d bytes from the add-on: over the limit", tooLarge.Size)
			continue
		case errors.Is(err, io.EOF):
			return nil // Thunderbird closed the add-on's connection, or quit
		case err != nil:
			return fmt.Errorf("read from Thunderbird: %w", err)
		}
		var env wire.Envelope
		if err := json.Unmarshal(payload, &env); err != nil {
			h.logf("dropped a message from the add-on that was not valid JSON")
			continue
		}
		switch {
		case env.Event != "":
			h.broadcast(env)
		case env.ID != nil:
			h.deliver(*env.ID, env)
		}
	}
}

func (h *host) broadcast(env wire.Envelope) {
	if !wire.KnownEvent(env.Event) {
		return
	}
	frame, err := json.Marshal(wire.Event{Event: env.Event, Data: env.Data})
	if err != nil {
		return
	}
	h.mu.Lock()
	clients := make([]*hostClient, 0, len(h.clients))
	for c := range h.clients {
		clients = append(clients, c)
	}
	h.mu.Unlock()
	for _, c := range clients {
		c.enqueue(frame)
	}
}

func (h *host) deliver(id uint64, env wire.Envelope) {
	h.mu.Lock()
	p, ok := h.pending[id]
	delete(h.pending, id)
	h.mu.Unlock()
	if !ok {
		return // the sully that asked has gone
	}
	reply := wire.Reply{ID: p.id, OK: env.OK, Result: env.Result, Error: env.Error}
	if !reply.OK && reply.Error == nil {
		reply.Error = &wire.Error{Code: wire.CodeFailed, Message: "The add-on answered without saying what went wrong."}
	}
	p.client.reply(reply)
}

func (h *host) accept(ln net.Listener) {
	defer h.wg.Done()
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		c := &hostClient{conn: conn, send: make(chan []byte, hostClientQueue), done: make(chan struct{})}
		h.mu.Lock()
		closing, full := h.closing, len(h.clients) >= hostMaxClients
		if !closing && !full {
			h.clients[c] = struct{}{}
		}
		h.mu.Unlock()
		if closing {
			_ = conn.Close()
			return
		}
		if full {
			h.logf("refused a connection: too many are open")
			_ = conn.Close()
			continue
		}
		h.wg.Add(2)
		go h.writeClient(c)
		go h.readClient(c)
	}
}

func (h *host) writeClient(c *hostClient) {
	defer h.wg.Done()
	for {
		select {
		case frame := <-c.send:
			_ = c.conn.SetWriteDeadline(time.Now().Add(hostWriteTimeout))
			if err := wire.WriteFrame(c.conn, frame); err != nil {
				c.close()
				return
			}
		case <-c.done:
			return
		}
	}
}

// readClient reads one sully's requests, checks each against the fixed list and passes it on under
// an id of the host's own, so that two sullys can never receive each other's answers.
func (h *host) readClient(c *hostClient) {
	defer h.wg.Done()
	defer h.forget(c)
	for {
		payload, err := wire.ReadFrame(c.conn)
		if err != nil {
			var tooLarge *wire.TooLargeError
			if errors.As(err, &tooLarge) {
				h.logf("closed a connection that sent a message of %d bytes: over the limit", tooLarge.Size)
			}
			return
		}
		var req wire.Request
		if err := json.Unmarshal(payload, &req); err != nil {
			h.logf("closed a connection that sent something that was not a request")
			return
		}
		if problem := wire.Check(req.Op, req.Args); problem != nil {
			c.reply(wire.Reply{ID: req.ID, Error: problem})
			continue
		}
		h.mu.Lock()
		h.nextID++
		id := h.nextID
		h.pending[id] = hostPending{client: c, id: req.ID}
		h.mu.Unlock()

		frame, err := json.Marshal(wire.Request{ID: id, Op: req.Op, Args: req.Args})
		if err == nil {
			err = h.writeAddon(frame)
		}
		if err != nil {
			h.mu.Lock()
			delete(h.pending, id)
			h.mu.Unlock()
			var tooLarge *wire.TooLargeError
			if errors.As(err, &tooLarge) {
				c.reply(wire.Reply{ID: req.ID, Error: &wire.Error{Code: wire.CodeTooLarge, Message: "The request was too big to send to Thunderbird."}})
				continue
			}
			c.reply(wire.Reply{ID: req.ID, Error: &wire.Error{Code: wire.CodeFailed, Message: "The connection to Thunderbird broke."}})
			return
		}
	}
}

func (h *host) writeAddon(frame []byte) error {
	h.outMu.Lock()
	defer h.outMu.Unlock()
	return wire.WriteFrame(h.out, frame)
}

// forget drops a client and every request of its that is still waiting for an answer.
func (h *host) forget(c *hostClient) {
	c.close()
	h.mu.Lock()
	delete(h.clients, c)
	for id, p := range h.pending {
		if p.client == c {
			delete(h.pending, id)
		}
	}
	h.mu.Unlock()
}
