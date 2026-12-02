package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/usecase"
)

// retentionBatch bounds each DELETE (ADR 0019).
const retentionBatch = 5000

// Retention implements usecase.RetentionStore on one connection holding a
// session advisory lock: a busy lock means another instance is purging.
type Retention struct {
	DB *sql.DB
}

// PurgeBefore implements usecase.RetentionStore. finding rows follow their
// event through ON DELETE CASCADE.
func (r Retention) PurgeBefore(ctx context.Context, eventsBefore, rejectedBefore time.Time) (usecase.PurgeReport, error) {
	conn, err := r.DB.Conn(ctx)
	if err != nil {
		return usecase.PurgeReport{}, fmt.Errorf("connecting for retention: %w", err)
	}
	defer conn.Close()
	var locked bool
	if err := conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock($1)`, retentionLockID).Scan(&locked); err != nil {
		return usecase.PurgeReport{}, fmt.Errorf("taking the retention lock: %w", err)
	}
	if !locked {
		return usecase.PurgeReport{Skipped: true}, nil
	}
	defer conn.ExecContext(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock($1)`, retentionLockID) //nolint:errcheck // closing the connection releases it anyway

	var report usecase.PurgeReport
	report.Events, err = purge(ctx, conn, `DELETE FROM event WHERE id IN (SELECT id FROM event WHERE ts < $1 LIMIT $2)`, eventsBefore)
	if err != nil {
		return report, fmt.Errorf("purging events: %w", err)
	}
	report.Rejected, err = purge(ctx, conn, `DELETE FROM rejected_event WHERE id IN (SELECT id FROM rejected_event WHERE received_at < $1 LIMIT $2)`, rejectedBefore)
	if err != nil {
		return report, fmt.Errorf("purging rejected events: %w", err)
	}
	return report, nil
}

func purge(ctx context.Context, conn *sql.Conn, query string, before time.Time) (int64, error) {
	var total int64
	for {
		batchCtx, cancel := context.WithTimeout(ctx, TxTimeout)
		res, err := conn.ExecContext(batchCtx, query, before, retentionBatch)
		cancel()
		if err != nil {
			return total, err
		}
		n, _ := res.RowsAffected()
		total += n
		if n < retentionBatch {
			return total, nil
		}
	}
}
