package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/agentic-incubator/sully/internal/store/schema"
)

// What the brief pipeline reads back from the index: the briefs already written (where the next one's
// window starts, and when the last scheduled one ran) and the purchases of a span of time. All of it is
// read on the read-only handle.

const briefColumns = `id, recipe, window_start, window_end, engine, model, path, created_at, scheduled, rhythm`

// olderBriefColumns stand in for briefColumns on an index made before the rhythm column was added, where
// every brief is a main brief.
const olderBriefColumns = `id, recipe, window_start, window_end, engine, model, path, created_at, scheduled, '' AS rhythm`

// hasRhythm reports whether the brief table has its rhythm column. A command that only reads opens the
// index read-only, which adds no column (see addColumns), so an index an older sully wrote may lack it
// until something opens it for writing.
func (d *DB) hasRhythm(ctx context.Context) (bool, error) {
	var n int
	err := d.ro.QueryRowContext(ctx, `SELECT count(*) FROM pragma_table_info('brief') WHERE name = 'rhythm'`).Scan(&n)
	return n > 0, err
}

// LastBrief returns the main brief whose window ends latest (the newest row among equals): the next main
// brief's window starts where it ended. Briefs of the extra rhythms (weekly, monthly, yearly) do not
// count. ErrNotFound when no main brief was ever recorded.
func (d *DB) LastBrief(ctx context.Context) (BriefRecord, error) {
	has, err := d.hasRhythm(ctx)
	if err != nil {
		return BriefRecord{}, err
	}
	if !has {
		return scanBrief(d.ro.QueryRowContext(ctx, `SELECT `+olderBriefColumns+` FROM brief ORDER BY window_end DESC, id DESC LIMIT 1`))
	}
	return scanBrief(d.ro.QueryRowContext(ctx, `SELECT `+briefColumns+` FROM brief WHERE rhythm = '' ORDER BY window_end DESC, id DESC LIMIT 1`))
}

// LastScheduledBrief is LastBrief among the main briefs that ran on the schedule (BriefRecord.Scheduled).
// A brief written by hand in between does not count, so it cannot shift the day the next scheduled one
// is due. ErrNotFound when no scheduled brief was ever recorded.
func (d *DB) LastScheduledBrief(ctx context.Context) (BriefRecord, error) {
	return d.LastRhythmBrief(ctx, "")
}

// LastRhythmBrief returns the brief of one rhythm ("" for the main brief) that ran on the schedule and
// whose window ends latest. ErrNotFound when there is none.
func (d *DB) LastRhythmBrief(ctx context.Context, rhythm string) (BriefRecord, error) {
	has, err := d.hasRhythm(ctx)
	if err != nil {
		return BriefRecord{}, err
	}
	if !has {
		if rhythm != "" {
			return BriefRecord{}, ErrNotFound
		}
		return scanBrief(d.ro.QueryRowContext(ctx, `SELECT `+olderBriefColumns+` FROM brief WHERE scheduled = 1 ORDER BY window_end DESC, id DESC LIMIT 1`))
	}
	return scanBrief(d.ro.QueryRowContext(ctx, `SELECT `+briefColumns+` FROM brief WHERE scheduled = 1 AND rhythm = ? ORDER BY window_end DESC, id DESC LIMIT 1`, rhythm))
}

// HasRhythmBrief reports whether a brief of one rhythm that covers exactly the window starting at start
// ran on the schedule: a monthly brief of a month, or the yearly review of a year.
func (d *DB) HasRhythmBrief(ctx context.Context, rhythm string, start time.Time) (bool, error) {
	if has, err := d.hasRhythm(ctx); err != nil || !has {
		return false, err // an older index holds main briefs only
	}
	var n int
	err := d.ro.QueryRowContext(ctx, `SELECT count(*) FROM brief WHERE scheduled = 1 AND rhythm = ? AND window_start = ?`, rhythm, unix(start)).Scan(&n)
	return n > 0, err
}

func scanBrief(row *sql.Row) (BriefRecord, error) {
	var b BriefRecord
	var start, end, created int64
	err := row.Scan(&b.ID, &b.Recipe, &start, &end, &b.Engine, &b.Model, &b.Path, &created, &b.Scheduled, &b.Rhythm)
	if errors.Is(err, sql.ErrNoRows) {
		return BriefRecord{}, ErrNotFound
	}
	if err != nil {
		return BriefRecord{}, err
	}
	b.WindowStart, b.WindowEnd, b.CreatedAt = fromUnix(start), fromUnix(end), fromUnix(created)
	return b, nil
}

// purchasesBetweenSQL lists the purchases that count in a span of time. It does not ask where the
// receipt's mail is now (no schema.Present): see PurchasesBetween.
var purchasesBetweenSQL = schema.Lines(`
	SELECT p.id, p.message_id, p.kind, p.occurred_at, p.merchant, p.amount_minor, p.currency, p.category,
	       p.order_number, p.description, p.model
	FROM purchase p
	JOIN message m ON m.id = p.message_id
	JOIN account a ON a.id = m.account_id
	WHERE p.occurred_at >= ? AND p.occurred_at < ? AND p.dup_of IS NULL AND a.enabled = 1
	ORDER BY p.occurred_at, p.id`)

// PurchasesBetween lists the purchase rows dated from start up to (not including) end, oldest first:
// purchases, refunds, subscription charges and bookings read from receipt-like mail. Rows marked as a
// repeat of another row (the same order seen in a second mail) are left out, so every order counts
// once. Only mail of accounts that are turned on counts.
//
// A purchase stays listed when its mail left its folder and was put aside (ElsewherePath): the money
// was spent whether or not the receipt was kept, and most mail that is put aside was deleted or moved
// by hand after it was read. Leaving those rows out made a year's total shrink each time a receipt
// was tidied away. It returns nil when there are none.
func (d *DB) PurchasesBetween(ctx context.Context, start, end time.Time) ([]Purchase, error) {
	rows, err := d.ro.QueryContext(ctx, purchasesBetweenSQL, unix(start), unix(end))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Purchase
	for rows.Next() {
		var p Purchase
		var occurred int64
		if err := rows.Scan(&p.ID, &p.MessageID, &p.Kind, &occurred, &p.Merchant, &p.AmountMinor, &p.Currency, &p.Category,
			&p.OrderNumber, &p.Description, &p.Model); err != nil {
			return nil, err
		}
		p.OccurredAt = fromUnix(occurred)
		out = append(out, p)
	}
	return out, rows.Err()
}
