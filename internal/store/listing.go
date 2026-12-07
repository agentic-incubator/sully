package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/agentic-incubator/sully/internal/bridge"
)

// listingVersion is part of every listing fingerprint. Raise it whenever upsertMessage starts writing
// something different for the same listing (a new column, a changed link, a fixed bug): every stored
// fingerprint then stops matching, and the next sync records every message once more.
const listingVersion = 1

// listingHash is a fingerprint of everything upsertMessage reads to record a message: the whole
// listing, the client link, and the account's provider and address (the web link is built from them).
// The same fingerprint means recording the message again would write the same thing. It is not a
// secret and holds nothing readable: it is a SHA-256, cut to 128 bits.
func listingHash(provider, accountEmail, clientLink string, m bridge.Message) (string, error) {
	// The same moment is the same listing whatever time zone the computer is in.
	m.Date, m.Received = m.Date.UTC(), m.Received.UTC()
	data, err := json.Marshal(struct {
		Version         int
		Provider, Email string
		ClientLink      string
		Message         bridge.Message
	}{listingVersion, provider, accountEmail, clientLink, m})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:16]), nil
}
