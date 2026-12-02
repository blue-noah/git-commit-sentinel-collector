// Package system adapts the process clock and identifier generation.
package system

import (
	"time"
	"uuid"
)

// Clock implements usecase.Clock with the wall clock.
type Clock struct{}

// Now implements usecase.Clock.
func (Clock) Now() time.Time { return time.Now() }

// IDs implements usecase.IDGenerator with UUIDv7.
type IDs struct{}

// NewID implements usecase.IDGenerator.
func (IDs) NewID() uuid.UUID { return uuid.NewV7() }
