package usecase

import (
	"errors"
	"slices"
	"testing"
	"uuid"
)

var (
	tenantA = uuid.MustParse("0193a5b0-0000-7000-8000-0000000000a1")
	tenantB = uuid.MustParse("0193a5b0-0000-7000-8000-0000000000b1")
)

func commitOf(tenant uuid.UUID, source string) Commit {
	return Commit{ID: uuid.MustParse("0193a5b0-0000-7000-8000-000000000c01"), TenantID: tenant, Source: source}
}

// received drains what is buffered for s without blocking.
func received(s *Subscription) (msgs []FeedMessage, open bool) {
	for {
		select {
		case m, ok := <-s.C:
			if !ok {
				return msgs, false
			}
			msgs = append(msgs, m)
		default:
			return msgs, true
		}
	}
}

func subscribe(t *testing.T, f *Feed, tenant uuid.UUID, source string) *Subscription {
	t.Helper()
	s, err := f.Subscribe(tenant, source)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestFeed(t *testing.T) {
	t.Run("given subscribers of two tenants when a commit is published then only its tenant receives it", func(t *testing.T) {
		var f Feed
		a, b := subscribe(t, &f, tenantA, ""), subscribe(t, &f, tenantB, "")
		f.Publish([]Commit{commitOf(tenantA, "git-commit-sentinel")})
		if msgs, open := received(a); !open || len(msgs) != 1 || msgs[0].Commit.TenantID != tenantA || msgs[0].Resync {
			t.Errorf("tenant A got %+v, open %v", msgs, open)
		}
		if msgs, _ := received(b); len(msgs) != 0 {
			t.Errorf("tenant B got %+v", msgs)
		}
	})
	t.Run("given a subscriber of one source when commits of two sources arrive then it receives its source only", func(t *testing.T) {
		var f Feed
		s := subscribe(t, &f, tenantA, "scriptrunner")
		f.Publish([]Commit{commitOf(tenantA, "git-commit-sentinel"), commitOf(tenantA, "scriptrunner")})
		if msgs, _ := received(s); len(msgs) != 1 || msgs[0].Commit.Source != "scriptrunner" {
			t.Errorf("got %+v", msgs)
		}
	})
	t.Run("given a subscriber when the feed resyncs then it is told to read the summary again", func(t *testing.T) {
		var f Feed
		s := subscribe(t, &f, tenantA, "")
		f.Resync()
		if msgs, _ := received(s); len(msgs) != 1 || !msgs[0].Resync {
			t.Errorf("got %+v", msgs)
		}
	})
	t.Run("given a subscriber that does not read when its buffer is full then it is dropped", func(t *testing.T) {
		var f Feed
		slow := subscribe(t, &f, tenantA, "")
		fast := subscribe(t, &f, tenantB, "")
		for range subscriberBuffer {
			if dropped := f.Publish([]Commit{commitOf(tenantA, "x")}); dropped != 0 {
				t.Fatalf("dropped %d before the buffer was full", dropped)
			}
		}
		if f.Len() != 2 {
			t.Fatalf("dropped before the buffer was full: %d subscribers", f.Len())
		}
		if dropped := f.Publish([]Commit{commitOf(tenantA, "x")}); dropped != 1 {
			t.Errorf("Publish reported %d dropped, want 1", dropped)
		}
		msgs, open := received(slow)
		if open || len(msgs) != subscriberBuffer {
			t.Errorf("slow subscriber: %d messages, open %v", len(msgs), open)
		}
		if f.Len() != 1 || !slices.Equal(f.Tenants(), []uuid.UUID{tenantB}) {
			t.Errorf("subscribers %d, tenants %v", f.Len(), f.Tenants())
		}
		if _, open := received(fast); !open {
			t.Error("the other subscriber was dropped")
		}
	})
	t.Run("given a subscriber with a full buffer when resyncing then it is dropped and counted", func(t *testing.T) {
		var f Feed
		subscribe(t, &f, tenantA, "")
		for range subscriberBuffer {
			f.Publish([]Commit{commitOf(tenantA, "x")})
		}
		if dropped := f.Resync(); dropped != 1 || f.Len() != 0 {
			t.Errorf("Resync dropped %d, %d subscribers left", dropped, f.Len())
		}
	})
	t.Run("given two subscribers of one tenant when listing tenants then it appears once", func(t *testing.T) {
		var f Feed
		subscribe(t, &f, tenantA, "")
		subscribe(t, &f, tenantA, "x")
		if got := f.Tenants(); !slices.Equal(got, []uuid.UUID{tenantA}) {
			t.Errorf("Tenants() = %v", got)
		}
	})
	t.Run("given a subscription when unsubscribing twice then its channel is closed once", func(t *testing.T) {
		var f Feed
		s := subscribe(t, &f, tenantA, "")
		f.Unsubscribe(s)
		f.Unsubscribe(s)
		if _, open := received(s); open || f.Len() != 0 {
			t.Errorf("open %v, subscribers %d", open, f.Len())
		}
	})
	t.Run("given the maximum of subscribers when subscribing then the feed is busy", func(t *testing.T) {
		var f Feed
		for range MaxSubscribers {
			subscribe(t, &f, tenantA, "")
		}
		if _, err := f.Subscribe(tenantA, ""); !errors.Is(err, ErrFeedBusy) {
			t.Errorf("Subscribe() error = %v", err)
		}
	})
	t.Run("given open subscriptions when the feed closes then they end and new ones are refused", func(t *testing.T) {
		var f Feed
		s := subscribe(t, &f, tenantA, "")
		f.Close()
		if _, open := received(s); open {
			t.Error("subscription still open")
		}
		if _, err := f.Subscribe(tenantA, ""); !errors.Is(err, ErrFeedBusy) {
			t.Errorf("Subscribe() after Close error = %v", err)
		}
	})
}
