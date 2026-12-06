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
)

// refusing is a mail client that refuses everything for one reason.
type refusing struct{ err error }

func (r refusing) EnsureFolder(context.Context, string, string) (bridge.Folder, error) {
	return bridge.Folder{}, r.err
}

func (r refusing) Move(context.Context, []bridge.MessageRef, bridge.Folder) ([]bridge.MoveResult, error) {
	return nil, r.err
}

func TestClientRefusals(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantInText string
	}{
		{"permission missing", fmt.Errorf("automation: %w", bridge.ErrPermission), "sully doctor"},
		{"not supported here", bridge.ErrUnsupported, "not supported"},
		{"something else", errBoom, "made-up failure"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			w.add(gmailRef, "INBOX", mailSpec{received: day(2026, 12, 1)})
			f := w.filer(nil)
			f.Client = refusing{tc.err}
			rep, err := f.Run(bg(), Options{})
			if !errors.Is(err, tc.err) || !strings.Contains(err.Error(), tc.wantInText) {
				t.Errorf("err = %v, want it to wrap %v and mention %q", err, tc.err, tc.wantInText)
			}
			if rep.Moved != 0 || rep.Failed != 0 || rep.ClientDown || rep.Remaining != 1 || len(w.store.log) != 0 {
				t.Errorf("report = %+v, log = %v", rep, w.store.log)
			}
			if want := errors.Is(tc.err, bridge.ErrPermission); rep.NeedsPermission != want {
				t.Errorf("NeedsPermission = %v, want %v", rep.NeedsPermission, want)
			}
		})
	}
}

func TestPlainReason(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{bridge.ErrClientNotRunning, "not running"},
		{fmt.Errorf("osascript: %w", bridge.ErrPermission), "sully doctor"},
		{bridge.ErrNotFound, "could not find this message"},
		{bridge.ErrUnsupported, "can't make this move"},
		// What the mail app could not do is said in its own words, not swallowed.
		{fmt.Errorf("%w: the osascript program was not found", bridge.ErrUnsupported), "the osascript program was not found"},
		{errCopied, "it is now in both folders"},
		{fmt.Errorf("move: %w", errRefused), "refused by the mail app's rules"},
		{context.Canceled, "stopped before"},
		{errNoAnswer, "gave no answer"},
		{errBoom, "made-up failure"},
	}
	for _, tc := range cases {
		if got := plainReason(tc.err); !strings.Contains(got, tc.want) {
			t.Errorf("plainReason(%v) = %q, want it to mention %q", tc.err, got, tc.want)
		}
	}
	if got := plainReason(errors.New(strings.Repeat("x", 500))); len(got) > 250 {
		t.Errorf("a long client error must be cut short, got %d characters", len(got))
	}
}

// shortAnswer is a mail client that answers for fewer messages than it was asked about.
type shortAnswer struct{ bridge.Organizer }

func (s shortAnswer) Move(ctx context.Context, refs []bridge.MessageRef, to bridge.Folder) ([]bridge.MoveResult, error) {
	return s.Organizer.Move(ctx, refs[:1], to)
}

func TestClientAnswersForFewerMessages(t *testing.T) {
	w := newWorld(t)
	first := w.add(gmailRef, "INBOX", mailSpec{received: day(2026, 12, 1)})
	second := w.add(gmailRef, "INBOX", mailSpec{received: day(2026, 12, 2)})
	f := w.filer(nil)
	f.Client = shortAnswer{w.client}
	rep := mustRun(t, f, Options{})
	if rep.Moved != 1 || rep.Failed != 1 || !strings.Contains(rep.Failures[0].Reason, "gave no answer") {
		t.Errorf("report = %+v", rep)
	}
	if w.where(first) != "2026/12" || w.where(second) != "INBOX" || w.store.msg(second).FolderPath != "INBOX" {
		t.Errorf("first in %q, second in %q", w.where(first), w.where(second))
	}
}

// bareFolders is a mail client that returns only a folder's own id, as a terse bridge might.
type bareFolders struct{ bridge.Organizer }

func (b bareFolders) EnsureFolder(ctx context.Context, accountRef, path string) (bridge.Folder, error) {
	f, err := b.Organizer.EnsureFolder(ctx, accountRef, path)
	return bridge.Folder{Ref: f.Ref}, err
}

func TestMonthFolderIsRecordedAsSuch(t *testing.T) {
	w := newWorld(t)
	id := w.add(outlookRef, "INBOX", mailSpec{received: day(2026, 12, 1)})
	f := w.filer(nil)
	f.Client = bareFolders{w.client}
	mustRun(t, f, Options{})
	folder, err := w.store.FolderByPath(bg(), w.store.account(outlookRef).ID, "2026/12")
	if err != nil || folder.Role != bridge.RoleYearMonth || folder.ClientRef != outlookRef+":2026/12" {
		t.Errorf("index folder = %+v, %v; want a year_month folder at 2026/12", folder, err)
	}
	if e := w.store.entriesFor(id); len(e) != 1 || e[0].ToFolder != "2026/12" {
		t.Errorf("log = %+v", e)
	}
}

func TestDefaultsWithoutClockOrZone(t *testing.T) {
	w := newWorld(t)
	id := w.add(outlookRef, "INBOX", mailSpec{received: time.Now().Add(-48 * time.Hour)})
	f := &Filer{Client: w.client, Store: w.store, Config: config.Default().File} // no Zone, no Now
	if rep := mustRun(t, f, Options{}); rep.Moved != 1 {
		t.Fatalf("report = %+v", rep)
	}
	want := FolderFor("{yyyy}/{mm}", w.store.msg(id).Received.In(time.Local))
	if got := w.where(id); got != want {
		t.Errorf("went to %q, want %q", got, want)
	}
}
