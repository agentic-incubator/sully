package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// MetaFilingSince is the meta key for the moment sully started on this computer: the time its first
// sync began (not when it ended, or mail that arrives during a long first sync would count as old),
// written once as an RFC 3339 time in UTC ("2026-12-05T09:00:00Z"). Mail that arrived before it was
// already in the Inbox when sully came along; the filer leaves that backlog to `sully file --backfill`
// (filer.Filer.Since).
const MetaFilingSince = "filing_since"

// MetaEmbedScheme is the meta key for how the vectors in the index were made: the embedding model, how
// many numbers each vector has and which labels its texts carried. Package embed writes it with the
// first vector it stores (embed.Scheme is the value's form; the store only keeps the text) and reads it
// before comparing vectors. ResetEmbeddings changes it together with the vectors it describes.
const MetaEmbedScheme = "embed_scheme"

// Meta returns a small setting sully keeps in its own index, or "" when it was never set.
func (d *DB) Meta(ctx context.Context, key string) (string, error) {
	var value string
	err := d.ro.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return value, err
}

// SetMeta writes a small setting into the index, replacing any earlier value.
func (d *DB) SetMeta(ctx context.Context, key, value string) error {
	rw, err := d.writer()
	if err != nil {
		return err
	}
	if strings.TrimSpace(key) == "" {
		return errors.New("a setting kept in the index needs a name")
	}
	_, err = rw.ExecContext(ctx, `
		INSERT INTO meta (key, value) VALUES (?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}
