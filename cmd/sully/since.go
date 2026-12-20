package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/store"
	"github.com/agentic-incubator/sully/internal/syncer"
)

// metaLastSync is where sully notes when it last finished reading the mail app (RFC 3339, UTC).
const metaLastSync = "last_sync_at"

// refreshRoles are the folders sully lists again from the start on a sync, to learn what was read and
// what the person moved by hand.
var refreshRoles = []string{bridge.RoleInbox, bridge.RoleSent}

// errNeverSynced means the line between old mail and new has not been drawn yet. Without it, every
// message in the Inbox would look new.
var errNeverSynced = errors.New("sully has not looked at your mail yet, so it does not know which mail is new. Run `sully sync` first")

// filingSince reads the line between "the existing Inbox" and new mail: the moment sully's first sync
// began. Mail that arrived before it was already there; mail after it is new. (The name is from when
// sully filed mail; the line itself is still what tells old mail from new.)
func filingSince(ctx context.Context, db *store.DB) (time.Time, error) {
	value, err := db.Meta(ctx, store.MetaFilingSince)
	if err != nil {
		return time.Time{}, fmt.Errorf("could not read sully's start time from its index: %w", err)
	}
	if value == "" {
		return time.Time{}, errNeverSynced
	}
	since, err := time.Parse(time.RFC3339, value)
	if err != nil || since.IsZero() {
		return time.Time{}, fmt.Errorf("sully's index holds a start time it can't read (%q), so it can't tell old mail from new. Run `sully doctor`, and please report this", value)
	}
	return since, nil
}

// ensureFilingSince draws that line the first time and never moves it afterwards. start is when the
// sync that is under way began. first reports whether this call drew the line.
func ensureFilingSince(ctx context.Context, db *store.DB, start time.Time) (since time.Time, first bool, err error) {
	since, err = filingSince(ctx, db)
	if err == nil {
		return since, false, nil
	}
	if !errors.Is(err, errNeverSynced) {
		return time.Time{}, false, err
	}
	since = start.UTC().Truncate(time.Second)
	if err := db.SetMeta(ctx, store.MetaFilingSince, since.Format(time.RFC3339)); err != nil {
		return time.Time{}, false, fmt.Errorf("could not write sully's start time into its index: %w", err)
	}
	return since, true, nil
}

// discover asks one mail app which accounts it has, records them, and turns each on or off to match
// the settings.
func discover(ctx context.Context, src bridge.Source, db *store.DB, cfg config.Config) error {
	if _, err := syncer.DiscoverFor(ctx, src, db, cfg.Accounts.Uses); err != nil {
		return err
	}
	return syncer.Apply(ctx, db, cfg.Accounts.Uses)
}

// accountsOf lists the accounts sully's index knows for these mail apps.
func accountsOf(ctx context.Context, db *store.DB, clients []string) ([]store.Account, error) {
	all, err := db.Accounts(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the accounts from sully's index: %w", err)
	}
	var accounts []store.Account
	for _, acct := range all {
		for _, client := range clients {
			if acct.Client == client {
				accounts = append(accounts, acct)
				break
			}
		}
	}
	return accounts, nil
}

// look is the start of every sync: ask every mail app in use for its accounts, then draw the line
// between old mail and new if this is the first time. start is when the sync began. The line is drawn
// there, but only once a mail app has answered, so a first try that fails (a missing permission, say)
// leaves no line behind.
//
// accounts are the accounts of the mail apps in use, as sully's index now knows them. away lists the
// mail apps that did not answer: their accounts are the ones found the last time they did. When none
// answered, that is the error.
func look(ctx context.Context, apps *mailApps, db *store.DB, cfg config.Config, start time.Time) (accounts []store.Account, since time.Time, first bool, away []awayApp, err error) {
	away, err = apps.each(nil, func(b bridge.Bridge) error { return discover(ctx, b, db, cfg) })
	if err != nil {
		return nil, time.Time{}, false, away, err
	}
	if accounts, err = accountsOf(ctx, db, apps.clients()); err != nil {
		return nil, time.Time{}, false, away, err
	}
	since, first, err = ensureFilingSince(ctx, db, start)
	return accounts, since, first, away, err
}

// readNew copies what is new in every mail app in use into sully's index and adds the results up.
// A mail app in away is not asked again; one that stops answering now joins the list, and the others
// are still read. When none answered, that is the error.
func readNew(ctx context.Context, apps *mailApps, away []awayApp, db *store.DB, opts syncer.Options) (syncer.Result, []awayApp, error) {
	var total syncer.Result
	away, err := apps.each(away, func(b bridge.Bridge) error {
		res, err := syncer.Run(ctx, b, db, opts)
		total.Accounts += res.Accounts
		total.Folders += res.Folders
		total.Seen += res.Seen
		total.New += res.New
		total.Refreshed += res.Refreshed
		total.Left += res.Left
		return err
	})
	return total, away, err
}

// errNoAccountInUse means no Gmail or Outlook account of a mail app in use is turned on.
var errNoAccountInUse = errors.New("no Gmail or Outlook account is in use. Run `sully accounts` to see what your mail app has")

// supported reports whether sully works with this account's provider.
func supported(a store.Account) bool {
	return a.Provider == bridge.ProviderGmail || a.Provider == bridge.ProviderOutlook
}

// inUse counts the accounts sully works with.
func inUse(accounts []store.Account) int {
	n := 0
	for _, a := range accounts {
		if a.Enabled && supported(a) {
			n++
		}
	}
	return n
}
