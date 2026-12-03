package usecase

import (
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/entity"
)

// Dashboard limits (ADR 0021).
const (
	// TopRepos is how many repositories the summary lists.
	TopRepos = 10
	// RecentCommits is how many of the latest events the summary lists.
	RecentCommits = 50
)

// ErrInvalidReportRequest names a bad query parameter (400).
var ErrInvalidReportRequest = errors.New("invalid report request")

// Commit is one stored event as the dashboard shows it: never an identity.
type Commit struct {
	ID          uuid.UUID
	TenantID    uuid.UUID
	TS          time.Time
	Source      string
	ToolVersion string
	Repo        entity.Repo
	Outcome     entity.Outcome
	Findings    []entity.Finding
}

// RuleCount is how often one rule fired, by level.
type RuleCount struct {
	Rule  string
	Warn  int
	Error int
}

// RepoCount summarizes one repository; personal and local repositories are
// one group each, with no host or path.
type RepoCount struct {
	Repo     entity.Repo
	Commits  int
	Warned   int
	Rejected int
}

// Summary is the dashboard's view of a tenant over a period (ADR 0021).
type Summary struct {
	Tenant   string
	Days     int
	Source   string
	Sources  []string
	Outcomes map[entity.Outcome]int
	Rules    []RuleCount
	Repos    []RepoCount
	Recent   []Commit
}

// SummaryQuery selects the events of a summary.
type SummaryQuery struct {
	TenantID uuid.UUID
	Since    time.Time
	// Source is a tool.name, or empty for every source.
	Source string
}

// ReportStore reads the dashboard data, on the reports role (ADR 0021).
type ReportStore interface {
	// Summary fills every field of Summary except Tenant, Days and Source.
	Summary(ctx context.Context, q SummaryQuery) (Summary, error)
}

// AuthorizeReports checks that a token may read a tenant's reports.
func AuthorizeReports(p Principal, tenantSlug string) error {
	if p.Tenant != tenantSlug || p.Scope != ScopeReportsRead {
		return ErrForbidden
	}
	return nil
}

// ReadSummary builds the dashboard summary.
type ReadSummary struct {
	Tenants TenantFinder
	Store   ReportStore
	Clock   Clock
}

// SummaryRequest is one summary read.
type SummaryRequest struct {
	Principal  Principal
	TenantSlug string
	// Days is 7 or 30.
	Days   int
	Source string
}

// Execute authorizes the request and reads the summary.
func (u ReadSummary) Execute(ctx context.Context, req SummaryRequest) (Summary, error) {
	if err := AuthorizeReports(req.Principal, req.TenantSlug); err != nil {
		return Summary{}, err
	}
	if req.Days != 7 && req.Days != 30 {
		return Summary{}, fmt.Errorf("%w: days must be 7 or 30", ErrInvalidReportRequest)
	}
	tenant, err := ResolveTenant(ctx, u.Tenants, req.TenantSlug)
	if err != nil {
		return Summary{}, err
	}
	s, err := u.Store.Summary(ctx, SummaryQuery{
		TenantID: tenant.ID, Since: u.Clock.Now().Add(-time.Duration(req.Days) * 24 * time.Hour), Source: req.Source,
	})
	if err != nil {
		return Summary{}, fmt.Errorf("%w: reading the summary: %w", ErrStoreUnavailable, err)
	}
	s.Tenant, s.Days, s.Source = tenant.Slug, req.Days, req.Source
	return s, nil
}

// ResolveTenant finds a tenant; an unknown slug is forbidden, as for ingest.
func ResolveTenant(ctx context.Context, tenants TenantFinder, slug string) (entity.Tenant, error) {
	tenant, err := tenants.FindTenant(ctx, slug)
	if errors.Is(err, ErrUnknownTenant) {
		return entity.Tenant{}, ErrForbidden
	}
	if err != nil {
		return entity.Tenant{}, fmt.Errorf("%w: finding tenant: %w", ErrStoreUnavailable, err)
	}
	return tenant, nil
}
