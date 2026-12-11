package usecase

import (
	"errors"
	"sync"
	"uuid"
)

// Feed limits (ADR 0021).
const (
	// MaxSubscribers bounds the open streams of one instance.
	MaxSubscribers = 100
	// subscriberBuffer is how far a subscriber may fall behind before it is dropped.
	subscriberBuffer = 256
)

// ErrFeedBusy means the instance already serves MaxSubscribers streams (503).
var ErrFeedBusy = errors.New("too many open streams")

// FeedMessage is a new commit, or Resync when commits may have been missed
// and the summary must be read again.
type FeedMessage struct {
	Commit Commit
	Resync bool
}

// Subscription receives the commits of one tenant, optionally of one source.
// C is closed when the subscriber is dropped or the feed closes.
type Subscription struct {
	C      <-chan FeedMessage
	c      chan FeedMessage
	tenant uuid.UUID
	source string
}

// Feed fans the commits notified by the database out to the open streams
// (ADR 0021). The zero value is ready to use.
type Feed struct {
	mu     sync.Mutex
	subs   map[*Subscription]struct{}
	closed bool
}

// Subscribe opens a subscription; source empty means every source.
func (f *Feed) Subscribe(tenant uuid.UUID, source string) (*Subscription, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed || len(f.subs) >= MaxSubscribers {
		return nil, ErrFeedBusy
	}
	if f.subs == nil {
		f.subs = map[*Subscription]struct{}{}
	}
	c := make(chan FeedMessage, subscriberBuffer)
	s := &Subscription{C: c, c: c, tenant: tenant, source: source}
	f.subs[s] = struct{}{}
	return s, nil
}

// Unsubscribe closes a subscription; it is safe to call more than once.
func (f *Feed) Unsubscribe(s *Subscription) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.drop(s)
}

func (f *Feed) drop(s *Subscription) {
	if _, ok := f.subs[s]; ok {
		delete(f.subs, s)
		close(s.c)
	}
}

// Tenants lists the tenants with at least one subscriber: only their
// commits need to be read.
func (f *Feed) Tenants() []uuid.UUID {
	f.mu.Lock()
	defer f.mu.Unlock()
	seen := map[uuid.UUID]bool{}
	var out []uuid.UUID
	for s := range f.subs {
		if !seen[s.tenant] {
			seen[s.tenant] = true
			out = append(out, s.tenant)
		}
	}
	return out
}

// Len is the number of open subscriptions.
func (f *Feed) Len() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.subs)
}

// Publish delivers commits to the matching subscribers and returns how many
// were dropped. A subscriber whose buffer is full is dropped: it reconnects
// and reads the summary again.
func (f *Feed) Publish(commits []Commit) (dropped int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range commits {
		for s := range f.subs {
			if s.tenant == c.TenantID && (s.source == "" || s.source == c.Source) && !f.send(s, FeedMessage{Commit: c}) {
				dropped++
			}
		}
	}
	return dropped
}

// Resync tells every subscriber that commits may have been missed and
// returns how many were dropped because their buffer was full.
func (f *Feed) Resync() (dropped int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for s := range f.subs {
		if !f.send(s, FeedMessage{Resync: true}) {
			dropped++
		}
	}
	return dropped
}

func (f *Feed) send(s *Subscription, m FeedMessage) bool {
	select {
	case s.c <- m:
		return true
	default:
		f.drop(s)
		return false
	}
}

// Close drops every subscriber and refuses new ones: streams end at shutdown.
func (f *Feed) Close() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	for s := range f.subs {
		f.drop(s)
	}
}
