package usecase

import (
	"context"
	"testing"
	"time"
)

type fakeRetentionStore struct {
	events, rejected time.Time
}

func (f *fakeRetentionStore) PurgeBefore(_ context.Context, events, rejected time.Time) (PurgeReport, error) {
	f.events, f.rejected = events, rejected
	return PurgeReport{Events: 3, Rejected: 1}, nil
}

func TestApplyRetention(t *testing.T) {
	t.Run("given the current time when applying retention then events older than 12 months and rejections older than 90 days go", func(t *testing.T) {
		store := &fakeRetentionStore{}
		report, err := ApplyRetention{Store: store, Clock: fixedClock{}}.Execute(context.Background())
		if err != nil || report != (PurgeReport{Events: 3, Rejected: 1}) {
			t.Fatalf("Execute() = %+v, %v", report, err)
		}
		if want := time.Date(2025, 12, 2, 12, 0, 0, 0, time.UTC); !store.events.Equal(want) || store.events.Location() != time.UTC {
			t.Errorf("events cutoff = %v, want %v", store.events, want)
		}
		if want := time.Date(2026, 9, 3, 12, 0, 0, 0, time.UTC); !store.rejected.Equal(want) {
			t.Errorf("rejected cutoff = %v, want %v", store.rejected, want)
		}
	})
}
