package postgres

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"fmt"
	"time"
	"uuid"

	"github.com/lib/pq"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/entity"
	"github.com/blue-noah/git-commit-sentinel-collector/internal/usecase"
)

// Reports implements usecase.ReportStore on the reports role (ADR 0021).
type Reports struct {
	DB *sql.DB
}

// ReportTimeout bounds one dashboard read; the role's statement_timeout is 30 s.
const ReportTimeout = 10 * time.Second

// Every statement is a full literal (no SQL is assembled at run time). They
// filter on tenant and ts (index event_tenant_ts), and on the source when $3
// is not empty; commit rows are read by scanCommit.
const (
	sourcesSQL = `SELECT DISTINCT tool_name FROM event e WHERE e.tenant_id = $1 AND e.ts >= $2 ORDER BY 1`

	outcomesSQL = `SELECT outcome, count(*) FROM event e WHERE e.tenant_id = $1 AND e.ts >= $2 AND ($3 = '' OR e.tool_name = $3) GROUP BY outcome`

	rulesSQL = `
SELECT f.rule,
    count(*) FILTER (WHERE f.level = 'warn'),
    count(*) FILTER (WHERE f.level = 'error')
FROM event e JOIN finding f ON f.event_id = e.id
WHERE e.tenant_id = $1 AND e.ts >= $2 AND ($3 = '' OR e.tool_name = $3)
GROUP BY f.rule
ORDER BY count(*) DESC, f.rule`

	reposSQL = `
SELECT repo_kind, coalesce(repo_host, ''), coalesce(repo_path, ''), count(*),
    count(*) FILTER (WHERE outcome = 'warned'),
    count(*) FILTER (WHERE outcome = 'rejected')
FROM event e
WHERE e.tenant_id = $1 AND e.ts >= $2 AND ($3 = '' OR e.tool_name = $3)
GROUP BY repo_kind, repo_host, repo_path
ORDER BY count(*) FILTER (WHERE outcome <> 'passed') DESC, count(*) DESC, 2, 3
LIMIT $4`

	recentSQL = `SELECT e.id, e.tenant_id, e.ts, e.tool_name, e.tool_version, e.repo_kind,
    coalesce(e.repo_host, ''), coalesce(e.repo_path, ''), e.outcome,
    coalesce((SELECT json_agg(json_build_object('rule', f.rule, 'level', f.level) ORDER BY f.rule)
              FROM finding f WHERE f.event_id = e.id), '[]')
FROM event e WHERE e.tenant_id = $1 AND e.ts >= $2 AND ($3 = '' OR e.tool_name = $3)
ORDER BY e.ts DESC, e.id DESC LIMIT $4`

	commitsByIDSQL = `SELECT e.id, e.tenant_id, e.ts, e.tool_name, e.tool_version, e.repo_kind,
    coalesce(e.repo_host, ''), coalesce(e.repo_path, ''), e.outcome,
    coalesce((SELECT json_agg(json_build_object('rule', f.rule, 'level', f.level) ORDER BY f.rule)
              FROM finding f WHERE f.event_id = e.id), '[]')
FROM event e WHERE e.id = ANY($1::uuid[]) AND e.tenant_id = ANY($2::uuid[])
ORDER BY e.ts, e.id`
)

// Summary reads every figure in one read-only snapshot.
func (r Reports) Summary(ctx context.Context, q usecase.SummaryQuery) (usecase.Summary, error) {
	ctx, cancel := context.WithTimeout(ctx, ReportTimeout)
	defer cancel()
	tx, err := r.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return usecase.Summary{}, fmt.Errorf("starting the summary: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	id, since := q.TenantID.String(), q.Since
	s := usecase.Summary{Outcomes: map[entity.Outcome]int{}}
	if s.Sources, err = queryList(ctx, tx, sourcesSQL, func(rows *sql.Rows) (string, error) {
		var v string
		return v, rows.Scan(&v)
	}, id, since); err != nil {
		return usecase.Summary{}, fmt.Errorf("reading sources: %w", err)
	}
	outcomes, err := queryList(ctx, tx, outcomesSQL, func(rows *sql.Rows) (struct {
		o string
		n int
	}, error) {
		var v struct {
			o string
			n int
		}
		return v, rows.Scan(&v.o, &v.n)
	}, id, since, q.Source)
	if err != nil {
		return usecase.Summary{}, fmt.Errorf("reading outcomes: %w", err)
	}
	for _, o := range outcomes {
		s.Outcomes[entity.Outcome(o.o)] = o.n
	}
	if s.Rules, err = queryList(ctx, tx, rulesSQL, func(rows *sql.Rows) (usecase.RuleCount, error) {
		var v usecase.RuleCount
		return v, rows.Scan(&v.Rule, &v.Warn, &v.Error)
	}, id, since, q.Source); err != nil {
		return usecase.Summary{}, fmt.Errorf("reading rules: %w", err)
	}
	if s.Repos, err = queryList(ctx, tx, reposSQL, func(rows *sql.Rows) (usecase.RepoCount, error) {
		var v usecase.RepoCount
		var kind string
		err := rows.Scan(&kind, &v.Repo.Host, &v.Repo.Path, &v.Commits, &v.Warned, &v.Rejected)
		v.Repo.Kind = entity.RepoKind(kind)
		return v, err
	}, id, since, q.Source, usecase.TopRepos); err != nil {
		return usecase.Summary{}, fmt.Errorf("reading repositories: %w", err)
	}
	if s.Recent, err = queryList(ctx, tx, recentSQL, scanCommit, id, since, q.Source, usecase.RecentCommits); err != nil {
		return usecase.Summary{}, fmt.Errorf("reading recent commits: %w", err)
	}
	return s, nil
}

// CommitsByID reads the notified events of the given tenants, oldest first.
func (r Reports) CommitsByID(ctx context.Context, ids, tenants []uuid.UUID) ([]usecase.Commit, error) {
	ctx, cancel := context.WithTimeout(ctx, ReportTimeout)
	defer cancel()
	commits, err := queryList(ctx, r.DB, commitsByIDSQL, scanCommit, pq.Array(uuidStrings(ids)), pq.Array(uuidStrings(tenants)))
	if err != nil {
		return nil, fmt.Errorf("reading notified commits: %w", err)
	}
	return commits, nil
}

func uuidStrings(ids []uuid.UUID) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = id.String()
	}
	return out
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func queryList[T any](ctx context.Context, db querier, query string, scan func(*sql.Rows) (T, error), args ...any) ([]T, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	var out []T
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, v)
	}
	return out, closeRows(rows)
}

func scanCommit(rows *sql.Rows) (usecase.Commit, error) {
	var (
		c                       usecase.Commit
		id, tenant, kind, outco string
		findings                []byte
	)
	if err := rows.Scan(&id, &tenant, &c.TS, &c.Source, &c.ToolVersion, &kind, &c.Repo.Host, &c.Repo.Path, &outco, &findings); err != nil {
		return c, err
	}
	if err := parseUUID(id, &c.ID); err != nil {
		return c, err
	}
	if err := parseUUID(tenant, &c.TenantID); err != nil {
		return c, err
	}
	c.Repo.Kind, c.Outcome = entity.RepoKind(kind), entity.Outcome(outco)
	var fs []struct {
		Rule  string `json:"rule"`
		Level string `json:"level"`
	}
	if err := json.Unmarshal(findings, &fs); err != nil {
		return c, fmt.Errorf("decoding findings: %w", err)
	}
	for _, f := range fs {
		c.Findings = append(c.Findings, entity.Finding{Rule: f.Rule, Level: entity.Level(f.Level)})
	}
	return c, nil
}
