package jwtauth

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/usecase"
)

var (
	now  = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	jti  = uuid.MustParse("0193a5b0-7c1e-7d2a-9f3b-000000000001")
	priv = ed25519.NewKeyFromSeed(make([]byte, 32))
)

type fakeTrust struct {
	keys   map[string]TrustedKey
	tokens map[uuid.UUID]TokenRecord
}

func (f fakeTrust) SigningKey(kid string) (TrustedKey, bool) { k, ok := f.keys[kid]; return k, ok }
func (f fakeTrust) Token(j uuid.UUID) (TokenRecord, bool)    { r, ok := f.tokens[j]; return r, ok }

func trust() fakeTrust {
	return fakeTrust{
		keys: map[string]TrustedKey{"k1": {PublicKey: priv.Public().(ed25519.PublicKey)}},
		tokens: map[uuid.UUID]TokenRecord{jti: {
			Tenant: "div-a", Source: "git-commit-sentinel", Scope: usecase.ScopeEventsWrite, ExpiresAt: now.Add(365 * 24 * time.Hour),
		}},
	}
}

func verifier(tr fakeTrust) Verifier {
	return Verifier{Issuer: "collector", Audience: "collector-ingest", Trust: tr, Now: func() time.Time { return now }}
}

func token() Token {
	return Token{
		JTI: jti, Issuer: "collector", Audience: "collector-ingest",
		IssuedAt: now.Add(-time.Hour), ExpiresAt: now.Add(365 * 24 * time.Hour),
		Claims: Claims{Tenant: "div-a", Source: "git-commit-sentinel", Scope: usecase.ScopeEventsWrite},
	}
}

func sign(t *testing.T, tok Token, kid string, key ed25519.PrivateKey) string {
	t.Helper()
	raw, err := Sign(tok, kid, key)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestVerifyAccepts(t *testing.T) {
	t.Run("given a registered token when verifying then its principal is returned", func(t *testing.T) {
		got, err := verifier(trust()).Verify(sign(t, token(), "k1", priv))
		want := usecase.Principal{Tenant: "div-a", Source: "git-commit-sentinel", Scope: usecase.ScopeEventsWrite, TokenID: jti.String(), ExpiresAt: now.Add(365 * 24 * time.Hour)}
		if err != nil || got != want {
			t.Errorf("Verify() = %+v, %v", got, err)
		}
	})
	t.Run("given a token expired 30 seconds ago when verifying then the leeway accepts it", func(t *testing.T) {
		tok := token()
		tok.ExpiresAt = now.Add(-30 * time.Second)
		tr := trust()
		rec := tr.tokens[jti]
		rec.ExpiresAt = tok.ExpiresAt
		tr.tokens[jti] = rec
		if _, err := verifier(tr).Verify(sign(t, tok, "k1", priv)); err != nil {
			t.Errorf("Verify() = %v", err)
		}
	})
}

func TestVerifyRejects(t *testing.T) {
	_, otherPriv, _ := ed25519.GenerateKey(rand.Reader)
	valid := func(t *testing.T) string { return sign(t, token(), "k1", priv) }
	cases := []struct {
		name  string
		raw   func(t *testing.T) string
		trust func() fakeTrust
	}{
		{"given garbage when verifying then it is rejected", func(*testing.T) string { return "not-a-jwt" }, trust},
		{"given a tampered payload when verifying then it is rejected", func(t *testing.T) string {
			parts := strings.Split(valid(t), ".")
			parts[1] = base64.RawURLEncoding.EncodeToString([]byte(`{"tenant":"div-b"}`))
			return strings.Join(parts, ".")
		}, trust},
		{"given a token signed by another key with the same kid when verifying then it is rejected", func(t *testing.T) string {
			return sign(t, token(), "k1", otherPriv)
		}, trust},
		{"given an HS256 token when verifying then it is rejected", func(t *testing.T) string {
			signer, _ := jose.NewSigner(jose.SigningKey{Algorithm: jose.HS256, Key: []byte("0123456789abcdef0123456789abcdef")},
				(&jose.SignerOptions{}).WithHeader("kid", "k1"))
			raw, _ := jwt.Signed(signer).Claims(jwt.Claims{ID: jti.String()}).Serialize()
			return raw
		}, trust},
		{"given an unsigned token when verifying then it is rejected", func(*testing.T) string {
			header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","kid":"k1"}`))
			body := base64.RawURLEncoding.EncodeToString([]byte(`{"jti":"` + jti.String() + `"}`))
			return header + "." + body + "."
		}, trust},
		{"given an unknown kid when verifying then it is rejected", func(t *testing.T) string { return sign(t, token(), "k9", priv) }, trust},
		{"given a revoked signing key when verifying then it is rejected", valid, func() fakeTrust {
			tr := trust()
			tr.keys["k1"] = TrustedKey{PublicKey: priv.Public().(ed25519.PublicKey), Revoked: true}
			return tr
		}},
		{"given an expired token when verifying then it is rejected", func(t *testing.T) string {
			tok := token()
			tok.ExpiresAt = now.Add(-2 * time.Minute)
			return sign(t, tok, "k1", priv)
		}, trust},
		{"given another issuer when verifying then it is rejected", func(t *testing.T) string {
			tok := token()
			tok.Issuer = "someone"
			return sign(t, tok, "k1", priv)
		}, trust},
		{"given another audience when verifying then it is rejected", func(t *testing.T) string {
			tok := token()
			tok.Audience = "elsewhere"
			return sign(t, tok, "k1", priv)
		}, trust},
		{"given no exp when verifying then it is rejected", func(t *testing.T) string {
			signer, _ := jose.NewSigner(jose.SigningKey{Algorithm: jose.EdDSA, Key: priv}, (&jose.SignerOptions{}).WithHeader("kid", "k1"))
			raw, _ := jwt.Signed(signer).Claims(jwt.Claims{ID: jti.String(), Issuer: "collector", Audience: jwt.Audience{"collector-ingest"}}).
				Claims(Claims{Tenant: "div-a", Source: "git-commit-sentinel", Scope: usecase.ScopeEventsWrite}).Serialize()
			return raw
		}, trust},
		{"given a jti that is not a uuid when verifying then it is rejected", func(t *testing.T) string {
			signer, _ := jose.NewSigner(jose.SigningKey{Algorithm: jose.EdDSA, Key: priv}, (&jose.SignerOptions{}).WithHeader("kid", "k1"))
			raw, _ := jwt.Signed(signer).Claims(jwt.Claims{ID: "x", Issuer: "collector", Audience: jwt.Audience{"collector-ingest"}, Expiry: jwt.NewNumericDate(now.Add(time.Hour))}).Serialize()
			return raw
		}, trust},
		{"given an unregistered jti when verifying then it is rejected", valid, func() fakeTrust {
			tr := trust()
			delete(tr.tokens, jti)
			return tr
		}},
		{"given a revoked jti when verifying then it is rejected", valid, func() fakeTrust {
			tr := trust()
			rec := tr.tokens[jti]
			rec.Revoked = true
			tr.tokens[jti] = rec
			return tr
		}},
		{"given a jti expired in the registry when verifying then it is rejected", valid, func() fakeTrust {
			tr := trust()
			rec := tr.tokens[jti]
			rec.ExpiresAt = now.Add(-2 * time.Minute)
			tr.tokens[jti] = rec
			return tr
		}},
		{"given claims that differ from the registry when verifying then it is rejected", valid, func() fakeTrust {
			tr := trust()
			rec := tr.tokens[jti]
			rec.Tenant = "div-b"
			tr.tokens[jti] = rec
			return tr
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := verifier(c.trust()).Verify(c.raw(t)); !errors.Is(err, ErrUnauthenticated) {
				t.Errorf("Verify() error = %v, want ErrUnauthenticated", err)
			}
		})
	}
	t.Run("given a token with two signatures when verifying then it is rejected", func(t *testing.T) {
		signer, _ := jose.NewMultiSigner([]jose.SigningKey{{Algorithm: jose.EdDSA, Key: priv}, {Algorithm: jose.EdDSA, Key: otherPriv}}, nil)
		obj, _ := signer.Sign([]byte(`{}`))
		raw := obj.FullSerialize()
		if _, err := verifier(trust()).Verify(raw); !errors.Is(err, ErrUnauthenticated) {
			t.Errorf("Verify() error = %v", err)
		}
	})
}

func TestSign(t *testing.T) {
	t.Run("given an invalid key when signing then it fails", func(t *testing.T) {
		if _, err := Sign(token(), "k1", ed25519.PrivateKey{1, 2}); err == nil {
			t.Error("Sign() succeeded")
		}
	})
}

func FuzzVerify(f *testing.F) {
	raw, _ := Sign(token(), "k1", priv)
	f.Add(raw)
	f.Add("a.b.c")
	f.Add("")
	f.Fuzz(func(t *testing.T, raw string) {
		p, err := verifier(trust()).Verify(raw)
		if err != nil && !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("Verify() error = %v", err)
		}
		if err == nil && p.Tenant != "div-a" {
			t.Fatalf("Verify() accepted a foreign principal %+v", p)
		}
	})
}
