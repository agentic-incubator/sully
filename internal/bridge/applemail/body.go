package applemail

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/mailtext"
	"github.com/agentic-incubator/sully/internal/textcut"
)

// Body implements bridge.Source: the readable text of one message, in memory only.
//
// It reads Mail's own file for the message. When the file is missing, or is a partly downloaded
// message with no text in it, it asks Mail for the text instead (only if Mail is already open: a
// read never opens Mail). When that is not possible either, it returns bridge.ErrBodyNotLocal.
//
// maxChars counts characters, and the cut never falls inside one. Nothing is written to disk.
func (b *Bridge) Body(ctx context.Context, ref bridge.MessageRef, maxChars int) (bridge.Body, error) {
	rowid, err := strconv.ParseInt(ref.Ref, 10, 64)
	if err != nil || rowid <= 0 {
		return bridge.Body{}, fmt.Errorf("%w: %q is not a message number from Apple Mail", bridge.ErrNotFound, ref.Ref)
	}
	ix, err := b.index(ctx)
	if err != nil {
		return bridge.Body{}, err
	}
	physical, err := ix.physicalMailbox(ctx, rowid)
	if err != nil {
		return bridge.Body{}, err
	}

	// The file sits under the folder the message is stored in (for Gmail, All Mail), whatever folder
	// the reference names.
	if path, _, ok := findEmlx(ix.vdir, physical, rowid, storeLister{}); ok {
		if raw, err := readEmlx(path); err == nil {
			if part := extractText(raw); part.found {
				text, cut := textcut.Runes(part.text, maxChars)
				return bridge.Body{Text: text, Links: part.links, Truncated: cut}, nil
			}
		}
	}
	return b.bodyFromMail(ctx, ref, physical, rowid, maxChars)
}

// physicalMailbox returns the mailbox a message is stored in.
func (ix *index) physicalMailbox(ctx context.Context, rowid int64) (mailbox, error) {
	var raw sql.NullString
	err := ix.db.QueryRowContext(ctx,
		`SELECT b.url FROM messages m JOIN mailboxes b ON m.mailbox = b.ROWID WHERE m.ROWID = ? AND m.deleted = 0`, rowid).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return mailbox{}, fmt.Errorf("%w: Mail no longer has message %d", bridge.ErrNotFound, rowid)
	}
	if err != nil {
		return mailbox{}, fmt.Errorf("could not look up the message in Mail's index: %w", err)
	}
	mb, ok := parseMailboxURL(raw.String)
	if !ok {
		return mailbox{}, fmt.Errorf("%w: Mail's index does not say where message %d is kept", bridge.ErrNotFound, rowid)
	}
	return mb, nil
}

// bodyFromMail asks Mail for a message's text with the body script.
//
// UNVERIFIED: which folder a Gmail message must be looked up in. The folder the caller named (the
// one the message shows in) is tried, and the folder it is stored in when the caller named none.
func (b *Bridge) bodyFromMail(ctx context.Context, ref bridge.MessageRef, physical mailbox, rowid int64, maxChars int) (bridge.Body, error) {
	box := physical
	if named, ok := parseMailboxURL(ref.FolderRef); ok && named.account == physical.account {
		box = named
	}
	ask := maxChars
	if ask > 0 {
		ask++ // one extra, so a cut made here can still be told from a text that just fits
	}
	arg := struct {
		AccountID string `json:"accountId"`
		Mailbox   string `json:"mailbox"`
		ID        int64  `json:"id"`
		MaxChars  int    `json:"maxChars"`
	}{box.account, box.path, rowid, ask}
	var data struct {
		Content   string `json:"content"`
		Truncated bool   `json:"truncated"`
	}
	if err := b.runScript(ctx, scripts.Body, arg, &data); err != nil {
		if ctx.Err() != nil {
			return bridge.Body{}, ctx.Err()
		}
		return bridge.Body{}, fmt.Errorf("%w: Mail has not downloaded this message's text, and it could not be read from Mail directly (%w)", bridge.ErrBodyNotLocal, err)
	}
	text := tidyText(data.Content)
	if text == "" {
		return bridge.Body{}, fmt.Errorf("%w: Mail has no text for this message yet", bridge.ErrBodyNotLocal)
	}
	links := mailtext.Unique(mailtext.Links(text))
	text, cut := textcut.Runes(text, maxChars)
	// The script counts UTF-16 units, so it may already have cut a text that is short in characters.
	return bridge.Body{Text: text, Links: links, Truncated: cut || data.Truncated}, nil
}

var _ bridge.Source = (*Bridge)(nil)
