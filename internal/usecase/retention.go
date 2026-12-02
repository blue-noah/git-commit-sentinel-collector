package usecase

import (
	"context"
	"time"
)

// Retention periods (ADR 0007): events on ts, rejected events on received_at.
const (
	eventRetentionMonths = 12
	rejectedRetention    = 90 * 24 * time.Hour
)

// PurgeReport tells what one retention run deleted.
type PurgeReport struct {
	Events   int64
	Rejected int64
	// Skipped is set when another instance held the retention lock.
	Skipped bool
}

// RetentionStore deletes expired rows in batches, one instance at a time.
type RetentionStore interface {
	PurgeBefore(ctx context.Context, eventsBefore, rejectedBefore time.Time) (PurgeReport, error)
}

// ApplyRetention deletes data older than the retention periods (ADR 0019).
type ApplyRetention struct {
	Store RetentionStore
	Clock Clock
}

// Execute runs one retention round.
func (u ApplyRetention) Execute(ctx context.Context) (PurgeReport, error) {
	now := u.Clock.Now().UTC()
	return u.Store.PurgeBefore(ctx, now.AddDate(0, -eventRetentionMonths, 0), now.Add(-rejectedRetention))
}
