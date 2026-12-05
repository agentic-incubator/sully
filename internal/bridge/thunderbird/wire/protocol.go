package wire

import (
	"encoding/json"
	"slices"
)

// Protocol is the version sully and the add-on must agree on (PROTOCOL in rules.js).
const Protocol = 1

// The eight requests. There are no others, and the host and the add-on each refuse anything else.
const (
	OpPing         = "ping"
	OpAccounts     = "accounts"
	OpFolders      = "folders"
	OpList         = "list"
	OpGet          = "get"
	OpBody         = "body"
	OpEnsureFolder = "ensure_folder"
	OpMove         = "move"
)

// Ops lists every request sully may make, in the order rules.js lists them. Only the last two
// change anything in Thunderbird.
var Ops = []string{OpPing, OpAccounts, OpFolders, OpList, OpGet, OpBody, OpEnsureFolder, OpMove}

// KnownOp reports whether op is one of the eight requests.
func KnownOp(op string) bool { return slices.Contains(Ops, op) }

// The two things the add-on tells sully without being asked.
const (
	EventNewMail = "new_mail"
	EventMoved   = "moved"
)

// KnownEvent reports whether name is an event sully passes on.
func KnownEvent(name string) bool { return name == EventNewMail || name == EventMoved }

// Error codes a reply may carry (CODES in rules.js).
const (
	CodeBadRequest   = "bad_request"
	CodeUnknownOp    = "unknown_op"
	CodeRefused      = "refused"
	CodeNotFound     = "not_found"
	CodeBodyNotLocal = "body_not_local"
	CodeTooLarge     = "too_large"
	CodeFailed       = "failed"
)

// What can go wrong for one message of a move.
const (
	MoveNotFound       = "not_found"
	MoveCopiedNotMoved = "copied_not_moved"
	MoveNotMoved       = "not_moved"
	MoveUnconfirmed    = "unconfirmed"
)

// Limits, equal to the ones in rules.js.
const (
	MaxMove      = 500
	MaxLimit     = 1000
	DefaultLimit = 200
	MaxPath      = 512
	MaxLevels    = 6
	MaxID        = 1000
	MaxAccount   = 200
)

// Request is one question from sully.
type Request struct {
	ID   uint64          `json:"id"`
	Op   string          `json:"op"`
	Args json.RawMessage `json:"args,omitempty"`
}

// Error is why a request failed.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Message }

// Reply answers the request with the same ID.
type Reply struct {
	ID     uint64          `json:"id"`
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *Error          `json:"error,omitempty"`
}

// Event is something the add-on tells sully without being asked. It never carries mail text.
type Event struct {
	Event string          `json:"event"`
	Data  json.RawMessage `json:"data,omitempty"`
}

// Envelope is any frame: a request, a reply or an event. ID is nil for an event.
type Envelope struct {
	ID     *uint64         `json:"id,omitempty"`
	Op     string          `json:"op,omitempty"`
	Args   json.RawMessage `json:"args,omitempty"`
	OK     bool            `json:"ok,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *Error          `json:"error,omitempty"`
	Event  string          `json:"event,omitempty"`
	Data   json.RawMessage `json:"data,omitempty"`
}

// PingResult answers "ping".
type PingResult struct {
	Protocol   int    `json:"protocol"`
	Addon      string `json:"addon"`
	App        string `json:"app"`
	AppVersion string `json:"app_version"`
}

// Account is one account as Thunderbird describes it. Top holds the paths of its top-level folders.
type Account struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Type   string   `json:"type"`
	Emails []string `json:"emails"`
	Top    []string `json:"top"`
}

// AccountsResult answers "accounts".
type AccountsResult struct {
	Accounts []Account `json:"accounts"`
}

// Folder is one folder. Path has no leading slash. Special holds Thunderbird's "specialUse" words:
// inbox, sent, drafts, trash, junk, archives, templates, outbox.
type Folder struct {
	Path    string   `json:"path"`
	Name    string   `json:"name"`
	Special []string `json:"special"`
}

// FoldersArgs asks for the folders of one account.
type FoldersArgs struct {
	Account string `json:"account"`
}

// FoldersResult answers "folders".
type FoldersResult struct {
	Folders []Folder `json:"folders"`
}

// Message is the details of one message. It never carries body text. ID is the Message-ID header
// without angle brackets; Date is in milliseconds since 1970.
type Message struct {
	ID      string   `json:"id"`
	Date    int64    `json:"date"`
	Author  string   `json:"author"`
	To      []string `json:"to"`
	Cc      []string `json:"cc"`
	Bcc     []string `json:"bcc"`
	Subject string   `json:"subject"`
	Read    bool     `json:"read"`
	Flagged bool     `json:"flagged"`
	Size    int64    `json:"size"`
	Path    string   `json:"path"`
}

// Position is a place in a listing: the last message already handed over.
type Position struct {
	Date int64  `json:"date"`
	ID   string `json:"id"`
}

// Next is where a listing goes on, with the add-on's name for the listing it kept.
type Next struct {
	Date int64  `json:"date"`
	ID   string `json:"id"`
	Snap string `json:"snap"`
}

// ListArgs asks for messages, oldest first. Path "" means the whole account, with each message
// reported once, in its best folder. Since is in milliseconds; 0 means from the beginning.
type ListArgs struct {
	Account string    `json:"account"`
	Path    string    `json:"path,omitempty"`
	Since   int64     `json:"since,omitempty"`
	After   *Position `json:"after,omitempty"`
	Snap    string    `json:"snap,omitempty"`
	Limit   int       `json:"limit,omitempty"`
}

// ListResult answers "list". Next is nil on the last page.
type ListResult struct {
	Messages []Message `json:"messages"`
	Next     *Next     `json:"next"`
}

// GetArgs asks for one message, and for a few more header lines when Headers is true.
type GetArgs struct {
	Account string `json:"account"`
	Path    string `json:"path"`
	ID      string `json:"id"`
	Headers bool   `json:"headers,omitempty"`
}

// GetResult answers "get". Header names are lowercase.
type GetResult struct {
	Message        Message             `json:"message"`
	Headers        map[string][]string `json:"headers,omitempty"`
	HeadersMissing bool                `json:"headers_missing,omitempty"`
}

// BodyArgs asks for the text of one message.
type BodyArgs struct {
	Account string `json:"account"`
	Path    string `json:"path"`
	ID      string `json:"id"`
}

// BodyResult answers "body". It is held in memory only and never written to disk.
type BodyResult struct {
	Plain     string `json:"plain"`
	HTML      string `json:"html"`
	Truncated bool   `json:"truncated"`
}

// EnsureFolderArgs asks for the folder at a path, creating it when it is a month folder.
type EnsureFolderArgs struct {
	Account string `json:"account"`
	Path    string `json:"path"`
}

// EnsureFolderResult answers "ensure_folder".
type EnsureFolderResult struct {
	Folder  Folder `json:"folder"`
	Created bool   `json:"created"`
}

// MoveArgs asks to move messages from one folder into another. Restore marks an undo, the only
// kind of move that may go anywhere but a month folder.
type MoveArgs struct {
	Account string   `json:"account"`
	From    string   `json:"from"`
	To      string   `json:"to"`
	IDs     []string `json:"ids"`
	Restore bool     `json:"restore,omitempty"`
	WaitMS  int      `json:"wait_ms,omitempty"`
}

// MoveItem is what happened to one message of a move.
type MoveItem struct {
	ID      string `json:"id"`
	OK      bool   `json:"ok"`
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
	Note    string `json:"note,omitempty"`
}

// MoveResult answers "move": one item per message asked for, in order.
type MoveResult struct {
	Results []MoveItem `json:"results"`
}

// NewMailData is the data of a "new_mail" event.
type NewMailData struct {
	Account string `json:"account"`
	Path    string `json:"path"`
	Count   int    `json:"count"`
}

// MovedData is the data of a "moved" event.
type MovedData struct {
	Account string `json:"account"`
	To      string `json:"to"`
	Count   int    `json:"count"`
}
