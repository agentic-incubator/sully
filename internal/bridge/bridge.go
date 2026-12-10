// Package bridge is the one door between sully and a mail client (Apple Mail or Thunderbird).
//
// sully never signs in to a mail server. The client holds the sign-in, keeps the local copy and syncs
// with Gmail or Outlook. A bridge reads that local copy (Source) and asks the client to make the two
// changes filing needs: create a month folder and move a message into it (Organizer). One more change
// sits apart from those, in Archiver: on Gmail, take a message sully filed out of the Inbox. Only the
// archive pass asks for it, and only when the person turned it on.
//
// There is deliberately no method here to send, reply, forward, delete, flag, mark read or change
// labels in any other way. Do not add one: see AGENTS.md.
package bridge

import (
	"context"
	"errors"
	"time"
)

// Clients sully can work through.
const (
	ClientAppleMail   = "applemail"
	ClientThunderbird = "thunderbird"
)

// Providers sully supports. Anything else is reported as ProviderOther and left alone.
const (
	ProviderGmail   = "gmail"
	ProviderOutlook = "outlook"
	ProviderOther   = "other"
)

// Folder roles. RoleYearMonth marks a folder sully filed into (path "2026/12").
const (
	RoleInbox     = "inbox"
	RoleSent      = "sent"
	RoleDrafts    = "drafts"
	RoleTrash     = "trash"
	RoleJunk      = "junk"
	RoleArchive   = "archive"
	RoleAll       = "all" // Gmail's All Mail
	RoleYearMonth = "year_month"
	RoleOther     = "other"
)

// Errors every bridge reports the same way, so callers can tell the person what to do.
var (
	// ErrClientNotRunning means the mail client must be open for this call (moves, folder creation).
	ErrClientNotRunning = errors.New("the mail client is not running")
	// ErrPermission means the OS or the client refused access (Full Disk Access, Automation, add-on missing).
	ErrPermission = errors.New("permission needed")
	// ErrNotFound means the account, folder or message is not in the client's local copy.
	ErrNotFound = errors.New("not found in the mail client")
	// ErrBodyNotLocal means the client has not downloaded this message's body.
	ErrBodyNotLocal = errors.New("the message body is not downloaded")
	// ErrUnsupported means this bridge cannot do this on this computer (for example Apple Mail on Linux).
	// It does not say whether asking again later could work: a missing piece may be put right.
	ErrUnsupported = errors.New("not supported by this mail client here")
	// ErrRefused means the bridge's own fixed rules refuse this request (for example a move into
	// Trash). The same request is refused every time, so a caller asks once and not again.
	ErrRefused = errors.New("refused by the rules for this mail client")
	// ErrCopiedNotMoved means the client copied a message instead of moving it, so it is now in both
	// folders. Asking again could leave another copy, so a caller asks once and not again.
	ErrCopiedNotMoved = errors.New("the message was copied instead of moved")
	// ErrUnexpected means the mail client did not do what it was asked, or did more, in a way that
	// could touch other mail. A caller stops at once and asks for nothing more in that run.
	ErrUnexpected = errors.New("the mail app did something unexpected")
	// ErrBatchFallback means a batch archive could not verify a clean selection in the mail client
	// (no viewer window open, threaded conversation with non-batch siblings, or selection mismatch),
	// so nothing was clicked and the caller should fall back to archiving one message at a time.
	ErrBatchFallback = errors.New("batch archive fell back to one message at a time")
)

// Account is one mail account as the client knows it.
type Account struct {
	Ref      string // the client's own id for the account (Apple Mail account UUID, Thunderbird account id)
	Client   string // ClientAppleMail or ClientThunderbird
	Provider string // ProviderGmail, ProviderOutlook or ProviderOther
	Email    string // primary address, lowercase
	Name     string // the name the client shows
}

// Folder is one mailbox. Path uses "/" between levels whatever the client or server uses: "INBOX",
// "2026/12", "[Gmail]/Sent Mail".
type Folder struct {
	AccountRef string
	Ref        string // the client's own id for the folder (Apple Mail mailbox URL, Thunderbird folder id)
	Path       string
	Role       string // one of the Role constants
}

// Address is a name and an email address from a header. Email is lowercase.
type Address struct {
	Name  string
	Email string
}

// Attachment describes a file on a message. The contents are never read into sully's index.
type Attachment struct {
	Part     string // MIME part number, if the client gives one
	Filename string
	MIMEType string
	Size     int64
	Inline   bool
}

// Message is the metadata of one message. It never carries body text.
type Message struct {
	AccountRef string
	FolderRef  string
	Ref        string // the client's own id for the message in that folder; may change when it moves
	MessageID  string // RFC 5322 Message-ID without the angle brackets; the stable key

	ProviderThreadID string // Gmail thread id or Outlook conversation id, when the client exposes it
	ProviderMsgID    string // Gmail message id, when the client exposes it
	InReplyTo        string // Message-ID without brackets
	References       []string

	Date     time.Time // Date header
	Received time.Time // when the client received it; falls back to Date
	Subject  string
	From     Address
	Sender   *Address
	To       []Address
	Cc       []Address
	Bcc      []Address
	ReplyTo  []Address
	Size     int64

	Seen     bool
	Answered bool
	Flagged  bool

	ListID              string
	ListUnsubscribe     string
	ListUnsubscribePost bool
	Precedence          string
	AutoSubmitted       string

	Labels      []string // Gmail labels or Outlook categories, when the client exposes them
	Attachments []Attachment
}

// MessageRef points at one message in the client.
type MessageRef struct {
	AccountRef string
	FolderRef  string
	Ref        string
	MessageID  string
}

// RefOf returns the reference for a message.
func RefOf(m Message) MessageRef {
	return MessageRef{AccountRef: m.AccountRef, FolderRef: m.FolderRef, Ref: m.Ref, MessageID: m.MessageID}
}

// Body is the readable text of one message, held in memory only. Callers must not write it to disk.
type Body struct {
	Text      string   // plain text; HTML mail is converted
	Links     []string // every URL found in the message, for the link guard
	Truncated bool     // the text was cut at the caller's limit
}

// ListQuery asks for message metadata. FolderRef "" means every folder of the account. Cursor "" starts
// from the beginning; pass Page.Next to continue or to ask later for what arrived since.
// KnownThrough, when set during a folder refresh, is the account's saved cursor up to which the caller
// already recorded immutable headers; a bridge may skip reading per-message files on disk for messages
// at or before KnownThrough whose Message-ID is already in its index.
type ListQuery struct {
	AccountRef   string
	FolderRef    string
	Cursor       string
	Limit        int // 0 lets the bridge choose
	KnownThrough string
}

// Page is one batch of messages, oldest first. Next is the cursor for the following call; it is also the
// cursor to keep for "what is new since". Done is true when nothing more is waiting right now.
type Page struct {
	Messages []Message
	Next     string
	Done     bool
}

// Source reads the client's local copy. Nothing in it changes anything.
type Source interface {
	// Client returns ClientAppleMail or ClientThunderbird.
	Client() string
	// Accounts lists the accounts the client is signed in to.
	Accounts(ctx context.Context) ([]Account, error)
	// Folders lists the folders of one account.
	Folders(ctx context.Context, accountRef string) ([]Folder, error)
	// Messages lists metadata, oldest first, after the cursor.
	Messages(ctx context.Context, q ListQuery) (Page, error)
	// Body reads one message's text from the local copy, cut to maxChars (0 = no limit).
	Body(ctx context.Context, ref MessageRef, maxChars int) (Body, error)
	// ClientLink returns a link that opens the message in the desktop client.
	ClientLink(messageID string) string
}

// LocalReader is implemented by bridges that can read a message's text from the files on this computer
// alone, without asking the mail client to fetch it from the server. Search by meaning uses it for its
// bulk work: asking the client message by message is slow (up to a minute each for Apple Mail) and makes
// it download mail. LocalBody answers ErrBodyNotLocal when the text is not on this computer.
type LocalReader interface {
	LocalBody(ctx context.Context, ref MessageRef, maxChars int) (Body, error)
}

// TextState says whether a message's text is on this computer.
type TextState int

const (
	TextUnknown    TextState = iota // the bridge cannot tell
	TextOnComputer                  // the text (or a message with none) is on this computer
	TextNotLocal                    // only the headers are: the client has not downloaded the text
)

// TextChecker is implemented by bridges that can tell, from the files on this computer alone, whether a
// message's text has been downloaded. It never asks the mail client and never returns the text.
type TextChecker interface {
	TextState(ctx context.Context, ref MessageRef) (TextState, error)
}

// Notifier is implemented by bridges that hear about new mail at once (Thunderbird). The watcher polls
// right away when a value arrives instead of waiting for its next check.
type Notifier interface {
	NewMail(ctx context.Context) <-chan struct{}
}

// MoveResult reports what happened to one message of a Move.
type MoveResult struct {
	Ref    MessageRef
	NewRef string // the client's id for the message in its new folder, when known
	Err    error  // nil when the client accepted the move
}

// Organizer asks the client to make filing's only two changes (Archiver is the one other change). The client then syncs them to the server.
type Organizer interface {
	// EnsureFolder returns the folder at path in the account, creating each missing level.
	EnsureFolder(ctx context.Context, accountRef, path string) (Folder, error)
	// Move moves messages of one account into a folder. It returns one result per message, in order.
	// A non-nil error means nothing could be attempted (client closed, permission refused).
	Move(ctx context.Context, refs []MessageRef, to Folder) ([]MoveResult, error)
}

// Archiver is implemented by a bridge that can take a Gmail message sully filed out of the Inbox.
//
// On Gmail, a filed message is only labelled: the client's scripting can add a label but not take the
// Inbox one off, so the message shows in the Inbox and in its month folder. Archive asks the client's
// own Archive command to take it out of the Inbox, keeping the month label. It is the one change sully
// makes beyond the two in Organizer, so it is kept out of Organizer: the filer never has it, no tool
// the model gets can reach it, and only the archive pass (`sully archive`) calls it, one message at a
// time, when the person turned it on.
type Archiver interface {
	// InboxWithLabel reports, changing nothing, whether a message is still in its Gmail account's
	// Inbox and also carries the label of the folder sully filed it into. An account that is not
	// Gmail gives ErrRefused.
	InboxWithLabel(ctx context.Context, ref MessageRef, label string) (bool, error)
	// Archive takes that one message out of the Inbox, keeping the label, then checks that it happened
	// and that no other mail changed. ErrNotFound means the message is no longer there to archive
	// (nothing was asked); ErrRefused means it was left alone on purpose (nothing was asked). Any other
	// error, ErrUnexpected above all, means the caller must stop.
	Archive(ctx context.Context, ref MessageRef, label string) error
	// ArchiveAccess checks, changing nothing, that the computer lets sully use the client's Archive
	// command. nil means it does.
	ArchiveAccess(ctx context.Context) error
}

// InboxCheck is one message to look for in a Gmail Inbox with its month label.
type InboxCheck struct {
	Ref   MessageRef
	Label string
}

// BulkInboxChecker is an optional fast path on an Archiver: it checks many messages in one look at
// the mail client's index instead of one by one. Items from non-Gmail accounts or without a usable
// Message-ID or folder are reported as false rather than failing the whole batch.
type BulkInboxChecker interface {
	InboxWithLabels(ctx context.Context, items []InboxCheck) ([]bool, error)
}

// BatchArchiveResult reports what happened to one batch of Gmail messages in ArchiveBatch.
type BatchArchiveResult struct {
	// ItemErrs is aligned with items: nil means archived, ErrNotFound/ErrRefused means left alone,
	// ErrBatchFallback means excluded from the batch so the caller should archive it one at a time.
	ItemErrs []error
	// Lag is how long the mail client's index took to reflect the archive (for adaptive pacing).
	Lag time.Duration
}

// BatchArchiver is an optional fast path on an Archiver: it archives many filed Gmail messages of
// one account in one verified Message > Archive click, falling back cleanly when a clean selection
// cannot be verified.
type BatchArchiver interface {
	ArchiveBatch(ctx context.Context, items []InboxCheck) (BatchArchiveResult, error)
}

// Check is one line of `sully doctor` for a bridge.
type Check struct {
	Name   string
	OK     bool
	Detail string // what was found
	Fix    string // what the person can do, when OK is false
}

// Doctor is implemented by bridges that can check their own permissions and versions.
type Doctor interface {
	Doctor(ctx context.Context) []Check
}

// Bridge is everything a mail client offers sully.
type Bridge interface {
	Source
	Organizer
}
