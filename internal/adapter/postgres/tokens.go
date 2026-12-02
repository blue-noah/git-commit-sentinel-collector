package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/entity"
	"github.com/blue-noah/git-commit-sentinel-collector/internal/usecase"
)

// Admin implements the registries used by collector-admin.
type Admin struct {
	Store
}

// ActiveSigningKey implements usecase.TokenRegistry.
func (a Admin) ActiveSigningKey(ctx context.Context) (usecase.RegisteredKey, error) {
	k := usecase.RegisteredKey{Status: usecase.KeyActive}
	err := a.DB.QueryRowContext(ctx, `SELECT kid, public_key FROM signing_key WHERE status = 'active'`).Scan(&k.Kid, &k.Material)
	if errors.Is(err, sql.ErrNoRows) {
		return usecase.RegisteredKey{}, errors.New("no active signing key: start the server once or run collector-admin keys init")
	}
	if err != nil {
		return usecase.RegisteredKey{}, fmt.Errorf("reading the active signing key: %w", err)
	}
	return k, nil
}

// RecordToken implements usecase.TokenRegistry.
func (a Admin) RecordToken(ctx context.Context, t usecase.IssuedToken) error {
	_, err := a.DB.ExecContext(ctx, `
		INSERT INTO issued_token (jti, tenant_id, kid, source, scope, issued_at, expires_at, note)
		VALUES ($1, $2, $3, NULLIF($4, ''), $5, $6, $7, $8)`,
		t.JTI.String(), t.TenantID.String(), t.Kid, t.Source, t.Scope, t.IssuedAt, t.ExpiresAt, t.Note)
	if err != nil {
		return fmt.Errorf("recording token: %w", err)
	}
	return nil
}

// RevokeToken implements usecase.TokenRegistry.
func (a Admin) RevokeToken(ctx context.Context, jti uuid.UUID, at time.Time) error {
	res, err := a.DB.ExecContext(ctx, `UPDATE issued_token SET revoked_at = coalesce(revoked_at, $2) WHERE jti = $1`, jti.String(), at)
	if err != nil {
		return fmt.Errorf("revoking token: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return usecase.ErrTokenNotFound
	}
	return nil
}

// ListTokens implements usecase.TokenRegistry.
func (a Admin) ListTokens(ctx context.Context) ([]usecase.IssuedToken, error) {
	rows, err := a.DB.QueryContext(ctx, `
		SELECT t.jti, t.tenant_id, tn.slug, t.kid, coalesce(t.source, ''), t.scope, t.issued_at, t.expires_at, t.note, t.revoked_at
		FROM issued_token t JOIN tenant tn ON tn.id = t.tenant_id
		ORDER BY tn.slug, t.issued_at`)
	if err != nil {
		return nil, fmt.Errorf("listing tokens: %w", err)
	}
	defer rows.Close()
	var out []usecase.IssuedToken
	for rows.Next() {
		var t usecase.IssuedToken
		var jti, tenantID string
		var revoked sql.NullTime
		if err := rows.Scan(&jti, &tenantID, &t.Tenant, &t.Kid, &t.Source, &t.Scope, &t.IssuedAt, &t.ExpiresAt, &t.Note, &revoked); err != nil {
			return nil, fmt.Errorf("listing tokens: %w", err)
		}
		if err := errors.Join(parseUUID(jti, &t.JTI), parseUUID(tenantID, &t.TenantID)); err != nil {
			return nil, err
		}
		if revoked.Valid {
			t.RevokedAt = &revoked.Time
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// CreateTenant registers a division.
func (a Admin) CreateTenant(ctx context.Context, t entity.Tenant, name string) error {
	_, err := a.DB.ExecContext(ctx, `INSERT INTO tenant (id, slug, name, identity_mode) VALUES ($1, $2, $3, $4)`,
		t.ID.String(), t.Slug, name, string(t.IdentityMode))
	if err != nil {
		return fmt.Errorf("creating tenant %s: %w", t.Slug, err)
	}
	return nil
}

// TenantRow is a tenant as listed by the CLI.
type TenantRow struct {
	entity.Tenant
	Name string
}

// ListTenants returns every tenant by slug.
func (a Admin) ListTenants(ctx context.Context) ([]TenantRow, error) {
	rows, err := a.DB.QueryContext(ctx, `SELECT id, slug, name, identity_mode FROM tenant ORDER BY slug`)
	if err != nil {
		return nil, fmt.Errorf("listing tenants: %w", err)
	}
	defer rows.Close()
	var out []TenantRow
	for rows.Next() {
		var r TenantRow
		var id, mode string
		if err := rows.Scan(&id, &r.Slug, &r.Name, &mode); err != nil {
			return nil, fmt.Errorf("listing tenants: %w", err)
		}
		if err := parseUUID(id, &r.ID); err != nil {
			return nil, err
		}
		r.IdentityMode = entity.IdentityMode(mode)
		out = append(out, r)
	}
	return out, rows.Err()
}
