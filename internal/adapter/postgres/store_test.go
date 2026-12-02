package postgres

import (
	"context"
	"crypto/sha256"
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/entity"
	"github.com/blue-noah/git-commit-sentinel-collector/internal/usecase"
)

var (
	testTenantID = uuid.MustParse("0193a5b0-0000-7000-8000-000000000001")
	testNow      = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
)

func seedTenant(t *testing.T) {
	t.Helper()
	_, err := adminDB.Exec(`INSERT INTO tenant (id, slug, name, identity_mode) VALUES ($1, 'div-a', 'Division A', 'clear')`, testTenantID.String())
	if err != nil {
		t.Fatal(err)
	}
}

func newStore() Store {
	return Store{DB: ingestDB, Breaker: NewBreaker()}
}

func storedEvent(serverID, clientID string, findings ...entity.Finding) usecase.StoredEvent {
	return usecase.StoredEvent{
		ID:         uuid.MustParse(serverID),
		ReceivedAt: testNow,
		Event: entity.Event{
			ID:            uuid.MustParse(clientID),
			SchemaVersion: 1,
			TS:            testNow.Add(-time.Minute),
			Actor:         entity.Actor{InstallationID: uuid.MustParse("0193a5b0-7c1e-7d2a-8f3b-4c5d6e7f8a9c")},
			Repo:          entity.Repo{Kind: entity.RepoRemote, Host: "github.com", Path: "blue-noah/x"},
			Result:        entity.Result{Outcome: entity.OutcomeWarned, Findings: findings},
			Tool:          entity.Tool{Name: "git-commit-sentinel", Version: "1.4.0"},
			Environment:   entity.Environment{GitVersion: "2.52.0", OS: "linux", Arch: "amd64"},
		},
		Identity:       "abc123",
		IdentityScheme: "hmac-sha256/k1",
		Payload:        []byte(`{"event_id":"` + clientID + `"}`),
	}
}

func count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := adminDB.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestFindTenant(t *testing.T) {
	requireDB(t)
	seedTenant(t)
	t.Run("given an existing slug when finding then the tenant is returned", func(t *testing.T) {
		got, err := newStore().FindTenant(context.Background(), "div-a")
		if err != nil {
			t.Fatal(err)
		}
		if got != (entity.Tenant{ID: testTenantID, Slug: "div-a", IdentityMode: entity.IdentityClear}) {
			t.Errorf("tenant = %+v", got)
		}
	})
	t.Run("given an unknown slug when finding then ErrUnknownTenant is returned", func(t *testing.T) {
		if _, err := newStore().FindTenant(context.Background(), "div-z"); !errors.Is(err, usecase.ErrUnknownTenant) {
			t.Errorf("error = %v", err)
		}
	})
}

func TestSaveBatch(t *testing.T) {
	ctx := context.Background()
	t.Run("given new events with findings and a rejection when saving then all rows are written", func(t *testing.T) {
		requireDB(t)
		seedTenant(t)
		sum := sha256.Sum256([]byte("body"))
		batch := usecase.Batch{
			TenantID: testTenantID,
			Events: []usecase.StoredEvent{
				storedEvent("00000000-0000-7000-8000-000000000001", "0193a5b0-7c1e-7d2a-9f3b-000000000001",
					entity.Finding{Rule: "r1", Level: entity.LevelWarn}, entity.Finding{Rule: "r2", Level: entity.LevelError}),
				storedEvent("00000000-0000-7000-8000-000000000002", "0193a5b0-7c1e-7d2a-9f3b-000000000002"),
			},
			Rejected: []usecase.RejectedEvent{
				{ID: uuid.MustParse("00000000-0000-7000-8000-000000000003"), ReceivedAt: testNow, Reason: usecase.RejectInvalidEvent,
					Detail: "ts: required", Raw: []byte(`{"x":1}`), BodySize: 4, BodySHA256: sum},
				{ID: uuid.MustParse("00000000-0000-7000-8000-000000000004"), ReceivedAt: testNow, Reason: usecase.RejectUndecodable,
					Detail: "body is not a JSON array", BodySize: 4, BodySHA256: sum},
			},
		}
		res, err := newStore().SaveBatch(ctx, batch)
		if err != nil {
			t.Fatal(err)
		}
		if res != (usecase.SaveResult{Inserted: 2}) {
			t.Errorf("result = %+v", res)
		}
		if n := count(t, `SELECT count(*) FROM event WHERE tenant_id = $1 AND repo_host = 'github.com' AND actor_identity = 'abc123'`, testTenantID.String()); n != 2 {
			t.Errorf("events = %d", n)
		}
		if n := count(t, `SELECT count(*) FROM finding WHERE event_id = '00000000-0000-7000-8000-000000000001'`); n != 2 {
			t.Errorf("findings = %d", n)
		}
		if n := count(t, `SELECT count(*) FROM rejected_event WHERE raw = '{"x":1}'::bytea AND body_sha256 = $1`, sum[:]); n != 1 {
			t.Errorf("rejected with raw = %d", n)
		}
		if n := count(t, `SELECT count(*) FROM rejected_event WHERE raw IS NULL`); n != 1 {
			t.Errorf("rejected without raw = %d", n)
		}
	})

	t.Run("given an event already stored when saving it again then it is a duplicate", func(t *testing.T) {
		requireDB(t)
		seedTenant(t)
		first := storedEvent("00000000-0000-7000-8000-000000000001", "0193a5b0-7c1e-7d2a-9f3b-000000000001",
			entity.Finding{Rule: "r1", Level: entity.LevelWarn})
		if _, err := newStore().SaveBatch(ctx, usecase.Batch{TenantID: testTenantID, Events: []usecase.StoredEvent{first}}); err != nil {
			t.Fatal(err)
		}
		retry := storedEvent("00000000-0000-7000-8000-000000000009", "0193a5b0-7c1e-7d2a-9f3b-000000000001",
			entity.Finding{Rule: "r1", Level: entity.LevelWarn})
		res, err := newStore().SaveBatch(ctx, usecase.Batch{TenantID: testTenantID, Events: []usecase.StoredEvent{retry}})
		if err != nil {
			t.Fatal(err)
		}
		if res != (usecase.SaveResult{Duplicates: 1}) {
			t.Errorf("result = %+v", res)
		}
		if n := count(t, `SELECT count(*) FROM finding`); n != 1 {
			t.Errorf("findings = %d", n)
		}
	})

	t.Run("given a duplicate with different content when saving then the first write wins and it is mismatched", func(t *testing.T) {
		requireDB(t)
		seedTenant(t)
		first := storedEvent("00000000-0000-7000-8000-000000000001", "0193a5b0-7c1e-7d2a-9f3b-000000000001")
		if _, err := newStore().SaveBatch(ctx, usecase.Batch{TenantID: testTenantID, Events: []usecase.StoredEvent{first}}); err != nil {
			t.Fatal(err)
		}
		changed := storedEvent("00000000-0000-7000-8000-000000000002", "0193a5b0-7c1e-7d2a-9f3b-000000000001")
		changed.Payload = []byte(`{"changed":true}`)
		res, err := newStore().SaveBatch(ctx, usecase.Batch{TenantID: testTenantID, Events: []usecase.StoredEvent{changed}})
		if err != nil {
			t.Fatal(err)
		}
		if res != (usecase.SaveResult{Duplicates: 1, Mismatched: 1}) {
			t.Errorf("result = %+v", res)
		}
	})

	t.Run("given the same event_id sent concurrently when saving then a single row is stored", func(t *testing.T) {
		requireDB(t)
		seedTenant(t)
		const workers = 8
		errs := make(chan error, workers)
		inserted := make(chan int, workers)
		for range workers {
			go func() {
				ev := storedEvent(uuid.NewV7().String(), "0193a5b0-7c1e-7d2a-9f3b-000000000001")
				res, err := newStore().SaveBatch(ctx, usecase.Batch{TenantID: testTenantID, Events: []usecase.StoredEvent{ev}})
				errs <- err
				inserted <- res.Inserted
			}()
		}
		total := 0
		for range workers {
			if err := <-errs; err != nil {
				t.Error(err)
			}
			total += <-inserted
		}
		if total != 1 || count(t, `SELECT count(*) FROM event`) != 1 {
			t.Errorf("inserted = %d", total)
		}
	})

	t.Run("given an empty batch when saving then the database is not called", func(t *testing.T) {
		s := Store{DB: nil, Breaker: NewBreaker()}
		if res, err := s.SaveBatch(ctx, usecase.Batch{}); err != nil || res != (usecase.SaveResult{}) {
			t.Errorf("SaveBatch() = %+v, %v", res, err)
		}
	})

	t.Run("given an open circuit when saving then the database is not called", func(t *testing.T) {
		b := NewBreaker()
		for range 5 {
			_ = b.Allow()
			b.Record(errConn)
		}
		s := Store{DB: nil, Breaker: b}
		ev := storedEvent("00000000-0000-7000-8000-000000000001", "0193a5b0-7c1e-7d2a-9f3b-000000000001")
		if _, err := s.SaveBatch(ctx, usecase.Batch{Events: []usecase.StoredEvent{ev}}); !errors.Is(err, ErrCircuitOpen) {
			t.Errorf("error = %v, want ErrCircuitOpen", err)
		}
		if _, err := s.FindTenant(ctx, "div-a"); !errors.Is(err, ErrCircuitOpen) {
			t.Errorf("error = %v, want ErrCircuitOpen", err)
		}
	})
}

func TestMigrations(t *testing.T) {
	requireDB(t)
	t.Run("given the migrated test database when checking then nothing is pending", func(t *testing.T) {
		if err := CheckMigrations(testDSN()); err != nil {
			t.Errorf("CheckMigrations() = %v", err)
		}
	})
	t.Run("given the ingest role when checking then it can read the applied migrations", func(t *testing.T) {
		if err := CheckMigrations(ingestDSN); err != nil {
			t.Errorf("CheckMigrations() = %v", err)
		}
	})
	t.Run("given an applied migration when migrating again then nothing changes", func(t *testing.T) {
		if err := Migrate(testDSN(), nil); err != nil {
			t.Errorf("Migrate() = %v", err)
		}
	})
	t.Run("given a DSN that is not a URL when migrating then it fails without echoing it", func(t *testing.T) {
		err := Migrate("host=x password=secret", nil)
		if err == nil || containsSecret(err.Error()) {
			t.Errorf("Migrate() = %v", err)
		}
	})
}
