package postgres

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"uuid"

	"github.com/lib/pq"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/usecase"
)

const eventChannel = "collector_events"

// EventFeed reads the events announced by the event_inserted trigger and
// publishes them to the dashboard streams (ADR 0021).
type EventFeed struct {
	Reports Reports
	Feed    *usecase.Feed
}

// Run listens until ctx ends. After a lost connection the subscribers are
// told to resync: notifications sent meanwhile are gone.
func (f EventFeed) Run(ctx context.Context, dsn string, log *slog.Logger) {
	log = log.With("listener", eventChannel)
	listener := pq.NewListener(dsn, time.Second, time.Minute, listenerEvents(log))
	defer listener.Close()
	// As in TrustCache.Run: Listen blocks while the database is down.
	go func() {
		if err := listener.Listen(eventChannel); err != nil && ctx.Err() == nil {
			log.Error("listening for new events failed", "cause", err.Error())
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case n := <-listener.Notify:
			if n == nil { // reconnected
				f.resync(log, "reconnected")
				continue
			}
			delivered, dropped, err := f.deliver(ctx, n.Extra)
			if err != nil {
				log.Warn("dashboard live update failed", "cause", err.Error())
				f.resync(log, "live update failed")
				continue
			}
			logDropped(log, dropped)
			log.Debug("dashboard live update", "commits", delivered, "streams", f.Feed.Len())
		}
	}
}

func (f EventFeed) resync(log *slog.Logger, reason string) {
	dropped := f.Feed.Resync()
	logDropped(log, dropped)
	log.Info("dashboard streams told to resync", "reason", reason, "streams", f.Feed.Len())
}

// logDropped reports the streams dropped because they fell behind: the
// dashboard reconnects, so it is a warning about the reader, not the collector.
func logDropped(log *slog.Logger, dropped int) {
	if dropped > 0 {
		log.Warn("slow dashboard streams dropped", "count", dropped)
	}
}

// deliver reads the notified commits and publishes them; it returns how many
// commits were read and how many streams were dropped.
func (f EventFeed) deliver(ctx context.Context, payload string) (delivered, dropped int, err error) {
	tenants := f.Feed.Tenants()
	if len(tenants) == 0 {
		return 0, 0, nil
	}
	ids, err := parseIDs(payload)
	if err != nil {
		return 0, 0, err
	}
	commits, err := f.Reports.CommitsByID(ctx, ids, tenants)
	if err != nil {
		return 0, 0, err
	}
	return len(commits), f.Feed.Publish(commits), nil
}

func parseIDs(payload string) ([]uuid.UUID, error) {
	parts := strings.Split(payload, ",")
	ids := make([]uuid.UUID, len(parts))
	for i, p := range parts {
		if err := parseUUID(p, &ids[i]); err != nil {
			return nil, fmt.Errorf("event notification: %w", err)
		}
	}
	return ids, nil
}
