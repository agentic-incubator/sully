package review

import (
	"regexp"
	"strconv"
	"strings"
)

// Money is held as whole numbers of a currency's smallest unit (cents, yen, fils) from the moment a
// receipt is read to the moment a total is printed. Nothing here uses floating point, and nothing
// converts one currency into another: that would need exchange rates from the internet.

// currency describes one ISO 4217 currency sully knows: how many decimals it has and how to print it.
type currency struct {
	decimals int
	symbol   string // printed before the amount; "" prints the code instead ("CHF 12.00")
	big      bool   // everyday prices run to the hundreds of thousands (yen, won, dong, rupiah)
}

// currencies is the list sully accepts. A code that is not here is treated as "currency unknown".
var currencies = map[string]currency{
	"USD": {2, "$", false}, "EUR": {2, "€", false}, "GBP": {2, "£", false}, "CAD": {2, "CA$", false},
	"AUD": {2, "A$", false}, "NZD": {2, "NZ$", false}, "CHF": {2, "", false}, "SEK": {2, "", false},
	"NOK": {2, "", false}, "DKK": {2, "", false}, "PLN": {2, "", false}, "CZK": {2, "", false},
	"HUF": {2, "", true}, "RON": {2, "", false}, "BGN": {2, "", false}, "TRY": {2, "₺", false},
	"ILS": {2, "₪", false}, "AED": {2, "", false}, "SAR": {2, "", false}, "EGP": {2, "", false},
	"ZAR": {2, "", false}, "NGN": {2, "", true}, "KES": {2, "", false}, "INR": {2, "₹", true},
	"CNY": {2, "CN¥", false}, "HKD": {2, "HK$", false}, "TWD": {2, "NT$", true}, "SGD": {2, "S$", false},
	"MYR": {2, "", false}, "THB": {2, "", false}, "PHP": {2, "₱", false}, "IDR": {2, "", true},
	"MXN": {2, "MX$", false}, "BRL": {2, "R$", false}, "ARS": {2, "", true}, "COP": {2, "", true},
	"PEN": {2, "", false}, "UAH": {2, "", false},
	// No decimals.
	"JPY": {0, "¥", true}, "KRW": {0, "₩", true}, "VND": {0, "₫", true}, "CLP": {0, "", true}, "ISK": {0, "", true},
	// Three decimals.
	"BHD": {3, "", false}, "KWD": {3, "", false}, "OMR": {3, "", false}, "JOD": {3, "", false}, "TND": {3, "", false},
}

// decimalsOf returns how many decimals a currency has; an unknown currency is read with two.
func decimalsOf(code string) int {
	if c, ok := currencies[code]; ok {
		return c.decimals
	}
	return 2
}

// symbolCodes maps what a receipt prints to the currencies it can mean. Longer symbols come first, so
// that "CA$" is not read as "$".
var symbolCodes = []struct {
	symbol string
	codes  []string
}{
	{"US$", []string{"USD"}}, {"CA$", []string{"CAD"}}, {"C$", []string{"CAD"}}, {"AU$", []string{"AUD"}},
	{"A$", []string{"AUD"}}, {"NZ$", []string{"NZD"}}, {"HK$", []string{"HKD"}}, {"NT$", []string{"TWD"}},
	{"S$", []string{"SGD"}}, {"MX$", []string{"MXN"}}, {"R$", []string{"BRL"}}, {"CN¥", []string{"CNY"}},
	{"$", []string{"USD", "CAD", "AUD", "NZD", "SGD", "HKD", "MXN", "TWD", "ARS", "COP", "CLP"}},
	{"€", []string{"EUR"}}, {"£", []string{"GBP"}}, {"¥", []string{"JPY", "CNY"}}, {"₹", []string{"INR"}},
	{"₩", []string{"KRW"}}, {"₪", []string{"ILS"}}, {"₺", []string{"TRY"}}, {"₫", []string{"VND"}}, {"₱", []string{"PHP"}},
}

var (
	codeWord = regexp.MustCompile(`\b[A-Z]{3}\b`)
	// krona and zloty are written as letters beside the number: "129 kr", "kr 129", "45 zł".
	kronaRE = regexp.MustCompile(`(?i)\d\s?kr\b|\bkr\.?\s?\d`)
	zlotyRE = regexp.MustCompile(`(?i)\d\s?zł|\bzł\s?\d`)
)

// currencyEvidence is what a text shows about its currencies: the codes it names or that only one
// symbol can mean (sure), and the symbols that could mean several currencies (unsure).
type currencyEvidence struct {
	sure   map[string]bool
	unsure [][]string
}

func evidenceOf(text string) currencyEvidence {
	ev := currencyEvidence{sure: map[string]bool{}}
	for _, code := range codeWord.FindAllString(text, -1) {
		if _, ok := currencies[code]; ok {
			ev.sure[code] = true
		}
	}
	rest := text
	for _, s := range symbolCodes {
		if !strings.Contains(rest, s.symbol) {
			continue
		}
		rest = strings.ReplaceAll(rest, s.symbol, " ")
		if len(s.codes) == 1 {
			ev.sure[s.codes[0]] = true
		} else {
			ev.unsure = append(ev.unsure, s.codes)
		}
	}
	if kronaRE.MatchString(text) {
		ev.unsure = append(ev.unsure, []string{"SEK", "NOK", "DKK", "ISK"})
	}
	if zlotyRE.MatchString(text) {
		ev.sure["PLN"] = true
	}
	return ev
}

// resolveCurrency decides the currency of an amount from the text Go read, not from what the model
// claims. A code is accepted when the text names it, or shows a symbol only that currency uses. A
// symbol several currencies share ("$", "¥", "kr") is settled by the person's own currency from the
// settings (fallback) when it is one of them; otherwise the currency stays unknown (""): a "$" is not
// assumed to be US dollars.
func resolveCurrency(claimed, text, fallback string) string {
	claimed = strings.ToUpper(strings.TrimSpace(claimed))
	fallback = strings.ToUpper(strings.TrimSpace(fallback))
	ev := evidenceOf(text)
	shares := func(code string) bool {
		for _, codes := range ev.unsure {
			for _, c := range codes {
				if c == code {
					return true
				}
			}
		}
		return false
	}
	if _, known := currencies[claimed]; known {
		if ev.sure[claimed] || (claimed == fallback && shares(claimed)) {
			return claimed
		}
	}
	if len(ev.sure) == 1 {
		for code := range ev.sure {
			return code
		}
	}
	if len(ev.sure) == 0 && fallback != "" && shares(fallback) {
		return fallback
	}
	return ""
}

// parseAmount reads an amount as a receipt or a model writes it ("1,234.56", "1.234,56 €", "$42",
// "1 234,50", "¥12,800", "-18.99") into the smallest unit of a currency with the given number of
// decimals. It refuses anything it cannot read exactly: more decimals than the currency has, letters
// in the middle, numbers too long to be money. negative reports a minus sign or accounting brackets.
func parseAmount(raw string, decimals int) (minor int64, negative, ok bool) {
	s := strings.TrimSpace(raw)
	first := strings.IndexFunc(s, isDigit)
	last := strings.LastIndexFunc(s, isDigit)
	if first < 0 {
		return 0, false, false
	}
	lead, tail := s[:first], s[last+1:]
	negative = strings.ContainsAny(lead, "-−–") || (strings.Contains(lead, "(") && strings.Contains(tail, ")"))
	var digits strings.Builder
	for _, r := range s[first : last+1] {
		switch {
		case isDigit(r) || r == '.' || r == ',':
			digits.WriteRune(r)
		case r == ' ' || r == ' ' || r == ' ' || r == '\'' || r == '’':
			// a space or an apostrophe between groups of thousands
		default:
			return 0, false, false
		}
	}
	whole, frac, ok := splitDecimal(digits.String(), decimals)
	if !ok || whole == "" || len(whole) > 15 {
		return 0, false, false
	}
	for len(frac) > decimals { // "12800.00" yen is fine, "12.345" dollars is not
		if frac[len(frac)-1] != '0' {
			return 0, false, false
		}
		frac = frac[:len(frac)-1]
	}
	frac += strings.Repeat("0", decimals-len(frac))
	n, err := strconv.ParseInt(whole+frac, 10, 64)
	if err != nil {
		return 0, false, false
	}
	return n, negative, true
}

func isDigit(r rune) bool { return r >= '0' && r <= '9' }

// splitDecimal separates the whole part of a number from its decimals. The number holds digits, "."
// and "," only. When both marks appear the last one is the decimal mark. A single mark followed by
// exactly three digits is a thousands mark ("1,234"), except a "." in a three-decimal currency.
func splitDecimal(s string, decimals int) (whole, frac string, ok bool) {
	dots, commas := strings.Count(s, "."), strings.Count(s, ",")
	var mark byte
	switch {
	case dots == 0 && commas == 0:
		return s, "", true
	case dots > 0 && commas > 0:
		mark = '.'
		if strings.LastIndexByte(s, ',') > strings.LastIndexByte(s, '.') {
			mark = ','
		}
		if strings.Count(s, string(mark)) != 1 {
			return "", "", false
		}
	case dots+commas == 1:
		mark = '.'
		if commas == 1 {
			mark = ','
		}
		i := strings.IndexByte(s, mark)
		if len(s)-i-1 == 3 && (mark != '.' || decimals != 3) {
			if i > 3 {
				return "", "", false // "1234,567" is neither thousands nor money
			}
			return s[:i] + s[i+1:], "", true
		}
	default: // one kind of mark, several times: thousands
		return groups(s)
	}
	i := strings.LastIndexByte(s, mark)
	whole, _, ok = groups(s[:i])
	return whole, s[i+1:], ok && whole != ""
}

// groups joins "1,234,567" or "1.234.567" into "1234567", checking that every group after the first
// has three digits.
func groups(s string) (whole, frac string, ok bool) {
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == '.' || r == ',' })
	if len(parts) == 0 || strings.ContainsAny(s[:1], ".,") || strings.ContainsAny(s[len(s)-1:], ".,") {
		return "", "", false
	}
	for i, p := range parts {
		if i > 0 && len(p) != 3 {
			return "", "", false
		}
	}
	if len(parts) > 1 && len(parts[0]) > 3 {
		return "", "", false
	}
	return strings.Join(parts, ""), "", true
}

// numberRE finds one number in running text: digits with "." "," or "'" inside.
var numberRE = regexp.MustCompile(`\d+(?:[.,'’]\d+)*`)

// amountsIn returns every amount the text shows as digits, in the smallest unit of a currency with the
// given decimals. "1 234,50" is read both as one number and as "1" and "234,50", so a quantity before a
// price never hides the price.
func amountsIn(text string, decimals int) map[int64]bool {
	found := map[int64]bool{}
	add := func(s string) {
		if n, _, ok := parseAmount(s, decimals); ok {
			found[n] = true
		}
	}
	spans := numberRE.FindAllStringIndex(text, -1)
	for i, span := range spans {
		add(text[span[0]:span[1]])
		// A space between groups of three digits: "1 234,50", "12 800".
		if span[1]-span[0] > 3 || strings.ContainsAny(text[span[0]:span[1]], ".,'’") {
			continue
		}
		for j := i + 1; j < len(spans); j++ {
			gap := text[spans[j-1][1]:spans[j][0]]
			if gap != " " && gap != " " && gap != " " {
				break
			}
			next := text[spans[j][0]:spans[j][1]]
			if len(next) < 3 || !allDigits(next[:3]) || (len(next) > 3 && next[3] != '.' && next[3] != ',') {
				break
			}
			add(text[span[0]:spans[j][1]])
			if len(next) > 3 {
				break // decimals end the number
			}
		}
	}
	return found
}

func allDigits(s string) bool {
	return s != "" && strings.IndexFunc(s, func(r rune) bool { return !isDigit(r) }) < 0
}

// FormatMoney prints an amount with thousands separators and then its currency's code, the same way
// for every currency: "1,234.56 USD", "40.00 EUR", "12,800 JPY", "1.250 KWD". An amount whose currency
// is unknown is printed bare: "1,234.56". Every amount in a review is printed here and nowhere else.
func FormatMoney(minor int64, code string) string {
	return withCode(minor, decimalsOf(code), code)
}

// withCode prints a number of smallest units with its decimals and then the currency's code, when the
// code is one sully knows.
func withCode(minor int64, decimals int, code string) string {
	sign := ""
	if minor < 0 {
		sign, minor = "-", -minor
	}
	number := sign + digitsOf(minor, decimals)
	if _, known := currencies[code]; !known {
		return number
	}
	return number + " " + code
}

// digitsOf prints a number of smallest units with thousands separators and its decimals: "1,234.56".
func digitsOf(minor int64, decimals int) string {
	digits := strconv.FormatInt(minor, 10)
	for len(digits) <= decimals {
		digits = "0" + digits
	}
	whole, frac := digits[:len(digits)-decimals], digits[len(digits)-decimals:]
	var b strings.Builder
	for i, r := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	if decimals > 0 {
		b.WriteString("." + frac)
	}
	return b.String()
}

// formatWhole prints an amount rounded to whole units of its currency: "1,732 USD". It is for "about"
// figures only.
func formatWhole(minor int64, code string) string {
	unit := int64(1)
	for range decimalsOf(code) {
		unit *= 10
	}
	rounded := (minor + unit/2) / unit
	if minor < 0 {
		rounded = -((-minor + unit/2) / unit)
	}
	return withCode(rounded, 0, code)
}

// plainAmount prints an amount for a spreadsheet: no symbol, no thousands separators ("1234.56").
func plainAmount(minor int64, code string) string {
	return strings.ReplaceAll(digitsOf(minor, decimalsOf(code)), ",", "")
}

// absurd reports an amount no household receipt carries: over a million units of an ordinary
// currency, or over a billion of one where prices run large.
func absurd(minor int64, code string) bool {
	unit := int64(1)
	for range decimalsOf(code) {
		unit *= 10
	}
	limit := int64(1_000_000)
	if currencies[code].big {
		limit = 1_000_000_000
	}
	return minor/unit > limit
}
