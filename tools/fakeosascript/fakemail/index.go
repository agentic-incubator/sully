package fakemail

import (
	"path/filepath"
	"strconv"
	"strings"
)

// StoreFolder is the made-up store folder (a UUID in real Mail) every mailbox keeps its files under.
const StoreFolder = "6E5D4C3B-2A19-4087-9F6E-5D4C3B2A1908"

// EmlxPath returns where Mail keeps the file of a message stored in a folder, under a version folder
// such as .../Mail/V10.
func EmlxPath(versionDir, account, mailbox string, rowid int64, partial bool) string {
	dir := filepath.Join(versionDir, account)
	for _, p := range strings.Split(mailbox, "/") {
		dir = filepath.Join(dir, p+".mbox")
	}
	dir = filepath.Join(dir, StoreFolder, "Data")
	for n := rowid / 1000; n > 0; n /= 10 {
		dir = filepath.Join(dir, strconv.FormatInt(n%10, 10))
	}
	name := strconv.FormatInt(rowid, 10) + ".emlx"
	if partial {
		name = strconv.FormatInt(rowid, 10) + ".partial.emlx"
	}
	return filepath.Join(dir, "Messages", name)
}
