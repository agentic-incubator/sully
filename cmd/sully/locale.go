package main

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/period"
)

// calendarOf is how the person counts weeks: the [calendar] settings, with the week starting on the day
// the computer's region uses when calendar.week_starts is left out.
func calendarOf(cfg config.Config) period.Calendar {
	return cfg.Calendar.Resolve(period.RegionWeekStart(systemLocale()))
}

// homeCurrency is the person's own currency: `review.currency` when it is set, otherwise the one of
// the region the computer is set to (en_US gives USD). It settles a "$" or a "¥" on a receipt that
// names no currency. "" when neither says.
func homeCurrency(setting string) string {
	if setting != "" {
		return setting
	}
	return regionCurrency(systemLocale())
}

// systemLocale is the computer's locale, such as "en_US.UTF-8". The environment comes first
// (LC_ALL, LC_MONETARY, LANG); a Mac started from launchd has none of these, so its own setting is
// asked for then. It is a variable so that tests can pin it.
var systemLocale = func() string {
	for _, key := range []string{"LC_ALL", "LC_MONETARY", "LANG"} {
		if v := os.Getenv(key); v != "" {
			return v
		}
	}
	if runtime.GOOS != "darwin" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/defaults", "read", "-g", "AppleLocale").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// regionCurrency is the currency of a locale's region: "en_US.UTF-8" and "en_US@currency=USD" give
// USD. A locale with no region ("C", "en") or a region not listed gives "".
func regionCurrency(locale string) string {
	if i := strings.Index(locale, "currency="); i >= 0 {
		code := strings.ToUpper(locale[i+len("currency="):])
		if len(code) >= 3 {
			return code[:3]
		}
	}
	locale, _, _ = strings.Cut(locale, ".")
	locale, _, _ = strings.Cut(locale, "@")
	_, region, ok := strings.Cut(strings.ReplaceAll(locale, "-", "_"), "_")
	if !ok {
		return ""
	}
	if i := strings.LastIndex(region, "_"); i >= 0 {
		region = region[i+1:] // zh_Hant_TW
	}
	return regionCurrencies[strings.ToUpper(region)]
}

var regionCurrencies = map[string]string{
	"US": "USD", "CA": "CAD", "MX": "MXN", "BR": "BRL", "GB": "GBP", "CH": "CHF", "SE": "SEK", "NO": "NOK",
	"DK": "DKK", "IS": "ISK", "PL": "PLN", "CZ": "CZK", "HU": "HUF", "JP": "JPY", "CN": "CNY", "KR": "KRW",
	"IN": "INR", "AU": "AUD", "NZ": "NZD", "SG": "SGD", "HK": "HKD", "TW": "TWD", "ZA": "ZAR", "IL": "ILS",
	"AT": "EUR", "BE": "EUR", "CY": "EUR", "DE": "EUR", "EE": "EUR", "ES": "EUR", "FI": "EUR", "FR": "EUR",
	"GR": "EUR", "HR": "EUR", "IE": "EUR", "IT": "EUR", "LT": "EUR", "LU": "EUR", "LV": "EUR", "MT": "EUR",
	"NL": "EUR", "PT": "EUR", "SI": "EUR", "SK": "EUR",
}
