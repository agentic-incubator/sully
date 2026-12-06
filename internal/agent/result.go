package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/agentic-incubator/sully/internal/textcut"
)

// EncodeJSON writes a value as one line of JSON for a model to read: compact, and with "&", "<" and
// ">" left as they are, so a link in a result is the same text as the link in the mail and the link
// rule can match the two. `sully ask` and the MCP server both hand out tool results this way.
func EncodeJSON(v any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimRight(buf.String(), "\n"), nil
}

// shaped is one tool result made ready for the model.
type shaped struct {
	text  string   // JSON, cut to the limits
	ids   []int64  // message ids found in it
	links []string // links found in it
}

// shape turns a tool's result into the text the model reads: JSON, with long lists cut to maxItems
// and the whole cut to maxBytes, each cut marked so the model knows there was more. It also notes the
// message ids and links in the result, for the citations and the link rule.
func shape(result any, maxItems, maxBytes int) (shaped, error) {
	raw, err := EncodeJSON(result)
	if err != nil {
		return shaped{}, fmt.Errorf("the tool's result could not be written as JSON: %w", err)
	}
	var v any
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return shaped{}, fmt.Errorf("the tool's result could not be read back: %w", err)
	}
	v, dropped := trimLists(v, maxItems)
	var out shaped
	collect(v, "", &out)
	if dropped > 0 {
		if raw, err = EncodeJSON(v); err != nil {
			return shaped{}, err
		}
	}
	text, cut := textcut.Bytes(raw, maxBytes)
	if dropped > 0 {
		text += fmt.Sprintf("\n[cut: %d more results are not shown; narrow the search to see them]", dropped)
	}
	if cut {
		text += fmt.Sprintf("\n[cut: the result was longer than %d bytes; ask for less at a time]", maxBytes)
	}
	out.text = text
	return out, nil
}

// trimLists cuts a list result, or the lists directly inside an object result, to max entries. It
// returns how many entries were dropped.
func trimLists(v any, limit int) (any, int) {
	if limit <= 0 {
		return v, 0
	}
	switch t := v.(type) {
	case []any:
		if len(t) > limit {
			return t[:limit], len(t) - limit
		}
	case map[string]any:
		dropped := 0
		for k, val := range t {
			if list, ok := val.([]any); ok && len(list) > limit {
				t[k] = list[:limit]
				dropped += len(list) - limit
			}
		}
		return t, dropped
	}
	return v, 0
}

// linkRE finds links in text: anything with a scheme (https://, message://), plus mailto: and mid:.
var linkRE = regexp.MustCompile(`(?i)\b(?:[a-z][a-z0-9+.-]*://|mailto:|mid:)[^\s<>"()\[\]]+`)

// collect walks a decoded result. A whole number under the key "id" or "message_id", or in a list
// under "ids" or "message_ids", is taken as a message id; every link in any text is noted.
func collect(v any, key string, out *shaped) {
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			collect(val, k, out)
		}
	case []any:
		for _, val := range t {
			if key == "ids" || key == "message_ids" {
				collect(val, "id", out)
			} else {
				collect(val, "", out)
			}
		}
	case json.Number:
		if key == "id" || key == "message_id" {
			if n, err := t.Int64(); err == nil && n > 0 {
				out.ids = append(out.ids, n)
			}
		}
	case string:
		out.links = append(out.links, linkRE.FindAllString(t, -1)...)
	}
}
