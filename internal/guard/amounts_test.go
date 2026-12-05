package guard

import (
	"reflect"
	"strings"
	"testing"
)

func TestAmounts(t *testing.T) {
	allowed := []string{"$1,234.50", "$64.00", "$212.00", "1 234,50 €", "USD 12", "£5", "$1,732", "CHF 1'250.00", "$20,778.85", "¥1,200", "$2 million", "CA$40.00"}
	cases := []struct {
		name, in, want string
		removed        []string
	}{
		{"an allowed amount stays", "You spent $1,234.50 in July.", "You spent $1,234.50 in July.", nil},
		{"an amount that was not computed goes", "You spent $1,234.51 in July.", "You spent [amount removed] in July.", []string{"$1,234.51"}},
		{"the same amount written another way", "USD 1234.5, 1,234.50 USD, $1234.50 and US$1,234.50", "USD 1234.5, 1,234.50 USD, $1234.50 and US$1,234.50", nil},
		{"the European way", "1 234,50 € and 1.234,50 € and €1234,5 and EUR 1,234.50", "1 234,50 € and 1.234,50 € and €1234,5 and EUR 1,234.50", nil},
		{"a no-break space between the thousands", "1 234,50 €", "1 234,50 €", nil},
		{"a code before or after", "USD 12, 12 USD, $12.00 and 12.00$", "USD 12, 12 USD, $12.00 and 12.00$", nil},
		{"a code with another number", "USD 13", "[amount removed]", []string{"USD 13"}},
		{"a pound sign", "£5 and £5.00 and GBP 5, but not £6", "£5 and £5.00 and GBP 5, but not [amount removed]", []string{"£6"}},
		{"a negative amount is the same amount", "-$64.00 and −$64.00 and $-64.00", "-$64.00 and −$64.00 and $-64.00", nil},
		{"a negative amount that was not computed goes with its sign", "a refund of -$65.00 came", "a refund of [amount removed] came", []string{"-$65.00"}},
		{"brackets around an allowed amount", "($212.00) back", "($212.00) back", nil},
		{"brackets around another amount go with it", "($213.00) back", "[amount removed] back", []string{"($213.00)"}},
		{"a rounded amount must be allowed as rounded", "about $1,732 a month, not $1,733", "about $1,732 a month, not [amount removed]", []string{"$1,733"}},
		{"cents that are only zeros do not matter", "$1,732.00 and $64 and $64.0", "$1,732.00 and $64 and $64.0", nil},
		{"an apostrophe between the thousands", "CHF 1'250.00 and 1'250 CHF and CHF 1250", "CHF 1'250.00 and 1'250 CHF and CHF 1250", nil},
		{"a currency is part of the amount", "€64.00 is not $64.00", "[amount removed] is not $64.00", []string{"€64.00"}},
		{"dollars of another country are another currency", "CA$40.00 and C$40, but $40.00 and A$40.00", "CA$40.00 and C$40, but [amount removed] and [amount removed]", []string{"$40.00", "A$40.00"}},
		{"yen have no cents", "¥1,200 and JPY 1200 and ¥1.200", "¥1,200 and JPY 1200 and ¥1.200", nil},
		{"thousands and millions in words", "$2 million and $2M, but $3 million and $5k", "$2 million and $2M, but [amount removed] and [amount removed]", []string{"$3 million", "$5k"}},
		{"several amounts in a sentence", "Paid: Northwind Internet $64.00, Fable Books $18.40. Refund: Contoso Air $212.00.",
			"Paid: Northwind Internet $64.00, Fable Books [amount removed]. Refund: Contoso Air $212.00.", []string{"$18.40"}},
		{"amounts in a table", "| Jan | $1,234.50 |\n| Feb | $964.55 |", "| Jan | $1,234.50 |\n| Feb | [amount removed] |", []string{"$964.55"}},
		{"bold around an amount", "You spent **$20,778.85** and **$9.99**.", "You spent **$20,778.85** and **[amount removed]**.", []string{"$9.99"}},
		{"numbers without a currency are not amounts", "412 receipts from 87 merchants, 26% in 2025, 5 Dec, 14:00, 1,236 sent", "412 receipts from 87 merchants, 26% in 2025, 5 Dec, 14:00, 1,236 sent", nil},
		{"words that look like codes are not currencies", "TOP 10, DEC 5, PDF 3 and AAA 100", "TOP 10, DEC 5, PDF 3 and AAA 100", nil},
		{"a year before an amount is not part of it", "in 2026 100 EUR", "in 2026 [amount removed]", []string{"100 EUR"}},
		{"a dollar sign after a word", "TACOS$5 and x$64", "TACOS[amount removed] and x$64", []string{"$5"}},
		{"a range", "from $64.00 to $70.00", "from $64.00 to [amount removed]", []string{"$70.00"}},
		{"a hyphen that joins is not a minus", "2025-$64.00", "2025-$64.00", nil},
		{"nothing to check", "No amounts here.", "No amounts here.", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, removed := Amounts(tc.in, allowed)
			if got != tc.want {
				t.Errorf("got  %q\nwant %q", got, tc.want)
			}
			if !reflect.DeepEqual(removed, tc.removed) {
				t.Errorf("removed %q, want %q", removed, tc.removed)
			}
		})
	}
}

func TestAmountsWithNothingAllowed(t *testing.T) {
	got, removed := Amounts("Spent $5.00 and 3,20 €.", nil)
	if got != "Spent [amount removed] and [amount removed]." || len(removed) != 2 {
		t.Errorf("got %q, removed %q", got, removed)
	}
}

func TestAmountKey(t *testing.T) {
	for written, want := range map[string]string{
		"$1,234.50":   "USD 1234.5",
		"1 234,50 €":  "EUR 1234.5",
		"1.234,50 €":  "EUR 1234.5",
		"USD 12":      "USD 12",
		"12 USD":      "USD 12",
		"£5":          "GBP 5",
		"$0.99":       "USD 0.99",
		"0,99 €":      "EUR 0.99",
		"$1,234":      "USD 1234",
		"€1.234":      "EUR 1234",
		"€12,5":       "EUR 12.5",
		"$1,234,567":  "USD 1234567",
		"$1234567.8":  "USD 1234567.8",
		"KWD 1.2345":  "KWD 1.2345",
		"$0.125":      "USD 0.125",
		"$1.5k":       "USD 1500",
		"$1.2 M":      "USD 1200000",
		"3 billion €": "EUR 3000000000",
		"US$7":        "USD 7",
		"R$ 10,00":    "BRL 10",
		"₹1,00,000":   "INR 100000",
	} {
		got, ok := amountKey(written)
		if !ok || got != want {
			t.Errorf("amountKey(%q) = %q, %v; want %q", written, got, ok, want)
		}
	}
}

// AmountsIn collects the allowed amounts from text that Go wrote, such as the review's tables.
func TestAmountsIn(t *testing.T) {
	table := "| Jan | $1,842.10 |\n| Feb | $964.55 |\nTotal: **$2,806.65**, refunds (€12,00), fee -£3.\nNot money: 12 orders, 2025."
	got := AmountsIn(table)
	want := []string{"$1,842.10", "$964.55", "$2,806.65", "(€12,00)", "-£3"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("AmountsIn = %q, want %q", got, want)
	}
	text := "You spent $2,806.65, most of it ($1,842.10) in January, and about $900 on books."
	cleaned, removed := Amounts(text, got)
	if !strings.Contains(cleaned, "about [amount removed] on books") || len(removed) != 1 || removed[0] != "$900" {
		t.Errorf("cleaned %q, removed %q", cleaned, removed)
	}
}
