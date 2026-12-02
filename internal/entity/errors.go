package entity

import "errors"

var (
	// ErrInvalidEvent marks an event that does not satisfy the schema.
	ErrInvalidEvent = errors.New("invalid event")
	// ErrUndecodableBody marks a request body that is not a JSON array.
	ErrUndecodableBody = errors.New("undecodable body")
)

// ValidationError names the field that broke a schema rule.
type ValidationError struct {
	Field  string
	Reason string
}

func (e *ValidationError) Error() string {
	return "invalid event: " + e.Field + ": " + e.Reason
}

// Is makes every ValidationError match ErrInvalidEvent.
func (e *ValidationError) Is(target error) bool {
	return target == ErrInvalidEvent
}

func invalid(field, reason string) error {
	return &ValidationError{Field: field, Reason: reason}
}
