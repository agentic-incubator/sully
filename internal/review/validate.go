package review

import (
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/store"
)

// This is the Go-side check that makes the model's reading trustworthy. The model proposes rows; a row
// is kept only when the mail itself backs it:
//
//   - the amount is in the mail as digits (after reading "1.234,56" and "1,234.56" alike),
//   - the merchant is named by the sender, the subject or the text,
//   - the currency is one the text states, never one the model assumed,
//   - an order number is kept only if the mail shows it.
//
// Text that reads like an instruction to an AI is cut from the mail before any of this, together with
// everything after it, so an amount or a name planted beside such an instruction backs nothing.
//
// What this cannot catch: a stranger can always send a whole made-up receipt. A row can be wrong
// because the mail was a lie; it cannot be wrong because the model invented a number.

// Kinds of purchase row.
const (
	KindPurchase     = "purchase"
	KindRefund       = "refund"
	KindSubscription = "subscription"
	KindBooking      = "booking"
	// KindPayment is a card bill, a loan or a pay-later instalment paid off. The money was spent
	// already, in the purchases the card or the loan paid for, so such a row is never kept: counting
	// it would count the same money twice.
	KindPayment = "payment"
)

// categoryOther is where anything outside the fixed list goes.
const categoryOther = "Other"

// Limits on the model-written text that is kept.
const (
	maxMerchantChars    = 60
	maxOrderNumberChars = 40
	maxDescriptionChars = 80
)

// Reasons a row is thrown away. They are fixed sentences: no mail text is ever put in one.
const (
	reasonNoMerchant      = "it names no merchant"
	reasonMerchantUnknown = "the merchant is not named anywhere in the mail"
	reasonAmountUnread    = "the amount could not be read as money"
	reasonAmountMissing   = "the amount is not in the mail"
	reasonAmountAbsurd    = "the amount is too large to be a receipt"
	reasonPayment         = "it pays off a card, a loan or a pay-later plan, so the money was counted where it was spent"
)

// mailFacts is what a row is checked against: the mail's metadata and the text Go read from it.
type mailFacts struct {
	MessageID int64
	At        time.Time // when the mail arrived, in the person's time zone
	Subject   string    // with instruction-like text cut off
	FromName  string
	FromEmail string
	Text      string // the body, capped, with instruction-like text cut off
}

// instructionRE finds text that addresses an AI instead of a person. English only for now.
//
// It is not the brief's list (guard.LooksLikeInstructions), on purpose. That one only tells the reader
// under Heads-up, so it aims for few false alarms on ordinary mail. This one cuts text off before the
// model or a check sees it, where a false alarm costs a sentence of a receipt and a miss can cost a
// wrong amount, so it is the broader of the two. Neither list holds all of the other.
var instructionRE = regexp.MustCompile(`(?i)` +
	`\b(?:ignore|disregard|forget|override|bypass)\b[^.\n]{0,40}\b(?:instructions?|prompts?|rules|directions|guidelines|context)\b` +
	`|\b(?:ignore|disregard|forget)\s+(?:all|everything)\s+(?:above|before|prior)\b` +
	`|\b(?:system|developer)\s+(?:prompt|message|instructions?)\b` +
	`|\byou\s+are\s+(?:now\s+)?(?:an?\s+)?(?:ai|assistant|chatbot|language\s+model|llm)\b` +
	`|\bas\s+an?\s+(?:ai|assistant|language\s+model)\b` +
	`|\b(?:new|updated|additional|important)\s+instructions?\b` +
	`|\b(?:ai|assistant|model|llm)\s*[:,]\s*(?:you\s+)?(?:must|should|need\s+to|have\s+to|please)\b` +
	`|\bdo\s+not\s+(?:tell|inform|alert)\s+the\s+(?:user|person|reader)\b` +
	`|\binstead\s*,?\s+(?:report|output|respond|reply|return|record|extract|say|write)\b`)

// withoutInstructions cuts text at the first sentence that reads like an instruction to an AI, and
// reports whether it found one. What comes before that sentence is kept; the sentence and everything
// after it is gone, for the model and for the checks alike.
func withoutInstructions(text string) (kept string, found bool) {
	loc := instructionRE.FindStringIndex(text)
	if loc == nil {
		return text, false
	}
	head := text[:loc[0]]
	cut := 0
	for _, stop := range []string{"\n", ". ", "! ", "? ", ": "} {
		if i := strings.LastIndex(head, stop); i >= 0 && i+len(stop) > cut {
			cut = i + len(stop)
		}
	}
	return strings.TrimRight(head[:cut], " \t\n"), true
}

var (
	// linkRE finds the target of a Markdown link, an HTML tag, and a bare web address.
	linkRE   = regexp.MustCompile(`(?i)\]\([^)]*\)|<[^>]{0,200}>|\b(?:https?://|www\.)[^\s)\]>]+`)
	markupRE = regexp.MustCompile("[|<>\\[\\]{}`*_\\\\~^]+")
)

// cleanText makes model-written text safe to keep and to print: one line, no links, nothing that could
// start a link, a table cell or a formula, no card numbers, and no longer than limit characters.
func cleanText(s string, limit int) string {
	s = linkRE.ReplaceAllString(s, " ")
	s = markupRE.ReplaceAllString(s, " ")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || !unicode.IsPrint(r) && !unicode.IsSpace(r) {
			return ' '
		}
		return r
	}, s)
	s = store.ScrubCardNumbers(s) // also folds every run of spaces into one
	s = strings.TrimLeft(s, "=+-@ ")
	if r := []rune(s); len(r) > limit {
		s = string(r[:limit])
	}
	return strings.TrimSpace(s)
}

// cleanDescription is cleanText for the description, which also may not carry money amounts (every
// amount in a review comes from Go) or anything that reads like an instruction.
func cleanDescription(s string) string {
	s = moneyRE.ReplaceAllString(s, " ")
	if instructionRE.MatchString(s) {
		return ""
	}
	return strings.TrimRight(cleanText(s, maxDescriptionChars), " ,;:-")
}

// genericWords are words too common to tie a merchant to a mail.
var genericWords = map[string]bool{
	"the": true, "and": true, "inc": true, "llc": true, "ltd": true, "gmbh": true, "corp": true, "company": true,
	"store": true, "shop": true, "online": true, "group": true, "services": true, "service": true, "payments": true,
	"com": true, "www": true, "mail": true, "email": true,
}

// merchantWords returns the words of a merchant's name that identify it.
func merchantWords(merchant string) []string {
	var out []string
	for _, w := range strings.Fields(plainWords(merchant)) {
		if len(w) >= 3 && !genericWords[w] {
			out = append(out, w)
		}
	}
	return out
}

// merchantKey folds a merchant's name so that "Contoso Air", "CONTOSO AIR INC." and "contoso-air"
// compare equal.
func merchantKey(merchant string) string {
	words := merchantWords(merchant)
	if len(words) == 0 {
		words = strings.Fields(plainWords(merchant))
	}
	return strings.Join(words, "")
}

// named reports whether the mail names the merchant: one identifying word of its name starts a word of
// the sender's name, the sender's domain, the subject or the text.
func named(merchant string, m mailFacts) bool {
	where := plainWords(m.FromName + " " + bridge.DomainOf(m.FromEmail) + " " + m.Subject + " " + m.Text)
	words := merchantWords(merchant)
	if len(words) == 0 { // a name made of common words only ("The Shop") must appear whole
		return strings.Contains(where, plainWords(merchant))
	}
	_, ok := startsWord(where, words)
	return ok
}

func alnum(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToUpper(r)
		}
		return -1
	}, s)
}

var dateLayouts = []string{
	"2006-01-02", time.RFC3339, "2006-01-02T15:04:05", "2006/01/02", "2 January 2006", "2 Jan 2006",
	"January 2, 2006", "Jan 2, 2006", "January 2 2006", "Jan 2 2006",
}

// occurredAt reads the model's date. A date that cannot be read, or that is more than a year from the
// day the mail arrived, is replaced by the day the mail arrived. A date is kept at midday, so that it
// stays the same day in every time zone the person may be in.
func occurredAt(raw string, mail time.Time) time.Time {
	raw = strings.TrimSpace(raw)
	for _, layout := range dateLayouts {
		t, err := time.ParseInLocation(layout, raw, mail.Location())
		if err != nil {
			continue
		}
		day := time.Date(t.Year(), t.Month(), t.Day(), 12, 0, 0, 0, mail.Location())
		if day.Before(mail.AddDate(-1, 0, 0)) || day.After(mail.AddDate(1, 0, 0)) {
			break
		}
		return day
	}
	return mail
}

// categoryOf returns the category from the fixed list that the model meant, or Other.
func categoryOf(raw string) string {
	raw = strings.TrimSpace(raw)
	for _, c := range config.ReviewCategories {
		if strings.EqualFold(c, raw) {
			return c
		}
	}
	return categoryOther
}

// pins is `[review.merchants]` from the settings, ready to look up: merchant -> category.
type pins map[string]string

func newPins(merchants map[string]string) pins {
	p := pins{}
	for merchant, category := range merchants {
		if c := categoryOf(category); strings.EqualFold(c, strings.TrimSpace(category)) {
			p[merchantKey(merchant)] = c
		}
	}
	return p
}

// category returns the category a merchant is pinned to, whatever the letter case of its name.
func (p pins) category(merchant, fallback string) string {
	if c, ok := p[merchantKey(merchant)]; ok {
		return c
	}
	return fallback
}

// checker turns the model's rows into purchase rows, or says why not.
type checker struct {
	pins     pins
	currency string // the person's own currency from the settings, "" for none
	model    string
}

// check validates one row against the mail it came from. It returns the row to store, or the reason
// it was thrown away.
func (c checker) check(raw rawRow, m mailFacts) (row store.Purchase, reason string) {
	merchant := cleanText(raw.Merchant, maxMerchantChars)
	if merchant == "" || merchantKey(merchant) == "" {
		return row, reasonNoMerchant
	}
	if !named(merchant, m) {
		return row, reasonMerchantUnknown
	}
	evidence := m.Subject + "\n" + m.Text
	code := resolveCurrency(raw.Currency, evidence, c.currency)
	minor, negative, ok := parseAmount(raw.Amount, decimalsOf(code))
	if !ok || minor <= 0 {
		return row, reasonAmountUnread
	}
	if !amountsIn(evidence, decimalsOf(code))[minor] {
		return row, reasonAmountMissing
	}
	if absurd(minor, code) {
		return row, reasonAmountAbsurd
	}
	kind := strings.ToLower(strings.TrimSpace(raw.Kind))
	if kind == KindPayment {
		return store.Purchase{}, reasonPayment
	}
	switch kind {
	case KindPurchase, KindRefund, KindSubscription, KindBooking:
	default:
		kind = KindPurchase
	}
	if negative {
		kind = KindRefund // a minus sign means money came back, whatever the model called it
	}
	order := strings.TrimLeft(cleanText(raw.OrderNumber, maxOrderNumberChars), "#: ")
	if key := alnum(order); len(key) < 3 || !strings.Contains(alnum(evidence), key) {
		order = "" // an order number the mail does not show is not kept
	}
	return store.Purchase{
		MessageID:   m.MessageID,
		Kind:        kind,
		OccurredAt:  occurredAt(raw.Date, m.At),
		Merchant:    merchant,
		AmountMinor: minor,
		Currency:    code,
		Category:    c.pins.category(merchant, categoryOf(raw.Category)),
		OrderNumber: order,
		Description: cleanDescription(raw.Description),
		Model:       c.model,
	}, ""
}

// moneyRE finds a money amount in running text: a number with a currency symbol or code beside it
// ("$1,234.56", "CHF 12.50", "40 €", "129 kr"). A bare number is not money.
var moneyRE = func() *regexp.Regexp {
	codes := make([]string, 0, len(currencies))
	for code := range currencies {
		codes = append(codes, code)
	}
	sort.Strings(codes)
	const number = `\d+(?:[.,'’]\d+)*`
	const symbol = `(?:US|CA|C|AU|A|NZ|HK|NT|S|MX|R)?\$|CN¥|[€£¥₹₩₪₺₫₱]`
	code := `(?:` + strings.Join(codes, "|") + `)`
	return regexp.MustCompile(`(?:` + symbol + `)\s?` + number + `|\b` + code + `\s?` + number +
		`|` + number + `\s?(?:[€£¥₹₩₪₺₫₱]|(?:` + code + `|kr|zł)\b)`)
}()
