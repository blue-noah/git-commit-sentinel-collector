// Package usecase holds the application rules and the ports they depend on
// (ADR 0001).
package usecase

import (
	"context"
	"time"
	"uuid"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/entity"
)

// Clock gives the current time (ADR 0007).
type Clock interface {
	Now() time.Time
}

// IDGenerator gives server-side UUIDv7 identifiers (ADR 0003).
type IDGenerator interface {
	NewID() uuid.UUID
}

// TenantFinder resolves a tenant by slug.
type TenantFinder interface {
	// FindTenant returns ErrUnknownTenant when no tenant has that slug.
	FindTenant(ctx context.Context, slug string) (entity.Tenant, error)
}

// Pseudonymizer computes the HMAC of a normalized email with the active key (ADR 0008).
type Pseudonymizer interface {
	Pseudonymize(normalizedEmail string) (digestHex, kid string)
}

// EventStore persists one batch in a single transaction (ADR 0006, ADR 0010).
type EventStore interface {
	SaveBatch(ctx context.Context, batch Batch) (SaveResult, error)
}

// Batch is everything one request writes.
type Batch struct {
	TenantID uuid.UUID
	Events   []StoredEvent
	Rejected []RejectedEvent
}

// StoredEvent is a valid event ready to be stored.
type StoredEvent struct {
	ID         uuid.UUID
	ReceivedAt time.Time
	Event      entity.Event
	// Identity is the stored form of the author: HMAC hex, email or empty (none).
	Identity       string
	IdentityScheme string
	// Payload is the event as received, without actor.email.
	Payload []byte
}

// RejectedEvent is a content error kept for diagnosis (ADR 0006).
type RejectedEvent struct {
	ID         uuid.UUID
	ReceivedAt time.Time
	Reason     RejectReason
	Detail     string
	// Raw is the event without actor.email, nil when it is not readable.
	Raw        []byte
	BodySize   int
	BodySHA256 [32]byte
}

// SaveResult tells how many events were new and how many were already stored.
type SaveResult struct {
	Inserted   int
	Duplicates int
	// Mismatched counts duplicates whose stored payload differs: first write wins (ADR 0003).
	Mismatched int
}
