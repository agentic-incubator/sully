package store

// This file is the store's contract: the row types and the write methods that sync, the watcher, the
// filer and the embedder call. Reads for search, tools and briefs do not live here: package query runs
// its own SELECTs on Reader().
//
// Other packages declare the small interface they need (for example filer.Log) and *DB satisfies it.
// Change a signature here only together with every caller.

import (
	"context"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
)

// Account is one row of account.
type Account struct {
	ID         int64
	Provider   string
	Email      string
	Name       string
	Client     string
	ClientRef  string
	Enabled    bool
	SyncCursor string
}

// Folder is one row of folder.
type Folder struct {
	ID        int64
	AccountID int64
	Path      string
	ClientRef string
	Role      string
}

// Bridge returns the folder as the bridge names it.
func (f Folder) Bridge(accountRef string) bridge.Folder {
	return bridge.Folder{AccountRef: accountRef, Ref: f.ClientRef, Path: f.Path, Role: f.Role}
}

// ForgetFilter says what Forget deletes. Exactly one field must be set.
type ForgetFilter struct {
	Sender string // an address, or "*@domain"
	Folder string // a folder path
	All    bool
}

// EmbedJob is a message waiting for an embedding.
type EmbedJob struct {
	MessageID int64
	Ref       bridge.MessageRef
	Subject   string
}

// EmbeddingRow is one vector to store with PutEmbeddings.
type EmbeddingRow struct {
	MessageID int64
	Vector    []int8
	Norm      float64
	// SubjectOnly is true when the vector was made from the subject alone, because the mail app had not
	// downloaded the message's text.
	SubjectOnly bool
}

// Purchase is one row of purchase.
type Purchase struct {
	ID          int64
	MessageID   int64
	Kind        string // purchase|refund|subscription|booking
	OccurredAt  time.Time
	Merchant    string
	AmountMinor int64
	Currency    string
	Category    string
	OrderNumber string
	Description string
	DupOf       int64 // 0 when it is not a duplicate
	Model       string
}

// BriefRecord is one row of brief.
type BriefRecord struct {
	ID          int64
	Recipe      string
	WindowStart time.Time
	WindowEnd   time.Time
	Engine      string
	Model       string
	Path        string
	CreatedAt   time.Time
	// Scheduled is true for a brief that ran on the schedule, false for one a person asked for by hand.
	// The day the next scheduled brief is due is worked out from the scheduled ones only.
	Scheduled bool
	// Rhythm is "" for the main brief, or the extra rhythm it belongs to (config.RhythmWeekly ...). Each
	// rhythm starts where its own last brief ended, and the main brief never starts where a weekly or
	// monthly one ended.
	Rhythm string
}

// Writer is every write the rest of sully makes. *DB implements it; tests may use a fake.
type Writer interface {
	// Accounts and folders.
	UpsertAccount(ctx context.Context, a bridge.Account) (Account, error)
	Accounts(ctx context.Context) ([]Account, error)
	SetAccountEnabled(ctx context.Context, id int64, enabled bool) error
	SetSyncCursor(ctx context.Context, accountID int64, cursor string) error
	UpsertFolder(ctx context.Context, accountID int64, f bridge.Folder) (Folder, error)
	FolderByPath(ctx context.Context, accountID int64, path string) (Folder, error)
	MarkMe(ctx context.Context, emails []string) error
	// Meta reads and SetMeta writes a small setting kept in the index itself, such as MetaFilingSince.
	// Meta returns "" for a key that was never set.
	Meta(ctx context.Context, key string) (string, error)
	SetMeta(ctx context.Context, key, value string) error

	// Messages. UpsertMessage records one message with its addresses, recipients, labels, attachments
	// and references, assigns its thread, keeps message_fts in step and builds its links. It reports
	// whether the message is new to the index. now sets first_seen_at for a new message.
	UpsertMessage(ctx context.Context, accountID int64, m bridge.Message, clientLink string, now time.Time) (id int64, created bool, err error)
	// UpsertMessages does the same for a page of messages in one transaction. Each message is recorded
	// whole or not at all; on an error the ones before the failing message stay recorded and are
	// returned, and the ones after it are not tried.
	UpsertMessages(ctx context.Context, accountID int64, msgs []bridge.Message, clientLinks []string, now time.Time) ([]Upserted, error)
	// MessageMoved records that the client moved a message: its folder and its new client ref. An empty
	// newClientRef keeps the ref the index already has (Apple Mail does not report a new one).
	MessageMoved(ctx context.Context, messageID, folderID int64, newClientRef string) error
	// MarkLeftFolder puts aside the messages the index has in a folder that the mail client no longer
	// lists there. stillThere is the complete listing, as message keys (see MessageKey).
	MarkLeftFolder(ctx context.Context, accountID, folderID int64, stillThere []string) (int64, error)

	// Embeddings.
	EmbedQueue(ctx context.Context, model string, limit int) ([]EmbedJob, error)
	PutEmbedding(ctx context.Context, messageID int64, model string, vector []int8, norm float64, at time.Time) error
	// PutEmbeddings stores a batch of vectors in one step and returns how many it stored.
	PutEmbeddings(ctx context.Context, model string, rows []EmbeddingRow, at time.Time) (int, error)
	// ResetEmbeddings drops every vector and sets the MetaEmbedScheme setting ("" removes it) in one step.
	ResetEmbeddings(ctx context.Context, scheme string) (dropped int64, err error)

	// Derived rows.
	RebuildSenderStats(ctx context.Context) error
	PutPurchases(ctx context.Context, messageID int64, rows []Purchase, at time.Time) error
	// SetPurchaseDuplicate marks one purchase row as a repeat of another (dupOf 0 clears the mark).
	SetPurchaseDuplicate(ctx context.Context, purchaseID, dupOf int64) error
	RecordBrief(ctx context.Context, b BriefRecord) (int64, error)

	// Forget deletes metadata, embeddings and derived rows. It returns how many messages went.
	Forget(ctx context.Context, f ForgetFilter) (int64, error)
}
