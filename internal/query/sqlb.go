package query

import (
	"context"
	"database/sql"
	"strings"

	"github.com/agentic-incubator/sully/internal/store/schema"
)

// Queries here are put together from fixed pieces of SQL and "?" marks. Everything a person or a model
// supplies is bound as a value; none of it is ever pasted into the SQL text.

// messageFrom is the FROM clause every message query shares. Aliases: m message, ac account, f folder,
// fa the sender's address (missing for mail without a From).
const messageFrom = `FROM message m
JOIN account ac ON ac.id = m.account_id
JOIN folder f ON f.id = m.folder_id
LEFT JOIN address fa ON fa.id = m.from_address_id`

// bulkExpr is true for list mail and automated mail, going by the mail's headers. It is the same test
// the store uses to fill sender_stats.bulk (schema.HeaderBulk). MessageSummary.Bulk and the list_only
// and not_list filters use it as it is. Senders, Subscriptions, the open loops and Window also count
// mail from an address nobody writes from by hand (see IsBulk), which no header reveals.
var bulkExpr = schema.HeaderBulk("m")

// visible is where every search, list and count of mail starts (aliases m and ac of messageFrom): the
// account is turned on, and the mail sits in a folder of the mail client. Mail that left its folder and
// was put aside under "(elsewhere)" is not shown (schema.Present, the rule the embedding queue and
// sender_stats follow too) until a sync finds it in a real folder again. Message and Ref, which answer
// for one id the caller already holds, are the only readers that do not use it.
var visible = schema.Lines(`ac.enabled = 1`, `AND`, schema.Present("m"))

// realAttachment is true for a message with at least one attachment that is not an inline image.
const realAttachment = `EXISTS (SELECT 1 FROM attachment at WHERE at.message_id = m.id AND at.is_inline = 0)`

// where collects conditions and the values bound to their "?" marks.
type where struct {
	parts []string
	args  []any
}

func (w *where) add(cond string, args ...any) {
	w.parts = append(w.parts, cond)
	w.args = append(w.args, args...)
}

// sql returns the conditions joined with AND ("1" when there are none).
func (w *where) sql() string {
	if len(w.parts) == 0 {
		return "1"
	}
	return strings.Join(w.parts, "\n  AND ")
}

// bind returns the bound values followed by extra ones, in a slice of its own.
func (w *where) bind(extra ...any) []any {
	out := make([]any, 0, len(w.args)+len(extra))
	out = append(out, w.args...)
	return append(out, extra...)
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// likeContains returns a LIKE pattern (for use with ESCAPE '\') matching text that contains s.
func likeContains(s string) string { return "%" + likeEscaper.Replace(s) + "%" }

// likeGlob returns a LIKE pattern for a glob where "*" stands for anything.
func likeGlob(s string) string {
	return strings.ReplaceAll(likeEscaper.Replace(s), "*", "%")
}

// addressMatch returns a condition on an address row (alias a) for what a person typed:
// "sam@acme.example" is that address, "*@acme.example" is a pattern, and "sam" or "acme" matches part
// of the name or the address.
func addressMatch(alias, v string) (string, []any) {
	v = strings.TrimSpace(v)
	switch {
	case strings.Contains(v, "*"):
		return alias + `.email LIKE ? ESCAPE '\'`, []any{likeGlob(v)}
	case strings.Contains(v, "@"):
		return alias + `.email = ?`, []any{strings.ToLower(v)}
	default:
		p := likeContains(v)
		return `(` + alias + `.email LIKE ? ESCAPE '\' OR ` + alias + `.display_name LIKE ? ESCAPE '\')`, []any{p, p}
	}
}

// Each runs a query on a read-only handle of the index and calls row once per result row; row reads the
// columns with scan. It is the one row loop of sully's readers: the Engine's own queries and the annual
// review's go through it. It only ever reads.
func Each(ctx context.Context, ro *sql.DB, query string, args []any, row func(scan func(dest ...any) error) error) error {
	rows, err := ro.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		if err := row(rows.Scan); err != nil {
			return err
		}
	}
	return rows.Err()
}

// each is Each on the Engine's own handle.
func (e *Engine) each(ctx context.Context, query string, args []any, row func(scan func(dest ...any) error) error) error {
	return Each(ctx, e.ro, query, args, row)
}

// ids runs a query that returns one integer column.
func (e *Engine) ids(ctx context.Context, query string, args ...any) ([]int64, error) {
	var out []int64
	err := e.each(ctx, query, args, func(scan func(...any) error) error {
		var id int64
		if err := scan(&id); err != nil {
			return err
		}
		out = append(out, id)
		return nil
	})
	return out, err
}

func anyIDs(ids []int64) []any {
	out := make([]any, len(ids))
	for i, id := range ids {
		out[i] = id
	}
	return out
}
