package filer_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/thunderbird"
	"github.com/agentic-incubator/sully/internal/bridge/thunderbird/thunderbirdtest"
	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/filer"
	"github.com/agentic-incubator/sully/internal/store"
	"github.com/agentic-incubator/sully/internal/store/storetest"
	"github.com/agentic-incubator/sully/internal/syncer"
)

// Every part that is sully's own, in a line: the Thunderbird bridge talking to the stand-in add-on,
// sync into a real index, and the filer working from that index. Gmail keeps sent mail in Sent, so
// Thunderbird can only copy it: the stand-in answers "copied, not moved" for it, as the add-on does.
//
// The message must then be in both folders, be asked for once, stay in Sent as far as sully's index
// knows, and never be asked for again, whatever else is filed around it.
func TestThunderbirdCopiedNotMovedEndToEnd(t *testing.T) {
	const (
		gmail = "account1"
		sent  = "[Gmail]/Sent Mail"
		reply = "g4.reply@example.com"
	)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	addon := thunderbirdtest.NewFakeAddon(t)
	o := addon.Options()
	o.Now = clock
	tb, err := thunderbird.New(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tb.Close() })
	db := storetest.OpenTemp(t)
	db.SetClock(clock)
	sync := func() {
		t.Helper()
		if _, err := syncer.Discover(ctx, tb, db); err != nil {
			t.Fatal(err)
		}
		if _, err := syncer.Run(ctx, tb, db, syncer.Options{Refresh: []string{bridge.RoleInbox, bridge.RoleSent}, Now: clock}); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.Default().File
	cfg.Sent = true
	restarted := func() *filer.Filer {
		return &filer.Filer{Client: tb, Store: db, Config: cfg, Zone: time.UTC, Now: clock}
	}
	gmailID := func() int64 {
		t.Helper()
		accounts, err := db.Accounts(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range accounts {
			if a.ClientRef == gmail {
				return a.ID
			}
		}
		t.Fatalf("no account %s in the index: %+v", gmail, accounts)
		return 0
	}

	sync()
	now = now.Add(10 * time.Minute)
	rep, err := restarted().Run(ctx, filer.Options{AccountIDs: []int64{gmailID()}})
	if err != nil {
		t.Fatalf("first run: %v (report %+v)", err, rep)
	}
	var told []filer.Failure
	for _, f := range rep.Failures {
		if f.FromFolder == sent {
			told = append(told, f)
		}
	}
	if len(told) != 1 || !strings.Contains(told[0].Reason, "will not ask again") || !strings.Contains(told[0].Reason, "it is now in both folders") {
		t.Fatalf("failures = %+v, want the sent message, once, with what happened in plain words", rep.Failures)
	}
	if rep.ClientDown || rep.NeedsPermission || rep.Moved == 0 {
		t.Errorf("report = %+v, want the Inbox mail filed and nothing about Thunderbird as a whole", rep)
	}
	// Sent mail goes beside the mail it answers, so the month folder is the one the filer chose.
	both := addon.Where(gmail, reply)
	if !reflect.DeepEqual(both, []string{told[0].ToFolder, "[Gmail]/All Mail", sent}) {
		t.Fatalf("the sent message is in %v, want %s and still Sent", both, told[0].ToFolder)
	}
	moves := addon.Count("move")

	// Look after look, and restart after restart: it is never asked for again.
	for range 3 {
		now = now.Add(time.Hour)
		sync()
		f := restarted()
		plan, err := f.Plan(ctx, filer.Options{AccountIDs: []int64{gmailID()}})
		if err != nil || plan.CantMove != 1 || plan.Due != 0 {
			t.Errorf("plan after a restart: %+v, %v", plan, err)
		}
		if rep, err := f.Run(ctx, filer.Options{AccountIDs: []int64{gmailID()}}); err != nil || rep.Moved != 0 || rep.Failed != 0 {
			t.Errorf("run after a restart: %+v, %v", rep, err)
		}
	}
	if got := addon.Count("move"); got != moves {
		t.Errorf("Thunderbird was asked to move mail %d more times", got-moves)
	}
	if got := addon.Where(gmail, reply); !reflect.DeepEqual(got, both) {
		t.Errorf("the sent message is now in %v", got)
	}

	// sully's index still has it in Sent, and the filing log has the one try with its reason.
	cands, err := db.Candidates(ctx, gmailID(), []string{bridge.RoleSent}, 0)
	if err != nil || len(cands) != 1 || cands[0].MessageHdr != reply || cands[0].FolderPath != sent {
		t.Errorf("sent mail in the index: %+v, %v", cands, err)
	}
	log, err := db.FilingLog(ctx, store.FilingFilter{})
	if err != nil {
		t.Fatal(err)
	}
	tries := 0
	for _, e := range log {
		if e.MessageHdr == reply {
			tries++
			if !e.ConfirmedAt.IsZero() || e.Error != told[0].Reason {
				t.Errorf("log entry = %+v", e)
			}
		}
	}
	if tries != 1 {
		t.Errorf("the filing log has %d entries for the sent message, want 1", tries)
	}
	// The filer got there without knowing the Thunderbird bridge: only through package bridge's
	// errors of the same names.
	if !errors.Is(thunderbird.ErrCopiedNotMoved, bridge.ErrCopiedNotMoved) {
		t.Error("ErrCopiedNotMoved is no longer a bridge.ErrCopiedNotMoved; the filer would ask again and again")
	}
	if !errors.Is(thunderbird.ErrRefused, bridge.ErrRefused) {
		t.Error("ErrRefused is no longer a bridge.ErrRefused; the filer would ask again and again")
	}
}
