package main

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/store"
)

// textCheckView is one account in `sully embed --check --json`.
type textCheckView struct {
	Account  string `json:"account"`
	Client   string `json:"client"`
	Messages int    `json:"messages"`
	// OnComputer: the text (or a message with none) is on this computer. NotDownloaded: only the
	// headers are. Unknown: the mail app cannot tell.
	OnComputer    int `json:"on_computer"`
	NotDownloaded int `json:"not_downloaded"`
	Unknown       int `json:"unknown"`
	// Prepared for search by meaning, and of those, prepared from the subject alone.
	Prepared    int `json:"prepared"`
	SubjectOnly int `json:"subject_only"`
}

// textCheckers is how many messages `sully embed --check` looks at at once.
const textCheckers = 8

// runEmbedCheck is `sully embed --check`: for each account, how much of its mail's text the mail app
// keeps on this computer, how much it has not downloaded, and how far search by meaning has got. It
// looks at the mail app's files only: nothing is prepared, the mail app is not asked, and no text is
// kept or shown.
func runEmbedCheck(ctx context.Context, a *app, asJSON bool) error {
	cfg, err := a.config()
	if err != nil {
		return err
	}
	db, err := a.existingIndex()
	if err != nil {
		return err
	}
	mail, err := a.bridge()
	if err != nil {
		return err
	}
	var rows []store.TextCheckRow
	if err := db.EachTextCheck(ctx, cfg.Embed.Model, func(r store.TextCheckRow) error {
		rows = append(rows, r)
		return nil
	}); err != nil {
		return err
	}
	clients := map[int64]string{}
	if accts, err := db.Accounts(ctx); err == nil {
		for _, acct := range accts {
			clients[acct.ID] = acct.Client
		}
	}

	states := make([]bridge.TextState, len(rows))
	errs := make([]error, len(rows))
	next := make(chan int)
	var wg sync.WaitGroup
	var mu sync.Mutex
	looked, began, lastShown := 0, time.Now(), time.Now()
	for range textCheckers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				states[i], errs[i] = mail.TextState(ctx, rows[i].Ref)
				mu.Lock()
				looked++
				if time.Since(lastShown) >= 2*time.Second {
					lastShown = time.Now()
					a.errf("looked at %d of %d messages%s\n", looked, len(rows), pace(looked, len(rows), time.Since(began)))
				}
				mu.Unlock()
			}
		}()
	}
	for i := range rows {
		if ctx.Err() != nil {
			break
		}
		next <- i
	}
	close(next)
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return err
	}

	var views []textCheckView
	at := map[int64]int{}
	for i, r := range rows {
		k, ok := at[r.AccountID]
		if !ok {
			k = len(views)
			at[r.AccountID] = k
			views = append(views, textCheckView{Account: r.Email, Client: clientName(clients[r.AccountID])})
		}
		v := &views[k]
		v.Messages++
		switch {
		case errs[i] != nil && !errors.Is(errs[i], bridge.ErrNotFound):
			v.Unknown++
		case states[i] == bridge.TextOnComputer:
			v.OnComputer++
		case states[i] == bridge.TextNotLocal || errors.Is(errs[i], bridge.ErrNotFound):
			v.NotDownloaded++
		default:
			v.Unknown++
		}
		if r.Prepared {
			v.Prepared++
			if r.SubjectOnly {
				v.SubjectOnly++
			}
		}
	}
	if asJSON {
		return a.printJSON(views)
	}
	if len(views) == 0 {
		a.out("sully has no mail recorded yet. Run `sully sync` first.\n")
		return nil
	}
	t := newTable(a.stdout)
	t.row("ACCOUNT", "MESSAGES", "TEXT ON THIS COMPUTER", "NOT DOWNLOADED", "PREPARED", "FROM SUBJECT ONLY")
	notDownloaded := map[string]int{}
	for _, v := range views {
		t.row(v.Account, thousands(v.Messages), percentOf(v.OnComputer, v.Messages), percentOf(v.NotDownloaded, v.Messages),
			thousands(v.Prepared), thousands(v.SubjectOnly))
		notDownloaded[v.Client] += v.NotDownloaded
	}
	t.flush()
	a.out("\n")
	if notDownloaded[clientName(bridge.ClientAppleMail)]+notDownloaded[clientName(bridge.ClientThunderbird)] == 0 {
		a.out("Your mail app keeps the text of all this mail on this computer, so search by meaning can use all of it.\n")
		return nil
	}
	a.out("Mail whose text is not downloaded is prepared from its subject only. Once your mail app has\n" +
		"downloaded the text, the nightly job prepares it again with the text (or run `sully embed --recheck`).\n")
	if n := notDownloaded[clientName(bridge.ClientAppleMail)]; n > 0 {
		a.out("\nTo have Apple Mail download the text it does not keep yet (%s messages):\n", thousands(n))
		a.out("  1. In Mail, choose Mail > Settings > Accounts, pick the account, and in Account Information\n" +
			"     set Download Attachments to All.\n" +
			"  2. Select the account's mailboxes in the sidebar (for Gmail, All Mail) and choose\n" +
			"     Mailbox > Synchronize. Leave Mail open until it is done: it can take hours.\n" +
			"  3. Run `sully embed --check` again to see how much is left.\n")
	}
	if n := notDownloaded[clientName(bridge.ClientThunderbird)]; n > 0 {
		a.out("\nTo have Thunderbird keep the text on this computer (%s): in Account Settings > Synchronization\n"+
			"& Storage, tick \"Keep messages for this account on this computer\", then let it download.\n", count(n, "message"))
	}
	if !cfg.Embed.FetchFromMail {
		a.out("\nOr let sully ask the mail app for each message as it prepares it (slow, up to a minute a\n" +
			"message in Apple Mail): sully config set embed.fetch_from_mail true\n")
	}
	return nil
}

// percentOf writes n with its share of total: "12,345 (8%)".
func percentOf(n, total int) string {
	if total == 0 {
		return "0"
	}
	return thousands(n) + " (" + strconv.Itoa((n*100+total/2)/total) + "%)"
}

// thousands writes a number with commas: 12345 is "12,345".
func thousands(n int) string {
	s := strconv.Itoa(n)
	if n < 0 {
		return "-" + thousands(-n)
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
