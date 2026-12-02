package usecase

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/entity"
)

// Identity is one stored form of a person: what actor_identity and
// actor_identity_scheme hold for them.
type Identity struct {
	Value  string
	Scheme string
}

// PersonEvent is an exported event row.
type PersonEvent struct {
	Tenant      string
	ClientID    string
	TS          time.Time
	ReceivedAt  time.Time
	Scheme      string
	Repo        entity.Repo
	Outcome     string
	Tool        entity.Tool
	Environment entity.Environment
	Findings    []entity.Finding
}

// PseudonymKeys lists the usable pseudonym keys and computes digests with them.
type PseudonymKeys interface {
	// UsableKids returns the active and retired kids: destroyed keys cannot
	// be computed any more, so their rows are anonymous.
	UsableKids(ctx context.Context) ([]string, error)
	Pseudonymize(kid, normalizedEmail string) (string, error)
}

// PersonStore finds and deletes the events of a set of identities.
type PersonStore interface {
	EventsOf(ctx context.Context, ids []Identity) ([]PersonEvent, error)
	DeleteEventsOf(ctx context.Context, ids []Identity) (int64, error)
}

// PersonData answers access and erasure requests for one email (ADR 0008).
type PersonData struct {
	Keys  PseudonymKeys
	Store PersonStore
}

// ErrNoEmail is returned for an empty email.
var ErrNoEmail = errors.New("email is required")

// Identities returns every stored form the email can have.
func (u PersonData) Identities(ctx context.Context, email string) ([]Identity, error) {
	normalized := entity.NormalizeEmail(email)
	if normalized == "" {
		return nil, ErrNoEmail
	}
	ids := []Identity{{Value: normalized, Scheme: "clear"}}
	kids, err := u.Keys.UsableKids(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing pseudonym keys: %w", err)
	}
	for _, kid := range kids {
		digest, err := u.Keys.Pseudonymize(kid, normalized)
		if err != nil {
			return nil, fmt.Errorf("pseudonym key %s: %w", kid, err)
		}
		ids = append(ids, Identity{Value: digest, Scheme: "hmac-sha256/" + kid})
	}
	return ids, nil
}

// Export returns the events of the email.
func (u PersonData) Export(ctx context.Context, email string) ([]PersonEvent, error) {
	ids, err := u.Identities(ctx, email)
	if err != nil {
		return nil, err
	}
	return u.Store.EventsOf(ctx, ids)
}

// Delete removes the events of the email and returns how many.
func (u PersonData) Delete(ctx context.Context, email string) (int64, error) {
	ids, err := u.Identities(ctx, email)
	if err != nil {
		return 0, err
	}
	return u.Store.DeleteEventsOf(ctx, ids)
}
