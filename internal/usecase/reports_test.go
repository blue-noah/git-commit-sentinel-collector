package usecase

import (
	"context"
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/entity"
)

type fakeReportStore struct {
	got     SummaryQuery
	summary Summary
	err     error
}

func (f *fakeReportStore) Summary(_ context.Context, q SummaryQuery) (Summary, error) {
	f.got = q
	return f.summary, f.err
}

var reportTenant = entity.Tenant{ID: uuid.MustParse("0193a5b0-0000-7000-8000-00000000000a"), Slug: "div-a"}

func reader(p Principal) Principal {
	p.Tenant, p.Scope = "div-a", ScopeReportsRead
	return p
}

func TestAuthorizeReports(t *testing.T) {
	cases := []struct {
		name string
		p    Principal
		want error
	}{
		{"given a reports token of the tenant when authorizing then it is allowed", reader(Principal{}), nil},
		{"given a reports token of another tenant when authorizing then it is forbidden", Principal{Tenant: "div-b", Scope: ScopeReportsRead}, ErrForbidden},
		{"given an ingest token of the tenant when authorizing then it is forbidden", Principal{Tenant: "div-a", Scope: ScopeEventsWrite}, ErrForbidden},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if err := AuthorizeReports(c.p, "div-a"); !errors.Is(err, c.want) || (c.want == nil && err != nil) {
				t.Errorf("AuthorizeReports() = %v, want %v", err, c.want)
			}
		})
	}
}

func TestReadSummary(t *testing.T) {
	ctx := context.Background()
	t.Run("given a reader of the tenant when reading 30 days of one source then the store gets the tenant, the period and the source", func(t *testing.T) {
		store := &fakeReportStore{summary: Summary{Sources: []string{"git-commit-sentinel"}}}
		u := ReadSummary{Tenants: fakeTenants{tenant: reportTenant}, Store: store, Clock: fixedClock{}}
		s, err := u.Execute(ctx, SummaryRequest{Principal: reader(Principal{}), TenantSlug: "div-a", Days: 30, Source: "git-commit-sentinel"})
		if err != nil {
			t.Fatal(err)
		}
		want := SummaryQuery{TenantID: reportTenant.ID, Since: now.Add(-30 * 24 * time.Hour), Source: "git-commit-sentinel"}
		if store.got.TenantID != want.TenantID || !store.got.Since.Equal(want.Since) || store.got.Source != want.Source {
			t.Errorf("query = %+v, want %+v", store.got, want)
		}
		if s.Tenant != "div-a" || s.Days != 30 || s.Source != "git-commit-sentinel" || len(s.Sources) != 1 {
			t.Errorf("summary = %+v", s)
		}
	})
	t.Run("given 7 days when reading then the period starts a week ago", func(t *testing.T) {
		store := &fakeReportStore{}
		u := ReadSummary{Tenants: fakeTenants{tenant: reportTenant}, Store: store, Clock: fixedClock{}}
		if _, err := u.Execute(ctx, SummaryRequest{Principal: reader(Principal{}), TenantSlug: "div-a", Days: 7}); err != nil {
			t.Fatal(err)
		}
		if !store.got.Since.Equal(now.Add(-7 * 24 * time.Hour)) {
			t.Errorf("since = %v", store.got.Since)
		}
	})
	failures := []struct {
		name    string
		tenants fakeTenants
		store   *fakeReportStore
		req     SummaryRequest
		want    error
	}{
		{"given another tenant's token when reading then it is forbidden", fakeTenants{tenant: reportTenant}, &fakeReportStore{},
			SummaryRequest{Principal: Principal{Tenant: "div-b", Scope: ScopeReportsRead}, TenantSlug: "div-a", Days: 7}, ErrForbidden},
		{"given a period other than 7 or 30 days when reading then the request is invalid", fakeTenants{tenant: reportTenant}, &fakeReportStore{},
			SummaryRequest{Principal: reader(Principal{}), TenantSlug: "div-a", Days: 8}, ErrInvalidReportRequest},
		{"given an unknown tenant when reading then it is forbidden", fakeTenants{tenant: entity.Tenant{Slug: "other"}}, &fakeReportStore{},
			SummaryRequest{Principal: reader(Principal{}), TenantSlug: "div-a", Days: 7}, ErrForbidden},
		{"given the tenant lookup fails when reading then the store is unavailable", fakeTenants{err: errors.New("down")}, &fakeReportStore{},
			SummaryRequest{Principal: reader(Principal{}), TenantSlug: "div-a", Days: 7}, ErrStoreUnavailable},
		{"given the summary read fails when reading then the store is unavailable", fakeTenants{tenant: reportTenant}, &fakeReportStore{err: errors.New("down")},
			SummaryRequest{Principal: reader(Principal{}), TenantSlug: "div-a", Days: 7}, ErrStoreUnavailable},
	}
	for _, c := range failures {
		t.Run(c.name, func(t *testing.T) {
			u := ReadSummary{Tenants: c.tenants, Store: c.store, Clock: fixedClock{}}
			if _, err := u.Execute(ctx, c.req); !errors.Is(err, c.want) {
				t.Errorf("Execute() error = %v, want %v", err, c.want)
			}
		})
	}
}
