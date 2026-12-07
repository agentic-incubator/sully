package config

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Patterns is a list of patterns in a filing rule. In the settings file it may be written as one string
// (from = "boss@example.com") or as a list (from = ["boss@example.com", "*@school.example.org"]).
type Patterns []string

// UnmarshalTOML reads one string or a list of strings.
func (p *Patterns) UnmarshalTOML(v any) error {
	list, err := stringList(v)
	if err != nil {
		return err
	}
	*p = list
	return nil
}

// Order is the order of the brief's sections. Empty means the built-in order, written "default".
type Order []string

// OrderDefault is how the built-in order is written in the settings file.
const OrderDefault = "default"

// IsDefault reports whether the built-in order is used.
func (o Order) IsDefault() bool { return len(o) == 0 }

// UnmarshalTOML reads "default" or a list of section names.
func (o *Order) UnmarshalTOML(v any) error {
	if s, ok := v.(string); ok {
		if s = strings.TrimSpace(s); s != "" && s != OrderDefault {
			return fmt.Errorf("brief.order must be %q or a list of sections, like [\"needs-you\", \"money\"], got %q", OrderDefault, s)
		}
		*o = Order{}
		return nil
	}
	list, err := stringList(v)
	if err != nil {
		return err
	}
	*o = Order(list)
	return nil
}

// MarshalTOML writes "default" or the list.
func (o Order) MarshalTOML() ([]byte, error) {
	if o.IsDefault() {
		return []byte(strconv.Quote(OrderDefault)), nil
	}
	quoted := make([]string, len(o))
	for i, s := range o {
		quoted[i] = strconv.Quote(s)
	}
	return []byte("[" + strings.Join(quoted, ", ") + "]"), nil
}

// String writes the order the way `sully config get` shows it.
func (o Order) String() string {
	if o.IsDefault() {
		return OrderDefault
	}
	return strings.Join(o, ",")
}

func stringList(v any) ([]string, error) {
	switch x := v.(type) {
	case string:
		return []string{x}, nil
	case []string:
		return append([]string{}, x...), nil
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			s, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("expected text in quotes, got %v", item)
			}
			out = append(out, s)
		}
		return out, nil
	}
	return nil, fmt.Errorf("expected text in quotes or a list of them, got %v", v)
}

// Section holds the options the person set for one brief section, as read from its table in the
// settings file ([brief.needs-you], [brief.money] ...). Which options a section understands is the
// recipe's business; the settings file only carries them. The getters never fail: a missing or
// mistyped option gives the fallback.
type Section map[string]any

// Sections holds the options of every brief section that has any, by section name.
type Sections map[string]Section

// Has reports whether the option is set.
func (s Section) Has(key string) bool {
	_, ok := s[key]
	return ok
}

// String returns a text option.
func (s Section) String(key, fallback string) string {
	if v, ok := s[key].(string); ok {
		return v
	}
	return fallback
}

// Strings returns a list option. One bare string counts as a list of one.
func (s Section) Strings(key string) []string {
	v, ok := s[key]
	if !ok {
		return nil
	}
	list, err := stringList(v)
	if err != nil {
		return nil
	}
	return list
}

// Bool returns a yes/no option.
func (s Section) Bool(key string, fallback bool) bool {
	if v, ok := s[key].(bool); ok {
		return v
	}
	return fallback
}

// Int returns a whole-number option.
func (s Section) Int(key string, fallback int) int {
	switch v := s[key].(type) {
	case int64:
		return int(v)
	case int:
		return v
	case float64:
		if v == float64(int(v)) {
			return int(v)
		}
	}
	return fallback
}

// Float returns a number option, such as an amount.
func (s Section) Float(key string, fallback float64) float64 {
	switch v := s[key].(type) {
	case float64:
		return v
	case int64:
		return float64(v)
	case int:
		return float64(v)
	}
	return fallback
}

// Duration returns a length-of-time option such as "14d".
func (s Section) Duration(key string, fallback Duration) Duration {
	switch v := s[key].(type) {
	case string:
		if d, err := ParseDuration(v); err == nil {
			return d
		}
	case int64:
		if v == 0 {
			return 0
		}
	}
	return fallback
}

// Names of brief sections, review sections and section options: lowercase words joined by dashes or
// underscores. This keeps them safe to write as TOML table names.
var plainName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// optionKind is how the value of a known section option is read by `sully config set`.
type optionKind int

const (
	kindText optionKind = iota
	kindList
	kindBool
	kindInt
	kindNumber
	kindDuration
	kindDurationOrUntilAnswered // a length of time, or UntilAnswered (brief.waiting-on.after only)
)

// UntilAnswered is the one value besides a length of time that brief.waiting-on.after takes: keep
// listing a message that waits for an answer until it gets one. Case and extra spaces are ignored when
// it is read; it is kept in this form.
const UntilAnswered = "until answered"

// untilAnswered reports whether s says UntilAnswered, ignoring case and extra spaces.
func untilAnswered(s string) bool {
	return strings.Join(strings.Fields(strings.ToLower(s)), " ") == UntilAnswered
}

// knownOptions are the section options the design names. They are listed by Keys and type-checked.
// Options outside this table still load and save: the catalog can grow without touching this package.
var knownOptions = map[string]map[string]optionKind{
	"needs-you":         {"vip": kindList, "include_cc": kindBool},
	"deadlines":         {"horizon": kindDuration},
	"waiting-on":        {"after": kindDurationOrUntilAnswered},
	"money":             {"min_amount": kindNumber, "totals": kindBool},
	"subscriptions":     {"renewals_within": kindDuration},
	"threads":           {"max": kindInt},
	"people":            {"domains": kindList},
	"attachments":       {"types": kindList},
	"newsletters":       {"mode": kindText},
	"suggested-replies": {"tone": kindText},
}

// normalizeOption turns a decoded TOML value into the plain Go value sully keeps for a section option:
// string, bool, int64, float64 or []string. Tables and mixed lists are refused.
func normalizeOption(v any) (any, error) {
	switch x := v.(type) {
	case string, bool, int64, float64, []string:
		return x, nil
	case int:
		return int64(x), nil
	case []any:
		return stringList(x)
	}
	return nil, fmt.Errorf("must be text, a number, true or false, or a list of text")
}

// checkOption checks a known option's value against its kind.
func checkOption(kind optionKind, v any) error {
	switch kind {
	case kindText:
		if _, ok := v.(string); !ok {
			return fmt.Errorf("must be text in quotes")
		}
	case kindList:
		if _, err := stringList(v); err != nil {
			return fmt.Errorf("must be a list of text, like [\"a\", \"b\"]")
		}
	case kindBool:
		if _, ok := v.(bool); !ok {
			return fmt.Errorf("must be true or false")
		}
	case kindInt:
		if n, ok := v.(int64); !ok || n < 0 {
			return fmt.Errorf("must be a whole number, 0 or more")
		}
	case kindNumber:
		switch n := v.(type) {
		case int64:
			if n < 0 {
				return fmt.Errorf("must be a number, 0 or more")
			}
		case float64:
			if n < 0 {
				return fmt.Errorf("must be a number, 0 or more")
			}
		default:
			return fmt.Errorf("must be a number")
		}
	case kindDuration, kindDurationOrUntilAnswered:
		s, ok := v.(string)
		if ok && kind == kindDurationOrUntilAnswered && untilAnswered(s) {
			return nil
		}
		if !ok {
			if n, isInt := v.(int64); isInt && n == 0 {
				return nil
			}
			return fmt.Errorf("must be a length of time in quotes, like \"14d\"")
		}
		if _, err := ParseDuration(s); err != nil {
			return err
		}
	}
	return nil
}

// parseOption reads a value typed on the command line for a section option.
func parseOption(kind optionKind, known bool, value string) (any, error) {
	value = strings.TrimSpace(value)
	if !known {
		// Guess: true/false, a whole number, a number, a comma list, else text.
		if b, err := strconv.ParseBool(value); err == nil && (value == "true" || value == "false") {
			return b, nil
		}
		if n, err := strconv.ParseInt(value, 10, 64); err == nil {
			return n, nil
		}
		if f, err := strconv.ParseFloat(value, 64); err == nil {
			return f, nil
		}
		if strings.Contains(value, ",") {
			return splitList(value), nil
		}
		return value, nil
	}
	switch kind {
	case kindList:
		return splitList(value), nil
	case kindBool:
		b, err := strconv.ParseBool(value)
		if err != nil {
			return nil, fmt.Errorf("must be true or false, got %q", value)
		}
		return b, nil
	case kindInt:
		n, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("must be a whole number, got %q", value)
		}
		return n, nil
	case kindNumber:
		if n, err := strconv.ParseInt(value, 10, 64); err == nil {
			return n, nil
		}
		f, err := strconv.ParseFloat(value, 64)
		if err != nil {
			return nil, fmt.Errorf("must be a number, got %q", value)
		}
		return f, nil
	case kindDuration, kindDurationOrUntilAnswered:
		if kind == kindDurationOrUntilAnswered && untilAnswered(value) {
			return UntilAnswered, nil
		}
		d, err := ParseDuration(value)
		if err != nil {
			return nil, err
		}
		return d.String(), nil
	}
	return value, nil
}

// formatOption writes a section option the way `sully config get` shows it.
func formatOption(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []string:
		return strings.Join(x, ",")
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return fmt.Sprint(v)
}

func splitList(value string) []string {
	out := []string{}
	for _, v := range strings.Split(value, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}
