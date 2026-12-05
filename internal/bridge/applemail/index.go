package applemail

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	_ "modernc.org/sqlite" // the pure-Go SQLite driver, registered as "sqlite"

	"github.com/agentic-incubator/sully/internal/bridge"
)

// index is the read-only handle on Mail's Envelope Index.
type index struct {
	db     *sql.DB
	vdir   string // .../Mail/V10
	vname  string // "V10"
	schema schemaInfo
}

var versionDirPattern = regexp.MustCompile(`^V(\d+)$`)

// findVersionDir returns the newest V<N> folder in Mail's data folder that holds an Envelope Index.
// The number is found at run time: it has been V10 since macOS 13 but nothing promises it stays so.
func findVersionDir(mailDir string) (dir, name string, err error) {
	entries, err := os.ReadDir(mailDir)
	if err != nil {
		return "", "", explainFileError(err, "Mail's data folder")
	}
	type candidate struct {
		n    int
		name string
	}
	var found []candidate
	for _, e := range entries {
		m := versionDirPattern.FindStringSubmatch(e.Name())
		if m == nil || !e.IsDir() {
			continue
		}
		n, convErr := strconv.Atoi(m[1])
		if convErr != nil {
			continue
		}
		found = append(found, candidate{n: n, name: e.Name()})
	}
	sort.Slice(found, func(i, j int) bool { return found[i].n > found[j].n })
	for _, c := range found {
		d := filepath.Join(mailDir, c.name)
		if _, statErr := os.Stat(indexPath(d)); statErr == nil {
			return d, c.name, nil
		} else if errors.Is(statErr, fs.ErrPermission) {
			return "", "", explainFileError(statErr, "Mail's index")
		}
	}
	return "", "", fmt.Errorf("%w: Mail's index was not found. Open Mail once, add your account and let it download your mail", bridge.ErrNotFound)
}

func indexPath(versionDir string) string {
	return filepath.Join(versionDir, "MailData", "Envelope Index")
}

// explainFileError turns a file error into words a person can act on.
func explainFileError(err error, what string) error {
	switch {
	case errors.Is(err, fs.ErrPermission):
		return fmt.Errorf("%w: sully is not allowed to read %s. %s", bridge.ErrPermission, what, fullDiskAccessFix)
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("%w: %s was not found. Open Mail once, add your account and let it download your mail", bridge.ErrNotFound, what)
	}
	return fmt.Errorf("could not read %s: %w", what, err)
}

// readOnlyDSN opens a SQLite file for reading only.
//
// mode=ro, not immutable=1: Mail keeps the index in WAL mode, and immutable skips the WAL and returns
// stale rows (apple-tools and the cupertino probe both measured that). query_only makes any write
// through this handle fail even if a bug tried one.
//
// One side effect comes with reading a write-ahead-mode database at all: SQLite needs its two helper
// files beside it ("-wal" and "-shm"). Mail keeps them there whenever it is open. If they are
// missing, this open creates an empty log and a lock table; neither holds any mail, and the index
// file itself is never changed (TestIndexIsNeverWritten pins exactly this).
//
// UNVERIFIED: whether Mail leaves those two files in place when it quits on macOS 27, in which case
// sully never creates anything.
func readOnlyDSN(path string) string {
	q := url.Values{}
	q.Set("mode", "ro")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "query_only(1)")
	return "file:" + (&url.URL{Path: path}).EscapedPath() + "?" + q.Encode()
}

// openReadOnly opens a SQLite file read-only and checks that it answers.
func openReadOnly(ctx context.Context, path, what string) (*sql.DB, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, explainFileError(err, what)
	}
	db, err := sql.Open("sqlite", readOnlyDSN(path))
	if err != nil {
		return nil, fmt.Errorf("could not open %s: %w", what, err)
	}
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		if isPermissionText(err) {
			return nil, fmt.Errorf("%w: sully is not allowed to read %s. %s", bridge.ErrPermission, what, fullDiskAccessFix)
		}
		return nil, fmt.Errorf("could not open %s: %w", what, err)
	}
	return db, nil
}

func isPermissionText(err error) bool {
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "not permitted") || strings.Contains(s, "permission denied") ||
		strings.Contains(s, "authorization denied") || strings.Contains(s, "unable to open database file")
}

// inspectIndex opens the newest index and reads its layout, whether or not sully supports it.
// The caller closes the handle.
func (b *Bridge) inspectIndex(ctx context.Context) (*index, error) {
	vdir, vname, err := findVersionDir(b.mailDir)
	if err != nil {
		return nil, err
	}
	db, err := openReadOnly(ctx, indexPath(vdir), "Mail's index")
	if err != nil {
		return nil, err
	}
	schema, err := readSchema(ctx, db)
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("could not read the layout of Mail's index: %w", err)
	}
	return &index{db: db, vdir: vdir, vname: vname, schema: schema}, nil
}

// index returns the shared read-only handle, opening it on first use. It fails with a SchemaError
// when the layout is not one sully knows.
func (b *Bridge) index(ctx context.Context) (*index, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.idx != nil {
		return b.idx, nil
	}
	ix, err := b.inspectIndex(ctx)
	if err != nil {
		return nil, err
	}
	if missing := ix.schema.missing(); len(missing) > 0 {
		_ = ix.db.Close()
		return nil, &SchemaError{Missing: missing}
	}
	b.idx = ix
	return ix, nil
}

// mailboxes lists every mailbox Mail knows, in index order. It is read fresh each time: new folders
// appear while sully runs.
func (ix *index) mailboxes(ctx context.Context) ([]mailbox, error) {
	rows, err := ix.db.QueryContext(ctx, `SELECT ROWID, url FROM mailboxes ORDER BY ROWID`)
	if err != nil {
		return nil, fmt.Errorf("could not read the folder list from Mail's index: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []mailbox
	for rows.Next() {
		var (
			id  int64
			raw sql.NullString
		)
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		mb, ok := parseMailboxURL(raw.String)
		if !ok {
			continue
		}
		mb.rowid = id
		out = append(out, mb)
	}
	return out, rows.Err()
}

// intList writes ids as "1,2,3" for an IN (...) clause. The values are integers read from the index,
// so there is nothing to escape, and it avoids SQLite's limit on bound parameters.
func intList(ids []int64) string {
	var sb strings.Builder
	for i, id := range ids {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(strconv.FormatInt(id, 10))
	}
	return sb.String()
}
