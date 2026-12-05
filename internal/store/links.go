package store

import (
	"net/url"
	"strings"

	"github.com/agentic-incubator/sully/internal/bridge"
)

// webLink builds the link that opens a message in the browser. hdr is the Message-ID without angle
// brackets ("" when the mail has none). Other providers get no link.
func webLink(provider, accountEmail, hdr, subject, fromEmail string) string {
	switch provider {
	case bridge.ProviderGmail:
		return gmailLink(hdr)
	case bridge.ProviderOutlook:
		return outlookLink(accountEmail, subject, fromEmail)
	}
	return ""
}

// gmailLink searches Gmail for the Message-ID, which keeps working after the mail is moved. The
// `rfc822msgid:` operator is Google's own (https://support.google.com/mail/answer/7190). QueryEscape,
// not PathEscape, so a "+" in the id is not read as a space.
func gmailLink(hdr string) string {
	if hdr == "" {
		return ""
	}
	return "https://mail.google.com/mail/u/0/#search/rfc822msgid%3A" + url.QueryEscape(hdr)
}

// Outlook.com addresses use the consumer site; work and school mailboxes use the Microsoft 365 one.
var outlookConsumerDomains = map[string]bool{
	"outlook.com": true, "hotmail.com": true, "live.com": true, "msn.com": true, "passport.com": true,
}

// outlookLink opens a search on Outlook on the web for the message's subject and sender.
//
// UNVERIFIED: Microsoft documents no web link by Message-ID (a real link needs Exchange's own item id,
// which only a signed-in API gives, and sully never signs in). The `/mail/deeplink/search?query=` form
// comes from a Microsoft Q&A answer (https://learn.microsoft.com/en-us/answers/questions/721762), not
// from product documentation, and the consumer host with `/mail/0/` is by analogy with its documented
// compose deep link. Neither was opened against a real mailbox here. The desktop link (client_link)
// is the one to rely on for Outlook mail.
func outlookLink(accountEmail, subject, fromEmail string) string {
	var terms []string
	if s := strings.TrimSpace(strings.ReplaceAll(subject, `"`, " ")); s != "" {
		terms = append(terms, `subject:"`+strings.Join(strings.Fields(s), " ")+`"`)
	}
	if fromEmail != "" {
		terms = append(terms, "from:"+fromEmail)
	}
	if len(terms) == 0 {
		return ""
	}
	base := "https://outlook.office.com/mail/deeplink/search?query="
	d := domainOf(accountEmail)
	if outlookConsumerDomains[d] || strings.HasPrefix(d, "hotmail.") || strings.HasPrefix(d, "live.") || strings.HasPrefix(d, "outlook.") {
		base = "https://outlook.live.com/mail/0/deeplink/search?query="
	}
	return base + url.QueryEscape(strings.Join(terms, " "))
}
