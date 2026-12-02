package entity

import (
	"strings"
	"testing"
)

func TestValidTenantSlug(t *testing.T) {
	cases := []struct {
		name string
		slug string
		want bool
	}{
		{"given a lowercase slug with dashes when validating then it is valid", "division-a1", true},
		{"given a 63 character slug when validating then it is valid", strings.Repeat("a", 63), true},
		{"given a 64 character slug when validating then it is invalid", strings.Repeat("a", 64), false},
		{"given an empty slug when validating then it is invalid", "", false},
		{"given an uppercase slug when validating then it is invalid", "Division", false},
		{"given a slug with a slash when validating then it is invalid", "a/b", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ValidTenantSlug(c.slug); got != c.want {
				t.Errorf("ValidTenantSlug(%q) = %v, want %v", c.slug, got, c.want)
			}
		})
	}
}

func TestNormalizeEmail(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"given mixed case and spaces when normalizing then it is trimmed and lowercase", "  Dev.Name@Example.COM \n", "dev.name@example.com"},
		{"given a normalized email when normalizing then it is unchanged", "dev@example.com", "dev@example.com"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := NormalizeEmail(c.in); got != c.want {
				t.Errorf("NormalizeEmail(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

func FuzzNormalizeEmail(f *testing.F) {
	f.Add(" Dev@Example.com ")
	f.Add("ÄÖ@ß.de")
	f.Fuzz(func(t *testing.T, email string) {
		once := NormalizeEmail(email)
		if NormalizeEmail(once) != once {
			t.Errorf("NormalizeEmail is not idempotent for %q", email)
		}
		if strings.TrimSpace(once) != once {
			t.Errorf("NormalizeEmail(%q) = %q keeps surrounding space", email, once)
		}
	})
}
