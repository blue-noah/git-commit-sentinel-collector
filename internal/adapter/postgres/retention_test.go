package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/usecase"
)

func TestRetention(t *testing.T) {
	ctx := context.Background()
	cutoff := time.Date(2025, 12, 2, 0, 0, 0, 0, time.UTC)
	seed := func(t *testing.T, oldEvents, newEvents int) {
		t.Helper()
		seedTenant(t)
		_, err := adminDB.Exec(`
			INSERT INTO event (id, tenant_id, client_event_id, schema_version, ts, received_at, actor_identity_scheme,
				actor_installation_id, repo_kind, outcome, tool_name, tool_version, git_version, os, arch, payload)
			SELECT gen_random_uuid(), $1, gen_random_uuid(), 1, $2::timestamptz + (CASE WHEN g <= $3::int THEN -1 ELSE 1 END) * interval '1 day',
				now(), 'none', gen_random_uuid(), 'local', 'warned', 'git-commit-sentinel', '1', '2', 'linux', 'amd64', '{}'
			FROM generate_series(1, $3::int + $4::int) g`, testTenantID.String(), cutoff, oldEvents, newEvents)
		if err != nil {
			t.Fatal(err)
		}
		_, err = adminDB.Exec(`INSERT INTO finding (event_id, rule, level) SELECT id, 'r', 'warn' FROM event`)
		if err != nil {
			t.Fatal(err)
		}
		_, err = adminDB.Exec(`
			INSERT INTO rejected_event (id, tenant_id, received_at, reason, detail, body_size, body_sha256)
			VALUES (gen_random_uuid(), $1, $2::timestamptz - interval '1 hour', 'invalid_event', '', 1, decode(repeat('00', 32), 'hex')),
			       (gen_random_uuid(), $1, $2::timestamptz + interval '1 hour', 'invalid_event', '', 1, decode(repeat('00', 32), 'hex'))`,
			testTenantID.String(), cutoff)
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Run("given rows on both sides of the cutoffs when purging then only old rows and their findings go", func(t *testing.T) {
		requireDB(t)
		seed(t, retentionBatch+7, 3)
		report, err := Retention{DB: ingestDB}.PurgeBefore(ctx, cutoff, cutoff)
		if err != nil {
			t.Fatal(err)
		}
		if report != (usecase.PurgeReport{Events: retentionBatch + 7, Rejected: 1}) {
			t.Errorf("report = %+v", report)
		}
		if count(t, `SELECT count(*) FROM event`) != 3 || count(t, `SELECT count(*) FROM finding`) != 3 || count(t, `SELECT count(*) FROM rejected_event`) != 1 {
			t.Error("wrong rows left")
		}
	})
	t.Run("given another instance holding the lock when purging then the round is skipped", func(t *testing.T) {
		requireDB(t)
		seed(t, 1, 0)
		conn, err := adminDB.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, retentionLockID); err != nil {
			t.Fatal(err)
		}
		defer conn.ExecContext(ctx, `SELECT pg_advisory_unlock($1)`, retentionLockID) //nolint:errcheck
		report, err := Retention{DB: ingestDB}.PurgeBefore(ctx, cutoff, cutoff)
		if err != nil || !report.Skipped || count(t, `SELECT count(*) FROM event`) != 1 {
			t.Errorf("report = %+v, %v", report, err)
		}
	})
}
