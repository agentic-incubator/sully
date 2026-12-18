package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/query"
	"github.com/agentic-incubator/sully/internal/store"
)

// inboxWindow is how far back the doctor looks to see where new bulk mail lands.
const inboxWindow = 7 * 24 * time.Hour

// inboxTooFew is the least mail worth a word about where it lands.
const inboxTooFew = 5

// checkInbox says, for each account, where new bulk mail landed in the last 7 days (R-SETUP-6): counts,
// not a verdict. It warns in plain words only when nearly all of it reached the Inbox of an account
// the person said to hide it in, or most of it kept out of one they said to leave alone, and when
// [inbox] bulk names an account sully does not know.
//
// Gmail mail is measured as hideable (what the filter file covers); Outlook mail by the Outlook rule's
// own condition, a List-Unsubscribe or List-Id header. Mail in Junk, Spam and Trash is left out.
func checkInbox(ctx context.Context, db *store.DB, cfg config.Config, now time.Time) []checkView {
	all, err := db.Accounts(ctx)
	if err != nil {
		return []checkView{{Name: "Bulk mail and the Inbox", Detail: "Could not read the accounts: " + err.Error(), Fix: "Run `sully sync`."}}
	}
	var checks []checkView
	known := map[string]bool{}
	for _, acct := range all {
		if !acct.Enabled || !supported(acct) {
			continue
		}
		known[strings.ToLower(acct.Email)] = true
		checks = append(checks, inboxLanding(ctx, db, cfg, acct, now))
	}
	for _, entry := range cfg.Inbox.Bulk {
		if e := strings.ToLower(strings.TrimSpace(entry)); e != "" && !known[e] {
			checks = append(checks, checkView{
				Name: "Bulk mail and the Inbox: " + entry, OK: true, Warning: true,
				Detail: "inbox.bulk names " + entry + ", which is not one of the accounts sully works with.",
				Fix:    "Set inbox.bulk again without it: `sully config set inbox.bulk " + listWithout(cfg.Inbox.Bulk, entry) + "`.",
			})
		}
	}
	return checks
}

func inboxLanding(ctx context.Context, db *store.DB, cfg config.Config, acct store.Account, now time.Time) checkView {
	c := checkView{Name: "Bulk mail and the Inbox: " + acct.Email, OK: true}
	mail, err := db.InboxLanding(ctx, acct.ID, now.Add(-inboxWindow), now)
	if err != nil {
		c.Warning, c.Detail, c.Fix = true, "Not counted yet: "+err.Error(), "Run `sully sync`, then `sully doctor` again."
		return c
	}
	gmail := acct.Provider == bridge.ProviderGmail
	kept, reached := 0, 0
	uncovered := map[string]bool{}
	for _, m := range mail {
		h := query.ListHeaders{ListID: m.ListID, ListUnsubscribe: m.ListUnsubscribe, Precedence: m.Precedence, AutoSubmitted: m.AutoSubmitted}
		measured := h.ListUnsubscribe != "" || h.ListID != ""
		if gmail {
			measured = query.IsHideable(h, m.Subject, m.From)
		}
		switch {
		case !measured:
		case m.InInboxEver:
			reached++
			uncovered[strings.ToLower(m.From)] = true
		default:
			kept++
		}
	}
	total := kept + reached
	hides := cfg.Inbox.HidesBulk(acct.Email)
	what := "mail with a list header"
	if gmail {
		what = "list mail that is safe to hide"
	}
	if total < inboxTooFew {
		c.Detail = fmt.Sprintf("Last 7 days: %d %s, too early to tell where it lands.", total, what)
		return c
	}
	c.Detail = fmt.Sprintf("Last 7 days, %s: %d kept out of the Inbox, %d reached the Inbox.", what, kept, reached)
	if gmail && hides && len(uncovered) > 0 {
		c.Detail += fmt.Sprintf(" %s no filter covers: new senders, or a family you skipped.", count(len(uncovered), "sender"))
	}
	switch {
	case hides && kept*10 <= total:
		c.Warning = true
		c.Fix = "Nearly all of it reached the Inbox, so no filter or rule seems to be on yet. The guide docs/inbox.md shows how to set one up."
		if gmail {
			c.Fix += " For Gmail, `sully subs --gmail-filters FILE` writes the filters to import."
		}
	case !hides && kept*2 > total:
		c.Warning = true
		c.Fix = "Most of it kept out of the Inbox, but inbox.bulk does not name this account. If you set up a filter or rule on purpose, add it: " +
			"`sully config set inbox.bulk " + strings.Join(append(append([]string{}, cfg.Inbox.Bulk...), acct.Email), ",") + "`."
	}
	return c
}

// listWithout is the list, comma-separated, without one entry.
func listWithout(list []string, drop string) string {
	var out []string
	for _, e := range list {
		if !strings.EqualFold(strings.TrimSpace(e), strings.TrimSpace(drop)) {
			out = append(out, strings.TrimSpace(e))
		}
	}
	return strings.Join(out, ",")
}

// checkDownloaded says, for each account, whether the mail app downloaded the folder that holds mail
// kept out of the Inbox (All Mail for Gmail, Archive for Outlook), how many messages it holds and how
// far back it goes next to the Inbox (R-READ-3). sully can only find and brief what the mail app
// downloaded.
func checkDownloaded(ctx context.Context, db *store.DB) []checkView {
	all, err := db.Accounts(ctx)
	if err != nil {
		return []checkView{{Name: "Mail kept out of the Inbox", Detail: "Could not read the accounts: " + err.Error(), Fix: "Run `sully sync`."}}
	}
	var checks []checkView
	for _, acct := range all {
		if !acct.Enabled || !supported(acct) {
			continue
		}
		role, folder := bridge.RoleArchive, "Archive"
		fix := "In Mail, choose Mailbox > Synchronize for this account. If Archive stays empty, check that it shows in Mail's sidebar, then run `sully sync`."
		if acct.Provider == bridge.ProviderGmail {
			role, folder = bridge.RoleAll, "All Mail"
			fix = "In Gmail on the web, open Settings > Labels and tick \"Show in IMAP\" for All Mail. Then in Mail choose Mailbox > Synchronize, and run `sully sync`."
		}
		c := checkView{Name: folder + " downloaded: " + acct.Email, OK: true}
		spans, err := db.FolderSpans(ctx, acct.ID)
		if err != nil {
			c.Warning, c.Detail, c.Fix = true, "Could not be read: "+err.Error(), "Run `sully sync`."
			checks = append(checks, c)
			continue
		}
		var kept, inbox store.FolderSpan
		for _, s := range spans {
			switch s.Role {
			case role:
				if s.Count > kept.Count {
					kept = s
				}
			case bridge.RoleInbox:
				inbox = s
			}
		}
		switch {
		case kept.Count == 0:
			c.Warning = true
			c.Detail = fmt.Sprintf("sully sees no mail in %s for this account, so mail kept out of the Inbox cannot be found or briefed.", folder)
			c.Fix = fix
		case !inbox.Oldest.IsZero() && kept.Oldest.Sub(inbox.Oldest) > 30*24*time.Hour:
			c.Warning = true
			c.Detail = fmt.Sprintf("%s: %s, but only back to %s, while the Inbox goes back to %s.", folder,
				count(kept.Count, "message"), kept.Oldest.Format("2006-01-02"), inbox.Oldest.Format("2006-01-02"))
			c.Fix = fix
		default:
			c.Detail = fmt.Sprintf("%s: %s, back to %s.", folder, count(kept.Count, "message"), kept.Oldest.Format("2006-01-02"))
		}
		checks = append(checks, c)
	}
	return checks
}
