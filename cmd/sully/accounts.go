package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/store"
)

var accountsCommand = command{
	name: "accounts",
	usage: []usageLine{
		{"accounts [--client C] [--json]", "list the mail accounts sully found, and which it uses"},
		{"accounts use <email>... | --all", "choose which accounts sully works with"},
	},
	notes: "sully works with Gmail and Outlook accounts (Hotmail and Live included). Accounts at other\n" +
		"providers are listed and left alone. `accounts use --all` goes back to every Gmail and Outlook account.\n\n" +
		"sully finds accounts in the mail apps it works through: Apple Mail, Thunderbird, or both when both\n" +
		"are set up on this computer. The setting accounts.client (auto, applemail or thunderbird) decides;\n" +
		"--client applemail or --client thunderbird asks one mail app only, for this run. Thunderbird must\n" +
		"be open to be asked: sully never opens it.\n",
	run: runAccounts,
}

// accountView is one account in `sully accounts --json`.
type accountView struct {
	Email     string `json:"email"`
	Name      string `json:"name"`
	Provider  string `json:"provider"`
	Client    string `json:"client"`
	On        bool   `json:"on"`
	Supported bool   `json:"supported"` // false for a provider other than Gmail and Outlook
}

type accountsView struct {
	Client   string        `json:"client"`    // the mail app in use; the first one when there are two
	Clients  []string      `json:"clients"`   // every mail app in use: applemail, thunderbird
	NotAsked []string      `json:"not_asked"` // mail apps that did not answer; their accounts are from the last time
	Accounts []accountView `json:"accounts"`
}

func runAccounts(ctx context.Context, a *app, args []string) error {
	fs := a.flags()
	asJSON := fs.Bool("json", false, "")
	all := fs.Bool("all", false, "")
	client := fs.String("client", "", "")
	words, err := a.parse(fs, args)
	if err != nil {
		return err
	}
	if err := a.useClient(*client); err != nil {
		return err
	}
	if len(words) > 0 && words[0] == "use" {
		return accountsUse(ctx, a, words[1:], *all, *asJSON)
	}
	if len(words) > 0 {
		return usagef("%q is not something `sully accounts` knows", words[0])
	}
	if *all {
		return usagef("--all goes with `sully accounts use`")
	}
	found, err := findAccounts(ctx, a)
	if err != nil {
		return err
	}
	return printAccounts(a, found, *asJSON)
}

// foundAccounts is what the mail apps in use said about their accounts.
type foundAccounts struct {
	clients  []string        // the mail apps in use
	away     []awayApp       // the ones that did not answer
	accounts []store.Account // their accounts, as sully's index now knows them
}

// findAccounts asks every mail app in use for its accounts and records them in sully's index.
func findAccounts(ctx context.Context, a *app) (foundAccounts, error) {
	cfg, err := a.config()
	if err != nil {
		return foundAccounts{}, err
	}
	mail, err := a.bridge()
	if err != nil {
		return foundAccounts{}, err
	}
	db, err := a.index()
	if err != nil {
		return foundAccounts{}, err
	}
	found := foundAccounts{clients: mail.clients()}
	if found.away, err = mail.each(nil, func(b bridge.Bridge) error { return discover(ctx, b, db, cfg) }); err != nil {
		return found, err
	}
	found.accounts, err = accountsOf(ctx, db, found.clients)
	return found, err
}

func printAccounts(a *app, found foundAccounts, asJSON bool) error {
	accounts := found.accounts
	for _, w := range found.away {
		a.errf("%s, so sully shows the accounts it found there the last time.\n", w.why())
	}
	if asJSON {
		view := accountsView{Clients: found.clients, NotAsked: []string{}, Accounts: []accountView{}}
		if len(found.clients) > 0 {
			view.Client = found.clients[0]
		}
		for _, w := range found.away {
			view.NotAsked = append(view.NotAsked, w.client)
		}
		for _, acct := range accounts {
			view.Accounts = append(view.Accounts, accountView{
				Email: acct.Email, Name: acct.Name, Provider: acct.Provider, Client: acct.Client,
				On: acct.Enabled && supported(acct), Supported: supported(acct),
			})
		}
		return a.printJSON(view)
	}
	if len(accounts) == 0 {
		a.out("No accounts were found in %s.\nAdd your Gmail or Outlook account there first, let it download your mail, then run `sully accounts` again.\n", clientNames(found.clients))
		return nil
	}
	t := newTable(a.stdout)
	t.row("ACCOUNT", "PROVIDER", "MAIL APP", "USED BY SULLY")
	for _, acct := range accounts {
		used := "off"
		switch {
		case !supported(acct):
			used = "no (sully works with Gmail and Outlook only)"
		case acct.Enabled:
			used = "on"
		}
		email := acct.Email
		if email == "" {
			email = "(address not known)"
		}
		t.row(email, acct.Provider, clientName(acct.Client), used)
	}
	t.flush()
	if inUse(accounts) == 0 {
		a.out("\nNo account is in use. Turn one on with `sully accounts use <email>`, or all of them with `sully accounts use --all`.\n")
	}
	return nil
}

// accountsUse writes the person's choice of accounts into the settings and applies it.
func accountsUse(ctx context.Context, a *app, emails []string, all, asJSON bool) error {
	switch {
	case all && len(emails) > 0:
		return usagef("give either addresses or --all, not both")
	case !all && len(emails) == 0:
		return usagef("say which accounts to use: `sully accounts use you@example.com`, or `sully accounts use --all`")
	}
	found, err := findAccounts(ctx, a)
	if err != nil {
		return err
	}
	var choice []string
	for _, email := range emails {
		acct, ok := accountByEmail(found.accounts, email)
		switch {
		case !ok:
			return fmt.Errorf("%s has no account %s. It has: %s", clientNames(found.clients), email, describeAccounts(found.accounts))
		case !supported(acct):
			return fmt.Errorf("%s is not a Gmail or Outlook account, and sully works with those only", acct.Email)
		}
		choice = append(choice, acct.Email)
	}
	cfg, err := a.config()
	if err != nil {
		return err
	}
	cfg.Accounts.Use = append([]string{}, choice...) // empty = every Gmail and Outlook account
	if err := a.saveConfig(cfg); err != nil {
		return err
	}
	// Discover again with the new choice, so the index matches the settings at once.
	if found, err = findAccounts(ctx, a); err != nil {
		return err
	}
	if !asJSON {
		if all {
			a.out("sully now works with every Gmail and Outlook account.\n\n")
		} else {
			a.out("sully now works with: %s.\n\n", strings.Join(choice, ", "))
		}
	}
	return printAccounts(a, found, asJSON)
}

func accountByEmail(accounts []store.Account, email string) (store.Account, bool) {
	for _, acct := range accounts {
		if acct.Email != "" && strings.EqualFold(acct.Email, strings.TrimSpace(email)) {
			return acct, true
		}
	}
	return store.Account{}, false
}

func describeAccounts(accounts []store.Account) string {
	var names []string
	for _, acct := range accounts {
		if acct.Email != "" {
			names = append(names, acct.Email)
		}
	}
	if len(names) == 0 {
		return "none that sully can see"
	}
	return strings.Join(names, ", ")
}
