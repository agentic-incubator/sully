package applemail

import (
	"bufio"
	"bytes"
	"io"
	"net/mail"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Mail keeps each downloaded message in its own file:
//
//	V10/<ACCOUNT>/<Level1>.mbox/<Level2>.mbox/<STORE>/Data/<d>/<d>/Messages/<ROWID>.emlx
//
// A file is: a line with a byte count, that many bytes of ordinary Internet mail (RFC 5322), then a
// small property list of Mail's own. "<ROWID>.partial.emlx" is the same with attachment bytes left
// out. The format handling follows msgvault's internal/emlx (MIT, Copyright (c) 2025-2026 Wes
// McKinney); the folder mapping follows apple-tools and apple-pim (both MIT).

// maxHeaderBytes caps how much of one message's header block is read into memory. Nothing read here
// is ever written anywhere.
const maxHeaderBytes = 256 << 10

// emlxShard returns the folders between "Data" and "Messages" for a message: the digits of
// ROWID/1000, least significant first. 198594 gives 8, 9, 1; anything under 1000 gives none.
func emlxShard(rowid int64) []string {
	var out []string
	for n := rowid / 1000; n > 0; n /= 10 {
		out = append(out, strconv.FormatInt(n%10, 10))
	}
	return out
}

// mailboxDir is where a mailbox keeps its files.
func mailboxDir(versionDir string, mb mailbox) string {
	dir := filepath.Join(versionDir, mb.account)
	for _, p := range mb.parts {
		dir = filepath.Join(dir, p+".mbox")
	}
	return dir
}

// storeLister lists the store folders under a mailbox folder, remembering each answer for the length
// of one call. The store folder's name is a UUID that is not recorded anywhere readable, so it has to
// be looked up.
type storeLister map[string][]string

func (s storeLister) stores(dir string) []string {
	if got, ok := s[dir]; ok {
		return got
	}
	var out []string
	entries, err := os.ReadDir(dir)
	if err == nil {
		for _, e := range entries {
			if e.IsDir() && !strings.HasSuffix(e.Name(), ".mbox") {
				out = append(out, filepath.Join(dir, e.Name()))
			}
		}
	}
	s[dir] = out
	return out
}

// findEmlx returns the file of a message, preferring the complete one over the partial one.
//
// UNVERIFIED: the layout on macOS 27 beyond what apple-tools documents, and how Mail writes a folder
// level whose name contains a character the file system does not allow.
func findEmlx(versionDir string, mb mailbox, rowid int64, lister storeLister) (path string, partial, ok bool) {
	stores := lister.stores(mailboxDir(versionDir, mb))
	name := strconv.FormatInt(rowid, 10)
	for _, suffix := range []string{".emlx", ".partial.emlx"} {
		for _, store := range stores {
			parts := append([]string{store, "Data"}, emlxShard(rowid)...)
			parts = append(parts, "Messages", name+suffix)
			candidate := filepath.Join(parts...)
			if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
				return candidate, suffix == ".partial.emlx", true
			}
		}
	}
	return "", false, false
}

// readEmlxHeader reads only the header block of a message file: it stops at the first blank line, so
// no body text is ever held.
func readEmlxHeader(path string) (mail.Header, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	r := bufio.NewReaderSize(io.LimitReader(f, maxHeaderBytes), 32<<10)
	if _, err := r.ReadString('\n'); err != nil { // the byte count line
		return nil, err
	}
	var block bytes.Buffer
	for {
		line, err := r.ReadBytes('\n')
		if len(bytes.TrimRight(line, "\r\n")) == 0 {
			break
		}
		block.Write(line)
		if err != nil {
			break
		}
	}
	block.WriteString("\r\n")
	msg, err := mail.ReadMessage(&block)
	if err != nil {
		return nil, err
	}
	return msg.Header, nil
}
