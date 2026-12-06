// Package thunderbird is sully's bridge to Thunderbird, on macOS and Linux.
//
// Thunderbird has no file sully could read safely and no scripting door, so sully works through a
// small companion add-on (bridges/thunderbird). Three parts talk in a line:
//
//	Thunderbird add-on  <-- stdin/stdout -->  sully host  <-- unix socket -->  sully (this package)
//
// The add-on answers eight fixed requests. Six only read; the other two create a month folder and
// move mail into a folder. There is no request to send, delete, flag, tag or mark mail, and the
// add-on does not hold the permissions for any of that. The same list is checked three times: here,
// in the host (wire.Check) and in the add-on.
//
// Thunderbird must be open for anything to work: the add-on lives inside it.
//
// UNVERIFIED: this bridge is tested against a stand-in add-on (thunderbirdtest) that answers like
// the real one, never against a running Thunderbird. Each point that still needs a hands-on trial
// carries a comment starting "UNVERIFIED:".
package thunderbird

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/thunderbird/wire"
)

// Defaults for Options.
const (
	DefaultTimeout      = 5 * time.Minute
	DefaultOverlap      = 48 * time.Hour
	DefaultHeaderWindow = 30 * 24 * time.Hour
)

// Errors of this bridge beyond the ones in package bridge.
//
// Each is also the error of the same name in package bridge (errors.Is says so): Thunderbird cannot
// do what was asked, and asking again will not change that. Code that knows only package bridge, such
// as the filer, goes by bridge.ErrRefused and bridge.ErrCopiedNotMoved: it asks once and not again,
// and it does not take either for a closed Thunderbird or a missing permission. Both also still count
// as bridge.ErrUnsupported, as they did before those two names existed.
var (
	// ErrCopiedNotMoved means Thunderbird copied a message instead of moving it: it is now in both
	// folders. Thunderbird does that when the server will not let the original go. Moving it again
	// would only make another copy.
	//
	// UNVERIFIED: "another copy" has not been seen with a real Thunderbird; the stand-in add-on
	// keeps one copy however often it is asked.
	ErrCopiedNotMoved error = &cannotError{text: "the message was copied instead of moved, so it is now in both folders", kind: bridge.ErrCopiedNotMoved}
	// ErrRefused means the add-on's own rules refused the request: for example a move into Trash.
	// The rules are fixed, so the same request is refused every time.
	ErrRefused error = &cannotError{text: "refused by sully's rules for Thunderbird", kind: bridge.ErrRefused}
)

// cannotError is an error of this bridge that is also one of package bridge's (kind) and a
// bridge.ErrUnsupported, without those errors' words: the text says what happened here.
type cannotError struct {
	text string
	kind error
}

func (e *cannotError) Error() string { return e.text }

// Is makes errors.Is(err, bridge.ErrRefused) or errors.Is(err, bridge.ErrCopiedNotMoved) true for
// the error of that kind, and for nothing else.
func (e *cannotError) Is(target error) bool { return target == e.kind }

func (e *cannotError) Unwrap() error { return bridge.ErrUnsupported }

// Options configures the bridge. The zero value works.
type Options struct {
	// Socket is the host's socket. "" means the default places (see DefaultSocket).
	Socket string
	// Timeout is how long one request may take. 0 means DefaultTimeout.
	Timeout time.Duration
	// Dial opens the connection to the host. nil means a unix socket connection.
	Dial func(ctx context.Context, socket string) (net.Conn, error)

	// Overlap is how far back each later read of an account looks again, by message date, so that
	// mail which arrived late is not missed. 0 means DefaultOverlap.
	Overlap time.Duration
	// HeaderWindow limits the extra look at a new message's header lines (mailing list,
	// unsubscribe, reply threading) to mail this recent when an account is first read. 0 means
	// DefaultHeaderWindow.
	HeaderWindow time.Duration
	// Now is the clock. nil means time.Now.
	Now func() time.Time
}

// Bridge talks to Thunderbird through the companion add-on. It is safe for use by several
// goroutines; they share one connection.
type Bridge struct {
	o      Options
	places places // where things are on this computer; tests replace it

	mu   sync.Mutex
	c    *conn
	subs map[chan struct{}]struct{}

	lookPath func(string) (string, error) // exec.LookPath; tests replace it
	retry    time.Duration                // the first pause before NewMail tries to connect again
}

// New returns a bridge. It does not connect: the first call does, so sully can start while
// Thunderbird is still closed.
func New(o Options) (*Bridge, error) {
	if o.Timeout < 0 || o.Overlap < 0 || o.HeaderWindow < 0 {
		return nil, errors.New("thunderbird: Timeout, Overlap and HeaderWindow must not be negative")
	}
	if o.Timeout == 0 {
		o.Timeout = DefaultTimeout
	}
	if o.Overlap == 0 {
		o.Overlap = DefaultOverlap
	}
	if o.HeaderWindow == 0 {
		o.HeaderWindow = DefaultHeaderWindow
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Dial == nil {
		o.Dial = func(ctx context.Context, socket string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		}
	}
	b := &Bridge{o: o, subs: map[chan struct{}]struct{}{}, lookPath: lookPath, retry: time.Second}
	p, err := realPlaces()
	if err != nil {
		if o.Socket == "" {
			return nil, err
		}
		// With a socket given, the home folder is only needed by Doctor, which then says so.
		p = places{goos: runtime.GOOS, getenv: os.Getenv, uid: os.Getuid(), stat: os.Stat}
	}
	b.places = p
	return b, nil
}

// Close drops the connection to the host. The bridge can be used again afterwards; the next call
// reconnects.
func (b *Bridge) Close() error {
	b.mu.Lock()
	c := b.c
	b.c = nil
	b.mu.Unlock()
	if c != nil {
		c.close()
	}
	return nil
}

// Client returns bridge.ClientThunderbird.
func (b *Bridge) Client() string { return bridge.ClientThunderbird }

// ClientLink returns a link that opens the message in Thunderbird: "mid:" followed by the
// Message-ID, as in RFC 2392. It is handed to Thunderbird as an argument: thunderbird 'mid:...'.
//
// UNVERIFIED: Thunderbird's source accepts this form on its command line. On macOS the "mid"
// scheme is not registered with the system, so whoever opens the link must hand it to Thunderbird
// itself (open -a Thunderbird 'mid:...'); which command works there has not been tried.
func (b *Bridge) ClientLink(messageID string) string {
	id := bridge.CleanMessageID(messageID)
	if id == "" {
		return ""
	}
	// Thunderbird percent-decodes what follows "mid:". "@" and the usual id characters stay as
	// they are; everything else is escaped.
	return "mid:" + strings.ReplaceAll(url.PathEscape(id), "%40", "@")
}

// ---- the connection ----

// conn is one connection to the host, shared by every request in flight.
type conn struct {
	nc      net.Conn
	writeMu sync.Mutex

	mu      sync.Mutex
	next    uint64
	pending map[uint64]chan wire.Reply
	done    chan struct{}
	once    sync.Once
	onEvent func(wire.Event)
}

func newConn(nc net.Conn, onEvent func(wire.Event)) *conn {
	c := &conn{nc: nc, pending: map[uint64]chan wire.Reply{}, done: make(chan struct{}), onEvent: onEvent}
	go c.read()
	return c
}

func (c *conn) close() {
	c.once.Do(func() {
		close(c.done)
		_ = c.nc.Close()
	})
}

func (c *conn) alive() bool {
	select {
	case <-c.done:
		return false
	default:
		return true
	}
}

func (c *conn) read() {
	defer c.close()
	for {
		payload, err := wire.ReadFrame(c.nc)
		if err != nil {
			return
		}
		var env wire.Envelope
		if err := json.Unmarshal(payload, &env); err != nil {
			return // not the host sully expects
		}
		switch {
		case env.Event != "":
			if c.onEvent != nil {
				c.onEvent(wire.Event{Event: env.Event, Data: env.Data})
			}
		case env.ID != nil:
			c.mu.Lock()
			ch := c.pending[*env.ID]
			delete(c.pending, *env.ID)
			c.mu.Unlock()
			if ch != nil {
				ch <- wire.Reply{ID: *env.ID, OK: env.OK, Result: env.Result, Error: env.Error}
			}
		}
	}
}

// errGone means the connection closed before the answer came.
var errGone = errors.New("the connection to Thunderbird closed")

func (c *conn) roundTrip(ctx context.Context, op string, args json.RawMessage) (wire.Reply, error) {
	ch := make(chan wire.Reply, 1)
	c.mu.Lock()
	c.next++
	id := c.next
	c.pending[id] = ch
	c.mu.Unlock()
	forget := func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}

	frame, err := json.Marshal(wire.Request{ID: id, Op: op, Args: args})
	if err != nil {
		forget()
		return wire.Reply{}, err
	}
	c.writeMu.Lock()
	if deadline, ok := ctx.Deadline(); ok {
		_ = c.nc.SetWriteDeadline(deadline)
	}
	err = wire.WriteFrame(c.nc, frame)
	c.writeMu.Unlock()
	if err != nil {
		forget()
		var tooLarge *wire.TooLargeError
		if errors.As(err, &tooLarge) {
			return wire.Reply{}, err
		}
		c.close()
		return wire.Reply{}, errGone
	}
	select {
	case reply := <-ch:
		return reply, nil
	case <-c.done:
		forget()
		return wire.Reply{}, errGone
	case <-ctx.Done():
		forget()
		return wire.Reply{}, ctx.Err()
	}
}

// sockets lists where the host's socket may be.
func (b *Bridge) sockets() []string {
	if b.o.Socket != "" {
		return []string{b.o.Socket}
	}
	return b.places.sockets()
}

// connect returns the shared connection, opening it when there is none.
func (b *Bridge) connect(ctx context.Context) (*conn, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.c != nil && b.c.alive() {
		return b.c, nil
	}
	b.c = nil
	for _, socket := range b.sockets() {
		nc, err := b.o.Dial(ctx, socket)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			continue
		}
		b.c = newConn(nc, b.event)
		// Whoever waits for new mail should look now: something may have arrived meanwhile.
		//
		// This wake-up is also what covers the moment right after connecting. The connection is
		// open as soon as the system has queued it, a little before the host has taken it up, and
		// the host passes a "new mail" event only to connections it has taken up. An event in
		// that moment is not passed on. Nothing is missed all the same: whoever is woken here
		// asks Thunderbird over this same connection, the host reads that request only after
		// taking the connection up, and so the answer already holds the mail the event was about.
		b.signal()
		return b.c, nil
	}
	return nil, b.whyNotConnected()
}

// whyNotConnected explains a failed connection in words the person can act on.
func (b *Bridge) whyNotConnected() error {
	if b.o.Socket == "" && b.places.home != "" {
		if path, err := NativeManifestPath(b.places.goos, b.places.home); err == nil {
			if _, err := b.places.stat(path); errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("%w: sully is not connected to Thunderbird yet. Run `sully bridge install` and follow its steps", bridge.ErrPermission)
			}
		}
	}
	return fmt.Errorf("%w: sully could not reach Thunderbird. Open Thunderbird and check that the sully add-on is turned on (menu, Add-ons and Themes). `sully doctor` shows what is missing", bridge.ErrClientNotRunning)
}

// call sends one request and decodes its answer into out (which may be nil).
func (b *Bridge) call(ctx context.Context, op string, args, out any) error {
	return b.callWithin(ctx, b.o.Timeout, op, args, out)
}

func (b *Bridge) callWithin(ctx context.Context, timeout time.Duration, op string, args, out any) error {
	if !wire.KnownOp(op) {
		return fmt.Errorf("%w: sully has no request named %q", ErrRefused, op)
	}
	var raw json.RawMessage
	if args != nil {
		var err error
		if raw, err = json.Marshal(args); err != nil {
			return err
		}
	}
	if problem := wire.Check(op, raw); problem != nil {
		return mapError(problem)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var reply wire.Reply
	// A connection that died while idle (Thunderbird was restarted) is only noticed on use: try
	// once more on a fresh one.
	for attempt := 0; ; attempt++ {
		c, err := b.connect(ctx)
		if err != nil {
			return err
		}
		reply, err = c.roundTrip(ctx, op, raw)
		if err == nil {
			break
		}
		if errors.Is(err, errGone) {
			if attempt == 0 && ctx.Err() == nil {
				continue
			}
			return fmt.Errorf("%w: the connection to Thunderbird closed before it answered. Is Thunderbird still open?", bridge.ErrClientNotRunning)
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("the add-on in Thunderbird did not answer within %s: %w", timeout, err)
		}
		return err
	}
	if !reply.OK {
		if reply.Error == nil {
			return errors.New("the add-on in Thunderbird answered without saying what went wrong")
		}
		return mapError(reply.Error)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(reply.Result, out); err != nil {
		return fmt.Errorf("sully could not read the add-on's answer to %q; the add-on and sully may be different versions (`sully doctor` checks): %w", op, err)
	}
	return nil
}

// mapError turns the add-on's error into one of the errors every bridge reports.
func mapError(e *wire.Error) error {
	switch e.Code {
	case wire.CodeNotFound:
		return fmt.Errorf("%w: %s", bridge.ErrNotFound, e.Message)
	case wire.CodeBodyNotLocal:
		return fmt.Errorf("%w: %s", bridge.ErrBodyNotLocal, e.Message)
	case wire.CodeRefused:
		return fmt.Errorf("%w: %s", ErrRefused, e.Message)
	case wire.CodeUnknownOp:
		// The add-on (or host) is older than this sully and does not know the request.
		return fmt.Errorf("%w: the sully add-on in Thunderbird does not know this request. Update the add-on with `sully bridge install`", bridge.ErrPermission)
	}
	return fmt.Errorf("the add-on in Thunderbird says: %s", e.Message)
}

// ---- new mail ----

func (b *Bridge) event(e wire.Event) {
	if e.Event == wire.EventNewMail {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.signal()
	}
}

// signal wakes everyone waiting in NewMail. The caller holds b.mu.
func (b *Bridge) signal() {
	for ch := range b.subs {
		select {
		case ch <- struct{}{}:
		default: // a wake-up is already waiting
		}
	}
}

// NewMail returns a channel that receives a value when Thunderbird reports new mail, and once
// each time sully (re)connects to Thunderbird, since mail may have arrived while it was away.
// It keeps the connection open, reconnecting with a growing pause, until ctx ends. The channel is
// never closed.
//
// A value means "look now", not "one message came": several arrivals may add up to one value, and
// the value sent on connecting stands in for anything Thunderbird reported while sully was away or
// still connecting. So answer every value by asking Thunderbird what is new.
func (b *Bridge) NewMail(ctx context.Context) <-chan struct{} {
	ch := make(chan struct{}, 1)
	b.mu.Lock()
	b.subs[ch] = struct{}{}
	b.mu.Unlock()
	go func() {
		defer func() {
			b.mu.Lock()
			delete(b.subs, ch)
			b.mu.Unlock()
		}()
		pause := b.retry
		for ctx.Err() == nil {
			c, err := b.connect(ctx)
			if err != nil {
				if !sleepCtx(ctx, pause) {
					return
				}
				pause = min(pause*2, 30*b.retry)
				continue
			}
			pause = b.retry
			select {
			case <-c.done:
			case <-ctx.Done():
				return
			}
		}
	}()
	return ch
}

// sleepCtx waits for d or until ctx ends, and reports whether the full wait passed.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

var (
	_ bridge.Bridge   = (*Bridge)(nil)
	_ bridge.Notifier = (*Bridge)(nil)
	_ bridge.Doctor   = (*Bridge)(nil)
)
