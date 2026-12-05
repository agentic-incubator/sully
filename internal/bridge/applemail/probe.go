package applemail

import (
	"context"
	"sort"
	"strings"
)

// ProbeReport describes the LAYOUT of Mail's index on this Mac, so that a new macOS version can be
// supported without anyone sharing their mail.
//
// It holds structure only: the macOS version, the name of Mail's data version folder, table names,
// column names and declared types, and how that compares with the layouts sully knows. It holds no
// row values, no addresses, no subjects, no account ids, no counts and no file paths.
type ProbeReport struct {
	MacOS          string       `json:"macos"`            // "27.2", or "" when it could not be read
	MailVersionDir string       `json:"mail_version_dir"` // "V10"
	UserVersion    int          `json:"user_version"`     // PRAGMA user_version (0 on every version seen so far)
	Variant        string       `json:"variant"`          // VariantMacOS15, VariantMacOS26, or "" when not recognised
	Supported      bool         `json:"supported"`
	Missing        []string     `json:"missing"`     // required tables and columns that are absent
	Differences    []string     `json:"differences"` // how the tables sully reads differ from the pinned macOS 26 layout
	HasMessageID   bool         `json:"has_message_id_header"`
	HasLabels      bool         `json:"has_labels"`
	HasRecipients  bool         `json:"has_recipients"`
	HasAttachments bool         `json:"has_attachments"`
	Tables         []ProbeTable `json:"tables"`
}

// ProbeTable is one table of the index: its name and its columns.
type ProbeTable struct {
	Name    string        `json:"name"`
	Columns []ProbeColumn `json:"columns"`
}

// ProbeColumn is one column: its name and the type it was declared with.
type ProbeColumn struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// Probe reads the layout of Mail's index and nothing else. It changes nothing and reads no rows of
// mail. It works on layouts sully does not support, which is the point: the report says what differs.
func (b *Bridge) Probe(ctx context.Context) (ProbeReport, error) {
	var r ProbeReport
	if v, err := b.osVersion(ctx); err == nil {
		r.MacOS = v
	}
	ix, err := b.inspectIndex(ctx)
	if err != nil {
		return r, err
	}
	defer func() { _ = ix.db.Close() }()

	s := ix.schema
	r.MailVersionDir = ix.vname
	r.UserVersion = s.userVersion
	r.Variant = s.variant()
	r.Missing = s.missing()
	r.Supported = len(r.Missing) == 0
	r.Differences = s.differences()
	r.HasMessageID = s.hasMessageIDHeader()
	r.HasLabels = s.hasLabels()
	r.HasRecipients = s.hasRecipients()
	r.HasAttachments = s.hasAttachments()
	for _, name := range s.tables {
		t := ProbeTable{Name: name}
		for _, c := range s.columns[name] {
			t.Columns = append(t.Columns, ProbeColumn(c))
		}
		r.Tables = append(r.Tables, t)
	}
	return r, nil
}

// pinnedColumns is the column list of each table sully reads, as published in the redacted probe of
// mgcrea/cupertino (docs/envelope-index.md, MIT) for macOS 26.6. Probe reports what differs from it.
//
// UNVERIFIED: the full column list on macOS 27 and on macOS 15. macOS 15 is known to differ only by
// the missing message_id_header column.
var pinnedColumns = map[string][]string{
	"messages": {
		"ROWID", "message_id", "global_message_id", "remote_id", "document_id", "sender", "subject_prefix",
		"subject", "summary", "date_sent", "date_received", "mailbox", "remote_mailbox", "flags", "read",
		"flagged", "deleted", "size", "conversation_id", "date_last_viewed", "list_id_hash",
		"unsubscribe_type", "searchable_message", "brand_indicator", "display_date", "flag_color",
		"is_urgent", "color", "type", "fuzzy_ancestor", "automated_conversation", "root_status",
	},
	"message_global_data": {
		"ROWID", "message_id", "follow_up_start_date", "follow_up_end_date",
		"follow_up_jsonstringformodelevaluationforsuggestions", "download_state", "read_later_date",
		"send_later_date", "validation_state", "model_category", "model_subcategory",
		"category_model_version", "category_is_temporary", "model_analytics", "model_high_impact",
		"generated_summary", "urgent", "message_id_header",
	},
	"mailboxes": {
		"ROWID", "url", "total_count", "unread_count", "deleted_count", "unseen_count",
		"unread_count_adjusted_for_duplicates", "change_identifier", "source", "alleged_change_identifier",
	},
	"subjects":    {"ROWID", "subject"},
	"addresses":   {"ROWID", "address", "comment"},
	"recipients":  {"ROWID", "message", "address", "type", "position"},
	"attachments": {"ROWID", "message", "attachment_id", "name"},
	"labels":      {"message_id", "mailbox_id"},
}

// differences compares the tables sully reads with the pinned column lists.
func (s schemaInfo) differences() []string {
	var out []string
	names := make([]string, 0, len(pinnedColumns))
	for t := range pinnedColumns {
		names = append(names, t)
	}
	sort.Strings(names)
	for _, t := range names {
		cols, ok := s.columns[t]
		if !ok {
			out = append(out, t+": table not present")
			continue
		}
		for _, want := range pinnedColumns[t] {
			// ROWID is implicit in SQLite and may not be listed as a column.
			if !strings.EqualFold(want, "ROWID") && !s.has(t, want) {
				out = append(out, t+": no column "+want)
			}
		}
		for _, c := range cols {
			known := false
			for _, want := range pinnedColumns[t] {
				if strings.EqualFold(c.Name, want) {
					known = true
					break
				}
			}
			if !known {
				out = append(out, t+": new column "+c.Name)
			}
		}
	}
	return out
}
