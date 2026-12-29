package main

import (
	"context"
	"expvar"
	"log/slog"
	"time"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/usecase"
)

// Retention runs every hour, starting a minute after startup (ADR 0019).
const (
	retentionEvery      = time.Hour
	retentionFirstDelay = time.Minute
)

type retentionMetrics struct {
	eventsDeleted   expvar.Int
	rejectedDeleted expvar.Int
	lastRun         expvar.String
	lastOutcome     expvar.String
}

// publish registers the metrics in /debug/vars: once per process, expvar
// names are global.
func (m *retentionMetrics) publish() {
	stats := new(expvar.Map).Init()
	stats.Set("events_deleted", &m.eventsDeleted)
	stats.Set("rejected_deleted", &m.rejectedDeleted)
	stats.Set("last_run", &m.lastRun)
	stats.Set("last_outcome", &m.lastOutcome)
	expvar.Publish("collector_retention", stats)
}

func runRetention(ctx context.Context, u usecase.ApplyRetention, log *slog.Logger, m *retentionMetrics) {
	timer := time.NewTimer(retentionFirstDelay)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		retentionRound(ctx, u, log, m)
		timer.Reset(retentionEvery)
	}
}

func retentionRound(ctx context.Context, u usecase.ApplyRetention, log *slog.Logger, m *retentionMetrics) {
	m.lastRun.Set(time.Now().UTC().Format(time.RFC3339))
	report, err := u.Execute(ctx)
	m.eventsDeleted.Add(report.Events)
	m.rejectedDeleted.Add(report.Rejected)
	switch {
	case err != nil:
		m.lastOutcome.Set("error")
		log.Error("retention failed", "cause", err.Error(), "events_deleted", report.Events, "rejected_deleted", report.Rejected)
	case report.Skipped:
		m.lastOutcome.Set("skipped")
		log.Info("retention skipped: another instance holds the lock")
	default:
		m.lastOutcome.Set("ok")
		log.Info("retention done", "events_deleted", report.Events, "rejected_deleted", report.Rejected)
	}
}
