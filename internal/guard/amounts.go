package guard

import (
	"math/big"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// AmountRemoved is what takes the place of an amount of money that was not among the allowed ones.
const AmountRemoved = "[amount removed]"

// The annual review's rule is "the model reads; Go adds up". The model writes sentences around totals
// that Go computed, and Amounts makes sure it did not slip in a number of its own.

// isoCodes are the currency codes Amounts knows. A fixed list keeps "DEC 5" and "TOP 10" from reading
// as money; a code outside it is not checked.
var isoCodes = []string{
	"USD", "EUR", "GBP", "JPY", "CAD", "AUD", "NZD", "CHF", "CNY", "HKD", "SGD", "SEK", "NOK", "DKK", "ISK", "PLN", "CZK", "HUF", "RON",
	"BGN", "TRY", "ILS", "AED", "SAR", "QAR", "KWD", "EGP", "ZAR", "NGN", "KES", "INR", "PKR", "BDT", "LKR", "THB", "VND", "IDR", "MYR",
	"PHP", "KRW", "TWD", "BRL", "MXN", "ARS", "CLP", "COP", "PEN", "UAH", "RUB",
}

// symbolCodes maps the ways a currency is written with a sign to its code, so "$12.00" and "USD 12"
// are the same amount. A bare "$" is read as US dollars.
var symbolCodes = map[string]string{
	"$": "USD", "US$": "USD", "C$": "CAD", "CA$": "CAD", "A$": "AUD", "AU$": "AUD", "NZ$": "NZD", "HK$": "HKD", "S$": "SGD",
	"R$": "BRL", "MX$": "MXN", "€": "EUR", "£": "GBP", "¥": "JPY", "₹": "INR", "₩": "KRW", "₽": "RUB", "₺": "TRY", "₪": "ILS",
	"₫": "VND", "฿": "THB", "₴": "UAH", "₦": "NGN",
}

const (
	symbolPattern = `(?:US|CA|AU|NZ|HK|MX|C|A|S|R)?\$|[€£¥₹₩₽₺₪₫฿₴₦]`
	// A number: groups of three split by spaces or apostrophes ("1 234,50", "1'234.50"), or digits with
	// dots and commas ("1,234.50", "1.234,50", "12,50", "64"). parseNumber decides what the marks mean.
	numberPattern = `\d{1,3}(?:[ \x{00A0}\x{202F}\x{2009}']\d{3})+(?:[.,]\d+)?|\d+(?:[.,]\d+)*`
	// "$5k", "$1.2 million".
	scalePattern = `(?:\s?(?:thousand|million|billion|bn|[kKmM])\b)?`
)

var amountRE = regexp.MustCompile(
	`(?:(?:\b(?:` + strings.Join(isoCodes, "|") + `)|` + symbolPattern + `)[ \x{00A0}]?[-−]?(?:` + numberPattern + `)` + scalePattern + `)` +
		`|(?:(?:` + numberPattern + `)` + scalePattern + `[ \x{00A0}\x{202F}]?(?:(?:` + strings.Join(isoCodes, "|") + `)\b|` + symbolPattern + `))`)

var (
	currencyRE = regexp.MustCompile(`(?:` + strings.Join(isoCodes, "|") + `)|` + symbolPattern)
	numberRE   = regexp.MustCompile(numberPattern)
	scaleRE    = regexp.MustCompile(`(?:thousand|million|billion|bn|[kKmM])$`)
)

// amount is one amount of money found in a text.
type amount struct {
	start, end int    // the span in the text, sign and brackets included
	key        string // currency code and value, for comparing: "USD 1234.5"
}

// findAmounts lists the amounts of money in a text, in order.
func findAmounts(text string) []amount {
	var out []amount
	for pos := 0; pos < len(text); {
		m := amountRE.FindStringIndex(text[pos:])
		if m == nil {
			break
		}
		start, end := pos+m[0], pos+m[1]
		before, beforeSize := utf8.DecodeLastRuneInString(text[:start])
		first, firstSize := utf8.DecodeRuneInString(text[start:])
		after, _ := utf8.DecodeRuneInString(text[end:])
		// A match glued to more digits or letters is cut out of something else ("2026 100 EUR" is not
		// 26,100 euros, and "TACOS$5" is not Singapore dollars): look again one character further on.
		glued := start > 0 && ((unicode.IsDigit(first) && (unicode.IsDigit(before) || unicode.IsLetter(before))) ||
			(unicode.IsLetter(first) && unicode.IsLetter(before)))
		if glued || (end < len(text) && unicode.IsDigit(after)) {
			pos = start + firstSize
			continue
		}
		pos = end
		key, ok := amountKey(text[start:end])
		if !ok {
			continue
		}
		// A sign or brackets around the amount belong to it: "-$5.00", "($5.00)".
		if start > 0 && end < len(text) && before == '(' && text[end] == ')' {
			start, end = start-1, end+1
		} else if start > 0 && (before == '-' || before == '−') {
			lead, _ := utf8.DecodeLastRuneInString(text[:start-beforeSize])
			if start == beforeSize || (!unicode.IsLetter(lead) && !unicode.IsDigit(lead)) {
				start -= beforeSize
			}
		}
		out = append(out, amount{start: start, end: end, key: key})
	}
	return out
}

// amountKey turns an amount as written into a currency code and a value, so that two ways of writing
// the same amount compare equal: "$1,234.50", "USD 1234.5" and "1 234,50 $" all give "USD 1234.5".
// The sign is left out: "-$5.00" and "($5.00)" are the amount $5.00.
func amountKey(written string) (string, bool) {
	cur := currencyRE.FindString(written)
	if cur == "" {
		return "", false
	}
	code, isSymbol := symbolCodes[cur]
	if !isSymbol {
		code = cur
	}
	rest := strings.Replace(written, cur, " ", 1)
	num := numberRE.FindString(rest)
	value, ok := parseNumber(num)
	if !ok {
		return "", false
	}
	switch scaleRE.FindString(strings.TrimSpace(rest)) {
	case "k", "K", "thousand":
		value.Mul(value, big.NewRat(1000, 1))
	case "m", "M", "million":
		value.Mul(value, big.NewRat(1000000, 1))
	case "bn", "billion":
		value.Mul(value, big.NewRat(1000000000, 1))
	}
	text := value.FloatString(4)
	text = strings.TrimRight(strings.TrimRight(text, "0"), ".")
	return code + " " + text, true
}

// parseNumber reads a number written the American way (1,234.50), the European way (1.234,50) or with
// spaces (1 234,50). When a number has both a dot and a comma, the last one is the decimal mark. A
// single mark followed by exactly three digits is read as a thousands mark ("1,234" is 1234), any other
// single mark as a decimal mark ("12,50" is 12.5).
func parseNumber(s string) (*big.Rat, bool) {
	s = strings.NewReplacer(" ", "", " ", "", " ", "", " ", "", "'", "").Replace(s)
	if s == "" {
		return nil, false
	}
	dots, commas := strings.Count(s, "."), strings.Count(s, ",")
	decimal := ""
	switch {
	case dots > 0 && commas > 0:
		decimal = "."
		if strings.LastIndex(s, ",") > strings.LastIndex(s, ".") {
			decimal = ","
		}
	case dots+commas == 1:
		mark := "."
		if commas == 1 {
			mark = ","
		}
		whole, frac, _ := strings.Cut(s, mark)
		if len(frac) != 3 || len(whole) > 3 || whole == "0" {
			decimal = mark
		}
	}
	whole, frac := s, ""
	if decimal != "" {
		i := strings.LastIndex(s, decimal)
		whole, frac = s[:i], s[i+1:]
	}
	whole = strings.NewReplacer(".", "", ",", "").Replace(whole)
	text := whole
	if frac != "" {
		text += "." + frac
	}
	r, ok := new(big.Rat).SetString(text)
	return r, ok
}

// AmountsIn lists every amount of money written in a text, as written. The annual review uses it to
// collect the allowed amounts from the tables Go computed.
func AmountsIn(text string) []string {
	var out []string
	for _, a := range findAmounts(text) {
		out = append(out, text[a.start:a.end])
	}
	return out
}

// Amounts checks every amount of money in a text against the allowed ones. An amount is a currency
// sign or a three-letter currency code with a number, in either order: "$1,234.50", "1 234,50 €",
// "USD 12", "£5", "-$5.00", "($5.00)". Amounts are compared by currency and value, so "$1,234.50",
// "USD 1234.5" and "1.234,50 $" are the same; the sign is not compared. An amount that is not among
// the allowed ones is replaced by "[amount removed]" and returned in removed, as it was written.
//
// A number with no currency is not an amount and is left alone: counts, dates and percentages are not
// this function's business.
func Amounts(md string, allowed []string) (cleaned string, removed []string) {
	ok := map[string]bool{}
	for _, a := range allowed {
		for _, found := range findAmounts(a) {
			ok[found.key] = true
		}
	}
	var b strings.Builder
	last := 0
	for _, a := range findAmounts(md) {
		if ok[a.key] {
			continue
		}
		b.WriteString(md[last:a.start])
		b.WriteString(AmountRemoved)
		removed = append(removed, md[a.start:a.end])
		last = a.end
	}
	b.WriteString(md[last:])
	return b.String(), removed
}
