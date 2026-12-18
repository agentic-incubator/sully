package config

import "strings"

// Inbox is the person's choice, per account, of what reaches the Inbox (R-SETUP-1). sully never acts
// on it: the person's own Gmail filter or Outlook rule keeps bulk mail out of the Inbox. sully reads the
// choice to check, in the doctor, that the mail lands where the person said it should.
//
// There is no "everything" choice (decided 18 December 2026): a rule that keeps every message out of
// the Inbox also hides sign-in codes.
type Inbox struct {
	// Bulk lists the accounts whose bulk mail the person keeps out of the Inbox. Every other account is
	// "leave the Inbox alone".
	Bulk []string `toml:"bulk"`
}

// HidesBulk reports whether the person chose to keep bulk mail out of this account's Inbox.
func (i Inbox) HidesBulk(email string) bool {
	for _, a := range i.Bulk {
		if strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(email)) {
			return true
		}
	}
	return false
}
