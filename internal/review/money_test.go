package review

import (
	"reflect"
	"sort"
	"testing"
)

func TestParseAmount(t *testing.T) {
	tests := []struct {
		raw      string
		decimals int
		want     int64
		negative bool
		ok       bool
	}{
		{"42.00", 2, 4200, false, true},
		{"$1,234.56", 2, 123456, false, true},
		{"1.234,56 €", 2, 123456, false, true},
		{"1 234,56", 2, 123456, false, true},
		{"1'234.50", 2, 123450, false, true},
		{"12,5", 2, 1250, false, true},
		{"12.5", 2, 1250, false, true},
		{"1,234", 2, 123400, false, true},
		{"1.234", 2, 123400, false, true},
		{"12.345", 2, 1234500, false, true}, // twelve thousand, as much of Europe writes it
		{"1,234,567.89", 2, 123456789, false, true},
		{"42", 2, 4200, false, true},
		{"-18.99", 2, 1899, true, true},
		{"(18.99)", 2, 1899, true, true},
		{"USD 64.00", 2, 6400, false, true},
		{"0.99", 2, 99, false, true},
		// A currency without decimals.
		{"¥12,800", 0, 12800, false, true},
		{"12800", 0, 12800, false, true},
		{"12,800.00", 0, 12800, false, true},
		{"1.234", 0, 1234, false, true},
		{"12800.50", 0, 0, false, false}, // half a yen does not exist
		// Three decimals.
		{"1.250", 3, 1250, false, true},
		{"KWD 12.345", 3, 12345, false, true},
		{"1,250", 3, 1250000, false, true},
		{"12.5", 3, 12500, false, true},
		// Refused.
		{"12.3456", 2, 0, false, false},
		{"12.34.56", 2, 0, false, false},
		{"1234,567", 2, 0, false, false},
		{"1,23,456", 2, 0, false, false},
		{"12abc34", 2, 0, false, false},
		{"1e3", 2, 0, false, false},
		{"", 2, 0, false, false},
		{"free", 2, 0, false, false},
		{"99999999999999999999", 2, 0, false, false},
	}
	for _, tc := range tests {
		got, negative, ok := parseAmount(tc.raw, tc.decimals)
		if ok != tc.ok || (ok && (got != tc.want || negative != tc.negative)) {
			t.Errorf("parseAmount(%q, %d) = %d, %v, %v; want %d, %v, %v", tc.raw, tc.decimals, got, negative, ok, tc.want, tc.negative, tc.ok)
		}
	}
}

func TestFormatMoney(t *testing.T) {
	tests := []struct {
		minor int64
		code  string
		want  string
		whole string
		plain string
	}{
		{123456, "USD", "1,234.56 USD", "1,235 USD", "1234.56"},
		{4000, "EUR", "40.00 EUR", "40 EUR", "40.00"},
		{5, "GBP", "0.05 GBP", "0 GBP", "0.05"},
		{12800, "JPY", "12,800 JPY", "12,800 JPY", "12800"},
		{1250, "KWD", "1.250 KWD", "1 KWD", "1.250"},
		{1250, "CHF", "12.50 CHF", "13 CHF", "12.50"},
		{2126505, "CAD", "21,265.05 CAD", "21,265 CAD", "21265.05"},
		{123456, "", "1,234.56", "1,235", "1234.56"},
		{-4200, "USD", "-42.00 USD", "-42 USD", "-42.00"},
		{100000000, "USD", "1,000,000.00 USD", "1,000,000 USD", "1000000.00"},
	}
	for _, tc := range tests {
		if got := FormatMoney(tc.minor, tc.code); got != tc.want {
			t.Errorf("FormatMoney(%d, %q) = %q, want %q", tc.minor, tc.code, got, tc.want)
		}
		if got := formatWhole(tc.minor, tc.code); got != tc.whole {
			t.Errorf("formatWhole(%d, %q) = %q, want %q", tc.minor, tc.code, got, tc.whole)
		}
		if tc.minor >= 0 {
			if got := plainAmount(tc.minor, tc.code); got != tc.plain {
				t.Errorf("plainAmount(%d, %q) = %q, want %q", tc.minor, tc.code, got, tc.plain)
			}
		}
	}
}

func TestAmountsIn(t *testing.T) {
	tests := []struct {
		text     string
		decimals int
		want     []int64
	}{
		{"Total: $42.00 (2 items)", 2, []int64{200, 4200}},
		{"Qty 2 42.00", 2, []int64{200, 4200}},
		{"Summe 1 234,50 EUR", 2, []int64{100, 23450, 123450}},
		{"Qty 1 250.00 each", 2, []int64{100, 25000, 125000}},
		{"Betrag 1.234,56", 2, []int64{123456}},
		{"Total ¥12,800 for 3 nights", 0, []int64{3, 12800}},
		{"Total 12 800 JPY", 0, []int64{12, 800, 12800}},
		{"KWD 1.250", 3, []int64{1250}},
		{"nine thousand dollars", 2, nil},
	}
	for _, tc := range tests {
		var got []int64
		for n := range amountsIn(tc.text, tc.decimals) {
			got = append(got, n)
		}
		sort.Slice(got, func(i, j int) bool { return got[i] < got[j] })
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("amountsIn(%q, %d) = %v, want %v", tc.text, tc.decimals, got, tc.want)
		}
	}
}

func TestResolveCurrency(t *testing.T) {
	tests := []struct {
		name                    string
		claimed, text, fallback string
		want                    string
	}{
		{"a dollar sign is not US dollars", "USD", "Total: $42.00", "", ""},
		{"a dollar sign and the person's own currency", "$", "Total: $42.00", "USD", "USD"},
		{"a dollar sign and a Canadian", "USD", "Total: $42.00", "CAD", "CAD"},
		{"a dollar sign and a currency that has another symbol", "$", "Total: $42.00", "EUR", ""},
		{"the mail says USD", "USD", "Total: $42.00 USD", "", "USD"},
		{"the mail says US$", "", "Total: US$42.00", "", "USD"},
		{"the mail says CA$", "USD", "Total: CA$42.00", "USD", "CAD"},
		{"euro sign", "", "Summe 40,00 €", "USD", "EUR"},
		{"the model claims what the mail does not show", "USD", "Summe 40,00 €", "", "EUR"},
		{"pound sign", "GBP", "Total £12.00", "", "GBP"},
		{"yen sign alone", "JPY", "合計 ¥12,800", "", ""},
		{"yen sign and the person's own currency", "¥", "Total ¥12,800", "JPY", "JPY"},
		{"JPY named", "JPY", "Total JPY 12,800", "", "JPY"},
		{"krona", "SEK", "Summa 129 kr", "SEK", "SEK"},
		{"krona, unknown which", "kr", "Summa 129 kr", "", ""},
		{"two currencies named, the model picks one", "EUR", "Charged EUR 40.00 (about USD 43.10)", "", "EUR"},
		{"two currencies named, the model picks neither", "", "Charged EUR 40.00 (about USD 43.10)", "", ""},
		{"nothing shown", "USD", "Total 42.00", "USD", ""},
		{"a code sully does not know", "XYZ", "Total XYZ 42.00", "", ""},
		{"three decimals", "KWD", "Total KWD 1.250", "", "KWD"},
	}
	for _, tc := range tests {
		if got := resolveCurrency(tc.claimed, tc.text, tc.fallback); got != tc.want {
			t.Errorf("%s: resolveCurrency(%q, %q, %q) = %q, want %q", tc.name, tc.claimed, tc.text, tc.fallback, got, tc.want)
		}
	}
}

func TestAbsurd(t *testing.T) {
	if absurd(99_999_999, "USD") || !absurd(100_000_100, "USD") {
		t.Error("a million dollars is the limit for an ordinary currency")
	}
	if absurd(5_000_000, "JPY") || !absurd(2_000_000_000, "JPY") {
		t.Error("yen prices run large; the limit is a billion")
	}
}
