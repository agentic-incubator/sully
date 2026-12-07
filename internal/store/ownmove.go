package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// A mail client's own index can lag behind what the client just did. Right after sully asks for a move
// and the client confirms it, a listing may still show the message in the folder it came from, and not
// yet in the folder it went to. Taken at its word, such a listing would undo in sully's index what was
// just recorded there (MessageMoved): the message would look as if the person had moved it back by
// hand, or as if it had left its new folder.
//
// So for a short while after one of its own moves, the index keeps to what it recorded. The rule looks
// at sully's latest confirmed move of the message in filing_log: a filing (from the old folder to the
// month folder), or its undo (back again). While that move is younger than OwnMoveGrace:
//
//   - a listing that shows the message in the folder the move took it out of does not change where the
//     index has it (UpsertMessage). Its flags, labels and the rest are still brought up to date.
//   - a listing of the folder the move put it into that does not show it yet does not put it aside
//     (MarkLeftFolder).
//
// After the grace the mail client is believed again, whatever it says: if the message really is back
// in the old folder, the person moved it there.

// OwnMoveGrace is how long after sully moved a message the index keeps to that move when the mail
// client's listings do not show it yet.
const OwnMoveGrace = 10 * time.Minute

// ownMove is sully's latest confirmed move of a message: out of one folder, into another (paths).
type ownMove struct {
	from, to string
	at       int64 // Unix seconds
}

// fresh reports whether the move is younger than the grace at the given moment. A move the clock puts
// in the future counts as fresh: whatever is being read was certainly listed before it.
func (m ownMove) fresh(now time.Time) bool {
	return unix(now)-m.at < int64(OwnMoveGrace/time.Second)
}

// lastOwnMove returns sully's latest confirmed move of a message; ok is false when it never moved it.
// An undone filing is a move back: out of the folder it was filed to, into the one it came from.
func lastOwnMove(ctx context.Context, tx sqlRunner, messageID int64) (m ownMove, ok bool, err error) {
	var confirmed, undone int64
	err = tx.QueryRowContext(ctx, `
		SELECT from_folder, to_folder, confirmed_at, undone_at FROM filing_log
		WHERE message_id = ? AND confirmed_at > 0
		ORDER BY id DESC LIMIT 1`, messageID).Scan(&m.from, &m.to, &confirmed, &undone)
	if errors.Is(err, sql.ErrNoRows) {
		return ownMove{}, false, nil
	}
	if err != nil {
		return ownMove{}, false, err
	}
	m.at = confirmed
	if undone > 0 {
		m.from, m.to, m.at = m.to, m.from, undone
	}
	return m, true, nil
}

// listedBeforeOwnMove reports whether a listing that shows a message in listedFolder is older news
// than sully's own move of it: the index has the message in currentFolder because sully just moved it
// there, out of listedFolder.
func listedBeforeOwnMove(ctx context.Context, tx sqlRunner, messageID, currentFolder, listedFolder int64, now time.Time) (bool, error) {
	move, ok, err := lastOwnMove(ctx, tx, messageID)
	if err != nil || !ok || !move.fresh(now) {
		return false, err
	}
	var current, listed string
	err = tx.QueryRowContext(ctx, `
		SELECT (SELECT path FROM folder WHERE id = ?), (SELECT path FROM folder WHERE id = ?)`,
		currentFolder, listedFolder).Scan(&current, &listed)
	if err != nil {
		return false, err
	}
	return current == move.to && listed == move.from, nil
}

// justMovedInto reports whether sully's own latest move put the message into the folder with this
// path, less than the grace ago.
func justMovedInto(ctx context.Context, tx sqlRunner, messageID int64, path string, now time.Time) (bool, error) {
	move, ok, err := lastOwnMove(ctx, tx, messageID)
	if err != nil || !ok {
		return false, err
	}
	return move.to == path && move.fresh(now), nil
}
