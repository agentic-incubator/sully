package applemail

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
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
	case "NO_ARCHIVE_VIEWER":
		return fmt.Errorf("%w: Mail has no message viewer window open for batch archiving", bridge.ErrBatchFallback)
	case "SELECTION_MISMATCH":
		return fmt.Errorf("%w: Mail selected a different set of messages than asked, so sully did not click Archive", bridge.ErrBatchFallback)
	}
	return nil
}

// archiveTarget is what the index says about one Gmail message and the account it is in.
type archiveTarget struct {
	ix       *index
	boxes    []mailbox
	account  string
	id       string  // Message-ID without angle brackets
	inbox    int64   // the account's INBOX row (0 when Mail has not listed it)
	label    int64   // the month folder's row (0 when Mail has not listed it)
	rows     place   // every row of the account that holds the message
	knownRow []int64 // cached ROWIDs from the first look, for fast indexed refresh polls
	labelled bool    // some row carries the month label
	inInbox  int     // how many rows show in the Inbox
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

// refresh looks the message up again. Once the first look has found the message's rows, later polls
// look those rows up directly by PRIMARY KEY (fast on large mailboxes) and only fall back to scanning
// by Message-ID if none of those rows are live anymore.
func (t *archiveTarget) refresh(ctx context.Context) error {
	t.rows, t.labelled, t.inInbox = nil, false, 0
	if t.inbox == 0 {
		return nil
	}
	f := newFinder(t.ix, t.boxes, t.account)
	var found lookup
	var err error
	if len(t.knownRow) > 0 {
		found, err = f.find(ctx, nil, t.knownRow)
		if err != nil {
			return err
		}
		for _, r := range t.knownRow {
			if s, ok := found.row(r); ok {
				t.rows = append(t.rows, s)
			}
		}
	}
	if len(t.rows) == 0 {
		found, err = f.find(ctx, []who{{messageID: t.id}}, nil)
		if err != nil {
			return err
		}
		t.rows = found.place(who{messageID: t.id})
	}
	if len(t.knownRow) == 0 && len(t.rows) > 0 {
		t.knownRow = make([]int64, len(t.rows))
		for i, s := range t.rows {
			t.knownRow[i] = s.rowid
		}
	}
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

// inboxRow returns the Envelope Index ROWID of the message row showing in the Inbox, or 0.
func (t archiveTarget) inboxRow() int64 {
	row, _ := t.rows.in(t.inbox)
	return row
}

// InboxWithLabel implements bridge.Archiver.
func (b *Bridge) InboxWithLabel(ctx context.Context, ref bridge.MessageRef, label string) (bool, error) {
	t, err := b.lookArchive(ctx, ref, label)
	if err != nil {
		return false, err
	}
	return t.inInbox > 0 && t.labelled, nil
}

// InboxWithLabels implements bridge.BulkInboxChecker: it checks many messages against Mail's index
// in chunked queries instead of one look per message, keeping `sully archive` fast on large backlogs.
func (b *Bridge) InboxWithLabels(ctx context.Context, items []bridge.InboxCheck) ([]bool, error) {
	out := make([]bool, len(items))
	if len(items) == 0 {
		return out, nil
	}
	ix, err := b.index(ctx)
	if err != nil {
		return nil, err
	}
	if !ix.schema.hasMessageIDHeader() || !ix.schema.hasLabels() {
		return nil, fmt.Errorf("%w: this version of Mail does not keep what sully needs in its index to check an archive (Message-IDs and Gmail labels)", bridge.ErrUnsupported)
	}
	boxes, err := ix.mailboxes(ctx)
	if err != nil {
		return nil, err
	}
	type acctInfo struct {
		inbox  int64
		byPath map[string]int64
		gmail  bool
	}
	accts := map[string]*acctInfo{}
	for _, mb := range boxes {
		info := accts[mb.account]
		if info == nil {
			_, isGmail := moverFor(boxes, mb.account).(gmailLabels)
			info = &acctInfo{byPath: map[string]int64{}, gmail: isGmail}
			accts[mb.account] = info
		}
		if roleOfPath(mb.path) == bridge.RoleInbox {
			info.inbox = mb.rowid
		}
		info.byPath[mb.path] = mb.rowid
	}
	type pendingItem struct {
		idx     int
		id      string
		hintRow int64
		labelID int64
	}
	byAcct := map[string][]pendingItem{}
	for i, it := range items {
		id := bridge.CleanMessageID(it.Ref.MessageID)
		if it.Ref.AccountRef == "" || id == "" {
			continue
		}
		if role := roleOfPath(it.Label); it.Label == "" || (role != bridge.RoleYearMonth && role != bridge.RoleOther) {
			continue
		}
		info := accts[it.Ref.AccountRef]
		if info == nil || !info.gmail || info.inbox == 0 {
			continue
		}
		labelID := info.byPath[it.Label]
		if labelID == 0 {
			continue
		}
		hintRow, _ := strconv.ParseInt(it.Ref.Ref, 10, 64)
		byAcct[it.Ref.AccountRef] = append(byAcct[it.Ref.AccountRef], pendingItem{
			idx: i, id: id, hintRow: hintRow, labelID: labelID,
		})
	}
	const chunkSize = 250
	for acct, list := range byAcct {
		info := accts[acct]
		f := newFinder(ix, boxes, acct)
		for start := 0; start < len(list); start += chunkSize {
			chunk := list[start:min(start+chunkSize, len(list))]
			var hintRows []int64
			for _, it := range chunk {
				if it.hintRow > 0 {
					hintRows = append(hintRows, it.hintRow)
				}
			}
			var byRow lookup
			if len(hintRows) > 0 {
				byRow, err = f.find(ctx, nil, hintRows)
				if err != nil {
					return nil, err
				}
			}
			// Check whether the hinted ROWID already answers each item (verifying its Message-ID
			// matches, in case SQLite reused a ROWID); fall back to Message-ID lookup only for items
			// whose ROWID is missing or did not match.
			var missing []pendingItem
			for _, it := range chunk {
				if it.hintRow > 0 {
					rows := byRow.place(who{messageID: it.id})
					if len(rows) > 0 {
						inInbox, labelled := false, false
						for _, s := range rows {
							if s.in(info.inbox) {
								inInbox = true
							}
							if s.in(it.labelID) {
								labelled = true
							}
						}
						if inInbox && labelled {
							out[it.idx] = true
							continue
						}
						// A message with a second row not in hintRows could still have the label on
						// another row; fall through only if only one of the two matched.
						if !inInbox && !labelled {
							continue
						}
					}
				}
				missing = append(missing, it)
			}
			if len(missing) == 0 {
				continue
			}
			whos := make([]who, len(missing))
			for i, it := range missing {
				whos[i] = who{messageID: it.id}
			}
			found, err := f.find(ctx, whos, nil)
			if err != nil {
				return nil, err
			}
			for _, it := range missing {
				rows := found.place(who{messageID: it.id})
				inInbox, labelled := false, false
				for _, s := range rows {
					if s.in(info.inbox) {
						inInbox = true
					}
					if s.in(it.labelID) {
						labelled = true
					}
				}
				out[it.idx] = inInbox && labelled
			}
		}
	}
	return out, nil
}

// inboxSpot is one (message row, inbox mailbox) pair in a snapshot. Using a flat struct key avoids
// allocating one slice per message across tens of thousands of Inbox rows.
type inboxSpot struct {
	row, box int64
}

// inboxSnapshot is which rows show in which Inbox, across every account.
type inboxSnapshot struct {
	spots map[inboxSpot]struct{}
	rows  map[int64]struct{}
}

// snapshotInboxes reads which messages show in an Inbox of any account, by their own folder or by a
// Gmail label.
func snapshotInboxes(ctx context.Context, ix *index, boxes []mailbox) (inboxSnapshot, error) {
	var inboxes []int64
	for _, mb := range boxes {
		if roleOfPath(mb.path) == bridge.RoleInbox {
			inboxes = append(inboxes, mb.rowid)
		}
	}
	out := inboxSnapshot{spots: map[inboxSpot]struct{}{}, rows: map[int64]struct{}{}}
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
		return inboxSnapshot{}, fmt.Errorf("could not read the Inboxes from Mail's index: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var row, box sql.NullInt64
		if err := rows.Scan(&row, &box); err != nil {
			return inboxSnapshot{}, err
		}
		out.spots[inboxSpot{row.Int64, box.Int64}] = struct{}{}
		out.rows[row.Int64] = struct{}{}
	}
	return out, rows.Err()
}

// leftBesides lists the rows that showed in an Inbox before and no longer do, other than the
// message's own rows.
func (s inboxSnapshot) leftBesides(after inboxSnapshot, own place) []int64 {
	var gone []int64
	seen := map[int64]bool{}
	for sp := range s.spots {
		if seen[sp.row] || slices.ContainsFunc(own, func(o spot) bool { return o.rowid == sp.row }) {
			continue
		}
		if _, ok := after.spots[sp]; !ok {
			seen[sp.row] = true
			gone = append(gone, sp.row)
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
		if _, ok := snap.rows[row]; ok {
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
		RowID          int64  `json:"rowId"`
		MessageID      string `json:"messageId"`
		Timeout        int    `json:"timeout"`
		TitleSeparator string `json:"titleSeparator"`
	}{t.account, t.inboxRow(), t.id, b.innerTimeoutSeconds(), messageTitleSeparator}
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
// Inbox with its label kept, and nothing else gone from any Inbox. While waiting for the one message
// to leave, only that message's row is refreshed (O(1)); the full Inbox snapshot runs once the
// message has settled (or timed out), avoiding dozens of 80k-row scans per message.
func (b *Bridge) archiveChecked(ctx context.Context, t *archiveTarget, before inboxSnapshot) error {
	settled := -1 // looks since the message was seen out of the Inbox
	checkOthers := func() error {
		after, err := snapshotInboxes(ctx, t.ix, t.boxes)
		if err != nil {
			return fmt.Errorf("%w: Mail took the click, but sully could not read Mail's index to check it: %v", bridge.ErrUnexpected, err)
		}
		if gone := before.leftBesides(after, t.rows); len(gone) > 0 {
			return othersLeft(len(gone))
		}
		return nil
	}
	for try := 1; ; try++ {
		if err := t.refresh(ctx); err != nil {
			return fmt.Errorf("%w: Mail took the click, but sully could not read Mail's index to check it: %v", bridge.ErrUnexpected, err)
		}
		if t.inInbox == 0 {
			if !t.labelled {
				if err := checkOthers(); err != nil {
					return err
				}
				return fmt.Errorf("%w: the message left the Inbox but lost the label %s as well", bridge.ErrUnexpected, folderWords(t.labelName()))
			}
			if settled++; settled >= archiveSettleTries {
				return checkOthers()
			}
		} else if settled >= 0 {
			if err := checkOthers(); err != nil {
				return err
			}
			return fmt.Errorf("%w: the message left the Inbox and then came back", bridge.ErrUnexpected)
		}
		if settled < 0 && try >= archiveCheckTries {
			if err := checkOthers(); err != nil {
				return err
			}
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

// ArchiveBatch implements bridge.BatchArchiver: it archives a verified batch of filed Gmail
// messages of one account in a single Message > Archive click in Mail's message viewer, then checks
// in the index that every message in the batch left the Inbox keeping its month label and that no
// other message left any Inbox.
//
// Any message sharing an Inbox conversation with a non-batch message is marked ErrBatchFallback so
// Organize by Conversation can never select a sibling; if the viewer is missing or the selection
// read-back does not match 1-to-1, nothing is clicked and the batch returns ErrBatchFallback so the
// caller falls back seamlessly to archiving one message at a time.
func (b *Bridge) ArchiveBatch(ctx context.Context, items []bridge.InboxCheck) (bridge.BatchArchiveResult, error) {
	res := bridge.BatchArchiveResult{ItemErrs: make([]error, len(items))}
	if len(items) == 0 {
		return res, nil
	}
	account := items[0].Ref.AccountRef
	if account == "" {
		return res, fmt.Errorf("%w: no account was given", bridge.ErrNotFound)
	}
	ix, err := b.index(ctx)
	if err != nil {
		return res, err
	}
	if !ix.schema.hasMessageIDHeader() || !ix.schema.hasLabels() {
		return res, fmt.Errorf("%w: this version of Mail does not keep what sully needs in its index to check an archive (Message-IDs and Gmail labels)", bridge.ErrUnsupported)
	}
	boxes, err := ix.mailboxes(ctx)
	if err != nil {
		return res, err
	}
	if _, gmail := moverFor(boxes, account).(gmailLabels); !gmail {
		return res, fmt.Errorf("%w: only Gmail accounts need the archive pass; a move in other accounts takes the message out of the Inbox already", bridge.ErrRefused)
	}
	var inbox int64
	byPath := map[string]int64{}
	for _, mb := range boxes {
		if mb.account != account {
			continue
		}
		if roleOfPath(mb.path) == bridge.RoleInbox {
			inbox = mb.rowid
		}
		byPath[mb.path] = mb.rowid
	}
	if inbox == 0 {
		for i := range items {
			res.ItemErrs[i] = fmt.Errorf("%w: the message is no longer in the Inbox", bridge.ErrNotFound)
		}
		return res, nil
	}

	type batchEntry struct {
		idx     int
		id      string
		label   string
		labelID int64
		rowID   int64
		rows    place
	}
	var pending []batchEntry
	var hintRows []int64
	for i, it := range items {
		if it.Ref.AccountRef != account {
			res.ItemErrs[i] = bridge.ErrBatchFallback
			continue
		}
		id := bridge.CleanMessageID(it.Ref.MessageID)
		if id == "" {
			res.ItemErrs[i] = fmt.Errorf("%w: the message has no Message-ID, so sully can't find it again safely and left it alone", bridge.ErrRefused)
			continue
		}
		if role := roleOfPath(it.Label); it.Label == "" || (role != bridge.RoleYearMonth && role != bridge.RoleOther) {
			res.ItemErrs[i] = fmt.Errorf("%w: %q is not a folder sully files into", bridge.ErrRefused, it.Label)
			continue
		}
		labelID := byPath[it.Label]
		if labelID == 0 {
			res.ItemErrs[i] = fmt.Errorf("%w: the message no longer has the label %s", bridge.ErrNotFound, folderWords(it.Label))
			continue
		}
		hint, _ := strconv.ParseInt(it.Ref.Ref, 10, 64)
		if hint > 0 {
			hintRows = append(hintRows, hint)
		}
		pending = append(pending, batchEntry{idx: i, id: id, label: it.Label, labelID: labelID, rowID: hint})
	}
	if len(pending) == 0 {
		return res, nil
	}

	// Look up all pending messages in the account (by Message-ID, so multi-copy detection is exact).
	whos := make([]who, len(pending))
	for i, p := range pending {
		whos[i] = who{messageID: p.id}
	}
	found, err := newFinder(ix, boxes, account).find(ctx, whos, hintRows)
	if err != nil {
		return res, err
	}

	var active []batchEntry
	seenRow := map[int64]bool{}
	for _, p := range pending {
		p.rows = found.place(who{messageID: p.id})
		inInbox := 0
		labelled := false
		var inboxRow int64
		for _, s := range p.rows {
			if s.in(inbox) {
				inInbox++
				inboxRow = s.rowid
			}
			if s.in(p.labelID) {
				labelled = true
			}
		}
		switch {
		case inInbox == 0:
			res.ItemErrs[p.idx] = fmt.Errorf("%w: the message is no longer in the Inbox", bridge.ErrNotFound)
		case !labelled:
			res.ItemErrs[p.idx] = fmt.Errorf("%w: the message no longer has the label %s", bridge.ErrNotFound, folderWords(p.label))
		case inInbox > 1:
			res.ItemErrs[p.idx] = fmt.Errorf("%w: the message is in the Inbox more than once, so sully can't tell which to archive and left it alone", bridge.ErrRefused)
		case seenRow[inboxRow]:
			res.ItemErrs[p.idx] = fmt.Errorf("%w: the message is no longer in the Inbox", bridge.ErrNotFound)
		default:
			seenRow[inboxRow] = true
			p.rowID = inboxRow
			active = append(active, p)
		}
	}
	if len(active) == 0 {
		return res, nil
	}

	before, err := snapshotInboxes(ctx, ix, boxes)
	if err != nil {
		return res, err
	}
	// Exclude any message that also shows in another account's Inbox.
	idsForOther := make([]string, len(active))
	for i, p := range active {
		idsForOther[i] = p.id
	}
	otherIDs, err := inOtherInboxes(ctx, ix, boxes, account, idsForOther, before)
	if err != nil {
		return res, err
	}
	filtered := active[:0]
	for _, p := range active {
		if otherIDs[p.id] {
			res.ItemErrs[p.idx] = fmt.Errorf("%w: the same message is in the Inbox of another account too, so sully left it alone to be safe", bridge.ErrRefused)
			continue
		}
		filtered = append(filtered, p)
	}
	active = filtered
	if len(active) == 0 {
		return res, nil
	}

	// Conversation-safety guard: exclude any message whose conversation has a non-batch sibling
	// currently in the Inbox, so Organize by Conversation can never expand selection onto it.
	if ix.schema.has("messages", "conversation_id") {
		batchRows := make([]int64, len(active))
		for i, p := range active {
			batchRows[i] = p.rowID
		}
		partial, err := partialInboxThreads(ctx, ix, inbox, batchRows)
		if err != nil {
			return res, err
		}
		safe := active[:0]
		for _, p := range active {
			if partial[p.rowID] {
				res.ItemErrs[p.idx] = bridge.ErrBatchFallback
				continue
			}
			safe = append(safe, p)
		}
		active = safe
	}
	if len(active) < 2 {
		for _, p := range active {
			res.ItemErrs[p.idx] = bridge.ErrBatchFallback
		}
		return res, nil
	}

	rowIDs := make([]int64, len(active))
	msgIDs := make([]string, len(active))
	var ownRows place
	for i, p := range active {
		rowIDs[i] = p.rowID
		msgIDs[i] = p.id
		ownRows = append(ownRows, p.rows...)
	}
	arg := struct {
		AccountID  string   `json:"accountId"`
		RowIDs     []int64  `json:"rowIds"`
		MessageIDs []string `json:"messageIds"`
		Timeout    int      `json:"timeout"`
	}{account, rowIDs, msgIDs, b.innerTimeoutSeconds()}
	var data struct {
		Clicked bool `json:"clicked"`
		Count   int  `json:"count"`
	}
	keep := context.WithoutCancel(ctx)
	if err := b.runScriptWithMail(ctx, scripts.ArchiveBatch, arg, &data); err != nil {
		if changed := b.archiveBatchChanged(keep, ix, boxes, account, inbox, rowIDs, ownRows, before); changed != nil {
			return res, fmt.Errorf("%w (and Mail reported: %v)", changed, err)
		}
		// Clean pre-click refusals in viewer mode (no viewer open, threaded selection mismatch,
		// or disabled menu on multi-selection) fall back safely to one-at-a-time window mode.
		if errors.Is(err, bridge.ErrBatchFallback) || errors.Is(err, bridge.ErrUnexpected) {
			for _, p := range active {
				res.ItemErrs[p.idx] = bridge.ErrBatchFallback
			}
			return res, nil
		}
		return res, err
	}
	if !data.Clicked {
		return res, fmt.Errorf("%w: Mail answered without saying it clicked Archive", bridge.ErrUnexpected)
	}
	clickedAt := time.Now()
	labelByRow := make(map[int64]int64, len(active))
	labelNameByRow := make(map[int64]string, len(active))
	for _, p := range active {
		labelByRow[p.rowID] = p.labelID
		labelNameByRow[p.rowID] = p.label
	}
	lag, err := b.archiveBatchChecked(keep, ix, boxes, account, inbox, rowIDs, labelByRow, labelNameByRow, ownRows, before, clickedAt)
	if err != nil {
		return res, err
	}
	res.Lag = lag
	return res, nil
}

// inOtherInboxes reports which Message-IDs show in the Inbox of any other account.
func inOtherInboxes(ctx context.Context, ix *index, boxes []mailbox, account string, ids []string, snap inboxSnapshot) (map[string]bool, error) {
	out := map[string]bool{}
	var others []int64
	for _, mb := range boxes {
		if mb.account != account {
			others = append(others, mb.rowid)
		}
	}
	if len(others) == 0 || len(ids) == 0 {
		return out, nil
	}
	params := make([]any, 0, len(ids)*2)
	for _, id := range ids {
		params = append(params, id, "<"+id+">")
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(params)), ",")
	//nolint:gosec // G202: intList writes whole numbers only; Message-IDs are parameters
	query := "SELECT m.ROWID, g.message_id_header FROM messages m JOIN message_global_data g ON m.global_message_id = g.ROWID" +
		" WHERE m.deleted = 0 AND m.mailbox IN (" + intList(others) + ") AND g.message_id_header IN (" + placeholders + ")"
	rows, err := ix.db.QueryContext(ctx, query, params...)
	if err != nil {
		return nil, fmt.Errorf("could not look the messages up in Mail's index: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var row int64
		var hdr sql.NullString
		if err := rows.Scan(&row, &hdr); err != nil {
			return nil, err
		}
		if _, ok := snap.rows[row]; ok && hdr.Valid {
			out[bridge.CleanMessageID(hdr.String)] = true
		}
	}
	return out, rows.Err()
}

// partialInboxThreads returns the subset of batchRows that share a non-zero conversation_id with
// another message currently in the Inbox that is NOT in batchRows.
func partialInboxThreads(ctx context.Context, ix *index, inbox int64, batchRows []int64) (map[int64]bool, error) {
	out := map[int64]bool{}
	if len(batchRows) == 0 {
		return out, nil
	}
	inBatch := make(map[int64]bool, len(batchRows))
	for _, r := range batchRows {
		inBatch[r] = true
	}
	//nolint:gosec // G202: intList writes whole numbers only
	rows, err := ix.db.QueryContext(ctx, "SELECT ROWID, conversation_id FROM messages WHERE ROWID IN ("+intList(batchRows)+") AND conversation_id > 0")
	if err != nil {
		return nil, fmt.Errorf("could not check conversations in Mail's index: %w", err)
	}
	convToRows := map[int64][]int64{}
	var convs []int64
	for rows.Next() {
		var r, c int64
		if err := rows.Scan(&r, &c); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if _, seen := convToRows[c]; !seen {
			convs = append(convs, c)
		}
		convToRows[c] = append(convToRows[c], r)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if len(convs) == 0 {
		return out, nil
	}
	// Find any message in those conversations that currently shows in INBOX.
	//nolint:gosec // G202: intList writes whole numbers only
	q := "SELECT m.ROWID, m.conversation_id FROM messages m WHERE m.deleted = 0 AND m.conversation_id IN (" + intList(convs) + ")" +
		" AND (m.mailbox = ? OR EXISTS (SELECT 1 FROM labels l WHERE l.message_id = m.ROWID AND l.mailbox_id = ?))"
	crows, err := ix.db.QueryContext(ctx, q, inbox, inbox)
	if err != nil {
		return nil, fmt.Errorf("could not check Inbox conversations in Mail's index: %w", err)
	}
	defer func() { _ = crows.Close() }()
	for crows.Next() {
		var r, c int64
		if err := crows.Scan(&r, &c); err != nil {
			return nil, err
		}
		if !inBatch[r] {
			for _, br := range convToRows[c] {
				out[br] = true
			}
		}
	}
	return out, crows.Err()
}

func (b *Bridge) archiveBatchChanged(ctx context.Context, ix *index, boxes []mailbox, account string, inbox int64, rowIDs []int64, ownRows place, before inboxSnapshot) error {
	found, err := newFinder(ix, boxes, account).find(ctx, nil, rowIDs)
	if err != nil {
		return fmt.Errorf("%w: sully could not read Mail's index to check what changed: %v", bridge.ErrUnexpected, err)
	}
	after, err := snapshotInboxes(ctx, ix, boxes)
	if err != nil {
		return fmt.Errorf("%w: sully could not read Mail's index to check what changed: %v", bridge.ErrUnexpected, err)
	}
	if gone := before.leftBesides(after, ownRows); len(gone) > 0 {
		return othersLeft(len(gone))
	}
	for _, r := range rowIDs {
		if s, ok := found.row(r); !ok || !s.in(inbox) {
			return fmt.Errorf("%w: a message left the Inbox although Mail reported a problem", bridge.ErrUnexpected)
		}
	}
	return nil
}

func (b *Bridge) archiveBatchChecked(ctx context.Context, ix *index, boxes []mailbox, account string, inbox int64, rowIDs []int64, labelByRow map[int64]int64, labelNameByRow map[int64]string, ownRows place, before inboxSnapshot, clickedAt time.Time) (time.Duration, error) {
	f := newFinder(ix, boxes, account)
	settled := -1
	var lag time.Duration
	checkOthers := func() error {
		after, err := snapshotInboxes(ctx, ix, boxes)
		if err != nil {
			return fmt.Errorf("%w: Mail took the click, but sully could not read Mail's index to check it: %v", bridge.ErrUnexpected, err)
		}
		if gone := before.leftBesides(after, ownRows); len(gone) > 0 {
			return othersLeft(len(gone))
		}
		return nil
	}
	for try := 1; ; try++ {
		found, err := f.find(ctx, nil, rowIDs)
		if err != nil {
			return 0, fmt.Errorf("%w: Mail took the click, but sully could not read Mail's index to check it: %v", bridge.ErrUnexpected, err)
		}
		stillInInbox := 0
		for _, r := range rowIDs {
			s, ok := found.row(r)
			if ok && s.in(inbox) {
				stillInInbox++
				continue
			}
			if !ok || !s.in(labelByRow[r]) {
				if err := checkOthers(); err != nil {
					return 0, err
				}
				return 0, fmt.Errorf("%w: a message left the Inbox but lost the label %s as well", bridge.ErrUnexpected, folderWords(labelNameByRow[r]))
			}
		}
		if stillInInbox == 0 {
			if settled < 0 {
				lag = time.Since(clickedAt)
			}
			if settled++; settled >= archiveSettleTries {
				return lag, checkOthers()
			}
		} else if settled >= 0 {
			if err := checkOthers(); err != nil {
				return 0, err
			}
			return 0, fmt.Errorf("%w: a message left the Inbox and then came back", bridge.ErrUnexpected)
		}
		if settled < 0 && try >= archiveCheckTries {
			if err := checkOthers(); err != nil {
				return 0, err
			}
			wait := time.Duration(archiveCheckTries) * b.moveCheckEvery
			return 0, fmt.Errorf("%w: Mail took the click on Archive, but after %s %d message(s) are still in the Inbox", bridge.ErrUnexpected, wait.Round(time.Second), stillInInbox)
		}
		if err := b.sleep(ctx, b.moveCheckEvery); err != nil {
			return 0, err
		}
	}
}

var (
	_ bridge.Archiver         = (*Bridge)(nil)
	_ bridge.BulkInboxChecker = (*Bridge)(nil)
	_ bridge.BatchArchiver    = (*Bridge)(nil)
)
