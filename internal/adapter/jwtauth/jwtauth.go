// Package jwtauth issues and verifies the collector's EdDSA tokens (ADR 0005).
package jwtauth

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/usecase"
)

// ErrUnauthenticated covers every reason a token is not accepted (401). The
// wrapped cause is for logs only.
var ErrUnauthenticated = errors.New("unauthenticated")

// leeway tolerates clock skew between the CLI host and the server.
const leeway = time.Minute

// Claims are the private claims of a collector token.
type Claims struct {
	Tenant string `json:"tenant"`
	Source string `json:"source,omitempty"`
	Scope  string `json:"scope"`
}

// TrustedKey is a registered signing public key.
type TrustedKey struct {
	PublicKey ed25519.PublicKey
	Revoked   bool
}

// TokenRecord is an issued_token row.
type TokenRecord struct {
	Tenant    string
	Source    string
	Scope     string
	ExpiresAt time.Time
	Revoked   bool
}

// TrustStore answers from the registries, normally through a cache.
type TrustStore interface {
	SigningKey(kid string) (TrustedKey, bool)
	Token(jti uuid.UUID) (TokenRecord, bool)
}

// Verifier checks tokens presented to the server.
type Verifier struct {
	Issuer   string
	Audience string
	Trust    TrustStore
	Now      func() time.Time
}

// Verify returns the principal of a valid, registered, unrevoked token.
func (v Verifier) Verify(raw string) (usecase.Principal, error) {
	principal, err := v.verify(raw)
	if err != nil {
		return usecase.Principal{}, fmt.Errorf("%w: %w", ErrUnauthenticated, err)
	}
	return principal, nil
}

func (v Verifier) verify(raw string) (usecase.Principal, error) {
	tok, err := jwt.ParseSigned(raw, []jose.SignatureAlgorithm{jose.EdDSA})
	if err != nil {
		return usecase.Principal{}, fmt.Errorf("parsing: %w", err)
	}
	if len(tok.Headers) != 1 {
		return usecase.Principal{}, errors.New("want exactly one signature")
	}
	kid := tok.Headers[0].KeyID
	key, ok := v.Trust.SigningKey(kid)
	if !ok {
		return usecase.Principal{}, fmt.Errorf("unknown kid %q", kid)
	}
	if key.Revoked {
		return usecase.Principal{}, fmt.Errorf("signing key %q revoked", kid)
	}
	var std jwt.Claims
	var private Claims
	if err := tok.Claims(key.PublicKey, &std, &private); err != nil {
		return usecase.Principal{}, fmt.Errorf("signature: %w", err)
	}
	now := v.Now()
	if std.Expiry == nil || std.ID == "" {
		return usecase.Principal{}, errors.New("exp and jti are required")
	}
	expected := jwt.Expected{Issuer: v.Issuer, AnyAudience: jwt.Audience{v.Audience}, Time: now}
	if err := std.ValidateWithLeeway(expected, leeway); err != nil {
		return usecase.Principal{}, fmt.Errorf("claims: %w", err)
	}
	jti, err := uuid.Parse(std.ID)
	if err != nil {
		return usecase.Principal{}, errors.New("jti is not a uuid")
	}
	record, ok := v.Trust.Token(jti)
	if !ok {
		return usecase.Principal{}, fmt.Errorf("jti %s not registered", jti)
	}
	if record.Revoked {
		return usecase.Principal{}, fmt.Errorf("jti %s revoked", jti)
	}
	if !now.Before(record.ExpiresAt.Add(leeway)) {
		return usecase.Principal{}, fmt.Errorf("jti %s expired", jti)
	}
	if record.Tenant != private.Tenant || record.Source != private.Source || record.Scope != private.Scope {
		return usecase.Principal{}, fmt.Errorf("jti %s claims differ from the registry", jti)
	}
	return usecase.Principal{
		Tenant: private.Tenant, Source: private.Source, Scope: private.Scope, TokenID: jti.String(), ExpiresAt: record.ExpiresAt,
	}, nil
}

// Token is what the CLI signs.
type Token struct {
	JTI       uuid.UUID
	Issuer    string
	Audience  string
	IssuedAt  time.Time
	ExpiresAt time.Time
	Claims    Claims
}

// Sign serializes t signed with key, carrying kid in the header.
func Sign(t Token, kid string, key ed25519.PrivateKey) (string, error) {
	if len(key) != ed25519.PrivateKeySize {
		return "", errors.New("signing key is not an Ed25519 private key")
	}
	opts := (&jose.SignerOptions{}).WithType("JWT").WithHeader(jose.HeaderKey("kid"), kid)
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.EdDSA, Key: key}, opts)
	if err != nil {
		return "", fmt.Errorf("creating signer: %w", err)
	}
	std := jwt.Claims{
		ID:       t.JTI.String(),
		Issuer:   t.Issuer,
		Audience: jwt.Audience{t.Audience},
		IssuedAt: jwt.NewNumericDate(t.IssuedAt),
		Expiry:   jwt.NewNumericDate(t.ExpiresAt),
	}
	raw, err := jwt.Signed(signer).Claims(std).Claims(t.Claims).Serialize()
	if err != nil {
		return "", fmt.Errorf("signing: %w", err)
	}
	return raw, nil
}
