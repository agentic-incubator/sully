package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"

	_ "modernc.org/sqlite" // the same pure-Go driver sully uses
)

// receiptRow is one purchase row, by the fields that decide a match. Merchant names and descriptions
// are not read.
type receiptRow struct {
	Kind     string
	Amount   int64
	Currency string
}

// readReceipts opens a run's copy of the index read-only and returns, for each mail that run read
// (extracted at or after since, in Unix seconds), the purchase rows it kept.
func readReceipts(ctx context.Context, path string, since int64) (map[int64][]receiptRow, error) {
	db, err := sql.Open("sqlite", "file:"+url.PathEscape(path)+"?mode=ro")
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()
	out := map[int64][]receiptRow{}
	rows, err := db.QueryContext(ctx, `SELECT id FROM message WHERE extracted_at >= ?`, since)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		out[id] = nil
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	rows, err = db.QueryContext(ctx, `SELECT p.message_id, p.kind, p.amount_minor, p.currency
		FROM purchase p JOIN message m ON m.id = p.message_id WHERE m.extracted_at >= ?`, since)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var r receiptRow
		if err := rows.Scan(&id, &r.Kind, &r.Amount, &r.Currency); err != nil {
			return nil, err
		}
		out[id] = append(out[id], r)
	}
	return out, rows.Err()
}

// receiptScore compares a run's rows with the reference's, on the mails the reference read.
type receiptScore struct {
	Sample  int // mails the reference read
	Unread  int // of those, mails this run did not read
	RefRows int
	Matched int // rows that agree on kind, amount and currency
	Missed  int // reference rows with no match
	Extra   int // this run's rows with no match in the reference
}

func compareReceipts(ref, got map[int64][]receiptRow) receiptScore {
	s := receiptScore{Sample: len(ref)}
	for id, want := range ref {
		s.RefRows += len(want)
		have, read := got[id]
		if !read {
			s.Unread++
			s.Missed += len(want)
			continue
		}
		left := map[receiptRow]int{}
		for _, r := range have {
			left[r]++
		}
		for _, r := range want {
			if left[r] > 0 {
				left[r]--
				s.Matched++
			} else {
				s.Missed++
			}
		}
		for _, n := range left {
			s.Extra += n
		}
	}
	return s
}
