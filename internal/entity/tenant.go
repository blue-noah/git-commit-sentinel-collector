package entity

import (
	"regexp"
	"uuid"
)

// IdentityMode is the per-tenant policy for storing the commit author (ADR 0008).
type IdentityMode string

// Identity modes.
const (
	IdentityNone  IdentityMode = "none"
	IdentityHMAC  IdentityMode = "hmac"
	IdentityClear IdentityMode = "clear"
)

var tenantSlugPattern = regexp.MustCompile(`^[a-z0-9-]{1,63}$`)

// ValidTenantSlug reports whether s is a well-formed tenant slug (ADR 0004).
func ValidTenantSlug(s string) bool {
	return tenantSlugPattern.MatchString(s)
}

// Tenant is a division whose events are kept apart from the others.
type Tenant struct {
	ID           uuid.UUID
	Slug         string
	IdentityMode IdentityMode
}
