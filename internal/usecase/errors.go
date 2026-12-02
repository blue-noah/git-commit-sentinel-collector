package usecase

import "errors"

var (
	// ErrForbidden means the token is valid but may not write to this tenant (403).
	ErrForbidden = errors.New("forbidden")
	// ErrUnknownTenant means no tenant has the requested slug.
	ErrUnknownTenant = errors.New("unknown tenant")
	// ErrStoreUnavailable wraps storage failures: the client must retry (503).
	ErrStoreUnavailable = errors.New("store unavailable")
)

// RejectReason is the stable code of a content error.
type RejectReason string

// Reject reasons stored in rejected_event.
const (
	RejectBodyTooLarge   RejectReason = "body_too_large"
	RejectUndecodable    RejectReason = "undecodable_body"
	RejectInvalidEvent   RejectReason = "invalid_event"
	RejectSourceMismatch RejectReason = "source_mismatch"
	RejectOutOfWindow    RejectReason = "ts_out_of_window"
)
