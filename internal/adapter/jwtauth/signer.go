package jwtauth

import (
	"crypto/ed25519"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/usecase"
)

// KeySource reads signing key files.
type KeySource interface {
	Material(kind usecase.KeyKind, kid string) ([]byte, error)
	SigningKey(kid string) (ed25519.PrivateKey, error)
}

// Signer implements usecase.TokenSigner for collector-admin.
type Signer struct {
	Keys     KeySource
	Issuer   string
	Audience string
}

// PublicKey implements usecase.TokenSigner.
func (s Signer) PublicKey(kid string) ([]byte, error) {
	return s.Keys.Material(usecase.SigningKey, kid)
}

// Sign implements usecase.TokenSigner.
func (s Signer) Sign(t usecase.IssuedToken) (string, error) {
	key, err := s.Keys.SigningKey(t.Kid)
	if err != nil {
		return "", err
	}
	return Sign(Token{
		JTI: t.JTI, Issuer: s.Issuer, Audience: s.Audience, IssuedAt: t.IssuedAt, ExpiresAt: t.ExpiresAt,
		Claims: Claims{Tenant: t.Tenant, Source: t.Source, Scope: t.Scope},
	}, t.Kid, key)
}
