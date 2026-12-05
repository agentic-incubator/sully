package review

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/agentic-incubator/sully/internal/engine"
)

// The model is asked for JSON in plain words: it gets no tools and no response format, so its answer
// is text that may carry reasoning, a code fence or a closing remark. This file finds the JSON in it
// and reads it loosely. What the JSON says is then checked hard, in validate.go.

// rawRow is one purchase as the model wrote it. Every field is still text and nothing is trusted yet.
type rawRow struct {
	Kind, Date, Merchant, Amount, Currency, Category, OrderNumber, Description string
}

// maxRowsPerMail is the most purchases taken from one mail. A mail with more is a statement, not a receipt.
const maxRowsPerMail = 12

var errNotJSON = errors.New("the model's answer was not the JSON it was asked for")

// parseAnswer finds the purchases in a model's answer: {"purchases": [...]}, a bare list, or a single
// object. It returns errNotJSON when no such thing is in the answer.
func parseAnswer(answer string) ([]rawRow, error) {
	s := engine.StripThinking(answer)
	// Try each place a JSON value could start, so a remark before it ("Here you go [1]:") is skipped.
	for tries, from := 0, 0; tries < 20; tries++ {
		i := strings.IndexAny(s[from:], "{[")
		if i < 0 {
			break
		}
		from += i
		dec := json.NewDecoder(strings.NewReader(s[from:]))
		dec.UseNumber() // amounts stay text: money never passes through floating point
		var v any
		if err := dec.Decode(&v); err == nil {
			if items, ok := purchaseList(v); ok {
				return readRows(items), nil
			}
		}
		from++
	}
	return nil, errNotJSON
}

// purchaseList returns the list of purchase objects inside a decoded answer.
func purchaseList(v any) ([]any, bool) {
	switch v := v.(type) {
	case []any:
		for _, item := range v {
			if _, ok := item.(map[string]any); !ok {
				return nil, false
			}
		}
		return v, true
	case map[string]any:
		for _, key := range []string{"purchases", "Purchases", "items", "rows", "results"} {
			inner, has := v[key]
			if !has {
				continue
			}
			if inner == nil {
				return nil, true
			}
			list, ok := inner.([]any)
			if !ok {
				return nil, false
			}
			return purchaseList(list)
		}
		if len(v) == 0 {
			return nil, true
		}
		if _, ok := v["amount"]; ok {
			return []any{v}, true
		}
		if _, ok := v["merchant"]; ok {
			return []any{v}, true
		}
	}
	return nil, false
}

func readRows(items []any) []rawRow {
	if len(items) > maxRowsPerMail {
		items = items[:maxRowsPerMail]
	}
	rows := make([]rawRow, 0, len(items))
	for _, item := range items {
		m, _ := item.(map[string]any)
		rows = append(rows, rawRow{
			Kind:        field(m, "kind", "type"),
			Date:        field(m, "date"),
			Merchant:    field(m, "merchant", "vendor", "seller"),
			Amount:      field(m, "amount", "total"),
			Currency:    field(m, "currency"),
			Category:    field(m, "category"),
			OrderNumber: field(m, "order_number", "orderNumber", "order", "invoice_number", "booking_number"),
			Description: field(m, "description", "items"),
		})
	}
	return rows
}

// field returns the first of the named values that is text or a number, as text.
func field(m map[string]any, names ...string) string {
	for _, name := range names {
		switch v := m[name].(type) {
		case string:
			if strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v)
			}
		case json.Number:
			return v.String()
		}
	}
	return ""
}
