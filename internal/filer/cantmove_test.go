package filer

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/store"
)

// cannot is what a mail client says when it will never make a move. Like the Thunderbird bridge's own
// two errors it is one of package bridge's two (kind), is also a bridge.ErrUnsupported, and keeps its
// own words.
type cannot struct {
	text string
	kind error
}

func (c cannot) Error() string { return c.text }

func (c cannot) Unwrap() []error { return []error{c.kind, bridge.ErrUnsupported} }

var (
	errCopied  = cannot{"the message was copied instead of moved, so it is now in both folders", bridge.ErrCopiedNotMoved}
	errRefused = cannot{"refused by the mail app's rules: nothing is ever moved into Trash", bridge.ErrRefused}
)

// stubborn is a mail client that will not move some messages. For those it answers with the error
// given for them and leaves them where they are; a copy, if that is what it made, lands in copies.
// Every other message goes to the made-up client.
type stubborn struct {
	inner  bridge.Organizer
	wont   map[string]error // by Message-ID: what it says instead of moving
	asked  map[string]int   // by Message-ID: how often a move was asked for
	copies map[string]int   // by Message-ID: how many copies it has left in month folders
}

func newStubborn(inner bridge.Organizer, wont map[string]error) *stubborn {
	return &stubborn{inner: inner, wont: wont, asked: map[string]int{}, copies: map[string]int{}}
}

func (s *stubborn) EnsureFolder(ctx context.Context, accountRef, path string) (bridge.Folder, error) {
	return s.inner.EnsureFolder(ctx, accountRef, path)
}

func (s *stubborn) Move(ctx context.Context, refs []bridge.MessageRef, to bridge.Folder) ([]bridge.MoveResult, error) {
	results := make([]bridge.MoveResult, len(refs))
	var rest []bridge.MessageRef
	var at []int
	for i, ref := range refs {
		s.asked[ref.MessageID]++
		if err := s.wont[ref.MessageID]; err != nil {
			if errors.Is(err, bridge.ErrCopiedNotMoved) {
				s.copies[ref.MessageID]++
			}
			results[i] = bridge.MoveResult{Ref: ref, Err: err}
			continue
		}
		rest = append(rest, ref)
		at = append(at, i)
	}
	if len(rest) > 0 {
		moved, err := s.inner.Move(ctx, rest, to)
		if err != nil {
			return nil, err
		}
		for k, i := range at {
			results[i] = moved[k]
		}
	}
	return results, nil
}

// A move the mail app cannot make is asked for once. The message is not recorded as filed, the
// person is told once why, and sully never asks again: not on the next check, not a month later, not
// after a restart, not in a backfill. Asking again could only repeat a refusal or make another copy.
func TestMoveTheMailAppCannotMakeIsAskedForOnce(t *testing.T) {
	cases := []struct {
		name string
		err  error
		says string
	}{
		{"copied instead of moved", fmt.Errorf("%w: the server kept the original", errCopied), "it is now in both folders"},
		{"refused by the mail app's rules", errRefused, "refused by the mail app's rules"},
		// Package bridge's own two errors, from a mail client that has no words of its own for them.
		{"copied, in the bridge's words", fmt.Errorf("move: %w", bridge.ErrCopiedNotMoved), "copied instead of moved"},
		{"refused, in the bridge's words", fmt.Errorf("%w: nothing is ever moved into Trash", bridge.ErrRefused), "nothing is ever moved into Trash"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			stuck := w.add(gmailRef, "INBOX", mailSpec{id: "stuck@example.net", received: day(2026, 12, 1)})
			fine := w.add(gmailRef, "INBOX", mailSpec{id: "fine@example.net", received: day(2026, 12, 2)})
			flaky := w.add(gmailRef, "INBOX", mailSpec{id: "flaky@example.net", received: day(2026, 12, 3)})
			client := newStubborn(w.client, map[string]error{"stuck@example.net": tc.err, "flaky@example.net": errBoom})
			f := w.filer(nil)
			f.Client = client

			// The first run asks for all three. It does not end in an error: the mail app is there
			// and has every permission, it just would not move two of them.
			rep, err := f.Run(bg(), Options{})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if rep.Moved != 1 || rep.Failed != 2 || rep.Remaining != 0 || rep.ClientDown || rep.NeedsPermission || rep.Paused {
				t.Errorf("report = %+v", rep)
			}
			if w.where(fine) != "2026/12" || !w.store.filed(fine) {
				t.Errorf("the ordinary message was not filed: it is in %q", w.where(fine))
			}

			// Told once, in plain words, in the report and in the filing log.
			var told []Failure
			for _, fail := range rep.Failures {
				if fail.MessageID == stuck {
					told = append(told, fail)
				}
			}
			if len(told) != 1 {
				t.Fatalf("failures = %+v, want one for the message that could not be moved", rep.Failures)
			}
			reason := told[0].Reason
			if !strings.HasPrefix(reason, reasonNotAgain) || !strings.Contains(reason, tc.says) {
				t.Errorf("reason = %q, want it to say sully will not ask again and %q", reason, tc.says)
			}
			if strings.Contains(reason, "not running") || strings.Contains(reason, "sully doctor") {
				t.Errorf("reason = %q reads like a closed mail app or a missing permission", reason)
			}
			if told[0].FromFolder != "INBOX" || told[0].ToFolder != "2026/12" {
				t.Errorf("failure = %+v", told[0])
			}

			// Not recorded as filed: the index still has it in the Inbox, and the log row is a failure.
			notFiled := func(when string) {
				t.Helper()
				if got := w.store.msg(stuck).FolderPath; got != "INBOX" {
					t.Errorf("%s: sully's index has the message in %q, want INBOX", when, got)
				}
				if w.store.filed(stuck) {
					t.Errorf("%s: the filing log says the message was filed", when)
				}
				entries := w.store.entriesFor(stuck)
				if len(entries) != 1 || !entries[0].ConfirmedAt.IsZero() || entries[0].Error != reason {
					t.Errorf("%s: log for the message = %+v, want the one failed row", when, entries)
				}
				if got := client.asked["stuck@example.net"]; got != 1 {
					t.Errorf("%s: the mail app was asked %d times to move it, want once", when, got)
				}
			}
			notFiled("after the first run")

			// The watcher keeps checking: seconds, minutes, hours and weeks later it never asks again,
			// while the message that failed for an ordinary reason is tried again after its wait.
			for _, wait := range []time.Duration{15 * time.Second, time.Minute, time.Hour, 24 * time.Hour, 30 * 24 * time.Hour} {
				w.now = w.now.Add(wait)
				rep := mustRun(t, f, Options{})
				for _, fail := range rep.Failures {
					if fail.MessageID == stuck {
						t.Errorf("%s later: told again: %+v", wait, fail)
					}
				}
				if rep.Plan.CantMove != 1 || rep.Plan.Accounts[0].CantMove != 1 || rep.Remaining != 0 {
					t.Errorf("%s later: plan = %+v, remaining %d; want the message counted under CantMove", wait, rep.Plan, rep.Remaining)
				}
				notFiled(wait.String() + " later")
			}
			if got := client.asked["flaky@example.net"]; got < 3 {
				t.Errorf("the message that failed for an ordinary reason was asked for %d times, want it tried again", got)
			}
			if w.where(flaky) != "INBOX" {
				t.Errorf("the flaky message is in %q", w.where(flaky))
			}

			// sully is restarted: a new Filer has forgotten ordinary failures, but reads this one back
			// from the filing log. The plan asks the mail app for nothing and already knows.
			f = w.filer(nil)
			f.Client = client
			flakyAsked := client.asked["flaky@example.net"]
			if plan := mustPlan(t, f, Options{}); plan.CantMove != 1 || plan.Due != 1 || plan.Retrying != 0 {
				t.Errorf("after a restart the plan = %+v, want 1 under CantMove and the flaky one due", plan)
			}
			mustRun(t, f, Options{})
			if client.asked["flaky@example.net"] != flakyAsked+1 {
				t.Error("after a restart the ordinary failure was not tried again at once")
			}
			notFiled("after a restart")

			// Nor does a backfill or a refile ask for it.
			f = w.filer(nil)
			f.Client = client
			w.now = w.now.Add(24 * time.Hour)
			mustRun(t, f, Options{Backfill: true, Refile: true})
			notFiled("after a backfill")
			if errors.Is(tc.err, bridge.ErrCopiedNotMoved) && client.copies["stuck@example.net"] != 1 {
				t.Errorf("%d copies were made, want the one from the first try", client.copies["stuck@example.net"])
			}
		})
	}
}

// A plain "not supported here" for one message is not a refusal for good: the mail app could not do
// it here and now, and a missing piece may be put right. sully does not give up on that message. It
// waits, as after any failure, and asks again; a restart forgets the wait and asks at once.
func TestPlainUnsupportedForOneMessageIsTriedAgain(t *testing.T) {
	for name, unsupported := range map[string]error{
		"bare":    bridge.ErrUnsupported,
		"wrapped": fmt.Errorf("%w: a made-up missing piece", bridge.ErrUnsupported),
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			stuck := w.add(gmailRef, "INBOX", mailSpec{id: "stuck@example.net", received: day(2026, 12, 1)})
			fine := w.add(gmailRef, "INBOX", mailSpec{id: "fine@example.net", received: day(2026, 12, 2)})
			client := newStubborn(w.client, map[string]error{"stuck@example.net": unsupported})
			f := w.filer(nil)
			f.Client = client

			rep, err := f.Run(bg(), Options{})
			if err != nil || rep.Moved != 1 || rep.Failed != 1 || rep.ClientDown || rep.NeedsPermission {
				t.Fatalf("err = %v, report = %+v", err, rep)
			}
			if w.where(fine) != "2026/12" {
				t.Errorf("the ordinary message is in %q", w.where(fine))
			}
			reason := rep.Failures[0].Reason
			if strings.HasPrefix(reason, reasonNotAgain) || !strings.Contains(reason, "can't make this move") {
				t.Errorf("reason = %q, want a failure sully tries again", reason)
			}
			if e := w.store.entriesFor(stuck); len(e) != 1 || e[0].Error != reason {
				t.Errorf("log = %+v", e)
			}
			if plan := mustPlan(t, f, Options{}); plan.CantMove != 0 || plan.Retrying != 1 {
				t.Errorf("plan = %+v, want the message waiting to be tried again", plan)
			}

			// Within the wait it is not asked for; after the wait it is, and the wait grows.
			w.now = w.now.Add(15 * time.Second)
			mustRun(t, f, Options{})
			if got := client.asked["stuck@example.net"]; got != 1 {
				t.Errorf("asked %d times within the first minute, want once", got)
			}
			w.now = w.now.Add(time.Minute)
			if rep := mustRun(t, f, Options{}); rep.Failed != 1 || rep.Plan.CantMove != 0 {
				t.Errorf("after the wait: %+v", rep)
			}
			if got := client.asked["stuck@example.net"]; got != 2 {
				t.Errorf("asked %d times after the first wait, want twice", got)
			}
			w.now = w.now.Add(time.Minute)
			mustRun(t, f, Options{})
			if got := client.asked["stuck@example.net"]; got != 2 {
				t.Errorf("asked %d times one minute after the second failure, want the wait to have grown", got)
			}

			// A restarted sully reads nothing back that holds the message: it asks at once.
			restarted := w.filer(nil)
			restarted.Client = client
			if plan := mustPlan(t, restarted, Options{}); plan.CantMove != 0 || plan.Due != 1 {
				t.Errorf("after a restart the plan = %+v, want the message due", plan)
			}
			// The missing piece is put right: the message is filed.
			delete(client.wont, "stuck@example.net")
			if rep := mustRun(t, restarted, Options{}); rep.Moved != 1 || rep.Failed != 0 {
				t.Errorf("after it was put right: %+v", rep)
			}
			if w.where(stuck) != "2026/12" || !w.store.filed(stuck) {
				t.Errorf("the message is in %q", w.where(stuck))
			}
		})
	}
}

// When the mail app refuses a whole request as unsupported, nothing says the single messages are the
// trouble: the computer may lack something that can be put right. Those stay due and are tried again.
func TestWholeRequestUnsupportedIsTriedAgain(t *testing.T) {
	w := newWorld(t)
	ids := addFive(w)
	client := &failingMoves{Organizer: w.client, err: fmt.Errorf("%w: a made-up missing piece", bridge.ErrUnsupported)}
	f := w.filer(func(c *config.File) { c.Batch = 5 })
	f.Client = client

	rep, err := f.Run(bg(), Options{})
	if !errors.Is(err, bridge.ErrUnsupported) || rep.Failed != 5 || rep.Moved != 0 || rep.ClientDown || rep.NeedsPermission {
		t.Fatalf("err = %v, report = %+v", err, rep)
	}
	for _, id := range ids {
		e := w.store.entriesFor(id)
		if len(e) != 1 || !strings.Contains(e[0].Error, "can't make this move") || !strings.Contains(e[0].Error, "a made-up missing piece") {
			t.Errorf("log for message %d = %+v", id, e)
		}
		if strings.HasPrefix(e[0].Error, reasonNotAgain) {
			t.Errorf("message %d was given up for good: %q", id, e[0].Error)
		}
	}
	// The missing piece is put right: after the usual wait, and at once after a restart, all is filed.
	f.Client = w.client
	if plan := mustPlan(t, f, Options{}); plan.CantMove != 0 || plan.Retrying != 5 {
		t.Errorf("plan = %+v, want all five waiting to be tried again", plan)
	}
	restarted := w.filer(nil)
	if rep := mustRun(t, restarted, Options{}); rep.Moved != 5 || rep.Plan.CantMove != 0 {
		t.Errorf("after a restart: %+v", rep)
	}
}

// noLog is an index whose filing log cannot be read.
type noLog struct{ *memStore }

func (noLog) FilingLog(context.Context, store.FilingFilter) ([]store.FilingEntry, error) {
	return nil, errBoom
}

// Without the filing log sully cannot know which moves it must not ask for again, so it asks for none.
func TestNoFilingWithoutTheFilingLog(t *testing.T) {
	w := newWorld(t)
	id := w.add(gmailRef, "INBOX", mailSpec{received: day(2026, 12, 1)})
	client := &counting{inner: w.client}
	f := w.filer(nil)
	f.Client = client
	f.Store = noLog{w.store}

	if _, err := f.Plan(bg(), Options{}); !errors.Is(err, errBoom) || !strings.Contains(err.Error(), "filing log") {
		t.Errorf("Plan: %v, want an error about the filing log", err)
	}
	rep, err := f.Run(bg(), Options{})
	if !errors.Is(err, errBoom) || rep.Moved != 0 || len(client.moves) != 0 || w.where(id) != "INBOX" {
		t.Errorf("Run: %v, report = %+v, %d move requests", err, rep, len(client.moves))
	}
	// Once the log can be read again, the same Filer carries on.
	f.Store = w.store
	if rep := mustRun(t, f, Options{}); rep.Moved != 1 {
		t.Errorf("after the log came back: %+v", rep)
	}
}

// Moving mail back is asked for by the person each time, so nothing is held back there. The reason
// still says what the mail app did, and the log keeps the message as filed.
func TestUnfileSaysWhenTheMailAppCopiedInstead(t *testing.T) {
	w := newWorld(t)
	id := w.add(gmailRef, "INBOX", mailSpec{id: "a@example.net", received: day(2026, 12, 1)})
	f := w.filer(nil)
	mustRun(t, f, Options{})
	w.client.FailMove["a@example.net"] = errCopied

	rep, err := f.Unfile(bg(), UnfileOptions{All: true})
	if err != nil || rep.Moved != 0 || rep.Failed != 1 || rep.ClientDown || rep.NeedsPermission {
		t.Fatalf("err = %v, report = %+v", err, rep)
	}
	if got := rep.Failures[0].Reason; !strings.Contains(got, "it is now in both folders") || strings.Contains(got, "will not ask again") {
		t.Errorf("reason = %q", got)
	}
	if e := w.store.entriesFor(id); len(e) != 1 || !e[0].UndoneAt.IsZero() || e[0].ConfirmedAt.IsZero() {
		t.Errorf("log = %+v, want the message still filed", e)
	}
}

func TestCantMoveIsOnlyAboutOneMessage(t *testing.T) {
	cases := []struct {
		err  error
		want bool
	}{
		{errCopied, true},
		{fmt.Errorf("move: %w", errRefused), true},
		{bridge.ErrCopiedNotMoved, true},
		{fmt.Errorf("%w: into Trash", bridge.ErrRefused), true},
		// "Not supported here" alone does not say "never": the message is tried again later.
		{bridge.ErrUnsupported, false},
		{fmt.Errorf("%w: the osascript program was not found", bridge.ErrUnsupported), false},
		{errBoom, false},
		{bridge.ErrNotFound, false},
		{bridge.ErrClientNotRunning, false},
		{bridge.ErrPermission, false},
		// A closed mail app or a missing permission ends the run, whatever else the error says.
		{fmt.Errorf("%w: %w", bridge.ErrClientNotRunning, bridge.ErrRefused), false},
		{fmt.Errorf("%w: %w", bridge.ErrPermission, bridge.ErrCopiedNotMoved), false},
	}
	for _, tc := range cases {
		if got := cantMove(tc.err); got != tc.want {
			t.Errorf("cantMove(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
	if got := notAgainReason(errors.New(strings.Repeat("x", 500))); len(got) > len(reasonNotAgain)+210 {
		t.Errorf("a long client error must be cut short, got %d characters", len(got))
	}
}
