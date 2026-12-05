package applemail

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
	"github.com/agentic-incubator/sully/internal/bridge"
)

// accountInfo is what is known about one account besides its id.
type accountInfo struct {
	email  string
	name   string
	hints  []string // descriptions and type names, for telling the provider
	server string
}

// Accounts implements bridge.Source.
//
// The list of accounts comes from the index (every mailbox URL names its account). The address and
// the name come from the system accounts file, or from Mail itself when that file can't be read.
// When neither works the accounts are still returned, with an empty Email, so the caller can say so.
func (b *Bridge) Accounts(ctx context.Context) ([]bridge.Account, error) {
	ix, err := b.index(ctx)
	if err != nil {
		return nil, err
	}
	boxes, err := ix.mailboxes(ctx)
	if err != nil {
		return nil, err
	}

	type seen struct {
		scheme string
		gmail  bool
	}
	var order []string
	found := map[string]*seen{}
	for _, mb := range boxes {
		if !mb.isMailAccount() {
			continue
		}
		s, ok := found[mb.account]
		if !ok {
			s = &seen{scheme: mb.scheme}
			found[mb.account] = s
			order = append(order, mb.account)
		}
		if lower := strings.ToLower(mb.path); strings.HasPrefix(lower, "[gmail]/") || strings.HasPrefix(lower, "[google mail]/") {
			s.gmail = true
		}
	}
	if len(order) == 0 {
		return nil, nil
	}

	info, err := readAccountsDB(ctx, b.accountsDB)
	if err != nil {
		// The accounts file is unreadable: ask Mail, if it is open. A closed Mail is not opened for a read.
		info, _ = b.accountsFromMail(ctx)
	}

	out := make([]bridge.Account, 0, len(order))
	for _, id := range order {
		a := lookupAccount(info, id)
		email := strings.ToLower(strings.TrimSpace(a.email))
		out = append(out, bridge.Account{
			Ref:      id,
			Client:   bridge.ClientAppleMail,
			Provider: classifyProvider(found[id].scheme, found[id].gmail, a.hints, a.server, email),
			Email:    email,
			Name:     firstNonEmpty(a.name, email, id),
		})
	}
	return out, nil
}

func lookupAccount(info map[string]accountInfo, id string) accountInfo {
	if a, ok := info[id]; ok {
		return a
	}
	return info[strings.ToUpper(id)]
}

// readAccountsDB maps account ids to addresses and names from macOS's Accounts4.sqlite, read-only.
//
// The approach is msgvault's (kenn-io/msgvault internal/applemail/accounts.go, MIT, Copyright (c)
// 2025-2026 Wes McKinney): a mail account's row is a child, and the address and name usually sit on
// its parent row. Following apple-pim, every ancestor is walked rather than just one, and following
// mailquery the account type's description is read too, to help tell Gmail from Outlook.
//
// UNVERIFIED: the type descriptions macOS 27 stores, and whether an inherited user name is always
// the mail address (apple-pim warns it can be a sign-in identity such as an Apple ID).
func readAccountsDB(ctx context.Context, path string) (map[string]accountInfo, error) {
	db, err := openReadOnly(ctx, path, "the list of accounts on this Mac")
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()

	hasTypes := false
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'ZACCOUNTTYPE'`).Scan(&n); err == nil && n > 0 {
		hasTypes = true
	}
	query := `SELECT a.Z_PK, a.ZPARENTACCOUNT, a.ZIDENTIFIER, a.ZUSERNAME, a.ZACCOUNTDESCRIPTION, NULL, NULL FROM ZACCOUNT a`
	if hasTypes {
		query = `SELECT a.Z_PK, a.ZPARENTACCOUNT, a.ZIDENTIFIER, a.ZUSERNAME, a.ZACCOUNTDESCRIPTION,
		                t.ZACCOUNTTYPEDESCRIPTION, t.ZIDENTIFIER
		         FROM ZACCOUNT a LEFT JOIN ZACCOUNTTYPE t ON t.Z_PK = a.ZACCOUNTTYPE`
	}
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("could not read the list of accounts on this Mac: %w", err)
	}
	defer func() { _ = rows.Close() }()

	type row struct {
		parent                                  sql.NullInt64
		id, user, description, typeDesc, typeID sql.NullString
	}
	byKey := map[int64]row{}
	var keys []int64
	for rows.Next() {
		var (
			pk int64
			r  row
		)
		if err := rows.Scan(&pk, &r.parent, &r.id, &r.user, &r.description, &r.typeDesc, &r.typeID); err != nil {
			return nil, err
		}
		byKey[pk] = r
		keys = append(keys, pk)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := map[string]accountInfo{}
	for _, pk := range keys {
		r := byKey[pk]
		if r.id.String == "" {
			continue
		}
		var a accountInfo
		visited := map[int64]bool{}
		cur, curKey := r, pk
		for depth := 0; depth < 8 && !visited[curKey]; depth++ {
			visited[curKey] = true
			if a.email == "" && strings.Contains(cur.user.String, "@") {
				a.email = cur.user.String
			}
			if a.name == "" && cur.description.String != "" {
				a.name = cur.description.String
			}
			for _, h := range []string{cur.description.String, cur.typeDesc.String, cur.typeID.String} {
				if h != "" {
					a.hints = append(a.hints, h)
				}
			}
			if !cur.parent.Valid {
				break
			}
			next, ok := byKey[cur.parent.Int64]
			if !ok {
				break
			}
			cur, curKey = next, cur.parent.Int64
		}
		out[r.id.String] = a
	}
	return out, nil
}

// accountsFromMail asks Mail for its accounts through the accounts script.
func (b *Bridge) accountsFromMail(ctx context.Context) (map[string]accountInfo, error) {
	var data struct {
		Accounts []struct {
			ID     string   `json:"id"`
			Name   string   `json:"name"`
			Emails []string `json:"emails"`
			Type   string   `json:"type"`
			Server string   `json:"server"`
		} `json:"accounts"`
	}
	if err := b.runScript(ctx, scripts.Accounts, struct{}{}, &data); err != nil {
		return nil, err
	}
	out := map[string]accountInfo{}
	for _, a := range data.Accounts {
		info := accountInfo{name: a.Name, server: a.Server, hints: []string{a.Type}}
		if len(a.Emails) > 0 {
			info.email = a.Emails[0]
		}
		out[a.ID] = info
	}
	return out, nil
}

// classifyProvider tells Gmail and Outlook apart from everything else, using the strongest sign
// first. The address's domain comes last: Google Workspace and Microsoft 365 use people's own domains.
func classifyProvider(scheme string, gmailFolders bool, hints []string, server, email string) string {
	if scheme == "ews" { // Exchange Web Services: Outlook.com, Hotmail, Live, Microsoft 365
		return bridge.ProviderOutlook
	}
	if gmailFolders { // only Gmail has "[Gmail]/..." folders
		return bridge.ProviderGmail
	}
	text := strings.ToLower(strings.Join(hints, " "))
	switch {
	case containsAny(text, "google", "gmail"):
		return bridge.ProviderGmail
	case containsAny(text, "exchange", "outlook", "hotmail", "office365", "office 365", "microsoft", "windows live"):
		return bridge.ProviderOutlook
	}
	host := strings.ToLower(server)
	switch {
	case containsAny(host, "gmail.com", "googlemail.com"):
		return bridge.ProviderGmail
	case containsAny(host, "outlook.com", "office365.com", "hotmail.com", "live.com"):
		return bridge.ProviderOutlook
	}
	_, domain, _ := strings.Cut(email, "@")
	switch {
	case domain == "gmail.com" || domain == "googlemail.com":
		return bridge.ProviderGmail
	case domain == "msn.com" || strings.HasPrefix(domain, "outlook.") || strings.HasPrefix(domain, "hotmail.") || strings.HasPrefix(domain, "live."):
		return bridge.ProviderOutlook
	}
	return bridge.ProviderOther
}

func containsAny(s string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}
