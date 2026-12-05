package review

import (
	"errors"
	"testing"
)

func TestParseAnswer(t *testing.T) {
	const one = `{"kind":"purchase","date":"2025-03-03","merchant":"Northwind Market","amount":"42.00","currency":"USD","category":"Groceries","order_number":"NW-1042","description":"Weekly groceries"}`
	want := rawRow{Kind: "purchase", Date: "2025-03-03", Merchant: "Northwind Market", Amount: "42.00", Currency: "USD", Category: "Groceries", OrderNumber: "NW-1042", Description: "Weekly groceries"}
	tests := []struct {
		name   string
		answer string
		rows   int
		bad    bool
	}{
		{"as asked", `{"purchases": [` + one + `]}`, 1, false},
		{"a bare list", `[` + one + `]`, 1, false},
		{"a single object", one, 1, false},
		{"in a code fence", "```json\n{\"purchases\": [" + one + "]}\n```", 1, false},
		{"after reasoning", "<think>The total is 42.00. {not json}</think>\n{\"purchases\": [" + one + "]}", 1, false},
		{"with a remark before and after", "Here you go [1]: {\"purchases\": [" + one + "]}\nLet me know if you need more.", 1, false},
		{"two purchases", `{"purchases": [` + one + `,` + one + `]}`, 2, false},
		{"not a receipt", `{"purchases": []}`, 0, false},
		{"not a receipt, null", `{"purchases": null}`, 0, false},
		{"an empty object", `{}`, 0, false},
		{"plain words", "This email is not a receipt.", 0, true},
		{"cut off", `{"purchases": [{"merchant": "Northwind`, 0, true},
		{"a list of words", `["Northwind Market", "42.00"]`, 0, true},
		{"purchases is not a list", `{"purchases": "none"}`, 0, true},
		{"empty", "", 0, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rows, err := parseAnswer(tc.answer)
			if tc.bad {
				if !errors.Is(err, errNotJSON) {
					t.Fatalf("parseAnswer = %v, %v; want errNotJSON", rows, err)
				}
				return
			}
			if err != nil || len(rows) != tc.rows {
				t.Fatalf("parseAnswer = %v, %v; want %d rows", rows, err, tc.rows)
			}
			if tc.rows > 0 && rows[0] != want {
				t.Errorf("first row = %+v, want %+v", rows[0], want)
			}
		})
	}
}

func TestParseAnswerReadsNumbersAsText(t *testing.T) {
	rows, err := parseAnswer(`{"purchases": [{"merchant": "Fabrikam", "amount": 1899.99, "order_number": 88213, "total": "ignored"}]}`)
	if err != nil || len(rows) != 1 {
		t.Fatalf("parseAnswer = %v, %v", rows, err)
	}
	// 1899.99 must not pass through floating point on its way to cents.
	if rows[0].Amount != "1899.99" || rows[0].OrderNumber != "88213" {
		t.Errorf("row = %+v", rows[0])
	}
}

func TestParseAnswerCapsRows(t *testing.T) {
	answer := `[`
	for i := range maxRowsPerMail + 8 {
		if i > 0 {
			answer += ","
		}
		answer += `{"merchant": "Northwind", "amount": "1.00"}`
	}
	rows, err := parseAnswer(answer + `]`)
	if err != nil || len(rows) != maxRowsPerMail {
		t.Fatalf("parseAnswer kept %d rows (%v), want %d", len(rows), err, maxRowsPerMail)
	}
}
