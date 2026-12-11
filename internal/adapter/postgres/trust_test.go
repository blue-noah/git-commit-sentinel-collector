package postgres

import (
	"bytes"
	"context"
	"log/slog"
	"testing"
	"time"
	"uuid"
)

func TestTrustCache(t *testing.T) {
	ctx := context.Background()
	jti := uuid.MustParse("0193a5b0-7c1e-7d2a-9f3b-000000000001")
	seed := func(t *testing.T) {
		t.Helper()
		seedTenant(t)
		stmts := []string{
			`INSERT INTO signing_key (kid, public_key, status) VALUES ('k1', '\x` + string(bytes.Repeat([]byte("01"), 32)) + `', 'active')`,
			`INSERT INTO signing_key (kid, public_key, status) VALUES ('k0', '\x` + string(bytes.Repeat([]byte("02"), 32)) + `', 'revoked')`,
			`INSERT INTO issued_token (jti, tenant_id, kid, source, scope, issued_at, expires_at)
			 VALUES ('` + jti.String() + `', '` + testTenantID.String() + `', 'k1', 'git-commit-sentinel', 'events:write', now(), now() + interval '1 year')`,
		}
		for _, s := range stmts {
			if _, err := adminDB.Exec(s); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Run("given an empty cache when reading then nothing is trusted", func(t *testing.T) {
		c := &TrustCache{}
		if _, ok := c.SigningKey("k1"); ok {
			t.Error("key trusted")
		}
		if _, ok := c.Token(jti); ok {
			t.Error("token trusted")
		}
		if !c.LoadedAt().IsZero() {
			t.Error("LoadedAt is set")
		}
	})
	t.Run("given registered keys and tokens when reloading then they are trusted", func(t *testing.T) {
		requireDB(t)
		seed(t)
		c := &TrustCache{DB: ingestDB}
		if err := c.Reload(ctx); err != nil {
			t.Fatal(err)
		}
		if k, ok := c.SigningKey("k1"); !ok || k.Revoked || len(k.PublicKey) != 32 {
			t.Errorf("k1 = %+v, %v", k, ok)
		}
		if k, ok := c.SigningKey("k0"); !ok || !k.Revoked {
			t.Errorf("k0 = %+v, %v", k, ok)
		}
		r, ok := c.Token(jti)
		if !ok || r.Tenant != "div-a" || r.Source != "git-commit-sentinel" || r.Scope != "events:write" || r.Revoked {
			t.Errorf("token = %+v, %v", r, ok)
		}
		if c.LoadedAt().IsZero() {
			t.Error("LoadedAt not set")
		}
	})
	t.Run("given a running cache when a token is revoked then the notification reloads it", func(t *testing.T) {
		requireDB(t)
		seed(t)
		c := &TrustCache{DB: ingestDB, PollEvery: time.Hour}
		if err := c.Reload(ctx); err != nil {
			t.Fatal(err)
		}
		runCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			c.Run(runCtx, testDSN(), testLogger(t))
			close(done)
		}()
		defer func() { cancel(); <-done }()
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := adminDB.Exec(`UPDATE issued_token SET revoked_at = now()`); err != nil {
				t.Fatal(err)
			}
			time.Sleep(100 * time.Millisecond)
			if r, _ := c.Token(jti); r.Revoked {
				return
			}
		}
		t.Error("revocation not seen within 10s")
	})
	t.Run("given an unreachable notification server when running then it keeps polling and stops on cancel", func(t *testing.T) {
		requireDB(t)
		c := &TrustCache{DB: ingestDB, PollEvery: 20 * time.Millisecond}
		runCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			c.Run(runCtx, "postgres://u:p@127.0.0.1:1/db?sslmode=disable&connect_timeout=1", slog.New(slog.DiscardHandler))
			close(done)
		}()
		deadline := time.Now().Add(5 * time.Second)
		for c.LoadedAt().IsZero() && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("Run did not return after cancel")
		}
		if c.LoadedAt().IsZero() {
			t.Error("no poll reload while notifications were down")
		}
	})
}
