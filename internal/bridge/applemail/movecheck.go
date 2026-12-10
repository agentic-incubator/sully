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

	"github.com/agentic-incubator/sully/internal/bridge"
)

// ---- checking a move in Mail's index ----
//
// Mail answers "done" to a move it did not make, and does not say what number a moved message has
// now. Tested on a real Mac (macOS 27):
//
//   - Outlook over Exchange gives a moved message a new number (a new row in the index).
//   - Gmail only adds the destination label. The message stays in the folder it came from as well,
//     whichever way the script asks (Mail.move from the Inbox or from All Mail, setting its mailbox).
//
// So a move is not trusted until the index shows it: the message in the destination and gone from
// the source. The message is found again by its Message-ID (the index keeps the header), which also
// gives its new number, and a filing log entry whose number has gone stale (Exchange renumbered it)
// is found the same way before Mail is asked. The wait for Mail to write the index is bounded.
//
// UNVERIFIED: how long Mail takes to write a move into the index on a slow or large account; on the
// older layout without the Message-ID header (macOS 15), that a renumbered message keeps its
// global_message_id, which is what it is found by there.

// Defaults for the check after a move: about ten seconds in all.
const (
	defaultMoveCheckTries = 40
	defaultMoveCheckEvery = 250 * time.Millisecond
	// gmailSettleTries is how many checks a Gmail message may show in both folders before sully
	// decides the move only added a label (about one second with the defaults).
	gmailSettleTries = 4
)

// ErrLabelledNotMoved means Gmail added the destination label but the message is still in the
// folder it came from: Mail can add a Gmail label but has not taken the old one off. It is also a
// bridge.ErrCopiedNotMoved: the message shows in both folders and asking again changes nothing.
var ErrLabelledNotMoved = errors.New("labelled but not moved")

// labelledError is ErrLabelledNotMoved for one message, in words.
type labelledError struct{ source, destination string }

func (e *labelledError) Error() string {
	return fmt.Sprintf("labelled %s but still in %s: Gmail shows the message in both, because Mail can add a Gmail label but did not take the old one off",
		folderWords(e.destination), folderWords(e.source))
}

func (e *labelledError) Is(target error) bool {
	return target == ErrLabelledNotMoved || target == bridge.ErrCopiedNotMoved
}

// folderWords names a folder for a person: "the Inbox", or its path in quotes.
func folderWords(path string) string {
	if roleOfPath(path) == bridge.RoleInbox {
		return "the Inbox"
	}
	return strconv.Quote(path)
}

// mover is how one kind of account moves messages in Mail. A later way of moving Gmail mail plugs
// in here: everything around it (finding the message, checking the index, the bounded wait) stays.
type mover interface {
	// move asks Mail to move messages, by number, from source to destination: one script run. It
	// returns one error (or nil, for "Mail says done") per number, in order.
	move(ctx context.Context, b *Bridge, account, source, destination string, ids []int64) ([]error, error)
	// inBoth is the error for a message Mail shows in both folders after the move.
	inBoth(source, destination string) error
	// askWhenInBoth says whether to ask Mail to move a message that already shows in both folders.
	askWhenInBoth() bool
	// settleTries is how many checks a message may show in both folders before that is final.
	settleTries(tries int) int
}

// plainMove is every account but Gmail: a moved message must leave the source.
type plainMove struct{}

func (plainMove) move(ctx context.Context, b *Bridge, account, source, destination string, ids []int64) ([]error, error) {
	return b.moveBatch(ctx, account, source, destination, ids)
}

func (plainMove) inBoth(source, destination string) error {
	return fmt.Errorf("%w: Mail put it in %s but it is still in %s too", bridge.ErrCopiedNotMoved, folderWords(destination), folderWords(source))
}

func (plainMove) askWhenInBoth() bool { return true }

func (plainMove) settleTries(tries int) int { return tries }

// gmailLabels is Gmail through Mail's scripting as it works today: the move adds the destination
// label and leaves the source label, so the message shows in both. sully reports that plainly and
// does not ask again for a message that already shows in both.
type gmailLabels struct{}

func (gmailLabels) move(ctx context.Context, b *Bridge, account, source, destination string, ids []int64) ([]error, error) {
	return b.moveBatch(ctx, account, source, destination, ids)
}

func (gmailLabels) inBoth(source, destination string) error {
	return &labelledError{source: source, destination: destination}
}

func (gmailLabels) askWhenInBoth() bool { return false }

func (gmailLabels) settleTries(tries int) int { return min(tries, gmailSettleTries) }

// moverFor picks the way to move mail for an account: Gmail when it has Gmail's own folders.
func moverFor(boxes []mailbox, account string) mover {
	for _, mb := range boxes {
		if mb.account != account {
			continue
		}
		if lower := strings.ToLower(mb.path); strings.HasPrefix(lower, "[gmail]/") || strings.HasPrefix(lower, "[google mail]/") {
			return gmailLabels{}
		}
	}
	return plainMove{}
}

// who is how one message is found in the index: by its Message-ID, by the global message number
// its row had, or (when neither is known) not at all. Both are kept when both are known: a message
// whose header Mail did not record is still found by its global number.
type who struct {
	messageID string
	global    int64
}

func (w who) known() bool { return w.messageID != "" || w.global != 0 }

// spot is one row of the index that holds a message: the row, the folder it is stored in, and its
// Gmail labels.
type spot struct {
	rowid    int64
	physical int64
	labels   []int64
}

// in reports whether the row shows in a folder.
func (s spot) in(box int64) bool {
	return box != 0 && (s.physical == box || slices.Contains(s.labels, box))
}

// place is everywhere a message is in one account, lowest row first.
type place []spot

// in reports whether the message shows in a folder, and by which row.
func (p place) in(box int64) (int64, bool) {
	for _, s := range p {
		if s.in(box) {
			return s.rowid, true
		}
	}
	return 0, false
}

// lookup is what one look in the index found: rows by Message-ID, by global number and by row.
type lookup struct {
	byID     map[string][]spot
	byGlobal map[int64][]spot
	byRow    map[int64]spot
}

// place returns every row that holds the message, by either of the ways it is known.
func (l lookup) place(w who) place {
	var p place
	add := func(ss []spot) {
		for _, s := range ss {
			if !slices.ContainsFunc(p, func(have spot) bool { return have.rowid == s.rowid }) {
				p = append(p, s)
			}
		}
	}
	if w.messageID != "" {
		add(l.byID[w.messageID])
	}
	if w.global != 0 {
		add(l.byGlobal[w.global])
	}
	slices.SortFunc(p, func(a, b spot) int { return int(a.rowid - b.rowid) })
	return p
}

// row returns a row of the index, when it is still there.
func (l lookup) row(rowid int64) (spot, bool) {
	if rowid <= 0 {
		return spot{}, false
	}
	s, ok := l.byRow[rowid]
	return s, ok
}

// finder looks messages up in one account of the index.
type finder struct {
	ix      *index
	account string
	boxes   []int64 // the account's folders
}

// folderRow returns the index number of a folder of the account, or 0 when Mail has not listed it.
func (ix *index) folderRow(ctx context.Context, account, path string) (int64, []mailbox, error) {
	boxes, err := ix.mailboxes(ctx)
	if err != nil {
		return 0, nil, err
	}
	for _, mb := range boxes {
		if mb.account == account && mb.path == path {
			return mb.rowid, boxes, nil
		}
	}
	return 0, boxes, nil
}

func newFinder(ix *index, boxes []mailbox, account string) finder {
	f := finder{ix: ix, account: account}
	for _, mb := range boxes {
		if mb.account == account {
			f.boxes = append(f.boxes, mb.rowid)
		}
	}
	return f
}

// whoOf works out how to find each message again: its Message-ID when the index keeps the header,
// and the global number of the row it has now.
func (f finder) whoOf(ctx context.Context, refs []bridge.MessageRef, ids []int64) ([]who, error) {
	out := make([]who, len(refs))
	byHeader := f.ix.schema.hasMessageIDHeader()
	var rows []int64
	for i, r := range refs {
		if id := bridge.CleanMessageID(r.MessageID); byHeader && id != "" {
			out[i].messageID = id
		}
		if ids[i] > 0 {
			rows = append(rows, ids[i])
		}
	}
	if len(rows) == 0 || !f.ix.schema.has("messages", "global_message_id") {
		return out, nil
	}
	//nolint:gosec // G202: intList writes whole numbers only
	res, err := f.ix.db.QueryContext(ctx, "SELECT ROWID, global_message_id FROM messages WHERE deleted = 0 AND ROWID IN ("+intList(rows)+")")
	if err != nil {
		return nil, fmt.Errorf("could not read messages from Mail's index: %w", err)
	}
	defer func() { _ = res.Close() }()
	globals := map[int64]int64{}
	for res.Next() {
		var row int64
		var global sql.NullInt64
		if err := res.Scan(&row, &global); err != nil {
			return nil, err
		}
		globals[row] = global.Int64
	}
	if err := res.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		out[i].global = globals[ids[i]]
	}
	return out, nil
}

// find looks up where each message is now, and the given rows of the index.
func (f finder) find(ctx context.Context, whos []who, rowids []int64) (lookup, error) {
	out := lookup{byID: map[string][]spot{}, byGlobal: map[int64][]spot{}, byRow: map[int64]spot{}}
	var headers []any
	var globals, rows []int64
	for _, w := range whos {
		if w.messageID != "" {
			// Mail stores the header value with its angle brackets; allow for either.
			headers = append(headers, w.messageID, "<"+w.messageID+">")
		}
		if w.global != 0 {
			globals = append(globals, w.global)
		}
	}
	for _, r := range rowids {
		if r > 0 {
			rows = append(rows, r)
		}
	}
	if len(headers) == 0 && len(globals) == 0 && len(rows) == 0 {
		return out, nil
	}
	cols, join := "m.ROWID, m.mailbox, NULL, m.global_message_id", ""
	if f.ix.schema.hasMessageIDHeader() {
		cols = "m.ROWID, m.mailbox, g.message_id_header, m.global_message_id"
		join = " LEFT JOIN message_global_data g ON m.global_message_id = g.ROWID"
	}
	type found struct {
		who
		spot
	}
	// Run each lookup predicate as its own query so SQLite uses PRIMARY KEY for ROWID and
	// messages_global_message_id_mailbox_index for global_message_id, instead of forcing a full
	// messages_deleted_index scan from an OR across LEFT JOIN message_global_data.
	seenRow := map[int64]bool{}
	var hits []found
	runQuery := func(clause string, args ...any) error {
		//nolint:gosec // G202: fixed column names, whole numbers from intList, every text value a parameter
		query := "SELECT " + cols + " FROM messages m" + join +
			" WHERE m.deleted = 0 AND m.mailbox IN (" + intList(f.boxes) + ") AND " + clause + " ORDER BY m.ROWID"
		res, err := f.ix.db.QueryContext(ctx, query, args...)
		if err != nil {
			return fmt.Errorf("could not look messages up in Mail's index: %w", err)
		}
		for res.Next() {
			var (
				r      found
				header sql.NullString
				global sql.NullInt64
			)
			if err := res.Scan(&r.rowid, &r.physical, &header, &global); err != nil {
				_ = res.Close()
				return err
			}
			if seenRow[r.rowid] {
				continue
			}
			seenRow[r.rowid] = true
			if header.Valid {
				r.messageID = bridge.CleanMessageID(header.String)
			}
			r.global = global.Int64
			hits = append(hits, r)
		}
		return res.Close()
	}
	if len(rows) > 0 {
		if err := runQuery("m.ROWID IN (" + intList(rows) + ")"); err != nil {
			return out, err
		}
	}
	if len(globals) > 0 {
		if err := runQuery("m.global_message_id IN (" + intList(globals) + ")"); err != nil {
			return out, err
		}
	}
	if len(headers) > 0 {
		if err := runQuery("g.message_id_header IN ("+strings.TrimSuffix(strings.Repeat("?,", len(headers)), ",")+")", headers...); err != nil {
			return out, err
		}
	}
	slices.SortFunc(hits, func(a, b found) int { return int(a.rowid - b.rowid) })
	if len(hits) > 0 && f.ix.schema.hasLabels() {
		ids := make([]int64, len(hits))
		at := map[int64]int{}
		for i, r := range hits {
			ids[i] = r.rowid
			at[r.rowid] = i
		}
		//nolint:gosec // G202: intList writes whole numbers only
		lres, err := f.ix.db.QueryContext(ctx, "SELECT message_id, mailbox_id FROM labels WHERE message_id IN ("+intList(ids)+")")
		if err != nil {
			return out, fmt.Errorf("could not read labels from Mail's index: %w", err)
		}
		for lres.Next() {
			var msg, box int64
			if err := lres.Scan(&msg, &box); err != nil {
				_ = lres.Close()
				return out, err
			}
			if i, ok := at[msg]; ok {
				hits[i].labels = append(hits[i].labels, box)
			}
		}
		if err := lres.Close(); err != nil {
			return out, err
		}
	}
	for _, r := range hits {
		out.byRow[r.rowid] = r.spot
		if r.messageID != "" {
			out.byID[r.messageID] = append(out.byID[r.messageID], r.spot)
		}
		if r.global != 0 {
			out.byGlobal[r.global] = append(out.byGlobal[r.global], r.spot)
		}
	}
	return out, nil
}

// moved is what became of one message of a checked move.
type moved struct {
	newRef string
	err    error
}

// moveChecked moves one batch of messages from source to destination and checks each move in the
// index. The returned error means Mail was not asked or did not answer: it is the error for every
// message of the batch.
//
// Each message is followed by its own row while it has one: the row the ref names, when it is still
// in the source. A message is found by Message-ID (or global number) only when that row is gone. So
// two copies of one message (mail to yourself, in the Inbox and in Sent) are kept apart: a copy has
// left when its own row has, and has arrived when its row shows in the destination or a row that
// was not there before the move does.
func (b *Bridge) moveChecked(ctx context.Context, account, source, destination string, refs []bridge.MessageRef, ids []int64) ([]moved, error) {
	out := make([]moved, len(ids))
	ix, err := b.index(ctx)
	if err != nil {
		return nil, err
	}
	src, boxes, err := ix.folderRow(ctx, account, source)
	if err != nil {
		return nil, err
	}
	dst, _, _ := ix.folderRow(ctx, account, destination)
	how := moverFor(boxes, account)
	look := newFinder(ix, boxes, account)
	whos, err := look.whoOf(ctx, refs, ids)
	if err != nil {
		return nil, err
	}
	before, err := look.find(ctx, whos, ids)
	if err != nil {
		return nil, err
	}

	// Before asking Mail: find each message where it is now. A message already in the destination and
	// gone from the source needs nothing (Mail was slow to show an earlier move). A stale number from
	// the filing log is replaced by the one the message has now.
	var send []int64
	var sent []int
	row := make([]int64, len(ids)) // the row each message was sent as
	asked := map[int64]bool{}
	ask := func(k int, r int64) {
		if asked[r] {
			out[k].err = fmt.Errorf("%w: Mail no longer has this message in %s", bridge.ErrNotFound, folderWords(source))
			return
		}
		asked[r] = true
		row[k] = r
		send, sent = append(send, r), append(sent, k)
	}
	for k := range ids {
		if s, ok := before.row(ids[k]); ok && s.in(src) {
			// The ref's own row is still in the source: that is the message.
			if s.in(dst) && !how.askWhenInBoth() {
				out[k].err = how.inBoth(source, destination)
				continue
			}
			ask(k, ids[k])
			continue
		} else if ok && s.in(dst) {
			// Its own row is already in the destination: an earlier move that Mail was slow to show.
			out[k].newRef = strconv.FormatInt(ids[k], 10)
			continue
		}
		p := before.place(whos[k])
		srcRow, inSrc := p.in(src)
		dstRow, inDst := p.in(dst)
		switch {
		case inDst && !inSrc:
			out[k].newRef = strconv.FormatInt(dstRow, 10)
		case inDst && inSrc && !how.askWhenInBoth():
			out[k].err = how.inBoth(source, destination)
		case inSrc:
			ask(k, srcRow)
		case whos[k].known() || ids[k] <= 0:
			out[k].err = fmt.Errorf("%w: Mail no longer has this message in %s", bridge.ErrNotFound, folderWords(source))
		default:
			ask(k, ids[k]) // nothing to look it up by: Mail answers
		}
	}
	if len(send) == 0 {
		return out, nil
	}
	// The rows each message already had in the destination: a row there after the move that is not
	// one of these is where the message arrived.
	there := make([][]int64, len(ids))
	for _, k := range sent {
		for _, s := range before.place(whos[k]) {
			if s.in(dst) {
				there[k] = append(there[k], s.rowid)
			}
		}
	}
	answers, err := how.move(ctx, b, account, source, destination, send)
	if err != nil {
		return nil, err
	}

	// After: wait, a bounded number of checks, until the index shows each message in the
	// destination and gone from the source.
	var pending []int
	for j, k := range sent {
		switch {
		case answers[j] != nil:
			out[k].err = answers[j]
		case !whos[k].known():
			// UNVERIFIED: nothing to find this message by (an older index layout with no global number);
			// Mail's word is all there is.
		default:
			pending = append(pending, k)
		}
	}
	keep := context.WithoutCancel(ctx) // a move Mail made is always checked
	type seen struct{ inSrc, inDst bool }
	last := map[int]seen{}
	taken := map[int64]bool{} // destination rows already given to a message of this batch
	for try := 1; len(pending) > 0; try++ {
		if dst == 0 {
			dst, _, _ = ix.folderRow(keep, account, destination)
		}
		rows := make([]int64, len(pending))
		for i, k := range pending {
			rows[i] = row[k]
		}
		// On Gmail, moves only add a label and never renumber a row: polling by ROWID alone uses
		// PRIMARY KEY (<0.2ms) instead of scanning message_global_data on every 250ms tick.
		var pollWhos []who
		if _, isGmail := how.(gmailLabels); !isGmail {
			pollWhos = whosOf(whos, pending)
		}
		after, err := look.find(keep, pollWhos, rows)
		if err != nil {
			for _, k := range pending {
				out[k].err = fmt.Errorf("not checked: Mail said the move was done, but sully could not read Mail's index to see: %w", err)
			}
			return out, nil
		}
		var still []int
		for _, k := range pending {
			s, live := after.row(row[k])
			inSrc := live && s.in(src)
			var arrived int64
			if live && s.in(dst) {
				arrived = row[k]
			} else {
				for _, n := range after.place(whos[k]) {
					if n.in(dst) && !slices.Contains(there[k], n.rowid) && !taken[n.rowid] {
						arrived = n.rowid
						break
					}
				}
			}
			inDst := arrived != 0
			last[k] = seen{inSrc, inDst}
			switch {
			case inDst && !inSrc:
				taken[arrived] = true
				out[k].newRef = strconv.FormatInt(arrived, 10)
			case inDst && inSrc && try >= how.settleTries(b.moveCheckTries):
				out[k].err = how.inBoth(source, destination)
			default:
				still = append(still, k)
			}
		}
		pending = still
		if len(pending) == 0 || try >= b.moveCheckTries || ctx.Err() != nil {
			break
		}
		if err := b.sleep(ctx, b.moveCheckEvery); err != nil {
			break
		}
	}
	for _, k := range pending {
		switch s := last[k]; {
		case s.inSrc && s.inDst:
			out[k].err = how.inBoth(source, destination)
		case s.inSrc:
			out[k].err = fmt.Errorf("not moved: Mail said the move was done, but the message is still in %s", folderWords(source))
		default:
			out[k].err = fmt.Errorf("not seen yet: Mail said the move was done, but the message does not show in %s yet; sully looks again next time", folderWords(destination))
		}
	}
	return out, nil
}

func whosOf(whos []who, at []int) []who {
	out := make([]who, len(at))
	for i, k := range at {
		out[i] = whos[k]
	}
	return out
}
