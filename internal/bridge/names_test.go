package bridge

import "testing"

func TestDomainOf(t *testing.T) {
	for email, want := range map[string]string{
		"dana@example.org":       "example.org",
		"Dana@Example.ORG":       "example.org",
		" dana@example.org ":     "example.org",
		`"odd@name"@example.org`: "example.org",
		"no-at-sign":             "",
		"":                       "",
		"dana@":                  "",
	} {
		if got := DomainOf(email); got != want {
			t.Errorf("DomainOf(%q) = %q, want %q", email, got, want)
		}
	}
}

func TestProviderOfDomain(t *testing.T) {
	cases := map[string]string{
		"gmail.com": ProviderGmail, "googlemail.com": ProviderGmail,
		"outlook.com": ProviderOutlook, "outlook.de": ProviderOutlook, "hotmail.com": ProviderOutlook,
		"hotmail.co.uk": ProviderOutlook, "live.com": ProviderOutlook, "live.com.au": ProviderOutlook,
		"msn.com": ProviderOutlook, "passport.com": ProviderOutlook,
		"example.com": ProviderOther, "contoso.example": ProviderOther, "notgmail.com": ProviderOther,
		"gmail.com.example": ProviderOther, "outlook.example.org": ProviderOther, "mail.live.example": ProviderOther,
		"live.example": ProviderOther, "delivery.example": ProviderOther,
		"": ProviderOther,
	}
	for domain, want := range cases {
		if got := ProviderOfDomain(domain); got != want {
			t.Errorf("ProviderOfDomain(%q) = %q, want %q", domain, got, want)
		}
	}
}

func TestCleanMessageID(t *testing.T) {
	for in, want := range map[string]string{
		"<a@example.org>":     "a@example.org",
		"  <a@example.org>\n": "a@example.org",
		"a@example.org":       "a@example.org",
		"< a@example.org >":   "a@example.org",
		"<<a@example.org>>":   "<a@example.org>", // one pair only
		"":                    "",
		"<>":                  "",
	} {
		if got := CleanMessageID(in); got != want {
			t.Errorf("CleanMessageID(%q) = %q, want %q", in, got, want)
		}
	}
}
