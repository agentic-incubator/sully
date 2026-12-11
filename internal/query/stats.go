package query

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/agentic-incubator/sully/internal/period"
	"github.com/agentic-incubator/sully/internal/store/schema"
)

// Range is a span of time: at or after Since, before Until. A zero end is open.
type Range struct {
	Since time.Time `json:"since,omitzero"`
	Until time.Time `json:"until,omitzero"`
}

// StatRow is one line of Stats: how much mail there is for one sender, domain, label, folder or month.
type StatRow struct {
	Key    string `json:"key"`    // the address, domain, label, folder path, or month as "2026-12"
	Count  int    `json:"count"`  // messages
	Unread int    `json:"unread"` // of which never opened
	Size   int64  `json:"size"`   // their total size in bytes
}

// maxStatRows caps the lines Stats returns; the biggest come first, so the tail is the least interesting.
const maxStatRows = 500

// Stats counts mail in a window, grouped by "sender", "domain", "label", "folder", "year", "month" or
// "week". Sender and domain count only mail written by others; the other groupings count everything,
// sent mail too. Rows come largest first, except years, months and weeks, which come in order. They
// follow the time zone of the engine's clock, and a week starts on Options.Calendar's day and is keyed
// by its first day ("2026-12-07").
func (e *Engine) Stats(ctx context.Context, groupBy string, window Range) ([]StatRow, error) {
	w := &where{}
	w.add(visible)
	if !window.Since.IsZero() {
		w.add(`m.received_at >= ?`, window.Since.Unix())
	}
	if !window.Until.IsZero() {
		w.add(`m.received_at < ?`, window.Until.Unix())
	}
	var key, from string
	from = messageFrom
	switch strings.ToLower(strings.TrimSpace(groupBy)) {
	case "sender":
		key = `fa.email`
		w.add(`fa.is_me = 0`)
	case "domain":
		key = `fa.domain`
		w.add(`fa.is_me = 0`)
	case "folder":
		key = `f.path`
	case "label":
		key = `l.name`
		from = schema.Lines(messageFrom, `JOIN message_label ml ON ml.message_id = m.id`, `JOIN label l ON l.id = ml.label_id`)
	case period.ByYear, period.ByMonth, period.ByWeek:
		return e.statsByTime(ctx, w, strings.ToLower(strings.TrimSpace(groupBy)))
	default:
		return nil, fmt.Errorf("group_by must be sender, domain, label, folder, year, month or week, not %q", groupBy)
	}
	out := []StatRow{}
	err := e.each(ctx, schema.Lines(`SELECT`, key, `, count(*), sum(1 - m.seen), sum(m.size_bytes)`, from,
		`WHERE`, w.sql(), `GROUP BY`, key, `ORDER BY 2 DESC, 1 LIMIT ?`), w.bind(maxStatRows),
		func(scan func(...any) error) error {
			var r StatRow
			if err := scan(&r.Key, &r.Count, &r.Unread, &r.Size); err != nil {
				return err
			}
			out = append(out, r)
			return nil
		})
	return out, err
}

// statsByTime groups in Go, so that a year, month or week starts at midnight where the person is and
// not in UTC.
func (e *Engine) statsByTime(ctx context.Context, w *where, by string) ([]StatRow, error) {
	loc := e.now().Location()
	byMonth := map[string]*StatRow{}
	err := e.each(ctx, schema.Lines(`SELECT m.received_at, m.seen, m.size_bytes`, messageFrom, `WHERE`, w.sql()), w.bind(),
		func(scan func(...any) error) error {
			var received, size int64
			var seen bool
			if err := scan(&received, &seen, &size); err != nil {
				return err
			}
			month, _, err := period.Group(time.Unix(received, 0).In(loc), by, e.opts.Calendar)
			if err != nil {
				return err
			}
			r := byMonth[month]
			if r == nil {
				r = &StatRow{Key: month}
				byMonth[month] = r
			}
			r.Count++
			r.Size += size
			if !seen {
				r.Unread++
			}
			return nil
		})
	if err != nil {
		return nil, err
	}
	out := make([]StatRow, 0, len(byMonth))
	for _, r := range byMonth {
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	if len(out) > maxStatRows {
		out = out[len(out)-maxStatRows:]
	}
	return out, nil
}
