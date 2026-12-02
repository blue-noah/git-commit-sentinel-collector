package postgres

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"time"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/entity"
	"github.com/blue-noah/git-commit-sentinel-collector/internal/usecase"
)

// Store implements usecase.EventStore and usecase.TenantFinder.
type Store struct {
	DB      *sql.DB
	Breaker *Breaker
}

// saveBatchSQL writes events, findings and rejected events in one statement
// (ADR 0010). Duplicates are input rows the insert did not return; a duplicate
// is mismatched when the stored payload differs (first write wins, ADR 0003).
const saveBatchSQL = `
WITH input AS (
    SELECT * FROM jsonb_to_recordset($2::jsonb) AS x(
        id uuid, client_event_id uuid, schema_version smallint, ts timestamptz,
        received_at timestamptz, actor_identity text, actor_identity_scheme text,
        actor_installation_id uuid, repo_kind text, repo_host text, repo_path text,
        outcome text, tool_name text, tool_version text, git_version text, os text,
        arch text, payload jsonb, findings jsonb)
), inserted AS (
    INSERT INTO event (id, tenant_id, client_event_id, schema_version, ts, received_at,
        actor_identity, actor_identity_scheme, actor_installation_id, repo_kind, repo_host,
        repo_path, outcome, tool_name, tool_version, git_version, os, arch, payload)
    SELECT id, $1, client_event_id, schema_version, ts, received_at, actor_identity,
        actor_identity_scheme, actor_installation_id, repo_kind, repo_host, repo_path,
        outcome, tool_name, tool_version, git_version, os, arch, payload
    FROM input
    ON CONFLICT (tenant_id, client_event_id) DO NOTHING
    RETURNING id
), inserted_findings AS (
    INSERT INTO finding (event_id, rule, level)
    SELECT x.id, f.rule, f.level
    FROM inserted i
    JOIN input x ON x.id = i.id
    CROSS JOIN LATERAL jsonb_to_recordset(x.findings) AS f(rule text, level text)
), inserted_rejected AS (
    INSERT INTO rejected_event (id, tenant_id, received_at, reason, detail, raw, body_size, body_sha256)
    SELECT id, $1, received_at, reason, detail, decode(raw, 'base64'), body_size, decode(body_sha256, 'hex')
    FROM jsonb_to_recordset($3::jsonb) AS r(
        id uuid, received_at timestamptz, reason text, detail text, raw text,
        body_size integer, body_sha256 text)
)
SELECT
    (SELECT count(*) FROM inserted),
    (SELECT count(*) FROM input x JOIN event e
        ON e.tenant_id = $1 AND e.client_event_id = x.client_event_id
        WHERE e.payload <> x.payload)
`

type eventRow struct {
	ID                  string         `json:"id"`
	ClientEventID       string         `json:"client_event_id"`
	SchemaVersion       int            `json:"schema_version"`
	TS                  time.Time      `json:"ts"`
	ReceivedAt          time.Time      `json:"received_at"`
	ActorIdentity       *string        `json:"actor_identity"`
	ActorIdentityScheme string         `json:"actor_identity_scheme"`
	ActorInstallationID string         `json:"actor_installation_id"`
	RepoKind            string         `json:"repo_kind"`
	RepoHost            *string        `json:"repo_host"`
	RepoPath            *string        `json:"repo_path"`
	Outcome             string         `json:"outcome"`
	ToolName            string         `json:"tool_name"`
	ToolVersion         string         `json:"tool_version"`
	GitVersion          string         `json:"git_version"`
	OS                  string         `json:"os"`
	Arch                string         `json:"arch"`
	Payload             jsontext.Value `json:"payload"`
	Findings            []findingRow   `json:"findings"`
}

type findingRow struct {
	Rule  string `json:"rule"`
	Level string `json:"level"`
}

type rejectedRow struct {
	ID         string    `json:"id"`
	ReceivedAt time.Time `json:"received_at"`
	Reason     string    `json:"reason"`
	Detail     string    `json:"detail"`
	Raw        *string   `json:"raw"`
	BodySize   int       `json:"body_size"`
	BodySHA256 string    `json:"body_sha256"`
}

// SaveBatch implements usecase.EventStore.
func (s Store) SaveBatch(ctx context.Context, b usecase.Batch) (usecase.SaveResult, error) {
	if len(b.Events) == 0 && len(b.Rejected) == 0 {
		return usecase.SaveResult{}, nil
	}
	events, rejected, err := encodeBatch(b)
	if err != nil {
		return usecase.SaveResult{}, err
	}
	var inserted, mismatched int
	err = s.call(ctx, func(ctx context.Context) error {
		return s.DB.QueryRowContext(ctx, saveBatchSQL, b.TenantID.String(), events, rejected).Scan(&inserted, &mismatched)
	})
	if err != nil {
		return usecase.SaveResult{}, fmt.Errorf("saving batch: %w", err)
	}
	return usecase.SaveResult{
		Inserted:   inserted,
		Duplicates: len(b.Events) - inserted,
		Mismatched: mismatched,
	}, nil
}

// FindTenant implements usecase.TenantFinder.
func (s Store) FindTenant(ctx context.Context, slug string) (entity.Tenant, error) {
	var (
		t       entity.Tenant
		id      string
		mode    string
		readErr error
	)
	err := s.call(ctx, func(ctx context.Context) error {
		readErr = s.DB.QueryRowContext(ctx,
			`SELECT id, slug, identity_mode FROM tenant WHERE slug = $1`, slug).Scan(&id, &t.Slug, &mode)
		if errors.Is(readErr, sql.ErrNoRows) {
			return nil
		}
		return readErr
	})
	if err != nil {
		return entity.Tenant{}, fmt.Errorf("finding tenant: %w", err)
	}
	if errors.Is(readErr, sql.ErrNoRows) {
		return entity.Tenant{}, usecase.ErrUnknownTenant
	}
	t.IdentityMode = entity.IdentityMode(mode)
	return t, parseUUID(id, &t.ID)
}

// call runs fn under the breaker with the transaction timeout.
func (s Store) call(ctx context.Context, fn func(context.Context) error) error {
	if err := s.Breaker.Allow(); err != nil {
		return err
	}
	callCtx, cancel := context.WithTimeout(ctx, TxTimeout)
	defer cancel()
	err := fn(callCtx)
	if ctx.Err() != nil {
		// The caller ended first (client gone, request deadline): whatever
		// failed was caused by that, not by the database.
		s.Breaker.Skip()
		return err
	}
	s.Breaker.Record(err)
	return err
}

func encodeBatch(b usecase.Batch) (events, rejected []byte, err error) {
	eventRows := make([]eventRow, 0, len(b.Events))
	for _, se := range b.Events {
		ev := se.Event
		row := eventRow{
			ID:                  se.ID.String(),
			ClientEventID:       ev.ID.String(),
			SchemaVersion:       ev.SchemaVersion,
			TS:                  ev.TS,
			ReceivedAt:          se.ReceivedAt,
			ActorIdentity:       optional(se.Identity),
			ActorIdentityScheme: se.IdentityScheme,
			ActorInstallationID: ev.Actor.InstallationID.String(),
			RepoKind:            string(ev.Repo.Kind),
			RepoHost:            optional(ev.Repo.Host),
			RepoPath:            optional(ev.Repo.Path),
			Outcome:             string(ev.Result.Outcome),
			ToolName:            ev.Tool.Name,
			ToolVersion:         ev.Tool.Version,
			GitVersion:          ev.Environment.GitVersion,
			OS:                  ev.Environment.OS,
			Arch:                ev.Environment.Arch,
			Payload:             se.Payload,
			Findings:            make([]findingRow, 0, len(ev.Result.Findings)),
		}
		for _, f := range ev.Result.Findings {
			row.Findings = append(row.Findings, findingRow{Rule: f.Rule, Level: string(f.Level)})
		}
		eventRows = append(eventRows, row)
	}
	rejectedRows := make([]rejectedRow, 0, len(b.Rejected))
	for _, r := range b.Rejected {
		row := rejectedRow{
			ID:         r.ID.String(),
			ReceivedAt: r.ReceivedAt,
			Reason:     string(r.Reason),
			Detail:     r.Detail,
			BodySize:   r.BodySize,
			BodySHA256: hex.EncodeToString(r.BodySHA256[:]),
		}
		if r.Raw != nil {
			raw := base64.StdEncoding.EncodeToString(r.Raw)
			row.Raw = &raw
		}
		rejectedRows = append(rejectedRows, row)
	}
	if events, err = json.Marshal(eventRows); err != nil {
		return nil, nil, fmt.Errorf("encoding events: %w", err)
	}
	if rejected, err = json.Marshal(rejectedRows); err != nil {
		return nil, nil, fmt.Errorf("encoding rejected events: %w", err)
	}
	return events, rejected, nil
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
