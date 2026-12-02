package entity

import "strings"

// NormalizeEmail returns the form an email is pseudonymized in: trimmed and lowercase.
func NormalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}
