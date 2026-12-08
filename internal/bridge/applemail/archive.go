package applemail

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
	"github.com/agentic-incubator/sully/internal/bridge"
)

// messageTitleSeparator comes between the subject and "account (mailbox)" in the title of a message
// window on newer macOS, such as "Lunch — Personal (All Mail)" (seen on macOS 27). The archive
// script gets it from here because its guard allows only plain ASCII outside comments.
const messageTitleSeparator = " — "

// ---- the archive pass ----
//
// On Gmail, Mail's scripting can only add a label: a message sully filed shows in its month folder
// and still in the Inbox. Mail's own Archive command takes the Inbox label off and keeps the others,
// and only a person (or a click on the menu) can give it. So the archive pass opens one message at a
// time and clicks Message > Archive (bridges/applemail/archive.applescript).
//
// A click is a blunt tool, so every step around it is checked in Mail's index, which sully reads and
// never writes:
//
//   - before: the message is in its account's Inbox exactly once and carries the month label; no
//     other account has the same message in its Inbox (in a spike on a real Mac, another account's
//     copy of a test message moved at the same moment, for no known reason);
//   - after: within about fifteen seconds this message has left the Inbox and kept its label, and no
//     other message left any Inbox. Mail that arrives meanwhile is fine.
//
// Anything else is ErrUnexpected, and the archive pass stops at once.

// Defaults for the check after an archive: about fifteen seconds in all, then a short settle so a
// second message leaving the Inbox at the same moment is seen too.
const (
	archiveCheckTries  = 60
	archiveSettleTries = 4
)

// archiveScriptError words the archive scripts' own codes (the two permission codes are worded by
// menuScriptError, which runs first). It returns nil for a code that is not one
// of theirs, so mapScriptError carries on with the codes every script shares.
func archiveScriptError(code string) error {
	switch code {
	case "TWO_COPIES":
		return fmt.Errorf("%w: more than one message in the Inbox has this Message-ID, so sully can't tell which to archive and left them alone", bridge.ErrRefused)
	case "NO_SUBJECT":
		return fmt.Errorf("%w: the message has no subject, so sully can't tell its window apart from others and left it alone", bridge.ErrRefused)
	case "WINDOW_IN_THE_WAY":
		return fmt.Errorf("%w: a window with the same title is open in Mail already, so sully left this message alone; close that window and run it again", bridge.ErrRefused)
	case "WRONG_WINDOW":
		return fmt.Errorf("%w: Mail did not show the message in a window of its own in front, so sully did not click Archive", bridge.ErrUnexpected)
	case "NO_ARCHIVE_ITEM":
		return fmt.Errorf("%w: Mail's Message menu has no Archive item, so sully did not click anything", bridge.ErrUnexpected)
	case "ARCHIVE_DISABLED":
		return fmt.Errorf("%w: Mail's Archive menu item was greyed out for the message, so sully did not click it", bridge.ErrUnexpected)
	}
	return nil
}

// archiveTarget is what the index says about one Gmail message and the account it is in.
type archiveTarget struct {
	ix       *index
	boxes    []mailbox
	account  string
	id       string // Message-ID without angle brackets
	inbox    int64  // the account's INBOX row (0 when Mail has not listed it)
	label    int64  // the month folder's row (0 when Mail has not listed it)
	rows     place  // every row of the account that holds the message
	labelled bool   // some row carries the month label
	inInbox  int    // how many rows show in the Inbox
}

// lookArchive finds a message of a Gmail account in the index. It refuses accounts that are not
// Gmail and messages it can't find by Message-ID.
func (b *Bridge) lookArchive(ctx context.Context, ref bridge.MessageRef, label string) (archiveTarget, error) {
	t := archiveTarget{account: ref.AccountRef, id: bridge.CleanMessageID(ref.MessageID)}
	if t.account == "" {
		return t, fmt.Errorf("%w: no account was given", bridge.ErrNotFound)
	}
	if t.id == "" {
		return t, fmt.Errorf("%w: the message has no Message-ID, so sully can't find it again safely and left it alone", bridge.ErrRefused)
	}
	if role := roleOfPath(label); label == "" || (role != bridge.RoleYearMonth && role != bridge.RoleOther) {
		return t, fmt.Errorf("%w: %q is not a folder sully files into", bridge.ErrRefused, label)
	}
	ix, err := b.index(ctx)
	if err != nil {
		return t, err
	}
	if !ix.schema.hasMessageIDHeader() || !ix.schema.hasLabels() {
		return t, fmt.Errorf("%w: this version of Mail does not keep what sully needs in its index to check an archive (Message-IDs and Gmail labels)", bridge.ErrUnsupported)
	}
	boxes, err := ix.mailboxes(ctx)
	if err != nil {
		return t, err
	}
	if _, gmail := moverFor(boxes, t.account).(gmailLabels); !gmail {
		return t, fmt.Errorf("%w: only Gmail accounts need the archive pass; a move in other accounts takes the message out of the Inbox already", bridge.ErrRefused)
	}
	t.ix, t.boxes = ix, boxes
	for _, mb := range boxes {
		if mb.account != t.account {
			continue
		}
		switch {
		case roleOfPath(mb.path) == bridge.RoleInbox:
			t.inbox = mb.rowid
		case mb.path == label:
			t.label = mb.rowid
		}
	}
	return t, t.refresh(ctx)
}

// refresh looks the message up again.
func (t *archiveTarget) refresh(ctx context.Context) error {
	t.rows, t.labelled, t.inInbox = nil, false, 0
	if t.inbox == 0 {
		return nil
	}
	found, err := newFinder(t.ix, t.boxes, t.account).find(ctx, []who{{messageID: t.id}}, nil)
	if err != nil {
		return err
	}
	t.rows = found.place(who{messageID: t.id})
	for _, s := range t.rows {
		if s.in(t.inbox) {
			t.inInbox++
		}
		if s.in(t.label) {
			t.labelled = true
		}
	}
	return nil
}

// InboxWithLabel implements bridge.Archiver.
func (b *Bridge) InboxWithLabel(ctx context.Context, ref bridge.MessageRef, label string) (bool, error) {
	t, err := b.lookArchive(ctx, ref, label)
	if err != nil {
		return false, err
	}
	return t.inInbox > 0 && t.labelled, nil
}

// inboxSnapshot is which rows show in which Inbox, across every account: row -> Inbox rows.
type inboxSnapshot map[int64][]int64

// snapshotInboxes reads which messages show in an Inbox of any account, by their own folder or by a
// Gmail label.
func snapshotInboxes(ctx context.Context, ix *index, boxes []mailbox) (inboxSnapshot, error) {
	var inboxes []int64
	for _, mb := range boxes {
		if roleOfPath(mb.path) == bridge.RoleInbox {
			inboxes = append(inboxes, mb.rowid)
		}
	}
	out := inboxSnapshot{}
	if len(inboxes) == 0 {
		return out, nil
	}
	list := intList(inboxes)
	//nolint:gosec // G202: intList writes whole numbers only
	query := "SELECT ROWID, mailbox FROM messages WHERE deleted = 0 AND mailbox IN (" + list + ")" +
		" UNION ALL SELECT l.message_id, l.mailbox_id FROM labels l JOIN messages m ON m.ROWID = l.message_id" +
		" WHERE m.deleted = 0 AND l.mailbox_id IN (" + list + ")"
	rows, err := ix.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("could not read the Inboxes from Mail's index: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var row, box sql.NullInt64
		if err := rows.Scan(&row, &box); err != nil {
			return nil, err
		}
		if !slices.Contains(out[row.Int64], box.Int64) {
			out[row.Int64] = append(out[row.Int64], box.Int64)
		}
	}
	return out, rows.Err()
}

// leftBesides lists the rows that showed in an Inbox before and no longer do, other than the
// message's own rows.
func (s inboxSnapshot) leftBesides(after inboxSnapshot, own place) []int64 {
	var gone []int64
	for row, boxes := range s {
		if slices.ContainsFunc(own, func(sp spot) bool { return sp.rowid == row }) {
			continue
		}
		for _, box := range boxes {
			if !slices.Contains(after[row], box) {
				gone = append(gone, row)
				break
			}
		}
	}
	slices.Sort(gone)
	return gone
}

// inOtherInbox reports whether a message with this Message-ID shows in the Inbox of another account.
func (t archiveTarget) inOtherInbox(ctx context.Context, snap inboxSnapshot) (bool, error) {
	var others []int64
	for _, mb := range t.boxes {
		if mb.account != t.account {
			others = append(others, mb.rowid)
		}
	}
	if len(others) == 0 {
		return false, nil
	}
	//nolint:gosec // G202: intList writes whole numbers only; the Message-ID is a parameter
	rows, err := t.ix.db.QueryContext(ctx, "SELECT m.ROWID FROM messages m JOIN message_global_data g ON m.global_message_id = g.ROWID"+
		" WHERE m.deleted = 0 AND m.mailbox IN ("+intList(others)+") AND g.message_id_header IN (?, ?)", t.id, "<"+t.id+">")
	if err != nil {
		return false, fmt.Errorf("could not look the message up in Mail's index: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var row int64
		if err := rows.Scan(&row); err != nil {
			return false, err
		}
		if len(snap[row]) > 0 {
			return true, nil
		}
	}
	return false, rows.Err()
}

// Archive implements bridge.Archiver: it asks Mail, through its Archive command, to take one Gmail
// message sully filed out of the Inbox, and checks in the index that it did exactly that.
//
// Mail must be open; if it is closed it is opened first. Mail comes to the front while the message is
// archived, and the message's window is closed again afterwards.
func (b *Bridge) Archive(ctx context.Context, ref bridge.MessageRef, label string) error {
	t, err := b.lookArchive(ctx, ref, label)
	if err != nil {
		return err
	}
	switch {
	case t.inInbox == 0:
		return fmt.Errorf("%w: the message is no longer in the Inbox", bridge.ErrNotFound)
	case !t.labelled:
		return fmt.Errorf("%w: the message no longer has the label %s", bridge.ErrNotFound, folderWords(label))
	case t.inInbox > 1:
		return fmt.Errorf("%w: the message is in the Inbox more than once, so sully can't tell which to archive and left it alone", bridge.ErrRefused)
	}
	before, err := snapshotInboxes(ctx, t.ix, t.boxes)
	if err != nil {
		return err
	}
	if other, err := t.inOtherInbox(ctx, before); err != nil {
		return err
	} else if other {
		return fmt.Errorf("%w: the same message is in the Inbox of another account too, so sully left it alone to be safe", bridge.ErrRefused)
	}

	arg := struct {
		AccountID      string `json:"accountId"`
		MessageID      string `json:"messageId"`
		Timeout        int    `json:"timeout"`
		TitleSeparator string `json:"titleSeparator"`
	}{t.account, t.id, b.innerTimeoutSeconds(), messageTitleSeparator}
	var data struct {
		Clicked bool `json:"clicked"`
		Closed  bool `json:"closed"`
	}
	keep := context.WithoutCancel(ctx) // a click Mail may have taken is always checked
	if err := b.runScriptWithMail(ctx, scripts.Archive, arg, &data); err != nil {
		// Nothing should have changed. Look once, in case the click went through after all.
		if changed := b.archiveChanged(keep, &t, before); changed != nil {
			return fmt.Errorf("%w (and Mail reported: %v)", changed, err)
		}
		return err
	}
	if !data.Clicked {
		return fmt.Errorf("%w: Mail answered without saying it clicked Archive", bridge.ErrUnexpected)
	}
	return b.archiveChecked(keep, &t, before)
}

// archiveChanged looks once whether the message or any other left an Inbox. nil means nothing did.
func (b *Bridge) archiveChanged(ctx context.Context, t *archiveTarget, before inboxSnapshot) error {
	if err := t.refresh(ctx); err != nil {
		return fmt.Errorf("%w: sully could not read Mail's index to check what changed: %v", bridge.ErrUnexpected, err)
	}
	after, err := snapshotInboxes(ctx, t.ix, t.boxes)
	if err != nil {
		return fmt.Errorf("%w: sully could not read Mail's index to check what changed: %v", bridge.ErrUnexpected, err)
	}
	if gone := before.leftBesides(after, t.rows); len(gone) > 0 {
		return othersLeft(len(gone))
	}
	if t.inInbox == 0 {
		return fmt.Errorf("%w: the message left the Inbox although Mail reported a problem", bridge.ErrUnexpected)
	}
	return nil
}

func othersLeft(n int) error {
	what := "another message"
	if n > 1 {
		what = fmt.Sprintf("%d other messages", n)
	}
	return fmt.Errorf("%w: %s left an Inbox at the same moment, which sully did not ask for. Look in Mail's Archive (or All Mail) for what moved", bridge.ErrUnexpected, what)
}

// archiveChecked waits, a bounded number of looks, for the index to show the message out of the
// Inbox with its label kept, and nothing else gone from any Inbox.
func (b *Bridge) archiveChecked(ctx context.Context, t *archiveTarget, before inboxSnapshot) error {
	settled := -1 // looks since the message was seen out of the Inbox
	for try := 1; ; try++ {
		if err := t.refresh(ctx); err != nil {
			return fmt.Errorf("%w: Mail took the click, but sully could not read Mail's index to check it: %v", bridge.ErrUnexpected, err)
		}
		after, err := snapshotInboxes(ctx, t.ix, t.boxes)
		if err != nil {
			return fmt.Errorf("%w: Mail took the click, but sully could not read Mail's index to check it: %v", bridge.ErrUnexpected, err)
		}
		if gone := before.leftBesides(after, t.rows); len(gone) > 0 {
			return othersLeft(len(gone))
		}
		if t.inInbox == 0 {
			if !t.labelled {
				return fmt.Errorf("%w: the message left the Inbox but lost the label %s as well", bridge.ErrUnexpected, folderWords(t.labelName()))
			}
			if settled++; settled >= archiveSettleTries {
				return nil
			}
		} else if settled >= 0 {
			return fmt.Errorf("%w: the message left the Inbox and then came back", bridge.ErrUnexpected)
		}
		if settled < 0 && try >= archiveCheckTries {
			wait := time.Duration(archiveCheckTries) * b.moveCheckEvery
			return fmt.Errorf("%w: Mail took the click on Archive, but after %s the message is still in the Inbox", bridge.ErrUnexpected, wait.Round(time.Second))
		}
		if err := b.sleep(ctx, b.moveCheckEvery); err != nil {
			return err
		}
	}
}

// labelName returns the path of the month folder.
func (t archiveTarget) labelName() string {
	for _, mb := range t.boxes {
		if mb.rowid == t.label {
			return mb.path
		}
	}
	return "of the month"
}

// ArchiveAccess implements bridge.Archiver: it asks System Events, changing nothing, whether Mail's
// Message menu has an Archive item. It never opens Mail: with Mail closed the answer is
// bridge.ErrClientNotRunning.
func (b *Bridge) ArchiveAccess(ctx context.Context) error {
	arg := struct {
		Timeout int `json:"timeout"`
	}{b.innerTimeoutSeconds()}
	var data struct {
		ArchiveItem bool `json:"archiveItem"`
	}
	if err := b.runScript(ctx, scripts.ArchiveCheck, arg, &data); err != nil {
		return err
	}
	if !data.ArchiveItem {
		return errors.New("macOS let sully look, but Mail's Message menu has no Archive item")
	}
	return nil
}

var _ bridge.Archiver = (*Bridge)(nil)
