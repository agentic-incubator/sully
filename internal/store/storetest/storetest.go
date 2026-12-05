// Package storetest opens a throwaway index for other packages' tests.
package storetest

import (
	"path/filepath"
	"testing"

	"github.com/agentic-incubator/sully/internal/store"
)

// OpenTemp opens a new, empty index in the test's temporary folder and closes it when the test ends.
func OpenTemp(tb testing.TB) *store.DB {
	tb.Helper()
	d, err := store.Open(filepath.Join(tb.TempDir(), "sully.db"))
	if err != nil {
		tb.Fatalf("open a temporary index: %v", err)
	}
	tb.Cleanup(func() { _ = d.Close() })
	return d
}
