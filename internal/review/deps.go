package review

import (
	"context"
	"encoding/json"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/store"
)

// The small interfaces this package needs from the rest of sully. The real types satisfy them:
// engine.Engine is a Model, every bridge.Source is a BodyReader, *store.DB is a PurchaseStore and
// *query.Engine is a RefFinder.

// Model is plain writing: the model reads and answers, and gets no tools.
type Model interface {
	Complete(ctx context.Context, system, instruction, input string) (string, error)
}

// JSONModel is a Model that can be held to a JSON schema for its answer, and then answers faster: the
// engine skips the thinking some models do first. Receipt reading uses it when the model offers it.
type JSONModel interface {
	CompleteJSON(ctx context.Context, system, instruction, input string, schema json.RawMessage) (string, error)
}

// BodyReader reads one message's text from the mail client's local copy, into memory only.
type BodyReader interface {
	Body(ctx context.Context, ref bridge.MessageRef, maxChars int) (bridge.Body, error)
}

// PurchaseStore is the two writes this package makes: the purchase rows found in one message, and the
// mark on a row that repeats an earlier mail's row.
type PurchaseStore interface {
	PutPurchases(ctx context.Context, messageID int64, rows []store.Purchase, at time.Time) error
	SetPurchaseDuplicate(ctx context.Context, purchaseID, dupOf int64) error
}

// RefFinder says where the mail client keeps a message.
type RefFinder interface {
	Ref(ctx context.Context, id int64) (bridge.MessageRef, error)
}

var (
	_ BodyReader    = bridge.Source(nil)
	_ PurchaseStore = (*store.DB)(nil)
)
