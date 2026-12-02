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

func keyTable(kind usecase.KeyKind) (table, materialColumn string, err error) {
	switch kind {
	case usecase.PseudonymKey:
		return "pseudonym_key", "fingerprint", nil
	case usecase.SigningKey:
		return "signing_key", "public_key", nil
	default:
		return "", "", fmt.Errorf("unknown key kind %q", kind)
	}
}

// Keys implements usecase.KeyRegistryTx.
func (k keyTx) Keys(ctx context.Context, kind usecase.KeyKind) ([]usecase.RegisteredKey, error) {
	table, column, err := keyTable(kind)
	if err != nil {
		return nil, err
	}
	rows, err := k.tx.QueryContext(ctx, `SELECT kid, `+column+`, status FROM `+table+` ORDER BY created_at, kid`)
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
	table, column, err := keyTable(kind)
	if err != nil {
		return err
	}
	_, err = k.tx.ExecContext(ctx, `INSERT INTO `+table+` (kid, `+column+`, status) VALUES ($1, $2, 'active')`, kid, material)
	if err != nil {
		return fmt.Errorf("registering %s %s: %w", table, kid, err)
	}
	return nil
}

// RetireActive implements usecase.KeyRegistryTx.
func (k keyTx) RetireActive(ctx context.Context, kind usecase.KeyKind) error {
	table, _, err := keyTable(kind)
	if err != nil {
		return err
	}
	if _, err := k.tx.ExecContext(ctx, `UPDATE `+table+` SET status = 'retired', retired_at = now() WHERE status = 'active'`); err != nil {
		return fmt.Errorf("retiring the active key in %s: %w", table, err)
	}
	return nil
}
