package applemail

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/agentic-incubator/sully/internal/bridge"
)

// mailbox is one row of the index's mailboxes table, taken apart.
//
// A mailbox URL looks like imap://ACCOUNT-UUID/%5BGmail%5D/All%20Mail: the scheme says what kind of
// account it is (imap, ews, local), the host is the account's id (the same id Mail's scripting
// uses), and the path is the folder path, each level percent-encoded.
type mailbox struct {
	rowid   int64
	url     string
	scheme  string
	account string
	parts   []string // decoded path levels
	path    string   // levels joined with "/": the name Mail's scripting accepts
}

// parseMailboxURL takes a mailbox URL apart. It reports false when the text is not one.
func parseMailboxURL(raw string) (mailbox, bool) {
	scheme, rest, ok := strings.Cut(raw, "://")
	if !ok || scheme == "" {
		return mailbox{}, false
	}
	host, rawPath, _ := strings.Cut(rest, "/")
	if host == "" {
		return mailbox{}, false
	}
	mb := mailbox{url: raw, scheme: strings.ToLower(scheme), account: host}
	for _, p := range strings.Split(rawPath, "/") {
		if p == "" {
			continue
		}
		decoded, err := url.PathUnescape(p)
		if err != nil {
			decoded = p
		}
		mb.parts = append(mb.parts, decoded)
	}
	if len(mb.parts) == 0 {
		return mailbox{}, false
	}
	mb.path = strings.Join(mb.parts, "/")
	return mb, true
}

// buildMailboxURL writes the URL Mail would use for a folder path in an account.
func buildMailboxURL(scheme, account, path string) string {
	parts := strings.Split(path, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return scheme + "://" + account + "/" + strings.Join(parts, "/")
}

var uuidPattern = regexp.MustCompile(`^[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}$`)

// isMailAccount reports whether a mailbox belongs to a real mail account: not Mail's own "On My Mac"
// storage, and with an account id as its host.
func (m mailbox) isMailAccount() bool {
	return m.scheme != "local" && uuidPattern.MatchString(m.account)
}

// yearMonthPattern matches month folders, such as the ones sully 0.1 filed into: "2026/12", also
// "2026/12 Dec".
var yearMonthPattern = regexp.MustCompile(`^\d{4}/(0[1-9]|1[0-2])\b`)

// role works out what a folder is for from its path. Names differ by provider, so the well-known
// English names of Gmail, Outlook and iCloud are all listed.
//
// UNVERIFIED: Mail on a Mac set to another language may store translated names for some of these.
func (m mailbox) role() string {
	return roleOfPath(m.path)
}

func roleOfPath(path string) string {
	lower := strings.ToLower(path)
	for _, prefix := range []string{"[gmail]/", "[google mail]/"} {
		if rest, ok := strings.CutPrefix(lower, prefix); ok {
			switch rest {
			case "all mail":
				return bridge.RoleAll
			case "sent mail":
				return bridge.RoleSent
			case "drafts":
				return bridge.RoleDrafts
			case "trash", "bin":
				return bridge.RoleTrash
			case "spam":
				return bridge.RoleJunk
			}
			return bridge.RoleOther
		}
	}
	switch lower {
	case "inbox":
		return bridge.RoleInbox
	case "sent", "sent messages", "sent items", "sent mail":
		return bridge.RoleSent
	case "drafts":
		return bridge.RoleDrafts
	case "trash", "deleted messages", "deleted items":
		return bridge.RoleTrash
	case "junk", "junk email", "junk e-mail", "spam", "bulk mail":
		return bridge.RoleJunk
	case "archive", "archives":
		return bridge.RoleArchive
	}
	if yearMonthPattern.MatchString(path) {
		return bridge.RoleYearMonth
	}
	return bridge.RoleOther
}

func (m mailbox) folder() bridge.Folder {
	return bridge.Folder{AccountRef: m.account, Ref: m.url, Path: m.path, Role: m.role()}
}

// Folders implements bridge.Source: the folders of one account, from the index.
func (b *Bridge) Folders(ctx context.Context, accountRef string) ([]bridge.Folder, error) {
	ix, err := b.index(ctx)
	if err != nil {
		return nil, err
	}
	boxes, err := ix.mailboxes(ctx)
	if err != nil {
		return nil, err
	}
	var out []bridge.Folder
	for _, mb := range boxes {
		if mb.account == accountRef {
			out = append(out, mb.folder())
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: Mail has no account with the id %q", bridge.ErrNotFound, accountRef)
	}
	return out, nil
}

// folderPriority orders the folders a Gmail message is labelled with: the one sully reports as "the"
// folder is the first of Inbox, Sent, a Year/Month folder, any other label.
func folderPriority(role string) int {
	switch role {
	case bridge.RoleInbox:
		return 0
	case bridge.RoleSent:
		return 1
	case bridge.RoleYearMonth:
		return 2
	case bridge.RoleAll:
		return 4
	}
	return 3
}

// effectiveFolder picks the folder a message is reported in.
//
// Gmail keeps one copy of every message in "[Gmail]/All Mail" and records the folders it shows in
// (its labels) in a separate table. So for a message stored in All Mail, the folder is the best of
// its labels; a message with no label is archived and stays reported in All Mail. Any other message
// is in the folder it is stored in.
func effectiveFolder(physical mailbox, labels []mailbox) mailbox {
	if physical.role() != bridge.RoleAll {
		return physical
	}
	best := physical
	bestRank := folderPriority(bridge.RoleAll)
	for _, l := range labels {
		if rank := folderPriority(l.role()); rank < bestRank {
			best, bestRank = l, rank
		}
	}
	return best
}
