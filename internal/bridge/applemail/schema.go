package applemail

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"

	"github.com/agentic-incubator/sully/internal/bridge"
)

// The index layouts sully knows. Apple does not document the Envelope Index and PRAGMA user_version
// is always 0, so the layout is recognised by which columns exist.
const (
	// VariantMacOS15 has no message_global_data.message_id_header column: the Message-ID is read
	// from each message's .emlx file instead (device-checked on macOS 15.6.1 and 15.7.9 by
	// elfensky/macos-apps-mcp).
	VariantMacOS15 = "macos15"
	// VariantMacOS26 has message_global_data.message_id_header (macOS 26 and 27).
	VariantMacOS26 = "macos26"
)

// requiredColumns are the tables and columns the reader cannot work without.
var requiredColumns = map[string][]string{
	"messages":  {"sender", "subject", "date_received", "mailbox", "read", "flagged", "deleted"},
	"mailboxes": {"url"},
	"subjects":  {"subject"},
	"addresses": {"address", "comment"},
}

// column is one column of a table: its name and the type it was declared with.
type column struct {
	Name string
	Type string
}

// schemaInfo is what the index looks like: names and types only, never row data.
type schemaInfo struct {
	tables      []string            // sorted
	columns     map[string][]column // by table name
	userVersion int
}

// readSchema lists every table with its columns. It reads structure only.
func readSchema(ctx context.Context, db *sql.DB) (schemaInfo, error) {
	s := schemaInfo{columns: map[string][]column{}}
	rows, err := db.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		return s, err
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			_ = rows.Close()
			return s, err
		}
		s.tables = append(s.tables, name)
	}
	if err := rows.Close(); err != nil {
		return s, err
	}
	if err := rows.Err(); err != nil {
		return s, err
	}
	for _, t := range s.tables {
		cols, err := tableColumns(ctx, db, t)
		if err != nil {
			return s, err
		}
		s.columns[t] = cols
	}
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&s.userVersion); err != nil {
		return s, err
	}
	return s, nil
}

func tableColumns(ctx context.Context, db *sql.DB, table string) ([]column, error) {
	// A PRAGMA takes no bound parameters; the name comes from sqlite_master and is quoted.
	rows, err := db.QueryContext(ctx, "PRAGMA table_info('"+strings.ReplaceAll(table, "'", "''")+"')")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []column
	for rows.Next() {
		var (
			cid, notNull, pk int
			name, typ        string
			dflt             sql.NullString
		)
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			return nil, err
		}
		out = append(out, column{Name: name, Type: typ})
	}
	return out, rows.Err()
}

// has reports whether the table has every one of the columns (names compared without case).
func (s schemaInfo) has(table string, columns ...string) bool {
	cols, ok := s.columns[table]
	if !ok {
		return false
	}
	for _, want := range columns {
		found := false
		for _, c := range cols {
			if strings.EqualFold(c.Name, want) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// missing lists the required tables and columns that are not there, as "table" or "table.column".
func (s schemaInfo) missing() []string {
	var out []string
	for table, cols := range requiredColumns {
		if _, ok := s.columns[table]; !ok {
			out = append(out, table)
			continue
		}
		for _, c := range cols {
			if !s.has(table, c) {
				out = append(out, table+"."+c)
			}
		}
	}
	sort.Strings(out)
	return out
}

func (s schemaInfo) hasMessageIDHeader() bool {
	return s.has("messages", "global_message_id") && s.has("message_global_data", "message_id_header")
}

func (s schemaInfo) hasLabels() bool { return s.has("labels", "message_id", "mailbox_id") }

func (s schemaInfo) hasRecipients() bool { return s.has("recipients", "message", "address", "type") }

func (s schemaInfo) hasAttachments() bool { return s.has("attachments", "message", "name") }

// variant names the layout, or "" when a required table or column is missing.
func (s schemaInfo) variant() string {
	if len(s.missing()) > 0 {
		return ""
	}
	if s.hasMessageIDHeader() {
		return VariantMacOS26
	}
	return VariantMacOS15
}

// SchemaError says Mail's index is laid out in a way sully does not know. It wraps
// bridge.ErrUnsupported, and Missing names what was expected.
type SchemaError struct {
	Missing []string
}

func (e *SchemaError) Error() string {
	return fmt.Sprintf("this version of Apple Mail keeps its index in a layout sully does not know yet "+
		"(expected but not found: %s). Run `sully doctor` and report what it shows; no mail content is included",
		strings.Join(e.Missing, ", "))
}

func (e *SchemaError) Unwrap() error { return bridge.ErrUnsupported }
