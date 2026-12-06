package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/store/schema"
)

// ElsewherePath is the path of the placeholder folder, one per account, for mail that left the folder
// the index had it in and has not been seen anywhere else yet. It is not a folder of the mail client:
// it has no client ref and the role "other", so nothing in it is ever a filing candidate. Mail in it is
// kept but not shown: the embedding queue, sender_stats and every search and list of the query package
// leave it out (schema.Present) until a sync finds it in a real folder again.
const ElsewherePath = schema.ElsewherePath

// EmptyListingGuard protects against a mail client that is still loading: when a folder's listing comes
// back empty while the index holds more than this many messages there, MarkLeftFolder changes nothing.
const EmptyListingGuard = 20

// leftChunk is how many message ids go into one UPDATE of MarkLeftFolder.
const leftChunk = 500

// MessageKey returns the key the index stores a message under (message.message_id_hdr): its Message-ID
// without angle brackets, or "noid:<client ref>" for mail that has none. "" means the message has
// neither and can't be recorded. Use it to build the stillThere list for MarkLeftFolder.
func MessageKey(m bridge.Message) string {
	if id := bridge.CleanMessageID(m.MessageID); id != "" {
		return id
	}
	if m.Ref == "" {
		return ""
	}
	return noIDPrefix + m.Ref
}

// MarkLeftFolder records that messages left a folder by the person's own hand. stillThere is the
// complete list of what the mail client has in the folder right now, as message keys (MessageKey: the
// Message-ID, which is what message.message_id_hdr holds). Every message the index has in that folder
// that is not on the list is put into the account's placeholder folder (ElsewherePath), so it stops
// being a filing candidate. Nothing is deleted and nothing is guessed about where it went: a later
// sync that sees the message in a real folder puts it right. It returns how many messages were put
// aside.
//
// Record what is listed (UpsertMessage) before calling this, and pass only a listing that was read to
// its end. An empty list while the index holds more than EmptyListingGuard messages in the folder is
// taken for a client that is still loading: nothing changes and 0 is returned.
//
// A message sully itself moved into this folder less than OwnMoveGrace ago is not put aside when the
// listing does not show it yet: the mail client's index is behind its own move (see ownmove.go).
func (d *DB) MarkLeftFolder(ctx context.Context, accountID, folderID int64, stillThere []string) (int64, error) {
	there := make(map[string]bool, len(stillThere))
	for _, key := range stillThere {
		if key = bridge.CleanMessageID(key); key != "" {
			there[key] = true
		}
	}
	var gone []int64
	err := d.inTx(ctx, func(tx *sql.Tx) error {
		var path string
		err := tx.QueryRowContext(ctx, `SELECT path FROM folder WHERE id = ? AND account_id = ?`, folderID, accountID).Scan(&path)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("folder %d of account %d: %w", folderID, accountID, ErrNotFound)
		} else if err != nil {
			return err
		}
		if path == ElsewherePath {
			return nil // the placeholder is not a folder anything can leave
		}
		total := 0
		if gone, total, err = notListed(ctx, tx, accountID, folderID, there); err != nil {
			return err
		}
		if len(there) == 0 && total > EmptyListingGuard {
			gone = nil
		}
		// Mail sully just moved here itself has not left: the client's listing has not caught up.
		now := d.clock()
		kept := gone[:0]
		for _, id := range gone {
			arriving, err := justMovedInto(ctx, tx, id, path, now)
			if err != nil {
				return err
			}
			if !arriving {
				kept = append(kept, id)
			}
		}
		if gone = kept; len(gone) == 0 {
			return nil
		}
		return putAside(ctx, tx, accountID, gone)
	})
	if err != nil {
		return 0, err
	}
	return int64(len(gone)), nil
}

// notListed returns the ids of the messages the index has in a folder that are not on the list, and how
// many messages the index has there in all. Mail without a Message-ID is known by the client's ref,
// which changes when it moves, so it is matched by the ref it has now.
func notListed(ctx context.Context, tx *sql.Tx, accountID, folderID int64, there map[string]bool) (gone []int64, total int, err error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, message_id_hdr, client_ref FROM message WHERE account_id = ? AND folder_id = ?`, accountID, folderID)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var key, clientRef string
		if err := rows.Scan(&id, &key, &clientRef); err != nil {
			return nil, 0, err
		}
		total++
		if there[key] || (strings.HasPrefix(key, noIDPrefix) && clientRef != "" && there[noIDPrefix+clientRef]) {
			continue
		}
		gone = append(gone, id)
	}
	return gone, total, rows.Err()
}

// putAside moves messages into the account's placeholder folder, making it if this is the first time.
func putAside(ctx context.Context, tx *sql.Tx, accountID int64, ids []int64) error {
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO folder (account_id, path, client_ref, role) VALUES (?, ?, '', ?)
		ON CONFLICT (account_id, path) DO NOTHING`, accountID, ElsewherePath, bridge.RoleOther); err != nil {
		return err
	}
	var elsewhere int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM folder WHERE account_id = ? AND path = ?`, accountID, ElsewherePath).Scan(&elsewhere); err != nil {
		return err
	}
	for start := 0; start < len(ids); start += leftChunk {
		list, err := jsonList(ids[start:min(start+leftChunk, len(ids))])
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE message SET folder_id = ? WHERE id IN (SELECT value FROM json_each(?))`, elsewhere, list); err != nil {
			return err
		}
	}
	return nil
}
