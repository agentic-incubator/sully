// Package atomicfile writes a file so that it appears whole or not at all.
//
// sully's settings, a finished brief and Thunderbird's helper file are all written this way: a reader
// (the person, a mail client, the next sully run) never finds half a file, and a crash part-way leaves
// the old file as it was.
package atomicfile

import (
	"os"
	"path/filepath"
)

// Write puts data in the file at path, readable as mode says (0o600 for anything of the person's).
// The data goes to a new file beside path first, is flushed to the disk, and takes path's place in
// one step. The folder must exist. When anything fails, path is left as it was and the new file is
// removed.
func Write(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".sully-*.tmp") // created with mode 0600
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // a no-op once the file has been moved into place
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
