package usecase

import (
	"context"
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/entity"
)

type fakeTokenRegistry struct {
	fakeTenants
	key       RegisteredKey
	keyErr    error
	recorded  []IssuedToken
	recordErr error
}

func (f *fakeTokenRegistry) ActiveSigningKey(context.Context) (RegisteredKey, error) {
	return f.key, f.keyErr
}
func (f *fakeTokenRegistry) RecordToken(_ context.Context, t IssuedToken) error {
	if f.recordErr != nil {
		return f.recordErr
	}
	f.recorded = append(f.recorded, t)
	return nil
}
func (f *fakeTokenRegistry) RevokeToken(context.Context, uuid.UUID, time.Time) error { return nil }
func (f *fakeTokenRegistry) ListTokens(context.Context) ([]IssuedToken, error)       { return nil, nil }

type fakeSigner struct {
	public  []byte
	readErr error
	signErr error
	signed  []IssuedToken
}

func (f *fakeSigner) PublicKey(string) ([]byte, error) { return f.public, f.readErr }
func (f *fakeSigner) Sign(t IssuedToken) (string, error) {
	if f.signErr != nil {
		return "", f.signErr
	}
	f.signed = append(f.signed, t)
	return "signed." + t.JTI.String(), nil
}

func newIssue() (IssueToken, *fakeTokenRegistry, *fakeSigner) {
	reg := &fakeTokenRegistry{
		fakeTenants: fakeTenants{tenant: entity.Tenant{ID: tenantID, Slug: "div-a", IdentityMode: entity.IdentityHMAC}},
		key:         RegisteredKey{Kid: "k2", Material: []byte("pub2"), Status: KeyActive},
	}
	signer := &fakeSigner{public: []byte("pub2")}
	return IssueToken{Registry: reg, Signer: signer, Clock: fixedClock{}, IDs: &seqIDs{}}, reg, signer
}

func ingestRequest() IssueTokenRequest {
	return IssueTokenRequest{Tenant: "div-a", Source: "git-commit-sentinel", Scope: ScopeEventsWrite, Validity: 365 * 24 * time.Hour, Note: "workstations"}
}

func TestIssueToken(t *testing.T) {
	ctx := context.Background()
	t.Run("given a valid request when issuing then the token is signed with the active key and registered", func(t *testing.T) {
		u, reg, signer := newIssue()
		raw, tok, err := u.Execute(ctx, ingestRequest())
		if err != nil {
			t.Fatal(err)
		}
		if raw != "signed."+tok.JTI.String() || len(signer.signed) != 1 || len(reg.recorded) != 1 || reg.recorded[0] != tok {
			t.Errorf("raw = %s, recorded = %+v", raw, reg.recorded)
		}
		want := IssuedToken{JTI: tok.JTI, TenantID: tenantID, Tenant: "div-a", Kid: "k2", Source: "git-commit-sentinel",
			Scope: ScopeEventsWrite, IssuedAt: now, ExpiresAt: now.Add(365 * 24 * time.Hour), Note: "workstations"}
		if tok != want {
			t.Errorf("token = %+v\nwant    %+v", tok, want)
		}
	})
	t.Run("given a reports request without source when issuing then it is accepted", func(t *testing.T) {
		u, _, _ := newIssue()
		req := ingestRequest()
		req.Scope, req.Source = ScopeReportsRead, ""
		if _, _, err := u.Execute(ctx, req); err != nil {
			t.Error(err)
		}
	})
	invalid := []struct {
		name   string
		mutate func(*IssueTokenRequest)
	}{
		{"given a bad tenant slug when issuing then it is invalid", func(r *IssueTokenRequest) { r.Tenant = "Div A" }},
		{"given an ingest token without source when issuing then it is invalid", func(r *IssueTokenRequest) { r.Source = "" }},
		{"given a reports token with a source when issuing then it is invalid", func(r *IssueTokenRequest) { r.Scope = ScopeReportsRead }},
		{"given an unknown scope when issuing then it is invalid", func(r *IssueTokenRequest) { r.Scope = "admin" }},
		{"given a zero validity when issuing then it is invalid", func(r *IssueTokenRequest) { r.Validity = 0 }},
	}
	for _, c := range invalid {
		t.Run(c.name, func(t *testing.T) {
			u, reg, _ := newIssue()
			req := ingestRequest()
			c.mutate(&req)
			if _, _, err := u.Execute(ctx, req); !errors.Is(err, ErrInvalidTokenRequest) || len(reg.recorded) != 0 {
				t.Errorf("error = %v", err)
			}
		})
	}
	failures := []struct {
		name   string
		mutate func(*fakeTokenRegistry, *fakeSigner)
		want   error
	}{
		{"given an unknown tenant when issuing then it fails", func(r *fakeTokenRegistry, _ *fakeSigner) { r.tenant.Slug = "other" }, ErrUnknownTenant},
		{"given no active signing key when issuing then it fails", func(r *fakeTokenRegistry, _ *fakeSigner) { r.keyErr = errors.New("none") }, nil},
		{"given an unreadable key file when issuing then it fails", func(_ *fakeTokenRegistry, s *fakeSigner) { s.readErr = ErrKeyFileMissing }, ErrKeyFileMissing},
		{"given a key file that does not match the registry when issuing then it is inconsistent", func(_ *fakeTokenRegistry, s *fakeSigner) { s.public = []byte("other") }, ErrKeyInconsistent},
		{"given a signing failure when issuing then nothing is registered", func(_ *fakeTokenRegistry, s *fakeSigner) { s.signErr = errors.New("bad key") }, nil},
		{"given a registry failure when issuing then it fails", func(r *fakeTokenRegistry, _ *fakeSigner) { r.recordErr = errors.New("db") }, nil},
	}
	for _, c := range failures {
		t.Run(c.name, func(t *testing.T) {
			u, reg, signer := newIssue()
			c.mutate(reg, signer)
			_, _, err := u.Execute(ctx, ingestRequest())
			if err == nil || (c.want != nil && !errors.Is(err, c.want)) {
				t.Errorf("error = %v, want %v", err, c.want)
			}
			if len(reg.recorded) != 0 {
				t.Error("token registered")
			}
		})
	}
}
