package main

import "testing"

func TestRegionCurrency(t *testing.T) {
	for locale, want := range map[string]string{
		"en_US.UTF-8": "USD", "en_US": "USD", "de_DE@euro": "EUR", "fr-CA": "CAD", "zh_Hant_TW": "TWD",
		"en_GB@currency=GBP": "GBP", "C": "", "POSIX": "", "en": "", "": "", "xx_ZZ": "",
	} {
		if got := regionCurrency(locale); got != want {
			t.Errorf("regionCurrency(%q) = %q, want %q", locale, got, want)
		}
	}
}

func TestHomeCurrency(t *testing.T) {
	was := systemLocale
	t.Cleanup(func() { systemLocale = was })
	systemLocale = func() string { return "en_GB.UTF-8" }
	if got := homeCurrency(""); got != "GBP" {
		t.Errorf("with no setting, the region's currency: got %q", got)
	}
	if got := homeCurrency("JPY"); got != "JPY" {
		t.Errorf("the setting wins: got %q", got)
	}
}
