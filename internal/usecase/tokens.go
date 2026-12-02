package usecase

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"
	"uuid"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/entity"
)

// ScopeReportsRead is the token scope allowed to read reports (ADR 0005).
const ScopeReportsRead = "reports:read"

var (
	// ErrInvalidTokenRequest names a bad CLI input.
	ErrInvalidTokenRequest = errors.New("invalid token request")
	// ErrTokenNotFound is returned when revoking an unknown jti.
	ErrTokenNotFound = errors.New("token not found")
)

var sourcePattern = regexp.MustCompile(`^[a-z0-9-]+$`)

// IssuedToken is a row of the issued_token allowlist.
type IssuedToken struct {
	JTI       uuid.UUID
	TenantID  uuid.UUID
	Tenant    string
	Kid       string
	Source    string
	Scope     string
	IssuedAt  time.Time
	ExpiresAt time.Time
	Note      string
	RevokedAt *time.Time
}

// TokenRegistry stores the allowlist and reads the signing key registry.
type TokenRegistry interface {
	TenantFinder
	ActiveSigningKey(ctx context.Context) (RegisteredKey, error)
	RecordToken(ctx context.Context, t IssuedToken) error
	// RevokeToken returns ErrTokenNotFound for an unknown jti.
	RevokeToken(ctx context.Context, jti uuid.UUID, at time.Time) error
	ListTokens(ctx context.Context) ([]IssuedToken, error)
}

// TokenSigner signs with the private key files.
type TokenSigner interface {
	// PublicKey derives the public key from the private key file of kid.
	PublicKey(kid string) ([]byte, error)
	Sign(t IssuedToken) (string, error)
}

// IssueTokenRequest is the input of `collector-admin token issue`.
type IssueTokenRequest struct {
	Tenant   string
	Source   string
	Scope    string
	Validity time.Duration
	Note     string
}

// IssueToken signs a token and registers its jti (ADR 0005).
type IssueToken struct {
	Registry TokenRegistry
	Signer   TokenSigner
	Clock    Clock
	IDs      IDGenerator
}

// Execute returns the serialized token and its registry row.
func (u IssueToken) Execute(ctx context.Context, req IssueTokenRequest) (string, IssuedToken, error) {
	if err := validateTokenRequest(req); err != nil {
		return "", IssuedToken{}, err
	}
	tenant, err := u.Registry.FindTenant(ctx, req.Tenant)
	if err != nil {
		return "", IssuedToken{}, fmt.Errorf("tenant %q: %w", req.Tenant, err)
	}
	key, err := u.Registry.ActiveSigningKey(ctx)
	if err != nil {
		return "", IssuedToken{}, fmt.Errorf("active signing key: %w", err)
	}
	public, err := u.Signer.PublicKey(key.Kid)
	if err != nil {
		return "", IssuedToken{}, fmt.Errorf("signing key %s: %w", key.Kid, err)
	}
	if !bytes.Equal(public, key.Material) {
		return "", IssuedToken{}, fmt.Errorf("%w: file of signing key %s does not match the registry", ErrKeyInconsistent, key.Kid)
	}
	now := u.Clock.Now().UTC().Truncate(time.Second)
	t := IssuedToken{
		JTI: u.IDs.NewID(), TenantID: tenant.ID, Tenant: tenant.Slug, Kid: key.Kid,
		Source: req.Source, Scope: req.Scope, IssuedAt: now, ExpiresAt: now.Add(req.Validity), Note: req.Note,
	}
	raw, err := u.Signer.Sign(t)
	if err != nil {
		return "", IssuedToken{}, fmt.Errorf("signing: %w", err)
	}
	if err := u.Registry.RecordToken(ctx, t); err != nil {
		return "", IssuedToken{}, fmt.Errorf("registering the token: %w", err)
	}
	return raw, t, nil
}

func validateTokenRequest(req IssueTokenRequest) error {
	switch {
	case !entity.ValidTenantSlug(req.Tenant):
		return fmt.Errorf("%w: tenant must match ^[a-z0-9-]{1,63}$", ErrInvalidTokenRequest)
	case req.Scope == ScopeEventsWrite && !sourcePattern.MatchString(req.Source):
		return fmt.Errorf("%w: an events:write token needs a source such as git-commit-sentinel", ErrInvalidTokenRequest)
	case req.Scope == ScopeReportsRead && req.Source != "":
		return fmt.Errorf("%w: a reports:read token has no source", ErrInvalidTokenRequest)
	case req.Scope != ScopeEventsWrite && req.Scope != ScopeReportsRead:
		return fmt.Errorf("%w: scope must be events:write or reports:read", ErrInvalidTokenRequest)
	case req.Validity <= 0:
		return fmt.Errorf("%w: validity must be positive", ErrInvalidTokenRequest)
	}
	return nil
}
