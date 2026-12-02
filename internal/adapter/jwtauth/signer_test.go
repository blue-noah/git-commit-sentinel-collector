package jwtauth

import (
	"crypto/ed25519"
	"errors"
	"testing"
	"time"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/usecase"
)

type fakeKeys struct{ err error }

func (f fakeKeys) Material(usecase.KeyKind, string) ([]byte, error) {
	return priv.Public().(ed25519.PublicKey), f.err
}
func (f fakeKeys) SigningKey(string) (ed25519.PrivateKey, error) { return priv, f.err }

func TestSigner(t *testing.T) {
	issued := usecase.IssuedToken{JTI: jti, Tenant: "div-a", Kid: "k1", Source: "git-commit-sentinel",
		Scope: usecase.ScopeEventsWrite, IssuedAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour)}
	t.Run("given an issued token when signing then the verifier accepts it", func(t *testing.T) {
		s := Signer{Keys: fakeKeys{}, Issuer: "collector", Audience: "collector-ingest"}
		raw, err := s.Sign(issued)
		if err != nil {
			t.Fatal(err)
		}
		if p, err := verifier(trust()).Verify(raw); err != nil || p.Tenant != "div-a" {
			t.Errorf("Verify() = %+v, %v", p, err)
		}
		if pub, err := s.PublicKey("k1"); err != nil || len(pub) != 32 {
			t.Errorf("PublicKey() = %x, %v", pub, err)
		}
	})
	t.Run("given a missing key file when signing then it fails", func(t *testing.T) {
		s := Signer{Keys: fakeKeys{err: usecase.ErrKeyFileMissing}}
		if _, err := s.Sign(issued); !errors.Is(err, usecase.ErrKeyFileMissing) {
			t.Errorf("Sign() = %v", err)
		}
	})
}
