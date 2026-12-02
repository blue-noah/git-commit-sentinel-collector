package usecase

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// RotateKeys replaces the active key of a kind with a new one; the previous
// key becomes retired and keeps verifying or identifying old data (ADR 0005, ADR 0008).
type RotateKeys struct {
	Files    KeyFiles
	Registry KeyRegistry
}

// Execute generates the next kid, retires the active key and registers the new one.
func (u RotateKeys) Execute(ctx context.Context, kind KeyKind) (string, error) {
	var kid string
	err := u.Registry.InKeyLock(ctx, func(tx KeyRegistryTx) error {
		keys, err := tx.Keys(ctx, kind)
		if err != nil {
			return fmt.Errorf("reading %s keys: %w", kind, err)
		}
		if active := activeKid(keys); active != "" {
			if err := u.checkFile(kind, keys, active); err != nil {
				return err
			}
		}
		kid = nextKid(keys)
		// A file for an unregistered kid is left by a rotation whose
		// transaction failed after generating it: it was never used, so it is reused.
		material, err := u.Files.Material(kind, kid)
		if errors.Is(err, ErrKeyFileMissing) {
			material, err = u.Files.Generate(kind, kid)
		}
		if err != nil {
			return fmt.Errorf("preparing %s key %s: %w", kind, kid, err)
		}
		if err := tx.RetireActive(ctx, kind); err != nil {
			return fmt.Errorf("retiring the active %s key: %w", kind, err)
		}
		if err := tx.RegisterActive(ctx, kind, kid, material); err != nil {
			return fmt.Errorf("registering %s key %s: %w", kind, kid, err)
		}
		return nil
	})
	return kid, err
}

// checkFile refuses to rotate away from an active key whose file is unusable:
// that would hide a broken setup until the next restart.
func (u RotateKeys) checkFile(kind KeyKind, keys []RegisteredKey, kid string) error {
	material, err := u.Files.Material(kind, kid)
	if err != nil {
		return fmt.Errorf("%w: %s key %s: %w", ErrKeyInconsistent, kind, kid, err)
	}
	for _, k := range keys {
		if k.Kid == kid && !bytes.Equal(k.Material, material) {
			return fmt.Errorf("%w: file of %s key %s does not match the registry", ErrKeyInconsistent, kind, kid)
		}
	}
	return nil
}

// nextKid returns k<n+1> for the highest registered k<n>.
func nextKid(keys []RegisteredKey) string {
	highest := 0
	for _, k := range keys {
		if n, err := strconv.Atoi(strings.TrimPrefix(k.Kid, "k")); err == nil && n > highest {
			highest = n
		}
	}
	return "k" + strconv.Itoa(highest+1)
}
