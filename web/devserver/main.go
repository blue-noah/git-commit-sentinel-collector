// Command devserver serves the dashboard with in-memory data, for working on
// the page and for its smoke test (ADR 0023). Never deployed.
//
//	go run ./web/devserver            # http://localhost:18480/v1/tenants/demo/dashboard/, token "demo"
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"time"
	"uuid"

	"golang.org/x/time/rate"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/adapter/httpapi"
	"github.com/blue-noah/git-commit-sentinel-collector/internal/entity"
	"github.com/blue-noah/git-commit-sentinel-collector/internal/usecase"
	"github.com/blue-noah/git-commit-sentinel-collector/web"
)

var tenant = entity.Tenant{ID: uuid.MustParse("0193a5b0-0000-7000-8000-00000000d3e0"), Slug: "demo"}

// auth accepts the token "demo" as a reader of tenant demo.
type auth struct{}

func (auth) Verify(raw string) (usecase.Principal, error) {
	if raw != "demo" {
		return usecase.Principal{}, errors.New("unknown token")
	}
	return usecase.Principal{Tenant: "demo", Scope: usecase.ScopeReportsRead, TokenID: "dev", ExpiresAt: time.Now().Add(24 * time.Hour)}, nil
}

type tenants struct{}

func (tenants) FindTenant(_ context.Context, slug string) (entity.Tenant, error) {
	if slug != tenant.Slug {
		return entity.Tenant{}, usecase.ErrUnknownTenant
	}
	return tenant, nil
}

var repos = []entity.Repo{
	{Kind: entity.RepoRemote, Host: "github.com", Path: "blue-noah/git-commit-sentinel"},
	{Kind: entity.RepoRemote, Host: "bitbucket.example.com", Path: "payments/ledger"},
	{Kind: entity.RepoRemote, Host: "bitbucket.example.com", Path: "platform/infra"},
	{Kind: entity.RepoPersonal},
	{Kind: entity.RepoLocal},
}

// commit returns the n-th fake commit: a stable mix of outcomes and findings.
func commit(n int, ts time.Time) usecase.Commit {
	c := usecase.Commit{
		ID: uuid.NewV7(), TenantID: tenant.ID, TS: ts, Source: "git-commit-sentinel", ToolVersion: "0.1.0",
		Repo: repos[n%len(repos)], Outcome: entity.OutcomePassed,
	}
	switch n % 4 {
	case 1:
		c.Outcome, c.Findings = entity.OutcomeWarned, []entity.Finding{{Rule: "description-period", Level: entity.LevelWarn}}
	case 2:
		c.Outcome, c.Findings = entity.OutcomeRejected, []entity.Finding{
			{Rule: "header-length", Level: entity.LevelWarn}, {Rule: "type", Level: entity.LevelError},
		}
	}
	if n%7 == 3 {
		c.Source = "scriptrunner-commit-check"
	}
	return c
}

type summary struct{}

func (summary) Execute(_ context.Context, req usecase.SummaryRequest) (usecase.Summary, error) {
	if err := usecase.AuthorizeReports(req.Principal, req.TenantSlug); err != nil {
		return usecase.Summary{}, err
	}
	if req.Days != 7 && req.Days != 30 {
		return usecase.Summary{}, fmt.Errorf("%w: days must be 7 or 30", usecase.ErrInvalidReportRequest)
	}
	s := usecase.Summary{
		Tenant: "demo", Days: req.Days, Source: req.Source,
		Sources:  []string{"git-commit-sentinel", "scriptrunner-commit-check"},
		Outcomes: map[entity.Outcome]int{},
	}
	rules := map[string]*usecase.RuleCount{}
	byRepo := map[entity.Repo]*usecase.RepoCount{}
	now := time.Now()
	for n := range 12 * req.Days {
		c := commit(n, now.Add(-time.Duration(n)*2*time.Hour))
		if req.Source != "" && c.Source != req.Source {
			continue
		}
		s.Outcomes[c.Outcome]++
		for _, f := range c.Findings {
			if rules[f.Rule] == nil {
				rules[f.Rule] = &usecase.RuleCount{Rule: f.Rule}
			}
			if f.Level == entity.LevelWarn {
				rules[f.Rule].Warn++
			} else {
				rules[f.Rule].Error++
			}
		}
		r := byRepo[c.Repo]
		if r == nil {
			r = &usecase.RepoCount{Repo: c.Repo}
			byRepo[c.Repo] = r
		}
		r.Commits++
		switch c.Outcome {
		case entity.OutcomeWarned:
			r.Warned++
		case entity.OutcomeRejected:
			r.Rejected++
		}
		if len(s.Recent) < usecase.RecentCommits {
			s.Recent = append(s.Recent, c)
		}
	}
	for _, name := range []string{"type", "description-period", "header-length"} {
		if r := rules[name]; r != nil {
			s.Rules = append(s.Rules, *r)
		}
	}
	for _, repo := range repos {
		if r := byRepo[repo]; r != nil {
			s.Repos = append(s.Repos, *r)
		}
	}
	return s, nil
}

func main() {
	addr := flag.String("addr", "127.0.0.1:18480", "listen address")
	every := flag.Duration("every", 2*time.Second, "interval between fake live commits")
	flag.Parse()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	feed := &usecase.Feed{}
	api := httpapi.NewAPI(nil, auth{}, log, httpapi.NewMetrics(), rate.Inf, 1, 1)
	api.Dashboard = &httpapi.Dashboard{Summary: summary{}, Tenants: tenants{}, Feed: feed, Assets: web.Dashboard()}
	go func() {
		for n := 0; ; n++ {
			time.Sleep(*every)
			feed.Publish([]usecase.Commit{commit(n, time.Now())})
		}
	}()
	log.Info("dashboard dev server", "url", "http://localhost"+(*addr)[len("127.0.0.1"):]+"/v1/tenants/demo/dashboard/", "token", "demo")
	if err := http.ListenAndServe(*addr, api.Handler()); err != nil {
		log.Error("serving", "cause", err.Error())
		os.Exit(1)
	}
}
