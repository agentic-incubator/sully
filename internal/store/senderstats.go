package store

import (
	"context"
	"database/sql"
	"slices"

	"github.com/agentic-incubator/sully/internal/store/schema"
)

const secondsPerDay = 86400.0

// inEnabledAccount is true for a message row (written without an alias, or as "mine") of an account the
// person turned on. Mail of an account that is turned off is not counted anywhere in sender_stats: the
// person chose not to use it, so it must not shape who "writes most" or who was "answered".
const (
	inEnabledAccount     = `account_id IN (SELECT id FROM account WHERE enabled = 1)`
	mineInEnabledAccount = `mine.` + inEnabledAccount
)

// counted is true for a message row (written without an alias) that sender_stats counts: its account is
// turned on, and it was not put aside for having left its folder (schema.Present), since the lists that
// read sender_stats show no such mail either.
var counted = schema.Lines(inEnabledAccount, `AND`, schema.Present(""))

// countSenders fills sender_stats with one row per sender: first and last mail, how many, how many were
// opened, and whether any of it is list or automated mail going by its headers (schema.HeaderBulk, the
// test searches and briefs use too). The statement is put together once, from fixed text in sully's own
// source only: nothing a person or a mail wrote is ever part of it.
var countSenders = schema.Lines(
	`INSERT INTO sender_stats (address_id, first_seen, last_seen, count, seen_count, bulk)`,
	`SELECT from_address_id, min(received_at), max(received_at), count(*), sum(seen),`,
	`  max(CASE WHEN`, schema.HeaderBulk(""), `THEN 1 ELSE 0 END)`,
	`FROM message WHERE from_address_id IS NOT NULL AND`, counted,
	`GROUP BY from_address_id`)

// senderMailSQL lists every counted mail of every sender in the order medianGaps reads them.
var senderMailSQL = schema.Lines(
	`SELECT from_address_id, received_at FROM message`,
	`WHERE from_address_id IS NOT NULL AND`, counted,
	`ORDER BY from_address_id, received_at`)

// RebuildSenderStats recomputes sender_stats from the mail of the accounts that are turned on: for each
// sender, when they first and last wrote, how often, the usual gap between their mails, how many were
// opened, whether they send list or automated mail, and whether the person ever replied to them. Mail of
// an account that is turned off counts for nothing here, and neither does mail that left its folder and
// was put aside (ElsewherePath); a reply the person wrote still counts as a reply after it was put
// aside. Counting is done in SQL; the median gap is worked out in Go.
func (d *DB) RebuildSenderStats(ctx context.Context) error {
	return d.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM sender_stats`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, countSenders); err != nil {
			return err
		}
		gaps, err := medianGaps(ctx, tx)
		if err != nil {
			return err
		}
		set, err := tx.PrepareContext(ctx, `UPDATE sender_stats SET median_gap_days = ? WHERE address_id = ?`)
		if err != nil {
			return err
		}
		defer func() { _ = set.Close() }()
		for id, days := range gaps {
			if _, err := set.ExecContext(ctx, days, id); err != nil {
				return err
			}
		}
		// The two queries below start from the person's own few addresses and their sent mail. CROSS JOIN
		// and INDEXED BY pin that order: left to itself, SQLite starts from every recipient row and the
		// rebuild takes minutes instead of a fraction of a second.
		//
		// You replied: one of your addresses sent a message that answers or cites one of theirs ...
		if _, err := tx.ExecContext(ctx, `
			UPDATE sender_stats SET you_replied = 1 WHERE address_id IN (
			  SELECT theirs.from_address_id
			  FROM address me
			  CROSS JOIN message mine ON mine.from_address_id = me.id
			  CROSS JOIN message_reference r ON r.message_id = mine.id
			  CROSS JOIN message theirs ON theirs.account_id = mine.account_id AND theirs.message_id_hdr = r.ref_message_id_hdr
			  WHERE me.is_me = 1 AND `+mineInEnabledAccount+` AND theirs.from_address_id IS NOT NULL)`); err != nil {
			return err
		}
		// ... or wrote to them in a conversation after they had written in it.
		_, err = tx.ExecContext(ctx, `
			UPDATE sender_stats SET you_replied = 1 WHERE you_replied = 0 AND address_id IN (
			  SELECT rc.address_id
			  FROM address me
			  CROSS JOIN message mine ON mine.from_address_id = me.id
			  CROSS JOIN message_recipient rc ON rc.message_id = mine.id AND rc.role IN ('to', 'cc', 'bcc')
			  WHERE me.is_me = 1 AND `+mineInEnabledAccount+` AND mine.thread_id IS NOT NULL AND EXISTS (
			    SELECT 1 FROM message theirs INDEXED BY message_thread
			    WHERE theirs.thread_id = mine.thread_id AND theirs.received_at <= mine.received_at
			      AND theirs.id <> mine.id AND theirs.from_address_id = rc.address_id))`)
		return err
	})
}

// medianGaps returns, for each sender with at least two messages, the median number of days between one
// message and the next. A weekly newsletter comes out near 7, a monthly bill near 30.
func medianGaps(ctx context.Context, tx *sql.Tx) (map[int64]float64, error) {
	rows, err := tx.QueryContext(ctx, senderMailSQL)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[int64]float64{}
	var current, previous int64
	var gaps []int64
	flush := func() {
		if len(gaps) > 0 {
			out[current] = median(gaps) / secondsPerDay
		}
		gaps = gaps[:0]
	}
	for rows.Next() {
		var id, at int64
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		if id != current {
			flush()
			current = id
		} else {
			gaps = append(gaps, at-previous)
		}
		previous = at
	}
	flush()
	return out, rows.Err()
}

// median sorts xs in place and returns its middle value (the mean of the two middle ones when even).
func median(xs []int64) float64 {
	slices.Sort(xs)
	n := len(xs)
	if n%2 == 1 {
		return float64(xs[n/2])
	}
	return float64(xs[n/2-1]+xs[n/2]) / 2
}
