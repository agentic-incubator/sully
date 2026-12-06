// Package schema holds what the writer and every reader of sully's index must agree on about how mail
// is kept there: the key a message without a Message-ID is stored under, how a vector is laid out in its
// column, which words at the start of a subject mean "reply", which mail is list mail, and which mail
// was put aside because it left its folder.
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

// HeaderBulk returns the SQL condition that is true for list mail and automated mail, going by the
// mail's own headers: it names a list, offers a way to unsubscribe, is marked bulk, list or junk, or
// says it was sent automatically. alias is the name the query gives the message table ("m"), or "" where
// the columns are written bare.
//
// It is the one definition of "bulk by its headers": the store fills sender_stats.bulk with it, and
// searches, briefs and the annual review test mail with it. It says nothing of mail from an address
// nobody writes from by hand (no-reply@), which no header reveals; the query package adds that in Go.
func HeaderBulk(alias string) string {
	m := columnPrefix(alias)
	return `(` + m + `list_id <> '' OR ` + m + `list_unsubscribe <> '' OR lower(` + m + `precedence) IN ('bulk', 'list', 'junk')
  OR (` + m + `auto_submitted <> '' AND lower(` + m + `auto_submitted) <> 'no'))`
}

// ElsewherePath is the path of the placeholder folder, one per account, for mail that left the folder
// the index had it in and has not been seen anywhere else yet: deleted for good, most often, or moved by
// hand to a folder the next sync has not read yet. It is not a folder of the mail client: it has no
// client ref and the role "other".
const ElsewherePath = "(elsewhere)"

// elsewhereFolders lists the placeholder folders, one per account at most.
const elsewhereFolders = `(SELECT id FROM folder WHERE path = '` + ElsewherePath + `')`

// Present returns the SQL condition that is true for a message that sits in a folder of the mail
// client, and false for one that was put aside under ElsewherePath. alias is the name the query gives
// the message table ("m"), or "" where the columns are written bare.
//
// It is the one definition of "mail sully still shows". Mail that was put aside is kept (a later sync
// that finds it in a real folder puts it right) but nothing lists, counts, searches or embeds it
// meanwhile: the index no longer knows where it is, and most of it was deleted.
func Present(alias string) string {
	return columnPrefix(alias) + `folder_id NOT IN ` + elsewhereFolders
}

// PutAside is the reverse of Present: true for a message under ElsewherePath.
func PutAside(alias string) string {
	return columnPrefix(alias) + `folder_id IN ` + elsewhereFolders
}

// columnPrefix returns "alias." for a table alias, or "" for none. An alias is a name written in sully's
// own source, never anything a person or a mail supplied; anything but letters, digits and "_" is a
// programming mistake and stops the program rather than reach a database.
func columnPrefix(alias string) string {
	if alias == "" {
		return ""
	}
	for _, r := range alias {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '_' {
			panic("schema: a table alias may hold only letters, digits and _: " + alias)
		}
	}
	return alias + "."
}

// The three small pieces below are how the writer and the readers put a statement together. They hold
// no rule about mail; they are here so that there is one copy, in the one package both sides import.

// Lines joins the pieces of a statement, each on a line of its own. Every piece is fixed text from
// sully's own source (a constant, or a condition from this package); what a person or a mail supplied
// is bound to a "?" and is never part of the text.
func Lines(parts ...string) string { return strings.Join(parts, "\n") }

// Marks returns "?,?,?" with n question marks, for a list of bound values. Zero or fewer gives "".
func Marks(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat("?,", n-1) + "?"
}

// BoolInt is how a yes or no is stored: 1 or 0.
func BoolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
