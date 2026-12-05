package filer

import (
	"fmt"
	"strings"
	"time"
)

// earliestDate is the oldest arrival date sully files by. A message with no date, or a date before
// email existed, is left where it is rather than filed into a folder like 1970/01.
var earliestDate = time.Date(1971, 1, 1, 0, 0, 0, 0, time.UTC)

// FolderFor returns the month folder for a message that arrived at t, in t's own time zone, using a
// pattern from file.folders: {yyyy} is the year, {mm} the month as two digits, {Mon} and {Month} the
// month's English name short and long. "{yyyy}/{mm}" gives "2026/12".
func FolderFor(pattern string, t time.Time) string {
	return strings.NewReplacer(
		"{yyyy}", fmt.Sprintf("%04d", t.Year()),
		"{mm}", fmt.Sprintf("%02d", int(t.Month())),
		"{Month}", t.Month().String(),
		"{Mon}", t.Month().String()[:3],
	).Replace(pattern)
}

// folderFor names the month folder for an arrival time, in the computer's time zone. ok is false when
// the time is missing or impossibly old.
func (f *Filer) folderFor(arrived time.Time) (folder string, ok bool) {
	if arrived.Before(earliestDate) {
		return "", false
	}
	return FolderFor(f.Config.Folders, arrived.In(f.zone())), true
}
