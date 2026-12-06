package thunderbird

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	addon "github.com/agentic-incubator/sully/bridges/thunderbird"
	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/thunderbird/wire"
)

// answering starts a host whose add-on side answers every request with fn.
func answering(t *testing.T, socket string, fn func(req wire.Request) wire.Reply) *testHost {
	t.Helper()
	h := startHostAt(t, socket)
	go func() {
		for {
			payload, err := wire.ReadFrame(h.from)
			if err != nil {
				return
			}
			var req wire.Request
			if json.Unmarshal(payload, &req) != nil {
				continue
			}
			reply := fn(req)
			reply.ID = req.ID
			raw, err := json.Marshal(reply)
			if err != nil || wire.WriteFrame(h.toHost, raw) != nil {
				return
			}
		}
	}()
	return h
}

func pong(version string, protocol int) func(wire.Request) wire.Reply {
	return func(wire.Request) wire.Reply {
		raw, _ := json.Marshal(wire.PingResult{Protocol: protocol, Addon: version, App: "Thunderbird", AppVersion: "161.0"})
		return wire.Reply{OK: true, Result: raw}
	}
}

func newBridge(t *testing.T, o Options) *Bridge {
	t.Helper()
	b, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	b.retry = 5 * time.Millisecond
	// Tests never look at this computer: the home folder is an empty temporary one, nothing is
	// "installed", and only temporary folders are looked into. Tests that need more replace these.
	b.places = places{goos: runtime.GOOS, home: t.TempDir(), getenv: func(string) string { return "" }, uid: os.Getuid(), stat: statTemp}
	b.lookPath = notFound
	t.Cleanup(func() { _ = b.Close() })
	return b
}

// statTemp answers for files in temporary folders only. Every other path "does not exist", so a
// test cannot find out what is installed on the computer it runs on.
func statTemp(path string) (os.FileInfo, error) {
	if strings.HasPrefix(path, os.TempDir()) {
		return os.Stat(path)
	}
	return nil, os.ErrNotExist
}

func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func socketIn(t *testing.T) string {
	t.Helper()
	return filepath.Join(shortDir(t), "sully", "tb.sock")
}

// ---- Doctor ----

// statWith reports the given paths as existing; the rest is looked up in temporary folders only.
func statWith(present ...string) func(string) (os.FileInfo, error) {
	return func(path string) (os.FileInfo, error) {
		for _, p := range present {
			if p == path {
				return fakeDir{}, nil
			}
		}
		return statTemp(path)
	}
}

func found(path string) func(string) (string, error) {
	return func(string) (string, error) { return path, nil }
}

func notFound(string) (string, error) { return "", errors.New("not found") }

func checkNamed(t *testing.T, checks []bridge.Check, name string) bridge.Check {
	t.Helper()
	for _, c := range checks {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no check named %q in %+v", name, checks)
	return bridge.Check{}
}

func TestDoctorAllGood(t *testing.T) {
	for _, goos := range []string{"linux", "darwin"} {
		t.Run(goos, func(t *testing.T) {
			home := t.TempDir()
			sully := fakeSully(t)
			if _, err := installHost(goos, home, sully); err != nil {
				t.Fatal(err)
			}
			socket := socketIn(t)
			answering(t, socket, pong(addon.Version(), wire.Protocol))
			b := newBridge(t, Options{Socket: socket})
			b.places = places{goos: goos, home: home, getenv: func(string) string { return "" }, stat: statWith("/Applications/Thunderbird.app")}
			b.lookPath = found("/usr/bin/thunderbird")

			checks := b.Doctor(testContext(t))
			var names []string
			for _, c := range checks {
				names = append(names, c.Name)
				if !c.OK || c.Fix != "" || c.Detail == "" {
					t.Errorf("%s: OK=%v Detail=%q Fix=%q", c.Name, c.OK, c.Detail, c.Fix)
				}
			}
			if want := []string{CheckInstalled, CheckHelper, CheckAddon, CheckVersion}; !reflect.DeepEqual(names, want) {
				t.Errorf("checks = %v, want %v", names, want)
			}
			if c := checkNamed(t, checks, CheckAddon); !strings.Contains(c.Detail, "Thunderbird 161.0") {
				t.Errorf("the add-on check does not name the Thunderbird version: %q", c.Detail)
			}
			if c := checkNamed(t, checks, CheckHelper); !strings.Contains(c.Detail, sully) {
				t.Errorf("the helper check does not say where sully is: %q", c.Detail)
			}
		})
	}
}

func TestDoctorBroken(t *testing.T) {
	ctx := testContext(t)
	nothing := func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }
	quiet := func(string) string { return "" }

	t.Run("Thunderbird is not installed", func(t *testing.T) {
		for _, goos := range []string{"linux", "darwin"} {
			b := newBridge(t, Options{Socket: socketIn(t)})
			b.places = places{goos: goos, home: t.TempDir(), getenv: quiet, stat: nothing}
			b.lookPath = notFound
			c := checkNamed(t, b.Doctor(ctx), CheckInstalled)
			if c.OK || !strings.Contains(c.Fix, "thunderbird.net") {
				t.Errorf("%s: %+v", goos, c)
			}
		}
	})

	t.Run("Thunderbird from Snap or Flatpak is not supported yet", func(t *testing.T) {
		cases := map[string]struct {
			look func(string) (string, error)
			stat func(string) (os.FileInfo, error)
		}{
			"Snap":    {found("/snap/bin/thunderbird"), nothing},
			"Flatpak": {notFound, statWith("/var/lib/flatpak/app/org.mozilla.Thunderbird")},
		}
		for kind, tc := range cases {
			b := newBridge(t, Options{Socket: socketIn(t)})
			b.places = places{goos: "linux", home: "/home/dana", getenv: quiet, stat: tc.stat}
			b.lookPath = tc.look
			c := checkNamed(t, b.Doctor(ctx), CheckInstalled)
			if c.OK || !strings.Contains(c.Detail, kind) || c.Fix == "" {
				t.Errorf("%s: %+v", kind, c)
			}
		}
		// A user-level Flatpak install is found too.
		b := newBridge(t, Options{Socket: socketIn(t)})
		b.places = places{goos: "linux", home: "/home/dana", getenv: quiet, stat: statWith("/home/dana/.local/share/flatpak/app/org.mozilla.Thunderbird")}
		b.lookPath = notFound
		if c := checkNamed(t, b.Doctor(ctx), CheckInstalled); c.OK || !strings.Contains(c.Detail, "Flatpak") {
			t.Errorf("%+v", c)
		}
	})

	t.Run("another kind of computer", func(t *testing.T) {
		b := newBridge(t, Options{Socket: socketIn(t)})
		b.places = places{goos: "windows", home: `C:\Users\dana`, getenv: quiet, stat: nothing}
		checks := b.Doctor(ctx)
		if c := checkNamed(t, checks, CheckInstalled); c.OK || !strings.Contains(c.Detail, "macOS and Linux") {
			t.Errorf("%+v", c)
		}
		if c := checkNamed(t, checks, CheckHelper); c.OK || c.Detail == "" {
			t.Errorf("%+v", c)
		}
	})

	t.Run("the helper file", func(t *testing.T) {
		sully := fakeSully(t)
		notRunnable := filepath.Join(t.TempDir(), "sully")
		if err := os.WriteFile(notRunnable, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		good, _ := NativeManifest(sully)
		cases := map[string]struct {
			content string // "" = no file
			want    string
		}{
			"missing":                    {"", "not installed yet"},
			"not JSON":                   {"{nope", "cannot be read"},
			"another program's":          {`{"name":"other","type":"stdio","path":"` + sully + `","allowed_extensions":["` + addon.ID() + `"]}`, "does not describe sully"},
			"another add-on's":           {`{"name":"sully","type":"stdio","path":"` + sully + `","allowed_extensions":["someone@example.org"]}`, "does not allow the sully add-on"},
			"sully is gone":              {`{"name":"sully","type":"stdio","path":"/nowhere/sully","allowed_extensions":["` + addon.ID() + `"]}`, "no sully program"},
			"sully is not a program":     {`{"name":"sully","type":"stdio","path":"` + notRunnable + `","allowed_extensions":["` + addon.ID() + `"]}`, "no sully program"},
			"good (to prove the others)": {string(good), ""},
		}
		for name, tc := range cases {
			home := t.TempDir()
			path, _ := NativeManifestPath("linux", home)
			if tc.content != "" {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { // #nosec G301 -- test folder
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(tc.content), 0o644); err != nil { // #nosec G306 -- test file
					t.Fatal(err)
				}
			}
			b := newBridge(t, Options{Socket: socketIn(t)})
			b.places = places{goos: "linux", home: home, getenv: quiet, stat: statTemp}
			b.lookPath = found("/usr/bin/thunderbird")
			c := checkNamed(t, b.Doctor(ctx), CheckHelper)
			if tc.want == "" {
				if !c.OK {
					t.Errorf("%s: %+v", name, c)
				}
				continue
			}
			if c.OK || !strings.Contains(c.Detail, tc.want) || !strings.Contains(c.Fix, "sully bridge install") {
				t.Errorf("%s: %+v, want a detail that says %q and a fix", name, c, tc.want)
			}
		}
	})

	t.Run("Thunderbird is closed or the add-on is missing", func(t *testing.T) {
		b := newBridge(t, Options{Socket: socketIn(t)})
		checks := b.Doctor(ctx)
		c := checkNamed(t, checks, CheckAddon)
		if c.OK || !strings.Contains(c.Fix, "Open Thunderbird") {
			t.Errorf("%+v", c)
		}
		for _, other := range checks {
			if other.Name == CheckVersion {
				t.Error("the version was judged although the add-on did not answer")
			}
		}
	})

	t.Run("the add-on is another version", func(t *testing.T) {
		cases := map[string]func(wire.Request) wire.Reply{
			"older add-on":     pong("0.0.1", wire.Protocol),
			"another protocol": pong(addon.Version(), wire.Protocol+1),
			"no version":       pong("", wire.Protocol),
		}
		for name, answer := range cases {
			socket := socketIn(t)
			answering(t, socket, answer)
			b := newBridge(t, Options{Socket: socket})
			checks := b.Doctor(ctx)
			if c := checkNamed(t, checks, CheckAddon); !c.OK {
				t.Errorf("%s: the add-on answered but %+v", name, c)
			}
			c := checkNamed(t, checks, CheckVersion)
			if c.OK || !strings.Contains(c.Fix, "sully bridge install") || !strings.Contains(c.Detail, addon.Version()) {
				t.Errorf("%s: %+v", name, c)
			}
		}
	})

	t.Run("the add-on answers nonsense", func(t *testing.T) {
		socket := socketIn(t)
		answering(t, socket, func(wire.Request) wire.Reply { return wire.Reply{OK: true, Result: json.RawMessage(`"pong"`)} })
		b := newBridge(t, Options{Socket: socket})
		if c := checkNamed(t, b.Doctor(ctx), CheckAddon); c.OK || c.Fix == "" {
			t.Errorf("%+v", c)
		}
	})

	t.Run("every failed check says what was found", func(t *testing.T) {
		b := newBridge(t, Options{Socket: socketIn(t)})
		b.places = places{goos: "linux", home: t.TempDir(), getenv: quiet, stat: nothing}
		b.lookPath = notFound
		for _, c := range b.Doctor(ctx) {
			if c.OK || c.Detail == "" || c.Fix == "" {
				t.Errorf("%s: OK=%v Detail=%q Fix=%q", c.Name, c.OK, c.Detail, c.Fix)
			}
		}
	})
}

// ---- errors ----

func TestNotConnectedSaysWhatToDo(t *testing.T) {
	ctx := testContext(t)
	home := t.TempDir()
	socket := socketIn(t)
	b := newBridge(t, Options{})
	b.places = places{goos: "linux", home: home, uid: 1000, stat: statTemp, getenv: func(key string) string {
		if key == SocketEnv {
			return socket
		}
		return ""
	}}

	// Nothing installed: the person has to run the install first.
	_, err := b.Accounts(ctx)
	if !errors.Is(err, bridge.ErrPermission) || !strings.Contains(err.Error(), "sully bridge install") {
		t.Errorf("before installing: %v, want ErrPermission and the install command", err)
	}
	// Installed, but Thunderbird is closed.
	if _, err := installHost("linux", home, fakeSully(t)); err != nil {
		t.Fatal(err)
	}
	_, err = b.Accounts(ctx)
	if !errors.Is(err, bridge.ErrClientNotRunning) || !strings.Contains(err.Error(), "Open Thunderbird") {
		t.Errorf("with Thunderbird closed: %v, want ErrClientNotRunning", err)
	}
	// Thunderbird opens: the same bridge works without being told.
	answering(t, socket, func(wire.Request) wire.Reply {
		return wire.Reply{OK: true, Result: json.RawMessage(`{"accounts":[{"id":"account1","name":"Dana","type":"imap","emails":["Dana@Example.com"],"top":[]}]}`)}
	})
	accounts, err := b.Accounts(ctx)
	if err != nil || len(accounts) != 1 || accounts[0].Email != "dana@example.com" {
		t.Errorf("after Thunderbird opened: %+v, %v", accounts, err)
	}
}

func TestErrorsFromTheAddon(t *testing.T) {
	ctx := testContext(t)
	cases := map[string]struct {
		reply wire.Reply
		is    error
		says  string
	}{
		"not found":                  {wire.Reply{Error: &wire.Error{Code: wire.CodeNotFound, Message: "That account is gone."}}, bridge.ErrNotFound, "That account is gone."},
		"refused":                    {wire.Reply{Error: &wire.Error{Code: wire.CodeRefused, Message: "Not there."}}, ErrRefused, "Not there."},
		"body not local":             {wire.Reply{Error: &wire.Error{Code: wire.CodeBodyNotLocal, Message: "Not downloaded."}}, bridge.ErrBodyNotLocal, "Not downloaded."},
		"an older add-on":            {wire.Reply{Error: &wire.Error{Code: wire.CodeUnknownOp, Message: "?"}}, bridge.ErrPermission, "Update the add-on"},
		"failed":                     {wire.Reply{Error: &wire.Error{Code: wire.CodeFailed, Message: "Thunderbird said no."}}, nil, "Thunderbird said no."},
		"too large":                  {wire.Reply{Error: &wire.Error{Code: wire.CodeTooLarge, Message: "Too big."}}, nil, "Too big."},
		"no reason given":            {wire.Reply{}, nil, "without saying what went wrong"},
		"an answer in another shape": {wire.Reply{OK: true, Result: json.RawMessage(`[1,2,3]`)}, nil, "different versions"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			socket := socketIn(t)
			answering(t, socket, func(wire.Request) wire.Reply { return tc.reply })
			b := newBridge(t, Options{Socket: socket})
			_, err := b.Folders(ctx, "account1")
			if err == nil || !strings.Contains(err.Error(), tc.says) {
				t.Fatalf("err = %v, want one that says %q", err, tc.says)
			}
			if tc.is != nil && !errors.Is(err, tc.is) {
				t.Errorf("err = %v, want %v", err, tc.is)
			}
			for _, known := range []error{bridge.ErrNotFound, bridge.ErrPermission, bridge.ErrBodyNotLocal, bridge.ErrClientNotRunning, ErrRefused} {
				if tc.is != known && errors.Is(err, known) {
					t.Errorf("err = %v is also %v", err, known)
				}
			}
		})
	}
}

// The two errors of this bridge are also bridge.ErrUnsupported, so that code which knows only package
// bridge (the filer) treats them as "this cannot be done, do not ask again". They keep their own
// words and stay apart from each other and from the errors about Thunderbird as a whole.
func TestRefusedAndCopiedAreUnsupported(t *testing.T) {
	cases := map[string]struct {
		sentinel error
		reported []error // the ways the bridge reports it
	}{
		"refused": {ErrRefused, []error{
			ErrRefused,
			mapError(&wire.Error{Code: wire.CodeRefused, Message: "Not there."}),
			errors.Join(errors.New("move"), ErrRefused),
		}},
		"copied, not moved": {ErrCopiedNotMoved, []error{
			ErrCopiedNotMoved,
			moveError(wire.MoveItem{Code: wire.MoveCopiedNotMoved, Message: "The server kept the original."}),
			moveError(wire.MoveItem{Code: wire.MoveCopiedNotMoved}),
		}},
	}
	for name, tc := range cases {
		for _, err := range tc.reported {
			if !errors.Is(err, tc.sentinel) || !errors.Is(err, bridge.ErrUnsupported) {
				t.Errorf("%s: %v must be both itself and bridge.ErrUnsupported", name, err)
			}
			if strings.Contains(err.Error(), bridge.ErrUnsupported.Error()) {
				t.Errorf("%s: %q repeats the words of bridge.ErrUnsupported instead of its own", name, err)
			}
			for _, other := range []error{bridge.ErrClientNotRunning, bridge.ErrPermission, bridge.ErrNotFound, bridge.ErrBodyNotLocal} {
				if errors.Is(err, other) {
					t.Errorf("%s: %v is also %v", name, err, other)
				}
			}
		}
	}
	if errors.Is(ErrRefused, ErrCopiedNotMoved) || errors.Is(ErrCopiedNotMoved, ErrRefused) {
		t.Error("the two errors are taken for each other")
	}
	// It does not work the other way round, and the failures that may go better next time stay ordinary.
	plain := errors.Join(errors.New("install"), bridge.ErrUnsupported)
	if errors.Is(plain, ErrRefused) || errors.Is(plain, ErrCopiedNotMoved) {
		t.Error("a plain bridge.ErrUnsupported is taken for one of the two")
	}
	for _, code := range []string{wire.MoveNotMoved, wire.MoveUnconfirmed, wire.MoveNotFound, ""} {
		if err := moveError(wire.MoveItem{Code: code}); errors.Is(err, bridge.ErrUnsupported) {
			t.Errorf("a move that ended as %q is reported as something another try can never fix: %v", code, err)
		}
	}
}

func TestRequestTimesOut(t *testing.T) {
	socket := socketIn(t)
	h := startHostAt(t, socket) // an add-on that never answers
	b := newBridge(t, Options{Socket: socket, Timeout: 50 * time.Millisecond})
	_, err := b.Accounts(testContext(t))
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "did not answer") {
		t.Errorf("err = %v", err)
	}
	if got := h.addonReads(); got.Op != wire.OpAccounts {
		t.Errorf("the add-on received %+v", got)
	}
	// A request that is cancelled comes back at once.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := b.Accounts(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}

func TestBridgeNeverAsksForAnythingElse(t *testing.T) {
	b := newBridge(t, Options{Socket: socketIn(t)})
	for _, op := range []string{"delete", "send", "archive", "update", "copy", "tags", ""} {
		err := b.call(testContext(t), op, nil, nil)
		if !errors.Is(err, ErrRefused) {
			t.Errorf("call(%q) = %v, want ErrRefused before anything is sent", op, err)
		}
	}
}

// ---- new mail ----

func waitSignal(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("no signal: %s", what)
	}
}

func noSignal(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
		t.Fatalf("a signal that should not have come: %s", what)
	case <-time.After(100 * time.Millisecond):
	}
}

// settled returns once everything sent so far has arrived, by sending one request through the host
// to the add-on and waiting for its answer. Two things then hold, and neither depends on timing:
//
//   - The host has taken up this sully's connection. It reads a sully's requests only after that, so
//     from here on every event the add-on sends is passed on. Before it, an event is not: a
//     connection counts as open as soon as the system has queued it, which is before the host has
//     seen it.
//   - Every event the add-on sent before the answer has been handled by the bridge, because one
//     connection keeps its order.
func settled(t *testing.T, b *Bridge) {
	t.Helper()
	var res wire.PingResult
	if err := b.call(testContext(t), wire.OpPing, nil, &res); err != nil {
		t.Fatalf("sully could not ask the add-on anything: %v", err)
	}
}

// nothingWaiting fails the test if a wake-up is waiting. Called after settled, when nothing is on
// its way either, it shows that no wake-up was sent.
func nothingWaiting(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	if len(ch) > 0 {
		t.Fatalf("a signal that should not have come: %s", what)
	}
}

func TestNewMail(t *testing.T) {
	socket := socketIn(t)
	b := newBridge(t, Options{Socket: socket})
	ctx, cancel := context.WithCancel(testContext(t))
	ch := b.NewMail(ctx)
	noSignal(t, ch, "Thunderbird is closed")

	h := answering(t, socket, pong(addon.Version(), wire.Protocol))
	waitSignal(t, ch, "connecting: mail may have arrived while sully was away")
	settled(t, b)
	nothingWaiting(t, ch, "nothing happened")

	h.addonWrites(wire.Event{Event: wire.EventNewMail, Data: json.RawMessage(`{"account":"account1","path":"INBOX","count":1}`)})
	waitSignal(t, ch, "new mail")
	h.addonWrites(wire.Event{Event: wire.EventMoved, Data: json.RawMessage(`{"account":"account1","to":"2026/12","count":1}`)})
	settled(t, b)
	nothingWaiting(t, ch, "a move is not new mail")

	// Several arrivals while nobody is looking add up to one wake-up, and nothing blocks.
	for range 5 {
		h.addonWrites(wire.Event{Event: wire.EventNewMail, Data: json.RawMessage(`{"count":1}`)})
	}
	settled(t, b)
	waitSignal(t, ch, "new mail, several times")
	nothingWaiting(t, ch, "five arrivals are one wake-up, not two")

	// Thunderbird is closed and opened again: sully reconnects by itself.
	b.mu.Lock()
	old := b.c
	b.mu.Unlock()
	_ = h.toHost.Close()
	if err := h.wait(); err != nil {
		t.Fatal(err)
	}
	// The host is gone; wait until sully has noticed. Nothing can still arrive on the old
	// connection after that, so the next wake-up can only come from connecting again.
	select {
	case <-old.done:
	case <-time.After(5 * time.Second):
		t.Fatal("sully did not notice that Thunderbird was closed")
	}
	nothingWaiting(t, ch, "Thunderbird closing is not new mail")
	h2 := answering(t, socket, pong(addon.Version(), wire.Protocol))
	waitSignal(t, ch, "reconnecting")
	// The wake-up says the connection is open, not that the host has taken it up yet.
	settled(t, b)
	nothingWaiting(t, ch, "connecting again is one wake-up, not two")
	h2.addonWrites(wire.Event{Event: wire.EventNewMail, Data: json.RawMessage(`{"count":1}`)})
	waitSignal(t, ch, "new mail after reconnecting")

	// A second listener gets its own wake-ups.
	ctx2, cancel2 := context.WithCancel(testContext(t))
	ch2 := b.NewMail(ctx2)
	h2.addonWrites(wire.Event{Event: wire.EventNewMail, Data: json.RawMessage(`{"count":1}`)})
	waitSignal(t, ch, "the first listener")
	waitSignal(t, ch2, "the second listener")
	settled(t, b)
	nothingWaiting(t, ch, "one arrival is one wake-up for the first listener")
	nothingWaiting(t, ch2, "one arrival is one wake-up for the second listener")

	cancel()
	cancel2()
	deadline := time.Now().Add(5 * time.Second)
	for {
		b.mu.Lock()
		left := len(b.subs)
		b.mu.Unlock()
		if left == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d listeners are still registered after their contexts ended", left)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// ---- small pieces ----

func TestProviderOfDomain(t *testing.T) {
	cases := map[string]string{
		"gmail.com": bridge.ProviderGmail, "googlemail.com": bridge.ProviderGmail,
		"outlook.com": bridge.ProviderOutlook, "outlook.de": bridge.ProviderOutlook, "hotmail.com": bridge.ProviderOutlook,
		"hotmail.co.uk": bridge.ProviderOutlook, "live.com": bridge.ProviderOutlook, "live.com.au": bridge.ProviderOutlook,
		"msn.com":     bridge.ProviderOutlook,
		"example.com": bridge.ProviderOther, "contoso.example": bridge.ProviderOther, "notgmail.com": bridge.ProviderOther,
		"gmail.com.example": bridge.ProviderOther, "outlook.example.org": bridge.ProviderOther, "mail.live.example": bridge.ProviderOther,
		"": bridge.ProviderOther,
	}
	for domain, want := range cases {
		if got := providerOfDomain(domain); got != want {
			t.Errorf("providerOfDomain(%q) = %q, want %q", domain, got, want)
		}
	}
}

func TestProviderOf(t *testing.T) {
	cases := []struct {
		name string
		a    wire.Account
		want string
	}{
		{"Exchange", wire.Account{Type: "ews", Emails: []string{"dana@contoso.example"}}, bridge.ProviderOutlook},
		{"Exchange through the Owl add-on", wire.Account{Type: "owl", Emails: []string{"dana@contoso.example"}}, bridge.ProviderOutlook},
		{"Gmail by its folder", wire.Account{Type: "imap", Emails: []string{"dana@contoso.example"}, Top: []string{"INBOX", "[Gmail]"}}, bridge.ProviderGmail},
		{"Gmail by its older folder name", wire.Account{Type: "imap", Emails: []string{"dana@example.org"}, Top: []string{"INBOX", "[Google Mail]"}}, bridge.ProviderGmail},
		{"Gmail by its address", wire.Account{Type: "imap", Emails: []string{"Dana.Reyes@GMail.com"}, Top: []string{"INBOX"}}, bridge.ProviderGmail},
		{"Outlook by its address", wire.Account{Type: "imap", Emails: []string{"dana.reyes@outlook.com"}, Top: []string{"Inbox"}}, bridge.ProviderOutlook},
		{"Outlook by a second address", wire.Account{Type: "imap", Emails: []string{"dana@example.org", "dana@hotmail.com"}}, bridge.ProviderOutlook},
		{"any other IMAP account", wire.Account{Type: "imap", Emails: []string{"dana@fabrikam.example"}, Top: []string{"INBOX"}}, bridge.ProviderOther},
		{"a POP account, even at Gmail", wire.Account{Type: "pop3", Emails: []string{"dana.reyes@gmail.com"}}, bridge.ProviderOther},
		{"no address", wire.Account{Type: "imap"}, bridge.ProviderOther},
	}
	for _, tc := range cases {
		if got := providerOf(tc.a); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestAccountsLeavesOutWhatIsNotMail(t *testing.T) {
	socket := socketIn(t)
	answering(t, socket, func(wire.Request) wire.Reply {
		return wire.Reply{OK: true, Result: json.RawMessage(`{"accounts":[
			{"id":"a1","name":"Local Folders","type":"local","emails":[],"top":["Trash"]},
			{"id":"a2","name":"Older Local Folders","type":"none","emails":[],"top":[]},
			{"id":"a3","name":"News","type":"nntp","emails":["dana@example.org"],"top":[]},
			{"id":"a4","name":"Feeds","type":"rss","emails":[],"top":[]},
			{"id":"a5","name":"No address","type":"imap","emails":[],"top":["INBOX"]},
			{"id":"a6","name":"Mail","type":"pop3","emails":[" Dana@Example.ORG "],"top":["Inbox"]}
		]}`)}
	})
	b := newBridge(t, Options{Socket: socket})
	got, err := b.Accounts(testContext(t))
	want := []bridge.Account{{Ref: "a6", Client: bridge.ClientThunderbird, Provider: bridge.ProviderOther, Email: "dana@example.org", Name: "Mail"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Accounts = %+v, %v\nwant %+v", got, err, want)
	}
}

func TestRoleOf(t *testing.T) {
	cases := []struct {
		f    wire.Folder
		want string
	}{
		{wire.Folder{Path: "INBOX", Special: []string{"inbox"}}, bridge.RoleInbox},
		{wire.Folder{Path: "Sent", Special: []string{"sent"}}, bridge.RoleSent},
		{wire.Folder{Path: "Drafts", Special: []string{"drafts"}}, bridge.RoleDrafts},
		{wire.Folder{Path: "Trash", Special: []string{"trash"}}, bridge.RoleTrash},
		{wire.Folder{Path: "Junk", Special: []string{"junk"}}, bridge.RoleJunk},
		{wire.Folder{Path: "Archives", Special: []string{"archives"}}, bridge.RoleArchive},
		{wire.Folder{Path: "[Gmail]/All Mail", Special: []string{"archives"}}, bridge.RoleAll},
		{wire.Folder{Path: "[Google Mail]/All Mail", Special: []string{"archives"}}, bridge.RoleAll},
		{wire.Folder{Path: "2026/12"}, bridge.RoleYearMonth},
		{wire.Folder{Path: "2026/12 Dec"}, bridge.RoleYearMonth},
		{wire.Folder{Path: "2026/13"}, bridge.RoleOther},
		{wire.Folder{Path: "2026"}, bridge.RoleOther},
		{wire.Folder{Path: "Receipts"}, bridge.RoleOther},
		{wire.Folder{Path: "Templates", Special: []string{"templates"}}, bridge.RoleOther},
		{wire.Folder{Path: "Outbox", Special: []string{"outbox"}}, bridge.RoleOther},
		{wire.Folder{Path: "2026/12", Special: []string{"trash"}}, bridge.RoleTrash},
	}
	for _, tc := range cases {
		if got := roleOf(tc.f); got != tc.want {
			t.Errorf("roleOf(%+v) = %q, want %q", tc.f, got, tc.want)
		}
	}
}

func TestParseFolderRef(t *testing.T) {
	account, path, ok := parseFolderRef(folderRef("account1", "[Gmail]/Sent Mail"))
	if !ok || account != "account1" || path != "[Gmail]/Sent Mail" {
		t.Errorf("round trip: %q, %q, %v", account, path, ok)
	}
	for _, bad := range []string{"", "INBOX", "account1", "account1:/", ":/INBOX", "account1:/a//b", "account1:/../x"} {
		if _, _, ok := parseFolderRef(bad); ok {
			t.Errorf("parseFolderRef(%q) was accepted", bad)
		}
	}
}

func TestCursor(t *testing.T) {
	c := cursor{V: cursorVersion, Scope: "account1\x00", Mark: 1796472000000, Seen: []string{"abc", "def"},
		Start: 1796472060000, Since: 1796299200000, After: &wire.Position{Date: 1796292000000, ID: "o1.meeting@contoso.example"},
		Snap: "1796472060000-3", Fresh: []string{"ghi"}}
	encoded := c.encode()
	if strings.ContainsAny(encoded, "+/= \n") {
		t.Errorf("the cursor %q is not plain enough to store anywhere", encoded)
	}
	if got := decodeCursor(encoded, "account1\x00"); !reflect.DeepEqual(got, c) {
		t.Errorf("round trip:\n%+v\nwant\n%+v", got, c)
	}
	empty := cursor{V: cursorVersion, Scope: "account2\x00"}
	for name, s := range map[string]string{"another scope": encoded, "empty": "", "not base64": "%%%", "not JSON": "bm90IGpzb24", "another version": "eyJ2Ijo5OSwicyI6ImFjY291bnQyXHUwMDAwIn0"} {
		if got := decodeCursor(s, "account2\x00"); !reflect.DeepEqual(got, empty) {
			t.Errorf("%s: %+v, want a fresh cursor", name, got)
		}
	}
	if fingerprint("a@example.com", "INBOX") == fingerprint("a@example.com", "2026/12") ||
		fingerprint("a@example.com", "INBOX") == fingerprint("b@example.com", "INBOX") ||
		fingerprint("ab", "c") == fingerprint("a", "bc") {
		t.Error("different messages share a fingerprint")
	}
}

func TestParseAddresses(t *testing.T) {
	cases := map[string][]bridge.Address{
		"Dana Reyes <Dana.Reyes@Example.com>":            {{Name: "Dana Reyes", Email: "dana.reyes@example.com"}},
		"dana@example.com":                               {{Email: "dana@example.com"}},
		`"Reyes, Dana" <dana@example.com>`:               {{Name: "Reyes, Dana", Email: "dana@example.com"}},
		"A <a@example.com>, B <b@example.org>":           {{Name: "A", Email: "a@example.com"}, {Name: "B", Email: "b@example.org"}},
		"Acme Billing [no reply] <BILLING@acme.example>": {{Name: "Acme Billing [no reply]", Email: "billing@acme.example"}},
		"undisclosed-recipients:;":                       nil,
		"Just A Name":                                    {{Name: "Just A Name"}},
		"":                                               nil,
		"   ":                                            nil,
	}
	for in, want := range cases {
		if got := parseAddresses(in); !reflect.DeepEqual(got, want) {
			t.Errorf("parseAddresses(%q) = %+v, want %+v", in, got, want)
		}
	}
	if got := firstAddress(""); got != (bridge.Address{}) {
		t.Errorf("firstAddress(\"\") = %+v", got)
	}
}

func TestApplyHeaders(t *testing.T) {
	var m bridge.Message
	applyHeaders(&m, map[string][]string{
		"list-id":               {" Garden Club <club.lists.example.org> "},
		"list-unsubscribe":      {"<mailto:leave@lists.example.org>"},
		"list-unsubscribe-post": {"List-Unsubscribe=One-Click"},
		"in-reply-to":           {"<a@example.org> (Dana's message)"},
		"references":            {"<a@example.org>\n <b@example.org>", "c@example.org"},
		"precedence":            {"list"},
		"auto-submitted":        {"auto-replied"},
		"reply-to":              {"Club <club@lists.example.org>, owner@lists.example.org"},
		"sender":                {"Bounces <bounces@lists.example.org>"},
	})
	want := bridge.Message{
		ListID: "Garden Club <club.lists.example.org>", ListUnsubscribe: "<mailto:leave@lists.example.org>", ListUnsubscribePost: true,
		InReplyTo: "a@example.org", References: []string{"a@example.org", "b@example.org", "c@example.org"},
		Precedence: "list", AutoSubmitted: "auto-replied",
		ReplyTo: []bridge.Address{{Name: "Club", Email: "club@lists.example.org"}, {Email: "owner@lists.example.org"}},
		Sender:  &bridge.Address{Name: "Bounces", Email: "bounces@lists.example.org"},
	}
	if !reflect.DeepEqual(m, want) {
		t.Errorf("got\n%+v\nwant\n%+v", m, want)
	}
	var untouched bridge.Message
	applyHeaders(&untouched, nil)
	if !reflect.DeepEqual(untouched, bridge.Message{}) {
		t.Errorf("no headers changed the message: %+v", untouched)
	}
}

func TestHTMLToText(t *testing.T) {
	cases := []struct {
		name, html, text string
		links            []string
	}{
		{"paragraphs", `<p>Hello Dana,</p><p>See you  on
			Friday.</p>`, "Hello Dana,\n\nSee you on Friday.", nil},
		{"line breaks", `one<br>two<br/>three<BR />four`, "one\ntwo\nthree\nfour", nil},
		{"entities", `Fish &amp; chips &lt;today&gt; for 5&nbsp;&euro; &#8211; &quot;cheap&quot;`, "Fish & chips <today> for 5 € – \"cheap\"", nil},
		{"scripts, styles and comments are dropped", `<style>p{color:red}</style>before<script>steal("<p>x</p>")</script><!-- hidden <b>note</b> -->after`, "beforeafter", nil},
		{"the head is dropped", `<html><head><title>Offer</title><meta charset="utf-8"></head><body>Body text</body></html>`, "Body text", nil},
		{"a link with its address", `<a href="https://acme.example/pay?id=1&amp;x=2">Pay now</a>`, "Pay now (https://acme.example/pay?id=1&x=2)", []string{"https://acme.example/pay?id=1&x=2"}},
		{"a link whose text is the address", `<a href="https://acme.example/">https://acme.example/</a>`, "https://acme.example/", []string{"https://acme.example/"}},
		{"a mail link", `Write to <a href='mailto:help@acme.example'>help@acme.example</a>.`, "Write to help@acme.example.", []string{"mailto:help@acme.example"}},
		{"links that are not addresses are left out", `<a href="javascript:alert(1)">a</a> <a href="#top">b</a> <a href="cid:img1">c</a> <a href="data:text/html,x">d</a> <a>e</a>`, "a b c d e", nil},
		{"an unquoted link, upper case", `<A HREF=https://acme.example/a>A</A>`, "A (https://acme.example/a)", []string{"https://acme.example/a"}},
		{"the same link twice", `<a href="https://acme.example/">one</a> <a href="https://acme.example/">two</a>`, "one (https://acme.example/) two (https://acme.example/)", []string{"https://acme.example/"}},
		{"a list", `<ul><li>One</li><li>Two</li></ul>`, "- One\n- Two", nil},
		{"a table", `<table><tr><td>Item</td><td>Price</td></tr><tr><td>Tea</td><td>3.00</td></tr></table>`, "Item Price\nTea 3.00", nil},
		{"headings", `<h1>News</h1><div>First</div><div>Second</div>`, "News\n\nFirst\nSecond", nil},
		{"no more than one empty line", `<p>a</p><p></p><br><br><br><p>b</p>`, "a\n\nb", nil},
		{"plain text passes through", `Just text`, "Just text", nil},
		{"an unfinished tag ends the text", `Hello <b`, "Hello", nil},
		{"an unfinished comment ends the text", `Hello <!-- never`, "Hello", nil},
		{"an unfinished script ends the text", `Hello <script>var x = 1;`, "Hello", nil},
		{"nothing", ``, "", nil},
	}
	for _, tc := range cases {
		text, links := htmlToText(tc.html)
		if text != tc.text {
			t.Errorf("%s: text = %q, want %q", tc.name, text, tc.text)
		}
		if !reflect.DeepEqual(links, tc.links) {
			t.Errorf("%s: links = %v, want %v", tc.name, links, tc.links)
		}
	}
}

func FuzzHTMLToText(f *testing.F) {
	f.Add(`<p>Hello <a href="https://example.com">there</a></p>`)
	f.Add(`<script>x</script><!-- c --><br/>&amp;`)
	f.Add(`<a href=`)
	f.Add("<<<>>>&#;&#x;</a></a><li>")
	f.Fuzz(func(t *testing.T, src string) {
		text, links := htmlToText(src)
		if strings.Contains(text, "\n\n\n") {
			t.Errorf("more than one empty line in %q", text)
		}
		for _, link := range links {
			lower := strings.ToLower(link)
			if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") && !strings.HasPrefix(lower, "mailto:") {
				t.Errorf("a link that is not a web or mail address: %q", link)
			}
		}
	})
}

func TestLinksAndCuts(t *testing.T) {
	got := linksInText("See https://acme.example/a?b=c. Or (http://northwind.example/x), or write to mailto:help@acme.example! Not a link: ftp.example.org")
	want := []string{"https://acme.example/a?b=c", "http://northwind.example/x", "mailto:help@acme.example"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("linksInText = %v, want %v", got, want)
	}
	if got := uniqueStrings([]string{"a", "", "b", "a"}); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Errorf("uniqueStrings = %v", got)
	}
	umlauts := strings.Repeat(string(rune(0xFC)), 5)
	for _, tc := range []struct {
		in    string
		limit int
		want  string
		cut   bool
	}{
		{"hello", 0, "hello", false}, {"hello", 5, "hello", false}, {"hello", 4, "hell", true},
		{umlauts, 3, umlauts[:6], true}, {"", 3, "", false},
	} {
		if got, cut := cutRunes(tc.in, tc.limit); got != tc.want || cut != tc.cut {
			t.Errorf("cutRunes(%q, %d) = %q, %v", tc.in, tc.limit, got, cut)
		}
	}
}
