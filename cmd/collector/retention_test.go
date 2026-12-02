package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/usecase"
)

type stubRetention struct {
	report usecase.PurgeReport
	err    error
}

func (s stubRetention) PurgeBefore(context.Context, time.Time, time.Time) (usecase.PurgeReport, error) {
	return s.report, s.err
}

type wallClock struct{}

func (wallClock) Now() time.Time { return time.Now() }

func TestRetentionRound(t *testing.T) {
	m := newRetentionMetrics()
	cases := []struct {
		name    string
		store   stubRetention
		outcome string
		log     string
	}{
		{"given a successful purge when running a round then counters grow and it logs info", stubRetention{report: usecase.PurgeReport{Events: 4, Rejected: 2}}, "ok", `"events_deleted":4`},
		{"given a busy lock when running a round then it is skipped", stubRetention{report: usecase.PurgeReport{Skipped: true}}, "skipped", "another instance"},
		{"given a database error when running a round then it logs an error", stubRetention{err: errors.New("timeout")}, "error", `"level":"ERROR"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var logs bytes.Buffer
			retentionRound(context.Background(), usecase.ApplyRetention{Store: c.store, Clock: wallClock{}}, slog.New(slog.NewJSONHandler(&logs, nil)), m)
			if m.lastOutcome.Value() != c.outcome || !strings.Contains(logs.String(), c.log) || m.lastRun.Value() == "" {
				t.Errorf("outcome = %s, log = %s", m.lastOutcome.Value(), logs.String())
			}
		})
	}
	if m.eventsDeleted.Value() != 4 || m.rejectedDeleted.Value() != 2 {
		t.Errorf("deleted = %d/%d", m.eventsDeleted.Value(), m.rejectedDeleted.Value())
	}
	t.Run("given a cancelled context when the scheduler runs then it returns", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		runRetention(ctx, usecase.ApplyRetention{Store: stubRetention{}, Clock: wallClock{}}, slog.New(slog.DiscardHandler), &retentionMetrics{})
	})
}
