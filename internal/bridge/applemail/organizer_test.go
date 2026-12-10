package applemail

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/applemail/applemailtest"
	"github.com/agentic-incubator/sully/tools/fakeosascript/fakemail"
)

const gmail = applemailtest.GmailAccount

// inboxRefs adds n made-up messages to the Gmail Inbox and returns their references, in order.
func inboxRefs(md *applemailtest.MailDir, n int) []bridge.MessageRef {
	refs := make([]bridge.MessageRef, 0, n)
	for i := 0; i < n; i++ {
		id := md.AddMessage(applemailtest.Message{Labels: []string{"INBOX"}, Subject: "Receipt " + strconv.Itoa(i+1), NoFile: true})
		refs = append(refs, bridge.MessageRef{AccountRef: gmail, FolderRef: md.MailboxURL(gmail, "INBOX"), Ref: itoa(id)})
	}
	return refs
}

// moveArgs decodes the argument of every recorded run of the move script.
type moveArg struct {
	AccountID   string  `json:"accountId"`
	Source      string  `json:"source"`
	Destination string  `json:"destination"`
	IDs         []int64 `json:"ids"`
	Timeout     int     `json:"timeout"`
}

func moveArgs(t *testing.T, s *fakemail.State) []moveArg {
	t.Helper()
	var out []moveArg
	for _, c := range s.CallsOf(scripts.Move) {
		var a moveArg
		if err := json.Unmarshal(c.Arg, &a); err != nil {
			t.Fatal(err)
		}
		out = append(out, a)
	}
	return out
}

func TestEnsureFolderCreatesEachMissingLevel(t *testing.T) {
	f := newFixture(t, applemailtest.VariantMacOS26, nil)
	state := f.runner.state
	before := len(state.Mailboxes)

	folder, err := f.b.EnsureFolder(ctx, gmail, "2027/01")
	if err != nil {
		t.Fatal(err)
	}
	want := bridge.Folder{AccountRef: gmail, Ref: f.md.MailboxURL(gmail, "2027/01"), Path: "2027/01", Role: bridge.RoleYearMonth}
	if folder != want {
		t.Errorf("got %+v, want %+v", folder, want)
	}
	if !state.HasMailbox(gmail, "2027") || !state.HasMailbox(gmail, "2027/01") {
		t.Errorf("Mail should now have 2027 and 2027/01: %+v", state.Mailboxes)
	}
	if got := len(state.Mailboxes) - before; got != 2 {
		t.Errorf("%d folders were created, want 2", got)
	}

	// Asking again changes nothing.
	again, err := f.b.EnsureFolder(ctx, gmail, "2027/01")
	if err != nil || again != want {
		t.Errorf("second time: %+v %v", again, err)
	}
	if got := len(state.Mailboxes) - before; got != 2 {
		t.Errorf("asking twice created more folders: %d", got)
	}

	// Only the missing level is created when the parent is already there.
	if _, err := f.b.EnsureFolder(ctx, gmail, "2027/02"); err != nil {
		t.Fatal(err)
	}
	if got := len(state.Mailboxes) - before; got != 3 {
		t.Errorf("%d folders after 2027/02, want 3", got)
	}

	// Three levels, with a space and a character that must be encoded in the reference.
	deep, err := f.b.EnsureFolder(ctx, gmail, "Clients/Acme & Co/2027")
	if err != nil {
		t.Fatal(err)
	}
	if deep.Ref != "imap://"+gmail+"/Clients/Acme%20&%20Co/2027" || deep.Role != bridge.RoleOther {
		t.Errorf("deep folder: %+v", deep)
	}
	for _, p := range []string{"Clients", "Clients/Acme & Co", "Clients/Acme & Co/2027"} {
		if !state.HasMailbox(gmail, p) {
			t.Errorf("missing level %q", p)
		}
	}

	// The script was told how long it may take, a little less than the outer limit.
	var arg struct {
		AccountID string `json:"accountId"`
		Path      string `json:"path"`
		Timeout   int    `json:"timeout"`
	}
	if err := json.Unmarshal(state.CallsOf(scripts.EnsureMailbox)[0].Arg, &arg); err != nil {
		t.Fatal(err)
	}
	if arg.AccountID != gmail || arg.Path != "2027/01" || arg.Timeout != 5 {
		t.Errorf("argument %+v", arg)
	}
}

func TestEnsureFolderReturnsTheIndexReference(t *testing.T) {
	f := newFixture(t, applemailtest.VariantMacOS26, nil)
	// A folder the index already knows: its own URL comes back, and nothing is created.
	before := len(f.runner.state.Mailboxes)
	folder, err := f.b.EnsureFolder(ctx, gmail, "2026/11")
	if err != nil {
		t.Fatal(err)
	}
	if folder.Ref != f.md.MailboxURL(gmail, "2026/11") || folder.Role != bridge.RoleYearMonth {
		t.Errorf("got %+v", folder)
	}
	// The folder is already in Mail's index, so no osascript call is needed.
	if got := f.runner.calls(scripts.EnsureMailbox); got != 0 {
		t.Errorf("EnsureMailbox ran %d times for a folder already in the index, want 0", got)
	}
	if got := len(f.runner.state.Mailboxes) - before; got != 0 {
		t.Errorf("created %d folders for one that exists", got)
	}
	// An Outlook account keeps its own kind of address.
	folder, err = f.b.EnsureFolder(ctx, applemailtest.OutlookAccount, "2026/12")
	if err != nil {
		t.Fatal(err)
	}
	if folder.Ref != "ews://"+applemailtest.OutlookAccount+"/2026/12" {
		t.Errorf("Outlook folder reference %q", folder.Ref)
	}
}

func TestEnsureFolderErrors(t *testing.T) {
	f := newFixture(t, applemailtest.VariantMacOS26, nil)
	for _, c := range []struct{ account, path string }{
		{"", "2026/12"}, {gmail, ""}, {gmail, "   "}, {gmail, "2026//12"}, {gmail, "/2026"}, {gmail, "2026/"},
	} {
		if _, err := f.b.EnsureFolder(ctx, c.account, c.path); err == nil {
			t.Errorf("EnsureFolder(%q, %q) should fail", c.account, c.path)
		}
	}
	if n := f.runner.calls(scripts.EnsureMailbox); n != 0 {
		t.Errorf("Mail was asked %d times about requests that make no sense", n)
	}
	if _, err := f.b.EnsureFolder(ctx, "00000000-0000-4000-8000-000000000000", "2026/12"); !errors.Is(err, bridge.ErrNotFound) {
		t.Errorf("unknown account: %v", err)
	}
}

func TestMailIsOpenedWhenAChangeNeedsIt(t *testing.T) {
	t.Run("opened once, then the change is made", func(t *testing.T) {
		f := newFixture(t, applemailtest.VariantMacOS26, nil)
		state := f.runner.state
		state.Running = false
		launches := 0
		f.b.launch = func(context.Context) error { launches++; state.Running = true; return nil }
		var slept []time.Duration
		f.b.sleep = func(_ context.Context, d time.Duration) error { slept = append(slept, d); return nil }

		if _, err := f.b.EnsureFolder(ctx, gmail, "2026/12"); err != nil {
			t.Fatal(err)
		}
		if launches != 1 {
			t.Errorf("Mail was opened %d times, want 1", launches)
		}
		if n := f.runner.calls(scripts.EnsureMailbox); n != 2 {
			t.Errorf("the folder script ran %d times, want 2 (refused, then done)", n)
		}
		if f.runner.calls(scripts.Ping) != 1 || !reflect.DeepEqual(slept, []time.Duration{launchSettle}) {
			t.Errorf("pings %d, waits %v", f.runner.calls(scripts.Ping), slept)
		}
		if !state.HasMailbox(gmail, "2026/12") {
			t.Error("the folder was not created")
		}
	})

	t.Run("Mail takes a few seconds to answer", func(t *testing.T) {
		f := newFixture(t, applemailtest.VariantMacOS26, nil)
		state := f.runner.state
		state.Running = false
		f.b.launch = func(context.Context) error { return nil }
		pings := 0
		f.runner.before = func(script string) error {
			if script == scripts.Ping {
				if pings++; pings == 4 {
					state.Running = true
				}
			}
			return nil
		}
		if _, err := f.b.EnsureFolder(ctx, gmail, "2026/12"); err != nil {
			t.Fatal(err)
		}
		if pings != 4 {
			t.Errorf("%d pings, want 4", pings)
		}
	})

	t.Run("Mail never answers", func(t *testing.T) {
		f := newFixture(t, applemailtest.VariantMacOS26, nil)
		f.runner.state.Running = false
		f.b.launch = func(context.Context) error { return nil }
		_, err := f.b.EnsureFolder(ctx, gmail, "2026/12")
		if !errors.Is(err, bridge.ErrClientNotRunning) || !strings.Contains(err.Error(), "Open Mail") {
			t.Errorf("err = %v", err)
		}
		if n := f.runner.calls(scripts.Ping); n != launchPolls {
			t.Errorf("%d pings, want %d", n, launchPolls)
		}
	})

	t.Run("Mail cannot be opened", func(t *testing.T) {
		f := newFixture(t, applemailtest.VariantMacOS26, nil)
		f.runner.state.Running = false
		f.b.launch = func(context.Context) error { return errors.New("made-up launch failure") }
		_, err := f.b.EnsureFolder(ctx, gmail, "2026/12")
		if !errors.Is(err, bridge.ErrClientNotRunning) || !strings.Contains(err.Error(), "made-up launch failure") {
			t.Errorf("err = %v", err)
		}
	})

	t.Run("no way to open Mail (as in every test by default)", func(t *testing.T) {
		f := newFixture(t, applemailtest.VariantMacOS26, nil)
		if f.b.launch != nil {
			t.Fatal("a bridge with a custom runner must not be able to open the real Mail")
		}
		f.runner.state.Running = false
		if _, err := f.b.EnsureFolder(ctx, gmail, "2026/12"); !errors.Is(err, bridge.ErrClientNotRunning) {
			t.Errorf("err = %v", err)
		}
	})

	t.Run("macOS refuses while Mail is starting", func(t *testing.T) {
		f := newFixture(t, applemailtest.VariantMacOS26, nil)
		f.runner.state.Running = false
		f.b.launch = func(context.Context) error { return nil }
		f.runner.before = func(script string) error {
			if script == scripts.Ping {
				return osascriptFailure("-1743", "Not authorized to send Apple events to Mail.")
			}
			return nil
		}
		_, err := f.b.EnsureFolder(ctx, gmail, "2026/12")
		if !errors.Is(err, bridge.ErrPermission) || !strings.Contains(err.Error(), "Automation") {
			t.Errorf("err = %v", err)
		}
	})
}

func TestMoveInChunks(t *testing.T) {
	var refs []bridge.MessageRef
	f := newFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) { refs = inboxRefs(md, 60) })
	to := bridge.Folder{AccountRef: gmail, Ref: f.md.MailboxURL(gmail, "2026/11"), Path: "2026/11", Role: bridge.RoleYearMonth}

	results, err := f.b.Move(ctx, refs, to)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 60 {
		t.Fatalf("%d results for 60 messages", len(results))
	}
	for i, r := range results {
		if r.Ref != refs[i] {
			t.Fatalf("result %d is for %+v, want %+v", i, r.Ref, refs[i])
		}
		if r.Err != nil {
			t.Errorf("message %s: %v", r.Ref.Ref, r.Err)
		}
		id, _ := strconv.ParseInt(r.Ref.Ref, 10, 64)
		if where := f.runner.state.Where(id); where != "2026/11" {
			t.Errorf("message %d is in %q", id, where)
		}
	}

	runs := moveArgs(t, f.runner.state)
	if len(runs) != 3 {
		t.Fatalf("the move script ran %d times, want 3", len(runs))
	}
	var seen []int64
	for i, want := range []int{25, 25, 10} {
		run := runs[i]
		if len(run.IDs) != want {
			t.Errorf("run %d moved %d messages, want %d", i+1, len(run.IDs), want)
		}
		if run.AccountID != gmail || run.Source != "INBOX" || run.Destination != "2026/11" || run.Timeout != 5 {
			t.Errorf("run %d: %+v", i+1, run)
		}
		seen = append(seen, run.IDs...)
	}
	for i, id := range seen {
		if itoa(id) != refs[i].Ref {
			t.Fatalf("message %d was sent out of order", id)
		}
	}
}

func TestMoveChunkSizeIsAnOption(t *testing.T) {
	md := applemailtest.NewMailDir(t, applemailtest.VariantMacOS26)
	refs := inboxRefs(md, 7)
	runner := &stateRunner{state: md.FakeMail()}
	b, err := New(Options{MailDir: md.Dir, AccountsDB: md.AccountsDB, Runner: runner, MoveChunk: 3})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()
	if _, err := b.Move(ctx, refs, bridge.Folder{AccountRef: gmail, Path: "Receipts"}); err != nil {
		t.Fatal(err)
	}
	if n := runner.calls(scripts.Move); n != 3 {
		t.Errorf("%d runs for 7 messages in chunks of 3, want 3", n)
	}
}

func TestMoveReportsEachMessage(t *testing.T) {
	var refs []bridge.MessageRef
	f := newFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) { refs = inboxRefs(md, 6) })
	state := f.runner.state
	state.FailMove = map[string]string{refs[1].Ref: "-10000", refs[4].Ref: "-1728"}
	// Message 3 has gone from the Inbox since the index was read (the person moved it by hand).
	gone, _ := strconv.ParseInt(refs[2].Ref, 10, 64)
	for i := range state.Messages {
		if state.Messages[i].ID == gone {
			state.Messages[i].Mailbox = "Receipts"
		}
	}

	results, err := f.b.Move(ctx, refs, bridge.Folder{AccountRef: gmail, Path: "2026/11"})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != len(refs) {
		t.Fatalf("%d results for %d messages", len(results), len(refs))
	}
	for i, r := range results {
		if r.Ref != refs[i] {
			t.Errorf("result %d is out of order", i)
		}
		// A Gmail message keeps its number (its row in All Mail); one that did not move has none.
		if want := map[bool]string{true: r.Ref.Ref, false: ""}[r.Err == nil]; r.NewRef != want {
			t.Errorf("result %d: NewRef %q, want %q", i, r.NewRef, want)
		}
	}
	for _, i := range []int{0, 3, 5} {
		if results[i].Err != nil {
			t.Errorf("message %d should have moved: %v", i, results[i].Err)
		}
	}
	if err := results[1].Err; err == nil || !strings.Contains(err.Error(), "-10000") || errors.Is(err, bridge.ErrNotFound) {
		t.Errorf("message 1: %v", err)
	}
	if !errors.Is(results[2].Err, bridge.ErrNotFound) || !errors.Is(results[4].Err, bridge.ErrNotFound) {
		t.Errorf("messages 2 and 4 should be not found: %v / %v", results[2].Err, results[4].Err)
	}
	if state.Where(gone) != "Receipts" {
		t.Error("a message that was not in the source folder was moved")
	}
	if n := f.runner.calls(scripts.Move); n != 1 {
		t.Errorf("%d runs, want 1: one failed message must not stop or repeat the batch", n)
	}
}

func TestMoveWhenMailRefusesBeforeAnythingIsTried(t *testing.T) {
	cases := []struct {
		code, text string
		want       error
		hint       string
	}{
		{"-1743", "Not authorized to send Apple events to Mail.", bridge.ErrPermission, "Automation"},
		{"-1744", "User consent would be required.", bridge.ErrPermission, AutomationLink},
		{"-600", "Application isn't running.", bridge.ErrClientNotRunning, "Open Mail"},
	}
	for _, c := range cases {
		t.Run(c.code, func(t *testing.T) {
			var refs []bridge.MessageRef
			f := newFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) { refs = inboxRefs(md, 30) })
			f.runner.before = func(string) error { return osascriptFailure(c.code, c.text) }
			results, err := f.b.Move(ctx, refs, bridge.Folder{AccountRef: gmail, Path: "2026/11"})
			if !errors.Is(err, c.want) || results != nil {
				t.Fatalf("got %d results and err %v, want no results and %v", len(results), err, c.want)
			}
			if !strings.Contains(err.Error(), c.hint) {
				t.Errorf("the message should say what to do (%q): %v", c.hint, err)
			}
			for _, r := range refs {
				id, _ := strconv.ParseInt(r.Ref, 10, 64)
				if f.runner.state.Where(id) != "INBOX" {
					t.Fatal("a message moved although Mail refused")
				}
			}
		})
	}
}

func TestMoveStopsAfterATimeout(t *testing.T) {
	t.Run("the script reports the timeout part-way", func(t *testing.T) {
		var refs []bridge.MessageRef
		f := newFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) { refs = inboxRefs(md, 60) })
		f.runner.state.FailMove = map[string]string{refs[2].Ref: "-1712"}
		results, err := f.b.Move(ctx, refs, bridge.Folder{AccountRef: gmail, Path: "2026/11"})
		if err != nil {
			t.Fatal(err)
		}
		if len(results) != 60 {
			t.Fatalf("%d results", len(results))
		}
		if results[0].Err != nil || results[1].Err != nil {
			t.Errorf("the first two moved before the timeout: %v %v", results[0].Err, results[1].Err)
		}
		for i := 2; i < 60; i++ {
			if !errors.Is(results[i].Err, ErrTooSlow) {
				t.Fatalf("message %d: %v, want ErrTooSlow", i, results[i].Err)
			}
		}
		if !strings.Contains(results[59].Err.Error(), "not tried") {
			t.Errorf("a message in a later batch should say it was not tried: %v", results[59].Err)
		}
		if n := f.runner.calls(scripts.Move); n != 1 {
			t.Errorf("Mail was asked %d times; after a timeout it must be left alone", n)
		}
	})

	t.Run("osascript itself is killed", func(t *testing.T) {
		var refs []bridge.MessageRef
		f := newFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) { refs = inboxRefs(md, 30) })
		f.runner.before = func(string) error { return osascriptFailure("-1712", "AppleEvent timed out.") }
		results, err := f.b.Move(ctx, refs, bridge.Folder{AccountRef: gmail, Path: "2026/11"})
		if err != nil {
			t.Fatalf("a timeout is reported per message, because some may have moved: %v", err)
		}
		for i, r := range results {
			if !errors.Is(r.Err, ErrTooSlow) {
				t.Fatalf("message %d: %v", i, r.Err)
			}
		}
	})

	t.Run("a missing folder fails the batch but not the run", func(t *testing.T) {
		var refs []bridge.MessageRef
		f := newFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) { refs = inboxRefs(md, 30) })
		results, err := f.b.Move(ctx, refs, bridge.Folder{AccountRef: gmail, Path: "No/Such/Folder"})
		if err != nil {
			t.Fatal(err)
		}
		for i, r := range results {
			if !errors.Is(r.Err, bridge.ErrNotFound) {
				t.Fatalf("message %d: %v", i, r.Err)
			}
		}
		if n := f.runner.calls(scripts.Move); n != 2 {
			t.Errorf("%d runs, want 2", n)
		}
	})
}

func TestMoveCanBeStoppedBetweenBatches(t *testing.T) {
	var refs []bridge.MessageRef
	f := newFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) { refs = inboxRefs(md, 60) })
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	f.runner.before = func(script string) error {
		if script == scripts.Move {
			cancel() // the person presses Ctrl-C while the first batch is with Mail
		}
		return nil
	}
	results, err := f.b.Move(runCtx, refs, bridge.Folder{AccountRef: gmail, Path: "2026/11"})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 60 {
		t.Fatalf("%d results", len(results))
	}
	for i, r := range results {
		switch {
		case i < 25 && r.Err != nil:
			t.Fatalf("message %d was in the batch Mail finished: %v", i, r.Err)
		case i >= 25 && !errors.Is(r.Err, context.Canceled):
			t.Fatalf("message %d: %v, want a stop", i, r.Err)
		}
	}
	if n := f.runner.calls(scripts.Move); n != 1 {
		t.Errorf("%d runs after the stop, want 1", n)
	}

	// Already stopped before the call: nothing is asked of Mail at all.
	f2 := newFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) { refs = inboxRefs(md, 3) })
	results, err = f2.b.Move(runCtx, refs, bridge.Folder{AccountRef: gmail, Path: "2026/11"})
	if err != nil || len(results) != 3 || !errors.Is(results[0].Err, context.Canceled) || f2.runner.calls(scripts.Move) != 0 {
		t.Errorf("stopped before the call: %v %v", results, err)
	}
}

func TestMoveGroupsBySourceFolder(t *testing.T) {
	var refs []bridge.MessageRef
	f := newFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) {
		for i := 0; i < 6; i++ {
			label := "INBOX"
			if i%2 == 1 {
				label = "Receipts"
			}
			id := md.AddMessage(applemailtest.Message{Labels: []string{label}, NoFile: true})
			refs = append(refs, bridge.MessageRef{AccountRef: gmail, FolderRef: md.MailboxURL(gmail, label), Ref: itoa(id)})
		}
	})
	results, err := f.b.Move(ctx, refs, bridge.Folder{Ref: f.md.MailboxURL(gmail, "2026/11")})
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range results {
		if r.Ref != refs[i] || r.Err != nil {
			t.Errorf("result %d: %+v", i, r)
		}
	}
	runs := moveArgs(t, f.runner.state)
	if len(runs) != 2 || runs[0].Source != "INBOX" || runs[1].Source != "Receipts" {
		t.Fatalf("runs: %+v", runs)
	}
	want := [][]string{{refs[0].Ref, refs[2].Ref, refs[4].Ref}, {refs[1].Ref, refs[3].Ref, refs[5].Ref}}
	for i, run := range runs {
		var got []string
		for _, id := range run.IDs {
			got = append(got, itoa(id))
		}
		if !reflect.DeepEqual(got, want[i]) {
			t.Errorf("run %d moved %v, want %v", i, got, want[i])
		}
	}
}

func TestMoveLeavesOutWhatItCannotMove(t *testing.T) {
	var good bridge.MessageRef
	f := newFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) { good = inboxRefs(md, 1)[0] })
	inbox := f.md.MailboxURL(gmail, "INBOX")
	refs := []bridge.MessageRef{
		{AccountRef: gmail, FolderRef: f.md.MailboxURL(gmail, "2026/11"), Ref: "501"},                                             // already there
		{AccountRef: applemailtest.OutlookAccount, FolderRef: f.md.MailboxURL(applemailtest.OutlookAccount, "Inbox"), Ref: "502"}, // another account
		{AccountRef: gmail, FolderRef: inbox, Ref: "not-a-number"},
		{AccountRef: gmail, FolderRef: "", Ref: "504"},
		{AccountRef: gmail, FolderRef: "thunderbird-folder-17", Ref: "505"},
		{AccountRef: gmail, FolderRef: inbox, Ref: "0"},
		good,
		{AccountRef: applemailtest.OtherAccount, FolderRef: inbox, Ref: "507"}, // the account and the folder disagree
	}
	results, err := f.b.Move(ctx, refs, bridge.Folder{AccountRef: gmail, Ref: f.md.MailboxURL(gmail, "2026/11"), Path: "2026/11"})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != len(refs) {
		t.Fatalf("%d results for %d messages", len(results), len(refs))
	}
	if results[0].Err != nil || results[0].NewRef != "501" {
		t.Errorf("already in the folder: %+v", results[0])
	}
	if results[1].Err == nil || !strings.Contains(results[1].Err.Error(), "another account") {
		t.Errorf("another account: %v", results[1].Err)
	}
	for _, i := range []int{2, 3, 4, 5} {
		if !errors.Is(results[i].Err, bridge.ErrNotFound) {
			t.Errorf("result %d: %v, want not found", i, results[i].Err)
		}
	}
	if results[6].Err != nil {
		t.Errorf("the one good message: %v", results[6].Err)
	}
	if results[7].Err == nil {
		t.Error("a reference whose account and folder disagree was accepted")
	}
	runs := moveArgs(t, f.runner.state)
	if len(runs) != 1 || len(runs[0].IDs) != 1 || itoa(runs[0].IDs[0]) != good.Ref {
		t.Errorf("only the good message should reach Mail: %+v", runs)
	}

	// Nothing to do, and a folder that is not Apple Mail's.
	if results, err := f.b.Move(ctx, nil, bridge.Folder{AccountRef: gmail, Path: "2026/11"}); results != nil || err != nil {
		t.Errorf("no messages: %v %v", results, err)
	}
	if _, err := f.b.Move(ctx, refs, bridge.Folder{}); !errors.Is(err, bridge.ErrNotFound) {
		t.Errorf("empty folder: %v", err)
	}
	if _, err := f.b.Move(ctx, refs, bridge.Folder{Ref: "thunderbird-folder-3"}); !errors.Is(err, bridge.ErrNotFound) {
		t.Errorf("another client's folder: %v", err)
	}
}

func TestMoveOpensMailOnce(t *testing.T) {
	var refs []bridge.MessageRef
	f := newFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) { refs = inboxRefs(md, 60) })
	state := f.runner.state
	state.Running = false
	launches := 0
	f.b.launch = func(context.Context) error { launches++; state.Running = true; return nil }
	results, err := f.b.Move(ctx, refs, bridge.Folder{AccountRef: gmail, Path: "2026/11"})
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range results {
		if r.Err != nil {
			t.Fatalf("message %d: %v", i, r.Err)
		}
	}
	if launches != 1 {
		t.Errorf("Mail was opened %d times, want 1", launches)
	}
	if n := f.runner.calls(scripts.Move); n != 4 {
		t.Errorf("%d runs, want 4 (one refused while Mail was closed, then three)", n)
	}
}

func TestMapScriptError(t *testing.T) {
	cases := []struct {
		code, message string
		want          error  // nil = a general problem, none of the named errors
		says          string // words the person must see
	}{
		{"-600", "Application isn't running.", bridge.ErrClientNotRunning, "Open Mail"},
		{"MAIL_NOT_RUNNING", "Mail is closed.", bridge.ErrClientNotRunning, "Open Mail"},
		{"-1743", "Not authorized to send Apple events to Mail.", bridge.ErrPermission, "Privacy & Security > Automation"},
		{"-1744", "", bridge.ErrPermission, AutomationLink},
		{"SCRIPT_ERROR", "Error: Not authorized to send Apple events to Mail.", bridge.ErrPermission, "Automation"},
		{"-1728", "Can't get object.", bridge.ErrNotFound, "Can't get object."},
		{"-1728", "", bridge.ErrNotFound, "could not find"},
		{"NOT_FOUND", "The message is not in that folder.", bridge.ErrNotFound, "not in that folder"},
		{"MAILBOX_MISSING", "Mail has no folder with that name.", bridge.ErrNotFound, "no folder"},
		{"ACCOUNT_MISSING", "Mail has no account with that id.", bridge.ErrNotFound, "no account"},
		{"-1712", "AppleEvent timed out.", ErrTooSlow, "try again in a few minutes"},
		{"TIMEOUT", "Not tried: Mail took too long.", ErrTooSlow, "try again"},
		{"MAILBOX_NOT_CONFIRMED", "2026/12", nil, "Check the folder list in Mail"},
		{"BAD_REQUEST", "The folder path has an empty level.", nil, "empty level"},
		{"-10000", "AppleEvent handler failed.", nil, "-10000"},
		{"", "", nil, "no details given"},
	}
	named := []error{bridge.ErrClientNotRunning, bridge.ErrPermission, bridge.ErrNotFound, ErrTooSlow, bridge.ErrUnsupported, bridge.ErrBodyNotLocal}
	for _, c := range cases {
		err := mapScriptError(c.code, c.message)
		if err == nil {
			t.Errorf("%s: no error", c.code)
			continue
		}
		for _, n := range named {
			if got, want := errors.Is(err, n), n == c.want; got != want {
				t.Errorf("code %q: errors.Is(%v) = %v, want %v (%v)", c.code, n, got, want, err)
			}
		}
		if !strings.Contains(err.Error(), c.says) {
			t.Errorf("code %q: the message should contain %q: %v", c.code, c.says, err)
		}
	}
}

func TestCodeInText(t *testing.T) {
	cases := map[string]string{
		"execution error: Error: Not authorized to send Apple events to Mail. (-1743)": "-1743",
		"exit status 1: execution error: Error: Application isn't running. (-600)":     "-600",
		"execution error: Error: AppleEvent timed out. (-1712)":                        "-1712",
		"Error: An error occurred.":                                                    "",
		"moved 3 messages (25 asked)":                                                  "",
		"a made-up amount (-5)":                                                        "",
		"":                                                                             "",
	}
	for text, want := range cases {
		if got := codeInText(text); got != want {
			t.Errorf("codeInText(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestScriptAnswersThatMakeNoSense(t *testing.T) {
	f := newFixture(t, applemailtest.VariantMacOS26, nil)
	answers := map[string]string{
		"not JSON":             "Mail got an error: something",
		"empty":                "",
		"failed with no error": `{"ok":false,"data":null,"error":null}`,
		"code hidden in text":  `{"ok":false,"data":null,"error":{"code":"SCRIPT_ERROR","message":"Error: Can't get object. (-1728)"}}`,
		"wrong shape of data":  `{"ok":true,"data":"a string","error":null}`,
	}
	for name, answer := range answers {
		t.Run(name, func(t *testing.T) {
			b, err := New(Options{MailDir: f.md.Dir, AccountsDB: f.md.AccountsDB, Runner: answerRunner(answer)})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = b.Close() }()
			_, err = b.EnsureFolder(ctx, gmail, "2026/12")
			if err == nil {
				t.Fatal("a broken answer was accepted")
			}
			if name == "code hidden in text" && !errors.Is(err, bridge.ErrNotFound) {
				t.Errorf("err = %v, want not found", err)
			}
		})
	}
}

// answerRunner answers every script with the same text.
type answerRunner string

func (a answerRunner) Run(context.Context, string, string) ([]byte, error) { return []byte(a), nil }

func TestInnerTimeout(t *testing.T) {
	cases := map[time.Duration]int{
		120 * time.Second:      115,
		10 * time.Second:       5,
		8 * time.Second:        4,
		time.Second:            1,
		100 * time.Millisecond: 1,
	}
	for outer, want := range cases {
		b := &Bridge{scriptTimeout: outer}
		if got := b.innerTimeoutSeconds(); got != want {
			t.Errorf("with %s the script gets %ds, want %ds", outer, got, want)
		}
	}
}

func TestClientLink(t *testing.T) {
	b := &Bridge{}
	cases := map[string]string{
		"<abc123@mail.example.org>":        "message://%3Cabc123@mail.example.org%3E",
		"abc123@mail.example.org":          "message://%3Cabc123@mail.example.org%3E",
		"  <abc123@mail.example.org>\r\n":  "message://%3Cabc123@mail.example.org%3E",
		"<a b/c%d?e#f@example.org>":        "message://%3Ca%20b%2Fc%25d%3Fe%23f@example.org%3E",
		"<CAF+x=1$2.3_4-5~6@mail.example>": "message://%3CCAF+x=1$2.3_4-5~6@mail.example%3E",
		"<ünïcode@example.org>":            "message://%3C%C3%BCn%C3%AFcode@example.org%3E",
		"<\"quoted\"<inner>@example.org>":  "message://%3C%22quoted%22%3Cinner%3E@example.org%3E",
		"":                                 "",
		"   ":                              "",
		"<>":                               "",
	}
	for id, want := range cases {
		if got := b.ClientLink(id); got != want {
			t.Errorf("ClientLink(%q) = %q, want %q", id, got, want)
		}
	}
	if b.Client() != bridge.ClientAppleMail {
		t.Errorf("Client() = %q", b.Client())
	}
}

// osascriptFailure mimics what the real runner returns when osascript exits with an Apple error.
func osascriptFailure(code, text string) error {
	return &RunError{Stderr: fmt.Sprintf("execution error: Error: %s (%s)", text, code), Err: errors.New("exit status 1")}
}
