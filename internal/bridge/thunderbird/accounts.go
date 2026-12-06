package thunderbird

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/thunderbird/wire"
)

// mailTypes are the kinds of Thunderbird account that hold mail on a server. Local Folders, feeds
// and newsgroups are left out. "owl" is what the Owl add-on calls its Exchange accounts.
var mailTypes = []string{"imap", "pop3", "ews", "owl"}

// Accounts lists the mail accounts Thunderbird is signed in to.
func (b *Bridge) Accounts(ctx context.Context) ([]bridge.Account, error) {
	var res wire.AccountsResult
	if err := b.call(ctx, wire.OpAccounts, nil, &res); err != nil {
		return nil, err
	}
	var out []bridge.Account
	for _, a := range res.Accounts {
		if !slices.Contains(mailTypes, a.Type) || len(a.Emails) == 0 {
			continue
		}
		out = append(out, bridge.Account{
			Ref:      a.ID,
			Client:   bridge.ClientThunderbird,
			Provider: providerOf(a),
			Email:    strings.ToLower(strings.TrimSpace(a.Emails[0])),
			Name:     a.Name,
		})
	}
	return out, nil
}

// providerOf works out whether an account is Gmail, Outlook or something else. Thunderbird's
// add-on API does not say which server an account uses, so sully goes by what it can see:
//
//   - an Exchange account ("ews", "owl") is Outlook;
//   - an IMAP account with Gmail's "[Gmail]" folder at the top, or a gmail.com address, is Gmail;
//   - an IMAP account with an outlook.com, hotmail, live or msn address is Outlook;
//   - everything else, and every POP account, is "other" and left alone.
//
// UNVERIFIED: a work or school Outlook account read over IMAP with the organisation's own domain
// cannot be told apart from any other IMAP account this way, and is reported as "other".
func providerOf(a wire.Account) string {
	switch a.Type {
	case "ews", "owl":
		return bridge.ProviderOutlook
	case "imap":
	default:
		return bridge.ProviderOther
	}
	for _, top := range a.Top {
		if top == "[Gmail]" || top == "[Google Mail]" {
			return bridge.ProviderGmail
		}
	}
	for _, email := range a.Emails {
		if p := providerOfDomain(domainOf(email)); p != bridge.ProviderOther {
			return p
		}
	}
	return bridge.ProviderOther
}

func domainOf(email string) string {
	at := strings.LastIndex(email, "@")
	if at < 0 {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(email[at+1:]))
}

var outlookDomain = regexp.MustCompile(`^(outlook|hotmail|live)(\.[a-z]{2,3}){1,2}$`)

// providerOfDomain names the provider that owns a mail domain, for the well-known personal ones.
func providerOfDomain(domain string) string {
	switch {
	case domain == "gmail.com" || domain == "googlemail.com":
		return bridge.ProviderGmail
	case domain == "msn.com" || domain == "passport.com" || outlookDomain.MatchString(domain):
		return bridge.ProviderOutlook
	}
	return bridge.ProviderOther
}

// folderRef builds the lasting name of a folder: the account's id, ":/" and the folder's path.
// Thunderbird's own folder ids are not used because they do not last across restarts.
func folderRef(account, path string) string { return account + ":/" + path }

// parseFolderRef splits a folder ref made by folderRef.
func parseFolderRef(ref string) (account, path string, ok bool) {
	account, path, ok = strings.Cut(ref, ":/")
	if !ok || account == "" {
		return "", "", false
	}
	if _, usable := wire.Levels(path); !usable {
		return "", "", false
	}
	return account, path, true
}

// yearMonthPattern is the shape of the folders sully files into with its usual setting. It is the
// same pattern the Apple Mail bridge uses, so both bridges give a folder the same role.
var yearMonthPattern = regexp.MustCompile(`^\d{4}/(0[1-9]|1[0-2])\b`)

// roleOf turns Thunderbird's special uses and the folder's path into one of sully's roles.
func roleOf(f wire.Folder) string {
	has := func(s string) bool { return slices.Contains(f.Special, s) }
	switch {
	case has("inbox"):
		return bridge.RoleInbox
	case has("sent"):
		return bridge.RoleSent
	case has("drafts"):
		return bridge.RoleDrafts
	case has("trash"):
		return bridge.RoleTrash
	case has("junk"):
		return bridge.RoleJunk
	case has("archives"):
		// Gmail's All Mail shows up as the account's archive folder.
		if strings.HasPrefix(f.Path, "[Gmail]/") || strings.HasPrefix(f.Path, "[Google Mail]/") {
			return bridge.RoleAll
		}
		return bridge.RoleArchive
	case len(f.Special) == 0 && yearMonthPattern.MatchString(f.Path):
		return bridge.RoleYearMonth
	}
	return bridge.RoleOther
}

func toFolder(account string, f wire.Folder) bridge.Folder {
	return bridge.Folder{AccountRef: account, Ref: folderRef(account, f.Path), Path: f.Path, Role: roleOf(f)}
}

// Folders lists the folders of one account. Saved searches and the account itself are left out.
func (b *Bridge) Folders(ctx context.Context, accountRef string) ([]bridge.Folder, error) {
	if accountRef == "" {
		return nil, fmt.Errorf("%w: no account was named", bridge.ErrNotFound)
	}
	var res wire.FoldersResult
	if err := b.call(ctx, wire.OpFolders, wire.FoldersArgs{Account: accountRef}, &res); err != nil {
		return nil, err
	}
	out := make([]bridge.Folder, 0, len(res.Folders))
	for _, f := range res.Folders {
		if _, ok := wire.Levels(f.Path); !ok {
			continue // a folder whose name sully could not ask for again
		}
		out = append(out, toFolder(accountRef, f))
	}
	return out, nil
}
