// Package schema holds what the writer and every reader of sully's index must agree on about how mail
// is kept there: the key a message without a Message-ID is stored under, how a vector is laid out in its
// column, and which words at the start of a subject mean "reply".
//
// It exists so that these rules have one home. Package store writes the index and package query reads
// it, and query must not be able to reach the writer (it does not import store, and a test holds it to
// that). Both import this package instead. It has no database handle, opens nothing and imports nothing
// of sully's: it is constants, pure functions and pieces of SQL text.
package schema

import "strings"

// NoIDPrefix starts message.message_id_hdr for mail that has no Message-ID header: "noid:" followed by
// the mail client's own id for the message.
const NoIDPrefix = "noid:"

// HeaderOfKey returns the Message-ID header behind a message key (message.message_id_hdr): the key
// itself, or "" for mail that has no Message-ID and is known by the mail client's own id instead.
func HeaderOfKey(key string) string {
	if strings.HasPrefix(key, NoIDPrefix) {
		return ""
	}
	return key
}

// VectorBlob turns an int8 vector into the bytes stored in embedding.vector: one byte per dimension.
func VectorBlob(v []int8) []byte {
	b := make([]byte, len(v))
	for i, x := range v {
		b[i] = byte(x) //nolint:gosec // G115: no overflow, the same eight bits stored as a byte (-1 is 0xff)
	}
	return b
}

// BlobVector is the reverse of VectorBlob.
func BlobVector(b []byte) []int8 {
	v := make([]int8, len(b))
	for i, x := range b {
		v[i] = int8(x) //nolint:gosec // G115: no overflow, the same eight bits read as a signed number (0xff is -1)
	}
	return v
}

// replyPrefixes are the words mail programs put in front of a subject when a mail is answered or passed
// on: English, German (AW) and Scandinavian (SV).
var replyPrefixes = []string{"re:", "fwd:", "fw:", "aw:", "sv:"}

// StripReplyPrefixes removes the reply and forward prefixes from the start of a subject (Re:, Fwd:, Fw:,
// AW:, SV:, in capitals or not, however many there are) and the spaces around what is left. The rest
// keeps its capitals, for showing to a person: "RE: Fwd: Kitchen remodel" becomes "Kitchen remodel".
func StripReplyPrefixes(s string) string {
	s = strings.TrimSpace(s)
	for {
		stripped := false
		for _, p := range replyPrefixes {
			if len(s) >= len(p) && strings.EqualFold(s[:len(p)], p) {
				s = strings.TrimSpace(s[len(p):])
				stripped = true
			}
		}
		if !stripped {
			return s
		}
	}
}

// NormalizeSubject is what thread.subject_norm holds: the subject without reply and forward prefixes,
// lowercase, with runs of spaces collapsed, so "RE: Fwd:  Kitchen remodel" and "kitchen remodel"
// compare equal.
func NormalizeSubject(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(StripReplyPrefixes(s)), " "))
}
