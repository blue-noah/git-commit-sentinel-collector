package usecase

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/entity"
)

// ScopeEventsWrite is the token scope allowed to ingest (ADR 0005).
const ScopeEventsWrite = "events:write"

// Principal is what a verified token grants.
type Principal struct {
	Tenant string
	Source string
	Scope  string
	// TokenID is the jti, the key of the per-token rate limit.
	TokenID string
	// ExpiresAt bounds the dashboard session (ADR 0022).
	ExpiresAt time.Time
}

// IngestRequest is one POST of a batch.
type IngestRequest struct {
	TenantSlug string
	Principal  Principal
	Body       []byte
	// BodyTooLarge is set when the body exceeded the limit; Body is then partial.
	BodyTooLarge bool
	BodySize     int
}

// IngestResult is reported back to the client, for debugging only (ADR 0006).
type IngestResult struct {
	Accepted   int
	Duplicates int
	Rejected   int
	Mismatched int
	Reasons    map[RejectReason]int
}

// TimeWindow bounds the accepted ts (ADR 0007).
type TimeWindow struct {
	FutureTolerance time.Duration
	MaxAge          time.Duration
}

// IngestEvents validates a batch and stores it in one transaction.
type IngestEvents struct {
	Tenants       TenantFinder
	Store         EventStore
	Pseudonymizer Pseudonymizer
	Clock         Clock
	IDs           IDGenerator
	Window        TimeWindow
}

// Execute runs the use case. Content errors never fail it: they become
// rejected events. Errors are ErrForbidden or ErrStoreUnavailable.
func (u IngestEvents) Execute(ctx context.Context, req IngestRequest) (IngestResult, error) {
	if req.Principal.Tenant != req.TenantSlug || req.Principal.Scope != ScopeEventsWrite {
		return IngestResult{}, ErrForbidden
	}
	tenant, err := u.Tenants.FindTenant(ctx, req.TenantSlug)
	if errors.Is(err, ErrUnknownTenant) {
		return IngestResult{}, ErrForbidden
	}
	if err != nil {
		return IngestResult{}, fmt.Errorf("%w: finding tenant: %w", ErrStoreUnavailable, err)
	}

	b := batchBuilder{
		u:      u,
		tenant: tenant,
		source: req.Principal.Source,
		now:    u.Clock.Now().UTC(),
		size:   req.BodySize,
		sum:    sha256.Sum256(req.Body),
		seen:   map[uuid.UUID]bool{},
		batch:  Batch{TenantID: tenant.ID},
	}
	b.build(req)

	saved, err := u.Store.SaveBatch(ctx, b.batch)
	if err != nil {
		return IngestResult{}, fmt.Errorf("%w: saving batch: %w", ErrStoreUnavailable, err)
	}
	return IngestResult{
		Accepted:   saved.Inserted,
		Duplicates: saved.Duplicates + b.inBatchDuplicates,
		Rejected:   len(b.batch.Rejected),
		Mismatched: saved.Mismatched,
		Reasons:    b.reasons,
	}, nil
}

type batchBuilder struct {
	u                 IngestEvents
	tenant            entity.Tenant
	source            string
	now               time.Time
	size              int
	sum               [32]byte
	seen              map[uuid.UUID]bool
	inBatchDuplicates int
	reasons           map[RejectReason]int
	batch             Batch
}

func (b *batchBuilder) build(req IngestRequest) {
	if req.BodyTooLarge {
		b.reject(RejectBodyTooLarge, "body over the size limit", nil)
		return
	}
	raws, err := entity.SplitBatch(req.Body)
	if err != nil {
		b.reject(RejectUndecodable, "body is not a JSON array", nil)
		return
	}
	for _, raw := range raws {
		b.add(raw)
	}
}

func (b *batchBuilder) add(raw []byte) {
	redacted, readable := entity.RedactEmail(raw)
	if !readable {
		redacted = nil
	}
	ev, err := entity.ParseEvent(raw)
	if err != nil {
		b.reject(RejectInvalidEvent, detail(err), redacted)
		return
	}
	if ev.Tool.Name != b.source {
		b.reject(RejectSourceMismatch, "tool.name differs from the token source", redacted)
		return
	}
	if ev.TS.After(b.now.Add(b.u.Window.FutureTolerance)) || ev.TS.Before(b.now.Add(-b.u.Window.MaxAge)) {
		b.reject(RejectOutOfWindow, "ts outside the accepted window", redacted)
		return
	}
	if b.seen[ev.ID] {
		b.inBatchDuplicates++
		return
	}
	b.seen[ev.ID] = true
	ev.Result.Findings = dedupeFindings(ev.Result.Findings)
	identity, scheme := b.identity(ev.Actor.Email)
	ev.Actor.Email = ""
	b.batch.Events = append(b.batch.Events, StoredEvent{
		ID:             b.u.IDs.NewID(),
		ReceivedAt:     b.now,
		Event:          ev,
		Identity:       identity,
		IdentityScheme: scheme,
		Payload:        redacted,
	})
}

func (b *batchBuilder) identity(email string) (identity, scheme string) {
	normalized := entity.NormalizeEmail(email)
	switch b.tenant.IdentityMode {
	case entity.IdentityClear:
		return normalized, "clear"
	case entity.IdentityNone:
		return "", "none"
	default:
		digest, kid := b.u.Pseudonymizer.Pseudonymize(normalized)
		return digest, "hmac-sha256/" + kid
	}
}

func (b *batchBuilder) reject(reason RejectReason, detail string, raw []byte) {
	if b.reasons == nil {
		b.reasons = map[RejectReason]int{}
	}
	b.reasons[reason]++
	b.batch.Rejected = append(b.batch.Rejected, RejectedEvent{
		ID:         b.u.IDs.NewID(),
		ReceivedAt: b.now,
		Reason:     reason,
		Detail:     detail,
		Raw:        raw,
		BodySize:   b.size,
		BodySHA256: b.sum,
	})
}

// detail keeps only the field and rule of a validation error, never values.
func detail(err error) string {
	var ve *entity.ValidationError
	if errors.As(err, &ve) {
		return ve.Field + ": " + ve.Reason
	}
	return "not decodable against the schema"
}

// dedupeFindings keeps one finding per rule; error wins over warn.
func dedupeFindings(findings []entity.Finding) []entity.Finding {
	out := make([]entity.Finding, 0, len(findings))
	index := map[string]int{}
	for _, f := range findings {
		i, found := index[f.Rule]
		if !found {
			index[f.Rule] = len(out)
			out = append(out, f)
			continue
		}
		if f.Level == entity.LevelError {
			out[i].Level = entity.LevelError
		}
	}
	return out
}
