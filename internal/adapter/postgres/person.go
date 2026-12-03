package postgres

import (
	"context"
	"encoding/json/v2"
	"fmt"

	"github.com/lib/pq"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/entity"
	"github.com/blue-noah/git-commit-sentinel-collector/internal/usecase"
)

func identityArrays(ids []usecase.Identity) (values, schemes any) {
	v := make([]string, len(ids))
	s := make([]string, len(ids))
	for i, id := range ids {
		v[i], s[i] = id.Value, id.Scheme
	}
	return pq.Array(v), pq.Array(s)
}

// EventsOf implements usecase.PersonStore.
func (a Admin) EventsOf(ctx context.Context, ids []usecase.Identity) ([]usecase.PersonEvent, error) {
	values, schemes := identityArrays(ids)
	rows, err := a.DB.QueryContext(ctx, `WITH ids AS (SELECT * FROM unnest($1::text[], $2::text[]) AS i(value, scheme))
		SELECT tn.slug, e.client_event_id, e.ts, e.received_at, e.actor_identity_scheme,
			e.repo_kind, coalesce(e.repo_host, ''), coalesce(e.repo_path, ''), e.outcome,
			e.tool_name, e.tool_version, e.git_version, e.os, e.arch,
			coalesce((SELECT json_agg(json_build_object('rule', f.rule, 'level', f.level) ORDER BY f.rule)
			          FROM finding f WHERE f.event_id = e.id), '[]')
		FROM event e
		JOIN ids ON e.actor_identity = ids.value AND e.actor_identity_scheme = ids.scheme
		JOIN tenant tn ON tn.id = e.tenant_id
		ORDER BY e.ts`, values, schemes)
	if err != nil {
		return nil, fmt.Errorf("exporting events: %w", err)
	}
	defer rows.Close()
	var out []usecase.PersonEvent
	for rows.Next() {
		var e usecase.PersonEvent
		var kind string
		var findings []byte
		if err := rows.Scan(&e.Tenant, &e.ClientID, &e.TS, &e.ReceivedAt, &e.Scheme, &kind, &e.Repo.Host, &e.Repo.Path,
			&e.Outcome, &e.Tool.Name, &e.Tool.Version, &e.Environment.GitVersion, &e.Environment.OS, &e.Environment.Arch, &findings); err != nil {
			return nil, fmt.Errorf("exporting events: %w", err)
		}
		e.Repo.Kind = entity.RepoKind(kind)
		var fs []struct {
			Rule  string `json:"rule"`
			Level string `json:"level"`
		}
		if err := json.Unmarshal(findings, &fs); err != nil {
			return nil, fmt.Errorf("exporting findings: %w", err)
		}
		for _, f := range fs {
			e.Findings = append(e.Findings, entity.Finding{Rule: f.Rule, Level: entity.Level(f.Level)})
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// DeleteEventsOf implements usecase.PersonStore; findings follow by cascade.
func (a Admin) DeleteEventsOf(ctx context.Context, ids []usecase.Identity) (int64, error) {
	values, schemes := identityArrays(ids)
	res, err := a.DB.ExecContext(ctx, `WITH ids AS (SELECT * FROM unnest($1::text[], $2::text[]) AS i(value, scheme))
		DELETE FROM event e USING ids
		WHERE e.actor_identity = ids.value AND e.actor_identity_scheme = ids.scheme`, values, schemes)
	if err != nil {
		return 0, fmt.Errorf("deleting events: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// UsablePseudonymKids returns the active and retired pseudonym kids.
func (a Admin) UsablePseudonymKids(ctx context.Context) ([]string, error) {
	rows, err := a.DB.QueryContext(ctx, `SELECT kid FROM pseudonym_key WHERE status IN ('active', 'retired') ORDER BY created_at, kid`)
	if err != nil {
		return nil, fmt.Errorf("listing pseudonym keys: %w", err)
	}
	defer rows.Close()
	var kids []string
	for rows.Next() {
		var kid string
		if err := rows.Scan(&kid); err != nil {
			return nil, fmt.Errorf("listing pseudonym keys: %w", err)
		}
		kids = append(kids, kid)
	}
	return kids, rows.Err()
}
