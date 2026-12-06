package review

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The amount check. Every amount of money in a review is computed and printed by Go. Before a review
// leaves, each amount in it is looked up among the amounts Go printed, and one that is not there is
// taken out: a model that writes "$9,999" in a sentence, or a merchant whose name carries a price,
// cannot put a number into the review that the receipts do not add up to.
//
// It has the shape of the brief's guard (guard.Amounts) and is kept here so that this package does not
// depend on it.

// amountRemoved takes the place of an amount the review did not compute.
const amountRemoved = "[amount removed]"

var (
	// bareMoneyRE finds a number written like a price with no currency beside it: "1,899.99", "12,50".
	bareMoneyRE = regexp.MustCompile(`\d+(?:[.,]\d{3})*[.,]\d{2}`)
	// linkTargetRE finds where a Markdown link points. An address is not prose and is left alone.
	linkTargetRE = regexp.MustCompile(`\]\([^)\n]*\)`)
)

// checkAmounts checks every money amount in md against the amounts Go computed. An amount stays only where
// it is written exactly as one of allowed ("$1,899.99"), or is the bare number of one ("1,899.99").
// Any other is replaced with "[amount removed]" and returned in removed, in the order found.
func checkAmounts(md string, allowed []string) (cleaned string, removed []string) {
	type span struct{ from, to int }
	var fine []span // where an allowed amount stands, or a link's address
	bare := map[string]bool{}
	for _, a := range allowed {
		if a == "" {
			continue
		}
		for at := 0; ; {
			i := strings.Index(md[at:], a)
			if i < 0 {
				break
			}
			fine = append(fine, span{at + i, at + i + len(a)})
			at += i + 1
		}
		bare[strings.TrimFunc(a, func(r rune) bool { return !unicode.IsDigit(r) })] = true
	}
	for _, loc := range linkTargetRE.FindAllStringIndex(md, -1) {
		fine = append(fine, span{loc[0], loc[1]})
	}
	inside := func(s span) bool {
		for _, f := range fine {
			if f.from <= s.from && s.to <= f.to {
				return true
			}
		}
		return false
	}

	var found, withCurrency []span
	for _, loc := range moneyRE.FindAllStringIndex(md, -1) {
		s := span{loc[0], loc[1]}
		withCurrency = append(withCurrency, s)
		if !inside(s) {
			found = append(found, s)
		}
	}
	for _, loc := range bareMoneyRE.FindAllStringIndex(md, -1) {
		s := span{loc[0], loc[1]}
		overlaps := false
		for _, w := range withCurrency {
			if s.from < w.to && w.from < s.to {
				overlaps = true
			}
		}
		if overlaps || inside(s) || bare[md[s.from:s.to]] || !standsAlone(md, s.from, s.to) {
			continue
		}
		found = append(found, s)
	}
	if len(found) == 0 {
		return md, nil
	}
	sort.Slice(found, func(i, j int) bool { return found[i].from < found[j].from })
	var b strings.Builder
	at := 0
	for _, s := range found {
		if s.from < at {
			continue
		}
		b.WriteString(md[at:s.from])
		b.WriteString(amountRemoved)
		removed = append(removed, md[s.from:s.to])
		at = s.to
	}
	b.WriteString(md[at:])
	return b.String(), removed
}

// standsAlone reports whether the number at md[from:to] is a number of its own, not a piece of a
// date, a version, a percentage or a reference such as "INV-2025.07".
func standsAlone(md string, from, to int) bool {
	partOfWord := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	prev, size := utf8.DecodeLastRuneInString(md[:from])
	switch {
	case size == 0:
	case partOfWord(prev), strings.ContainsRune(".,/:", prev):
		return false
	case prev == '-' || prev == '#':
		if earlier, n := utf8.DecodeLastRuneInString(md[:from-size]); n > 0 && partOfWord(earlier) {
			return false
		}
	}
	rest := md[to:]
	switch {
	case rest == "":
		return true
	case rest[0] == '%', rest[0] >= '0' && rest[0] <= '9':
		return false
	case len(rest) > 1 && strings.ContainsRune(".,/:-", rune(rest[0])) && rest[1] >= '0' && rest[1] <= '9':
		return false
	}
	return true
}

// Limits on what the model writes for a review.
const (
	maxMoneySentence = 240
	maxMonthPhrase   = 60
)

// cleanSentence makes a sentence the model wrote safe to print in a review: one line of plain text
// with no links, no markup, no exclamation marks and no pictures, cut at limit characters. Text that
// reads like an instruction to an AI is dropped whole.
func cleanSentence(s string, limit int) string {
	if instructionRE.MatchString(s) {
		return ""
	}
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '!':
			return '.'
		case unicode.Is(unicode.So, r), unicode.Is(unicode.Sk, r), unicode.Is(unicode.Co, r), r == '‍', r == '️':
			return -1
		}
		return r
	}, s)
	cut := []rune(cleanText(s, limit+1))
	if len(cut) > limit {
		// Too long: stop at the last whole word that fits.
		cut = cut[:limit]
		if i := strings.LastIndexByte(string(cut), ' '); i > 0 {
			cut = []rune(string(cut)[:i])
		}
		return strings.TrimRight(string(cut), " ,;:-")
	}
	return string(cut)
}
