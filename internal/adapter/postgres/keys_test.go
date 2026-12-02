package postgres

import (
	"bytes"
	"context"
	"sync"
	"testing"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/adapter/keyfiles"
	"github.com/blue-noah/git-commit-sentinel-collector/internal/usecase"
)

func inLock(t *testing.T, fn func(usecase.KeyRegistryTx) error) error {
	t.Helper()
	return KeyRegistry{DB: ingestDB}.InKeyLock(context.Background(), fn)
}

func TestKeyRegistry(t *testing.T) {
	ctx := context.Background()
	for _, kind := range []usecase.KeyKind{usecase.PseudonymKey, usecase.SigningKey} {
		t.Run("given an empty registry when registering a "+string(kind)+" key then it is listed as active", func(t *testing.T) {
			requireDB(t)
			material := bytes.Repeat([]byte{1}, 32)
			var keys []usecase.RegisteredKey
			err := inLock(t, func(tx usecase.KeyRegistryTx) error {
				if err := tx.RegisterActive(ctx, kind, "k1", material); err != nil {
					return err
				}
				var err error
				keys, err = tx.Keys(ctx, kind)
				return err
			})
			if err != nil || len(keys) != 1 || keys[0].Kid != "k1" || keys[0].Status != usecase.KeyActive || !bytes.Equal(keys[0].Material, material) {
				t.Errorf("Keys() = %+v, %v", keys, err)
			}
		})
	}
	t.Run("given an active key when registering a second active key then it fails and nothing is kept", func(t *testing.T) {
		requireDB(t)
		material := bytes.Repeat([]byte{1}, 32)
		err := inLock(t, func(tx usecase.KeyRegistryTx) error {
			_ = tx.RegisterActive(ctx, usecase.PseudonymKey, "k1", material)
			return tx.RegisterActive(ctx, usecase.PseudonymKey, "k2", material)
		})
		if err == nil || count(t, `SELECT count(*) FROM pseudonym_key`) != 0 {
			t.Errorf("error = %v", err)
		}
	})
	t.Run("given an unknown kind when using the registry then it fails", func(t *testing.T) {
		requireDB(t)
		_ = inLock(t, func(tx usecase.KeyRegistryTx) error {
			if _, err := tx.Keys(ctx, "other"); err == nil {
				t.Error("Keys() succeeded")
			}
			if err := tx.RegisterActive(ctx, "other", "k1", nil); err == nil {
				t.Error("RegisterActive() succeeded")
			}
			return nil
		})
	})
	t.Run("given instances starting together when bootstrapping then a single k1 is generated", func(t *testing.T) {
		requireDB(t)
		dir := keyfiles.Dir(t.TempDir())
		var wg sync.WaitGroup
		errs := make(chan error, 4)
		for range 4 {
			wg.Go(func() {
				_, _, err := usecase.BootstrapKeys{Files: dir, Registry: KeyRegistry{DB: ingestDB}}.Execute(ctx, usecase.PseudonymKey)
				errs <- err
			})
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Error(err)
			}
		}
		if n := count(t, `SELECT count(*) FROM pseudonym_key`); n != 1 {
			t.Errorf("keys = %d", n)
		}
	})
}
