package postgres

import (
	"context"
	"testing"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/entity"
	"github.com/blue-noah/git-commit-sentinel-collector/internal/usecase"
)

func TestPersonData(t *testing.T) {
	ctx := context.Background()
	t.Run("given events of two people when exporting and deleting one then only theirs are touched", func(t *testing.T) {
		requireDB(t)
		seedTenant(t)
		mine := storedEvent("00000000-0000-7000-8000-000000000001", "0193a5b0-7c1e-7d2a-9f3b-000000000001",
			entity.Finding{Rule: "r1", Level: entity.LevelWarn})
		mine.Identity, mine.IdentityScheme = "digest-me", "hmac-sha256/k1"
		clear := storedEvent("00000000-0000-7000-8000-000000000002", "0193a5b0-7c1e-7d2a-9f3b-000000000002")
		clear.Identity, clear.IdentityScheme = "me@example.com", "clear"
		other := storedEvent("00000000-0000-7000-8000-000000000003", "0193a5b0-7c1e-7d2a-9f3b-000000000003")
		other.Identity, other.IdentityScheme = "digest-me", "hmac-sha256/k2"
		if _, err := newStore().SaveBatch(ctx, usecase.Batch{TenantID: testTenantID, Events: []usecase.StoredEvent{mine, clear, other}}); err != nil {
			t.Fatal(err)
		}
		admin := Admin{Store: Store{DB: ingestDB, Breaker: NewBreaker()}}
		ids := []usecase.Identity{{Value: "digest-me", Scheme: "hmac-sha256/k1"}, {Value: "me@example.com", Scheme: "clear"}}
		events, err := admin.EventsOf(ctx, ids)
		if err != nil || len(events) != 2 {
			t.Fatalf("EventsOf() = %+v, %v", events, err)
		}
		var withFindings usecase.PersonEvent
		for _, e := range events {
			if e.Scheme == "hmac-sha256/k1" {
				withFindings = e
			}
		}
		if withFindings.Tenant != "div-a" || len(withFindings.Findings) != 1 || withFindings.Findings[0].Rule != "r1" || withFindings.Repo.Host != "github.com" {
			t.Errorf("event = %+v", withFindings)
		}
		n, err := admin.DeleteEventsOf(ctx, ids)
		if err != nil || n != 2 || count(t, `SELECT count(*) FROM event`) != 1 || count(t, `SELECT count(*) FROM finding`) != 0 {
			t.Errorf("DeleteEventsOf() = %d, %v", n, err)
		}
	})
	t.Run("given retired and destroyed pseudonym keys when listing usable kids then destroyed ones are left out", func(t *testing.T) {
		requireDB(t)
		_, err := adminDB.Exec(`INSERT INTO pseudonym_key (kid, fingerprint, status) VALUES
			('k1', decode(repeat('01', 32), 'hex'), 'destroyed'), ('k2', decode(repeat('02', 32), 'hex'), 'retired'),
			('k3', decode(repeat('03', 32), 'hex'), 'active')`)
		if err != nil {
			t.Fatal(err)
		}
		kids, err := Admin{Store: Store{DB: ingestDB}}.UsablePseudonymKids(ctx)
		if err != nil || len(kids) != 2 || kids[0] != "k2" || kids[1] != "k3" {
			t.Errorf("UsablePseudonymKids() = %v, %v", kids, err)
		}
	})
	t.Run("given a retired key when rotating in the registry then it is not touched", func(t *testing.T) {
		requireDB(t)
		err := KeyRegistry{DB: ingestDB}.InKeyLock(ctx, func(tx usecase.KeyRegistryTx) error {
			if err := tx.RegisterActive(ctx, usecase.SigningKey, "k1", make([]byte, 32)); err != nil {
				return err
			}
			if err := tx.RetireActive(ctx, usecase.SigningKey); err != nil {
				return err
			}
			return tx.RegisterActive(ctx, usecase.SigningKey, "k2", make([]byte, 32))
		})
		if err != nil || count(t, `SELECT count(*) FROM signing_key WHERE status = 'retired' AND retired_at IS NOT NULL`) != 1 {
			t.Errorf("rotation = %v", err)
		}
	})
}
