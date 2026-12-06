package brief

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/agentic-incubator/sully/internal/query"
)

// oneLine makes text that a stranger wrote (a subject, a sender's name, a file name) fit to stand in
// the model's input outside the fence: one line, no control characters, nothing that looks like one of
// the input's own marks, and not too long. Whether it reads like an instruction is checked separately.
func oneLine(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' { // line and paragraph separators
			return ' '
		}
		if unicode.Is(unicode.Cf, r) { // invisible marks: zero-width spaces, direction overrides
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	s = strings.NewReplacer("<<", "< <", ">>", "> >", "|", "/", "==", "= =", "#m", "# m", "#u", "# u").Replace(s)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > limit {
		s = strings.TrimSpace(string(r[:limit])) + "..."
	}
	return s
}

// who writes a sender as "Dana Reyes <dana@example.org>", or the address alone when there is no name.
func who(a query.Address) string {
	n, e := oneLine(a.Name, 60), oneLine(a.Email, 100)
	switch {
	case n == "" || strings.EqualFold(n, e):
		return e
	case e == "":
		return n
	}
	return n + " <" + e + ">"
}

// name is a sender's name, or their address when they gave none.
func name(a query.Address) string {
	if n := oneLine(a.Name, 60); n != "" {
		return n
	}
	return oneLine(a.Email, 100)
}

func days(n int) string {
	switch {
	case n <= 0:
		return "less than a day"
	case n == 1:
		return "1 day"
	}
	return strconv.Itoa(n) + " days"
}

func times(n int) string {
	switch {
	case n <= 1:
		return "wrote once"
	case n == 2:
		return "wrote twice"
	}
	return fmt.Sprintf("wrote %d times", n)
}

func cadence(c string) string {
	if c == "" || c == "irregular" {
		return "no fixed rhythm"
	}
	return "charges " + c
}

func size(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%d KB", n>>10)
	}
	return fmt.Sprintf("%d bytes", n)
}

// Currencies that are not written with two decimals.
var decimals = map[string]int{
	"JPY": 0, "KRW": 0, "VND": 0, "CLP": 0, "ISK": 0, "KWD": 3, "BHD": 3, "OMR": 3, "JOD": 3, "TND": 3,
}

// Currencies people write with a sign.
var signs = map[string]string{"USD": "$", "EUR": "€", "GBP": "£"}

// amount writes an amount held in the currency's smallest unit: 6400 in USD is "$64.00", 1234500 in
// CAD is "CAD 12,345.00". An amount is never converted to another currency.
func amount(minor int64, currency string) string {
	currency = strings.ToUpper(strings.TrimSpace(currency))
	places, known := decimals[currency]
	if !known {
		places = 2
	}
	negative := minor < 0
	if negative {
		minor = -minor
	}
	unit := int64(1)
	for range places {
		unit *= 10
	}
	whole := strconv.FormatInt(minor/unit, 10)
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "," + whole[i:]
	}
	text := whole
	if places > 0 {
		text += "." + fmt.Sprintf("%0*d", places, minor%unit)
	}
	switch sign, ok := signs[currency]; {
	case ok:
		text = sign + text
	case currency != "":
		text = currency + " " + text
	}
	if negative {
		text = "-" + text
	}
	return text
}
