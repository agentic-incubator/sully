package view

import (
	"bytes"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"
)

// FormatRaw writes one [[view]] block as TOML, its keys in the order the settings reference lists
// them (name first) and any key sully does not know after them, so that a block with a typing mistake
// is kept as the person wrote it until they fix it.
func FormatRaw(raw map[string]any) (string, error) {
	var b strings.Builder
	b.WriteString("[[view]]\n")
	if err := writeKeys(&b, raw, Keys()); err != nil {
		return "", err
	}
	if except, ok := raw["except"].(map[string]any); ok {
		b.WriteString("\n[view.except]\n")
		if err := writeKeys(&b, except, whichKeys); err != nil {
			return "", err
		}
	}
	if anys, ok := raw["any"].([]map[string]any); ok {
		for _, a := range anys {
			b.WriteString("\n[[view.any]]\n")
			if err := writeKeys(&b, a, whichKeys); err != nil {
				return "", err
			}
		}
	}
	return b.String(), nil
}

// writeKeys writes the plain keys of a table, known ones first in their order, then the rest sorted.
// Tables under it (except, any) are written by the caller.
func writeKeys(b *strings.Builder, table map[string]any, order []string) error {
	var keys []string
	for _, k := range order {
		if _, ok := table[k]; ok && k != "except" && k != "any" {
			keys = append(keys, k)
		}
	}
	var rest []string
	for k := range table {
		if !slices.Contains(order, k) {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	keys = append(keys, rest...)
	width := 0
	for _, k := range keys {
		width = max(width, len(k))
	}
	for _, k := range keys {
		value, err := tomlValue(table[k])
		if err != nil {
			return fmt.Errorf("%s: %w", k, err)
		}
		fmt.Fprintf(b, "%-*s = %s\n", width, tomlKey(k), value)
	}
	return nil
}

// tomlValue writes one value as TOML does.
func tomlValue(v any) (string, error) {
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(map[string]any{"v": v}); err != nil {
		return "", err
	}
	_, value, _ := strings.Cut(strings.TrimSpace(buf.String()), " = ")
	return value, nil
}

// tomlKey quotes a key that is not a plain word.
func tomlKey(k string) string {
	for _, r := range k {
		if r != '_' && r != '-' && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') {
			return fmt.Sprintf("%q", k)
		}
	}
	return k
}

// Raw turns a View back into the block a person would write: only the keys it sets.
func (v View) Raw() map[string]any {
	out := map[string]any{"name": v.Name}
	if v.About != "" {
		out["about"] = v.About
	}
	switch len(v.Use) {
	case 0:
	case 1:
		out["use"] = v.Use[0]
	default:
		out["use"] = v.Use
	}
	v.raw(out)
	if v.Except != nil {
		except := map[string]any{}
		v.Except.raw(except)
		out["except"] = except
	}
	for _, a := range v.Any {
		table := map[string]any{}
		a.raw(table)
		anys, _ := out["any"].([]map[string]any)
		out["any"] = append(anys, table)
	}
	if v.When != "" {
		out["when"] = v.When
	}
	if v.GroupBy != "" {
		out["group_by"] = v.GroupBy
	}
	if v.Sort != "" {
		out["sort"] = v.Sort
	}
	if v.Limit > 0 {
		out["limit"] = int64(v.Limit)
	}
	if v.Brief {
		out["brief"] = true
	}
	return out
}

func (c Conditions) raw(out map[string]any) {
	lists := map[string][]string{
		"from": c.From, "to": c.To, "company": c.Company, "subject": c.Subject, "list_id": c.ListID,
		"label": c.Label, "account": c.Account, "folder": c.Folder, "kind": c.Kind,
		"attachment_kind": c.AttachmentKind, "attachment_name": c.AttachmentName,
	}
	for k, l := range lists {
		if len(l) > 0 {
			out[k] = l
		}
	}
	texts := map[string]string{"direction": c.Direction, "open": c.Open, "sender": c.Sender}
	for k, s := range texts {
		if s != "" {
			out[k] = s
		}
	}
	bools := map[string]*bool{"unread": c.Unread, "flagged": c.Flagged, "answered": c.Answered, "has_attachment": c.HasAttachment}
	for k, b := range bools {
		if b != nil {
			out[k] = *b
		}
	}
}

// Format writes a view as a [[view]] block, ready to paste into the settings file.
func Format(v View) string {
	text, err := FormatRaw(v.Raw())
	if err != nil {
		// Raw holds only strings, lists of strings, booleans and whole numbers, which always encode.
		panic(err)
	}
	return text
}
