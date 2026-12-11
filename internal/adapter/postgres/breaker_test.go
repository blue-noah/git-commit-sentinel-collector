package postgres

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/lib/pq"
)

type manualClock struct{ t time.Time }

func (c *manualClock) now() time.Time { return c.t }

func newTestBreaker() (*Breaker, *manualClock) {
	clock := &manualClock{t: time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)}
	b := NewBreaker()
	b.Now = clock.now
	return b, clock
}

var errConn = errors.New("dial tcp: connection refused")

func failTimes(b *Breaker, n int) {
	for range n {
		_ = b.Allow()
		b.Record(errConn)
	}
}

func TestBreaker(t *testing.T) {
	t.Run("given a probe whose caller gave up when skipping then the next call probes again", func(t *testing.T) {
		b, clock := newTestBreaker()
		failTimes(b, 5)
		clock.t = clock.t.Add(5 * time.Second)
		if err := b.Allow(); err != nil {
			t.Fatal(err)
		}
		b.Skip()
		if b.State() != BreakerOpen || b.Allow() != nil {
			t.Errorf("state = %s", b.State())
		}
	})
	t.Run("given a closed circuit when skipping then nothing changes", func(t *testing.T) {
		b, _ := newTestBreaker()
		failTimes(b, 4)
		_ = b.Allow()
		b.Skip()
		failTimes(b, 1)
		if b.State() != BreakerOpen {
			t.Errorf("state = %s, want open after the fifth error", b.State())
		}
	})
	t.Run("given callers that gave up when their calls fail then the circuit stays closed", func(t *testing.T) {
		b, _ := newTestBreaker()
		ctx, cancel := context.WithTimeout(context.Background(), -time.Second)
		defer cancel()
		for range 10 {
			_ = Store{Breaker: b}.call(ctx, func(context.Context) error { return context.DeadlineExceeded })
		}
		if b.State() != BreakerClosed {
			t.Errorf("state = %s", b.State())
		}
	})
	t.Run("given live callers when their calls time out then the circuit opens", func(t *testing.T) {
		b, _ := newTestBreaker()
		for range 5 {
			_ = Store{Breaker: b}.call(context.Background(), func(context.Context) error { return context.DeadlineExceeded })
		}
		if b.State() != BreakerOpen {
			t.Errorf("state = %s", b.State())
		}
	})
	t.Run("given 4 connection errors when calling then the circuit stays closed", func(t *testing.T) {
		b, _ := newTestBreaker()
		failTimes(b, 4)
		if b.State() != BreakerClosed || b.Allow() != nil {
			t.Errorf("state = %s", b.State())
		}
	})
	t.Run("given 5 consecutive connection errors when calling then the circuit opens", func(t *testing.T) {
		b, _ := newTestBreaker()
		failTimes(b, 5)
		if b.State() != BreakerOpen || !errors.Is(b.Allow(), ErrCircuitOpen) {
			t.Errorf("state = %s", b.State())
		}
	})
	t.Run("given a success between errors when calling then the count restarts", func(t *testing.T) {
		b, _ := newTestBreaker()
		failTimes(b, 4)
		b.Record(nil)
		failTimes(b, 4)
		if b.State() != BreakerClosed {
			t.Errorf("state = %s", b.State())
		}
	})
	t.Run("given an open circuit when the open time elapses then one probe passes and others wait", func(t *testing.T) {
		b, clock := newTestBreaker()
		failTimes(b, 5)
		clock.t = clock.t.Add(5 * time.Second)
		if err := b.Allow(); err != nil {
			t.Fatalf("probe refused: %v", err)
		}
		if b.State() != BreakerHalfOpen || !errors.Is(b.Allow(), ErrCircuitOpen) {
			t.Errorf("state = %s, second call allowed", b.State())
		}
	})
	t.Run("given a successful probe when recording then the circuit closes", func(t *testing.T) {
		b, clock := newTestBreaker()
		failTimes(b, 5)
		clock.t = clock.t.Add(5 * time.Second)
		_ = b.Allow()
		b.Record(nil)
		if b.State() != BreakerClosed || b.Allow() != nil {
			t.Errorf("state = %s", b.State())
		}
	})
	t.Run("given a failed probe when recording then the circuit reopens for the full time", func(t *testing.T) {
		b, clock := newTestBreaker()
		failTimes(b, 5)
		clock.t = clock.t.Add(5 * time.Second)
		_ = b.Allow()
		b.Record(errConn)
		clock.t = clock.t.Add(4 * time.Second)
		if b.State() != BreakerOpen || !errors.Is(b.Allow(), ErrCircuitOpen) {
			t.Errorf("state = %s", b.State())
		}
	})
	t.Run("given a half-open circuit with no probe in flight when calling then a new probe passes", func(t *testing.T) {
		b, clock := newTestBreaker()
		failTimes(b, 5)
		clock.t = clock.t.Add(5 * time.Second)
		_ = b.Allow()
		b.mu.Lock()
		b.probing = false
		b.mu.Unlock()
		if err := b.Allow(); err != nil {
			t.Errorf("Allow() = %v", err)
		}
	})
}

func TestBreakerOnChange(t *testing.T) {
	t.Run("given an outage and a recovery when calling then every state change is reported once", func(t *testing.T) {
		b, clock := newTestBreaker()
		var got []string
		b.OnChange = func(from, to BreakerState) { got = append(got, string(from)+"→"+string(to)) }

		failTimes(b, 5)
		_ = b.Allow() // still open: no change
		clock.t = clock.t.Add(b.OpenFor)
		_ = b.Allow()
		b.Record(errConn)
		clock.t = clock.t.Add(b.OpenFor)
		_ = b.Allow()
		b.Record(nil)

		want := []string{"closed→open", "open→half-open", "half-open→open", "open→half-open", "half-open→closed"}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("changes = %v, want %v", got, want)
		}
	})
}

func TestIsConnectionError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"given no error when classifying then it is not a connection error", nil, false},
		{"given a cancelled request when classifying then it is not a connection error", fmt.Errorf("q: %w", context.Canceled), false},
		{"given a deadline when classifying then it is a connection error", context.DeadlineExceeded, true},
		{"given a network error when classifying then it is a connection error", errConn, true},
		{"given a connection exception when classifying then it is a connection error", &pq.Error{Code: "08006"}, true},
		{"given too many connections when classifying then it is a connection error", &pq.Error{Code: "53300"}, true},
		{"given a statement timeout when classifying then it is a connection error", &pq.Error{Code: "57014"}, true},
		{"given a unique violation when classifying then it is not a connection error", &pq.Error{Code: "23505"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := isConnectionError(c.err); got != c.want {
				t.Errorf("isConnectionError(%v) = %v, want %v", c.err, got, c.want)
			}
		})
	}
}
