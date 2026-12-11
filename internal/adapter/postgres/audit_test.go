package postgres

import (
	"context"
	"testing"
	"time"
	"uuid"
)

func TestAudit(t *testing.T) {
	ctx := context.Background()
	t.Run("given recorded commands when listing then they come back oldest first", func(t *testing.T) {
		requireDB(t)
		admin := Admin{Store: Store{DB: ingestDB, Breaker: NewBreaker()}}
		base := time.Now().UTC().Truncate(time.Microsecond)
		old := AuditEntry{ID: uuid.NewV7(), At: base.Add(-48 * time.Hour), Actor: "ops@host", Command: "token revoke", Outcome: "ok", Detail: map[string]any{"jti": "x"}}
		first := AuditEntry{ID: uuid.NewV7(), At: base.Add(-time.Hour), Actor: "ops@host", Command: "tenant add", Outcome: "ok", Detail: map[string]any{"tenant": "div-z"}}
		second := AuditEntry{ID: uuid.NewV7(), At: base, Actor: "ops@host", Command: "person delete", Outcome: "failed", Detail: map[string]any{"error": "boom"}}
		for _, e := range []AuditEntry{second, old, first} {
			if err := admin.RecordAudit(ctx, e); err != nil {
				t.Fatal(err)
			}
		}
		got, err := admin.ListAudit(ctx, base.Add(-2*time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 2 || got[0].ID != first.ID || got[1].ID != second.ID {
			t.Fatalf("ListAudit() = %+v", got)
		}
		if !got[0].At.Equal(first.At) || got[0].Actor != "ops@host" || got[0].Command != "tenant add" || got[0].Detail["tenant"] != "div-z" {
			t.Errorf("entry = %+v", got[0])
		}
		if got[1].Outcome != "failed" || got[1].Detail["error"] != "boom" {
			t.Errorf("entry = %+v", got[1])
		}
	})

	t.Run("given the admin role when changing the audit then it is refused", func(t *testing.T) {
		requireDB(t)
		for _, q := range []string{`UPDATE admin_audit SET outcome = 'ok'`, `DELETE FROM admin_audit`} {
			if _, err := ingestDB.ExecContext(ctx, q); err == nil {
				t.Errorf("%s as collector_ingest succeeded, want permission denied", q)
			}
		}
	})

	t.Run("given an invalid outcome when recording then the database refuses it", func(t *testing.T) {
		requireDB(t)
		admin := Admin{Store: Store{DB: ingestDB, Breaker: NewBreaker()}}
		e := AuditEntry{ID: uuid.NewV7(), At: time.Now(), Actor: "a", Command: "c", Outcome: "maybe"}
		if err := admin.RecordAudit(ctx, e); err == nil {
			t.Error("RecordAudit(outcome maybe) = nil, want an error")
		}
	})
}
