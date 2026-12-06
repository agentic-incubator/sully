package bridge

import (
	"regexp"
	"strings"
)

// The small readings of an address and a Message-ID that every bridge, the index and the reports must
// do the same way. They are here, in the package all of them already import, so there is one of each.

// DomainOf returns the part of an email address after its last "@", lowercase and without spaces
// around it: "Dana@Example.ORG" gives "example.org". Text with no "@" gives "".
func DomainOf(email string) string {
	at := strings.LastIndex(email, "@")
	if at < 0 {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(email[at+1:]))
}

// outlookDomain matches Microsoft's own personal mail domains in every country: outlook.com,
// outlook.de, hotmail.co.uk, live.com.au. A name that merely starts with one of the words
// ("outlook.example.org", "live.example") is somebody else's.
var outlookDomain = regexp.MustCompile(`^(outlook|hotmail|live)(\.[a-z]{2,3}){1,2}$`)

// ProviderOfDomain names the provider that owns a mail domain, for the well-known personal ones:
// ProviderGmail for gmail.com and googlemail.com, ProviderOutlook for Microsoft's personal domains
// (outlook.*, hotmail.*, live.*, msn.com, passport.com), ProviderOther for everything else. The domain
// is read as DomainOf returns it: lowercase.
//
// A person's own domain says nothing about who hosts it (Google Workspace and Microsoft 365 use
// people's own domains), so a bridge asks this last, after the signs the mail client itself shows.
func ProviderOfDomain(domain string) string {
	switch {
	case domain == "gmail.com" || domain == "googlemail.com":
		return ProviderGmail
	case domain == "msn.com" || domain == "passport.com" || outlookDomain.MatchString(domain):
		return ProviderOutlook
	}
	return ProviderOther
}

// CleanMessageID trims the spaces and one pair of angle brackets around a Message-ID:
// " <a@example.org> " gives "a@example.org". It is how Message.MessageID is written.
func CleanMessageID(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "<")
	s = strings.TrimSuffix(s, ">")
	return strings.TrimSpace(s)
}
