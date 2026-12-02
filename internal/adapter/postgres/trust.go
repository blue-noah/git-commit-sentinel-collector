package postgres

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"fmt"
	"sync/atomic"
	"time"
	"uuid"

	"github.com/lib/pq"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/adapter/jwtauth"
)

// tokenChannel is notified by the triggers on issued_token and signing_key.
const tokenChannel = "collector_tokens"

type trustSnapshot struct {
	keys   map[string]jwtauth.TrustedKey
	tokens map[uuid.UUID]jwtauth.TokenRecord
}

// TrustCache implements jwtauth.TrustStore from an in-memory snapshot of the
// registries, reloaded on NOTIFY and every PollEvery as a safety net (ADR 0010).
type TrustCache struct {
	DB        *sql.DB
	PollEvery time.Duration
	snapshot  atomic.Pointer[trustSnapshot]
	loadedAt  atomic.Int64
}

// SigningKey implements jwtauth.TrustStore.
func (c *TrustCache) SigningKey(kid string) (jwtauth.TrustedKey, bool) {
	s := c.snapshot.Load()
	if s == nil {
		return jwtauth.TrustedKey{}, false
	}
	k, ok := s.keys[kid]
	return k, ok
}

// Token implements jwtauth.TrustStore.
func (c *TrustCache) Token(jti uuid.UUID) (jwtauth.TokenRecord, bool) {
	s := c.snapshot.Load()
	if s == nil {
		return jwtauth.TokenRecord{}, false
	}
	r, ok := s.tokens[jti]
	return r, ok
}

// LoadedAt is the time of the last successful reload, zero before the first.
func (c *TrustCache) LoadedAt() time.Time {
	ns := c.loadedAt.Load()
	if ns == 0 {
		return time.Time{}
	}
	return time.Unix(0, ns)
}

// Reload replaces the snapshot with the current registries.
func (c *TrustCache) Reload(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, TxTimeout)
	defer cancel()
	s := &trustSnapshot{keys: map[string]jwtauth.TrustedKey{}, tokens: map[uuid.UUID]jwtauth.TokenRecord{}}

	rows, err := c.DB.QueryContext(ctx, `SELECT kid, public_key, status FROM signing_key`)
	if err != nil {
		return fmt.Errorf("reading signing keys: %w", err)
	}
	for rows.Next() {
		var kid, status string
		var public []byte
		if err := rows.Scan(&kid, &public, &status); err != nil {
			rows.Close()
			return fmt.Errorf("reading signing keys: %w", err)
		}
		s.keys[kid] = jwtauth.TrustedKey{PublicKey: ed25519.PublicKey(public), Revoked: status == "revoked"}
	}
	if err := closeRows(rows); err != nil {
		return fmt.Errorf("reading signing keys: %w", err)
	}

	rows, err = c.DB.QueryContext(ctx, `
		SELECT t.jti, tn.slug, coalesce(t.source, ''), t.scope, t.expires_at, t.revoked_at IS NOT NULL
		FROM issued_token t JOIN tenant tn ON tn.id = t.tenant_id
		WHERE t.expires_at > now() - interval '1 day'`)
	if err != nil {
		return fmt.Errorf("reading issued tokens: %w", err)
	}
	for rows.Next() {
		var jti string
		var r jwtauth.TokenRecord
		if err := rows.Scan(&jti, &r.Tenant, &r.Source, &r.Scope, &r.ExpiresAt, &r.Revoked); err != nil {
			rows.Close()
			return fmt.Errorf("reading issued tokens: %w", err)
		}
		var id uuid.UUID
		if err := parseUUID(jti, &id); err != nil {
			rows.Close()
			return err
		}
		s.tokens[id] = r
	}
	if err := closeRows(rows); err != nil {
		return fmt.Errorf("reading issued tokens: %w", err)
	}
	c.snapshot.Store(s)
	c.loadedAt.Store(time.Now().UnixNano())
	return nil
}

func closeRows(rows *sql.Rows) error {
	err := rows.Err()
	if cerr := rows.Close(); err == nil {
		err = cerr
	}
	return err
}

// Run reloads on every notification and every PollEvery until ctx ends.
// Reload failures are passed to onError; the previous snapshot stays in use.
func (c *TrustCache) Run(ctx context.Context, dsn string, onError func(error)) {
	listener := pq.NewListener(dsn, time.Second, time.Minute, func(_ pq.ListenerEventType, err error) {
		if err != nil {
			onError(fmt.Errorf("token notifications: %w", err))
		}
	})
	defer listener.Close()
	// Listen blocks until the listener connects: with the database down it
	// would stop polling and hold up shutdown. Close (deferred) unblocks it.
	go func() {
		if err := listener.Listen(tokenChannel); err != nil && ctx.Err() == nil {
			onError(fmt.Errorf("listening for token changes: %w", err))
		}
	}()
	ticker := time.NewTicker(c.PollEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-listener.Notify:
		case <-ticker.C:
		}
		if err := c.Reload(ctx); err != nil {
			onError(err)
		}
	}
}
