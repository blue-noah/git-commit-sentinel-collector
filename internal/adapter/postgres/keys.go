package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/usecase"
)

// Advisory lock keys; dbmate uses 48372615 for migrations.
const (
	keyLockID       = 7364021
	retentionLockID = 7364022
	keyLockTimeout  = 30 * time.Second
)

// KeyRegistry implements usecase.KeyRegistry on the pseudonym_key and
// signing_key tables.
type KeyRegistry struct {
	DB *sql.DB
}

// InKeyLock implements usecase.KeyRegistry with a transaction-scoped advisory
// lock, so two instances never generate k1 together.
func (r KeyRegistry) InKeyLock(ctx context.Context, fn func(usecase.KeyRegistryTx) error) error {
	ctx, cancel := context.WithTimeout(ctx, keyLockTimeout)
	defer cancel()
	tx, err := r.DB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("starting the key transaction: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op after Commit
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, keyLockID); err != nil {
		return fmt.Errorf("taking the key lock: %w", err)
	}
	if err := fn(keyTx{tx: tx}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing the key transaction: %w", err)
	}
	return nil
}

type keyTx struct {
	tx *sql.Tx
}

// keyQueries holds the statements of one key table, written out in full so
// no SQL is ever assembled at run time.
type keyQueries struct {
	table, list, register, retire string
}

var keyTables = map[usecase.KeyKind]keyQueries{
	usecase.PseudonymKey: {
		table:    "pseudonym_key",
		list:     `SELECT kid, fingerprint, status FROM pseudonym_key ORDER BY created_at, kid`,
		register: `INSERT INTO pseudonym_key (kid, fingerprint, status) VALUES ($1, $2, 'active')`,
		retire:   `UPDATE pseudonym_key SET status = 'retired', retired_at = now() WHERE status = 'active'`,
	},
	usecase.SigningKey: {
		table:    "signing_key",
		list:     `SELECT kid, public_key, status FROM signing_key ORDER BY created_at, kid`,
		register: `INSERT INTO signing_key (kid, public_key, status) VALUES ($1, $2, 'active')`,
		retire:   `UPDATE signing_key SET status = 'retired', retired_at = now() WHERE status = 'active'`,
	},
}

func keyTable(kind usecase.KeyKind) (keyQueries, error) {
	q, ok := keyTables[kind]
	if !ok {
		return keyQueries{}, fmt.Errorf("unknown key kind %q", kind)
	}
	return q, nil
}

// Keys implements usecase.KeyRegistryTx.
func (k keyTx) Keys(ctx context.Context, kind usecase.KeyKind) ([]usecase.RegisteredKey, error) {
	q, err := keyTable(kind)
	if err != nil {
		return nil, err
	}
	table := q.table
	rows, err := k.tx.QueryContext(ctx, q.list)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", table, err)
	}
	defer rows.Close()
	var keys []usecase.RegisteredKey
	for rows.Next() {
		var key usecase.RegisteredKey
		var status string
		if err := rows.Scan(&key.Kid, &key.Material, &status); err != nil {
			return nil, fmt.Errorf("reading %s: %w", table, err)
		}
		key.Status = usecase.KeyStatus(status)
		keys = append(keys, key)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading %s: %w", table, err)
	}
	return keys, nil
}

// RegisterActive implements usecase.KeyRegistryTx.
func (k keyTx) RegisterActive(ctx context.Context, kind usecase.KeyKind, kid string, material []byte) error {
	q, err := keyTable(kind)
	if err != nil {
		return err
	}
	if _, err := k.tx.ExecContext(ctx, q.register, kid, material); err != nil {
		return fmt.Errorf("registering %s %s: %w", q.table, kid, err)
	}
	return nil
}

// RetireActive implements usecase.KeyRegistryTx.
func (k keyTx) RetireActive(ctx context.Context, kind usecase.KeyKind) error {
	q, err := keyTable(kind)
	if err != nil {
		return err
	}
	if _, err := k.tx.ExecContext(ctx, q.retire); err != nil {
		return fmt.Errorf("retiring the active key in %s: %w", q.table, err)
	}
	return nil
}
