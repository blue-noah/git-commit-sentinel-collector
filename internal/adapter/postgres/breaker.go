package postgres

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/lib/pq"
)

// ErrCircuitOpen is returned without touching the database while the breaker is open.
var ErrCircuitOpen = errors.New("circuit breaker open")

// BreakerState is exposed in /debug/vars and drives /readyz.
type BreakerState string

// Breaker states.
const (
	BreakerClosed   BreakerState = "closed"
	BreakerOpen     BreakerState = "open"
	BreakerHalfOpen BreakerState = "half-open"
)

// Breaker stops calling the database after consecutive connection errors
// (ADR 0010): closed → open after Threshold errors; after OpenFor one probe
// passes (half-open); its outcome closes or reopens the circuit.
type Breaker struct {
	Threshold int
	OpenFor   time.Duration
	Now       func() time.Time
	// OnChange, when set, is called after every state change, outside the lock.
	OnChange func(from, to BreakerState)

	mu       sync.Mutex
	failures int
	openedAt time.Time
	state    BreakerState
	probing  bool
}

// NewBreaker returns a closed breaker with the ADR 0010 settings.
func NewBreaker() *Breaker {
	return &Breaker{Threshold: 5, OpenFor: 5 * time.Second, Now: time.Now, state: BreakerClosed}
}

// change runs f under the lock, then reports the state change, if any.
func (b *Breaker) change(f func()) {
	b.mu.Lock()
	from := b.state
	f()
	to := b.state
	b.mu.Unlock()
	if from != to && b.OnChange != nil {
		b.OnChange(from, to)
	}
}

// Allow reports whether a call may reach the database.
func (b *Breaker) Allow() (err error) {
	b.change(func() { err = b.allow() })
	return err
}

func (b *Breaker) allow() error {
	switch b.state {
	case BreakerOpen:
		if b.Now().Sub(b.openedAt) < b.OpenFor {
			return ErrCircuitOpen
		}
		b.state = BreakerHalfOpen
		b.probing = true
		return nil
	case BreakerHalfOpen:
		if b.probing {
			return ErrCircuitOpen
		}
		b.probing = true
		return nil
	default:
		return nil
	}
}

// Skip releases an allowed call without an outcome: the caller gave up,
// so the call says nothing about the database.
func (b *Breaker) Skip() {
	b.change(b.skip)
}

func (b *Breaker) skip() {
	if b.probing {
		b.probing = false
		if b.state == BreakerHalfOpen {
			b.openedAt = b.Now().Add(-b.OpenFor) // the next call probes again
			b.state = BreakerOpen
		}
	}
}

// Record updates the breaker with the outcome of an allowed call.
func (b *Breaker) Record(err error) {
	b.change(func() { b.record(err) })
}

func (b *Breaker) record(err error) {
	b.probing = false
	if !isConnectionError(err) {
		b.failures = 0
		b.state = BreakerClosed
		return
	}
	b.failures++
	if b.state == BreakerHalfOpen || b.failures >= b.Threshold {
		b.state = BreakerOpen
		b.openedAt = b.Now()
	}
}

// State returns the current state.
func (b *Breaker) State() BreakerState {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.state
}

// isConnectionError tells errors that say the database is unreachable or
// overloaded from those where it answered (constraint violations and the like).
// Any error that is not a server response (network, timeout, bad connection)
// counts as a connection error; a cancelled request does not.
func isConnectionError(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	var pqErr *pq.Error
	if errors.As(err, &pqErr) {
		switch pqErr.Code.Class() {
		case "08", "53", "57":
			return true
		default:
			return false
		}
	}
	return true
}
