package postgres

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"time"
	"uuid"
)

// AuditEntry is one collector-admin command in admin_audit (ADR 0024).
// Detail must never hold an email address or a token.
type AuditEntry struct {
	ID      uuid.UUID
	At      time.Time
	Actor   string
	Command string
	Outcome string // ok or failed
	Detail  map[string]any
}

// RecordAudit appends e to admin_audit.
func (a Admin) RecordAudit(ctx context.Context, e AuditEntry) error {
	if e.Detail == nil {
		e.Detail = map[string]any{}
	}
	detail, err := json.Marshal(e.Detail)
	if err != nil {
		return fmt.Errorf("encoding audit detail: %w", err)
	}
	_, err = a.DB.ExecContext(ctx, `
		INSERT INTO admin_audit (id, at, actor, command, outcome, detail)
		VALUES ($1, $2, $3, $4, $5, $6)`,
		e.ID.String(), e.At, e.Actor, e.Command, e.Outcome, string(detail))
	if err != nil {
		return fmt.Errorf("recording audit entry: %w", err)
	}
	return nil
}

// ListAudit returns the entries recorded since since, oldest first.
func (a Admin) ListAudit(ctx context.Context, since time.Time) ([]AuditEntry, error) {
	rows, err := a.DB.QueryContext(ctx, `
		SELECT id, at, actor, command, outcome, detail::text
		FROM admin_audit WHERE at >= $1 ORDER BY at, id`, since)
	if err != nil {
		return nil, fmt.Errorf("reading audit entries: %w", err)
	}
	defer rows.Close()
	var out []AuditEntry
	for rows.Next() {
		var e AuditEntry
		var id, detail string
		if err := rows.Scan(&id, &e.At, &e.Actor, &e.Command, &e.Outcome, &detail); err != nil {
			return nil, fmt.Errorf("reading audit entries: %w", err)
		}
		if err := parseUUID(id, &e.ID); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(detail), &e.Detail); err != nil {
			return nil, fmt.Errorf("decoding audit detail: %w", err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading audit entries: %w", err)
	}
	return out, nil
}
