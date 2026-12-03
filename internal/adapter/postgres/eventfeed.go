package postgres

import (
	"context"
	"fmt"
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
func (f EventFeed) Run(ctx context.Context, dsn string, onError func(error)) {
	listener := pq.NewListener(dsn, time.Second, time.Minute, func(_ pq.ListenerEventType, err error) {
		if err != nil {
			onError(fmt.Errorf("event notifications: %w", err))
		}
	})
	defer listener.Close()
	// As in TrustCache.Run: Listen blocks while the database is down.
	go func() {
		if err := listener.Listen(eventChannel); err != nil && ctx.Err() == nil {
			onError(fmt.Errorf("listening for new events: %w", err))
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case n := <-listener.Notify:
			if n == nil { // reconnected
				f.Feed.Resync()
				continue
			}
			if err := f.deliver(ctx, n.Extra); err != nil {
				onError(err)
				f.Feed.Resync()
			}
		}
	}
}

func (f EventFeed) deliver(ctx context.Context, payload string) error {
	tenants := f.Feed.Tenants()
	if len(tenants) == 0 {
		return nil
	}
	ids, err := parseIDs(payload)
	if err != nil {
		return err
	}
	commits, err := f.Reports.CommitsByID(ctx, ids, tenants)
	if err != nil {
		return err
	}
	f.Feed.Publish(commits)
	return nil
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
