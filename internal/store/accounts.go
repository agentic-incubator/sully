package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/store/schema"
)

const accountColumns = `id, provider, email, name, client, client_account_ref, enabled, sync_cursor`

func scanAccount(row interface{ Scan(...any) error }) (Account, error) {
	var a Account
	err := row.Scan(&a.ID, &a.Provider, &a.Email, &a.Name, &a.Client, &a.ClientRef, &a.Enabled, &a.SyncCursor)
	return a, err
}

// UpsertAccount records an account the mail client reports. A new account is turned on only when it is
// Gmail or Outlook; an account already in the index keeps its on/off choice and its sync cursor. The
// account's own address is marked as "me".
func (d *DB) UpsertAccount(ctx context.Context, a bridge.Account) (Account, error) {
	if a.Client == "" || a.Ref == "" {
		return Account{}, errors.New("an account needs its mail client and the client's id for it")
	}
	provider := a.Provider
	if provider == "" {
		provider = bridge.ProviderOther
	}
	email := cleanEmail(a.Email)
	enabled := provider == bridge.ProviderGmail || provider == bridge.ProviderOutlook
	var out Account
	err := d.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO account (provider, email, name, client, client_account_ref, enabled)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (client, client_account_ref) DO UPDATE SET
			  provider = excluded.provider,
			  email    = excluded.email,
			  name     = CASE WHEN excluded.name <> '' THEN excluded.name ELSE account.name END`,
			provider, email, a.Name, a.Client, a.Ref, schema.BoolInt(enabled)); err != nil {
			return err
		}
		if err := markMe(ctx, tx, []string{email}); err != nil {
			return err
		}
		var err error
		out, err = scanAccount(tx.QueryRowContext(ctx,
			`SELECT `+accountColumns+` FROM account WHERE client = ? AND client_account_ref = ?`, a.Client, a.Ref))
		return err
	})
	return out, err
}

// Accounts lists every account in the index, in the order they were first recorded.
func (d *DB) Accounts(ctx context.Context) ([]Account, error) {
	rows, err := d.ro.QueryContext(ctx, `SELECT `+accountColumns+` FROM account ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Account
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// SetAccountEnabled turns an account on or off. sully syncs and files only accounts that are on.
func (d *DB) SetAccountEnabled(ctx context.Context, id int64, enabled bool) error {
	return d.changed(ctx, `UPDATE account SET enabled = ? WHERE id = ?`, schema.BoolInt(enabled), id)
}

// SetSyncCursor saves how far sync has read an account. "" means "start again from the beginning".
func (d *DB) SetSyncCursor(ctx context.Context, accountID int64, cursor string) error {
	return d.changed(ctx, `UPDATE account SET sync_cursor = ? WHERE id = ?`, cursor, accountID)
}

// UpsertFolder records a folder of an account. The path is the key; a folder the client renamed (same
// client ref, new path) keeps its row, so its messages follow. A folder sully filed into stays a
// year_month folder even when the client later lists it as an ordinary one.
func (d *DB) UpsertFolder(ctx context.Context, accountID int64, f bridge.Folder) (Folder, error) {
	if f.Path == "" {
		return Folder{}, errors.New("a folder needs a path")
	}
	role := f.Role
	if role == "" {
		role = bridge.RoleOther
	}
	var out Folder
	err := d.inTx(ctx, func(tx *sql.Tx) error {
		var id int64
		err := tx.QueryRowContext(ctx, `SELECT id FROM folder WHERE account_id = ? AND path = ?`, accountID, f.Path).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) && f.Ref != "" {
			// Not known by path: the client may have renamed a folder we know by its ref.
			err = tx.QueryRowContext(ctx, `SELECT id FROM folder WHERE account_id = ? AND client_ref = ? ORDER BY id LIMIT 1`,
				accountID, f.Ref).Scan(&id)
		}
		switch {
		case errors.Is(err, sql.ErrNoRows):
			res, err := tx.ExecContext(ctx, `INSERT INTO folder (account_id, path, client_ref, role) VALUES (?, ?, ?, ?)`,
				accountID, f.Path, f.Ref, role)
			if err != nil {
				return fmt.Errorf("record folder %q: %w", f.Path, err)
			}
			if id, err = res.LastInsertId(); err != nil {
				return err
			}
		case err != nil:
			return err
		default:
			if _, err := tx.ExecContext(ctx, `
				UPDATE folder SET path = ?, client_ref = ?,
				  role = CASE WHEN role = ? AND ? = ? THEN role ELSE ? END
				WHERE id = ?`,
				f.Path, f.Ref, bridge.RoleYearMonth, role, bridge.RoleOther, role, id); err != nil {
				return err
			}
		}
		if f.Ref != "" {
			// One ref, one folder: an older row that still claims this ref is out of date.
			if _, err := tx.ExecContext(ctx, `UPDATE folder SET client_ref = '' WHERE account_id = ? AND client_ref = ? AND id <> ?`,
				accountID, f.Ref, id); err != nil {
				return err
			}
		}
		return tx.QueryRowContext(ctx, `SELECT id, account_id, path, client_ref, role FROM folder WHERE id = ?`, id).
			Scan(&out.ID, &out.AccountID, &out.Path, &out.ClientRef, &out.Role)
	})
	return out, err
}

// FolderByPath returns one folder of an account, or ErrNotFound.
func (d *DB) FolderByPath(ctx context.Context, accountID int64, path string) (Folder, error) {
	var f Folder
	err := d.ro.QueryRowContext(ctx, `SELECT id, account_id, path, client_ref, role FROM folder WHERE account_id = ? AND path = ?`,
		accountID, path).Scan(&f.ID, &f.AccountID, &f.Path, &f.ClientRef, &f.Role)
	if errors.Is(err, sql.ErrNoRows) {
		return Folder{}, fmt.Errorf("folder %q: %w", path, ErrNotFound)
	}
	return f, err
}

// MarkMe records that these addresses belong to the person using sully. "Did you reply" and "who is
// waiting on whom" are worked out from it.
func (d *DB) MarkMe(ctx context.Context, emails []string) error {
	return d.inTx(ctx, func(tx *sql.Tx) error { return markMe(ctx, tx, emails) })
}

func markMe(ctx context.Context, tx *sql.Tx, emails []string) error {
	for _, e := range emails {
		e = cleanEmail(e)
		if e == "" || !strings.Contains(e, "@") {
			continue
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO address (email, domain, is_me) VALUES (?, ?, 1)
			ON CONFLICT (email) DO UPDATE SET is_me = 1`, e, bridge.DomainOf(e)); err != nil {
			return err
		}
	}
	return nil
}
