package usecase

import (
	"bytes"
	"context"
	"errors"
	"fmt"
)

// KeyKind tells the two families of keys apart (ADR 0005, ADR 0008).
type KeyKind string

// Key kinds.
const (
	PseudonymKey KeyKind = "pseudonym"
	SigningKey   KeyKind = "signing"
)

// KeyStatus is the lifecycle state of a registered key.
type KeyStatus string

// Key statuses; destroyed applies to pseudonym keys, revoked to signing keys.
const (
	KeyActive    KeyStatus = "active"
	KeyRetired   KeyStatus = "retired"
	KeyRevoked   KeyStatus = "revoked"
	KeyDestroyed KeyStatus = "destroyed"
)

// FirstKeyID is the kid generated on the first start.
const FirstKeyID = "k1"

var (
	// ErrKeyFileMissing is returned by KeyFiles when no file exists for a kid.
	ErrKeyFileMissing = errors.New("key file missing")
	// ErrKeyInconsistent stops the service: files and registry disagree (ADR 0008).
	ErrKeyInconsistent = errors.New("key files and registry disagree")
)

// RegisteredKey is a row of the pseudonym_key or signing_key registry.
// Material is the SHA-256 fingerprint (pseudonym) or the public key (signing).
type RegisteredKey struct {
	Kid      string
	Material []byte
	Status   KeyStatus
}

// KeyFiles holds the secret key files, one per kid, mode 0400.
type KeyFiles interface {
	// Material derives the registry material from the file of kid, or ErrKeyFileMissing.
	Material(kind KeyKind, kid string) ([]byte, error)
	// Generate creates the file of kid exclusively and returns its material.
	Generate(kind KeyKind, kid string) ([]byte, error)
}

// KeyRegistry is the database registry of keys.
type KeyRegistry interface {
	// InKeyLock runs fn in one transaction holding the lock that serializes
	// key changes across instances and the CLI.
	InKeyLock(ctx context.Context, fn func(KeyRegistryTx) error) error
}

// KeyRegistryTx reads and writes the registry inside InKeyLock.
type KeyRegistryTx interface {
	Keys(ctx context.Context, kind KeyKind) ([]RegisteredKey, error)
	RegisterActive(ctx context.Context, kind KeyKind, kid string, material []byte) error
	// RetireActive moves the active key of kind, if any, to retired.
	RetireActive(ctx context.Context, kind KeyKind) error
}

// KeyEvent tells the caller what bootstrap did, for logging.
type KeyEvent string

// Key bootstrap outcomes.
const (
	KeysVerified   KeyEvent = "verified"
	KeyRegistered  KeyEvent = "registered existing file"
	KeyGenerated   KeyEvent = "generated"
	KeysNotChecked KeyEvent = "registry present"
)

// BootstrapKeys makes sure each key family has an active key at startup.
type BootstrapKeys struct {
	Files    KeyFiles
	Registry KeyRegistry
}

// Execute prepares the keys of one kind. With an empty registry it registers
// the k1 file, generating it if absent. Pseudonym keys must then match their
// files; signing keys are checked by the CLI before signing (ADR 0005).
// It returns the active kid.
func (u BootstrapKeys) Execute(ctx context.Context, kind KeyKind) (kid string, event KeyEvent, err error) {
	err = u.Registry.InKeyLock(ctx, func(tx KeyRegistryTx) error {
		keys, err := tx.Keys(ctx, kind)
		if err != nil {
			return fmt.Errorf("reading %s keys: %w", kind, err)
		}
		if len(keys) == 0 {
			kid, event, err = u.registerFirst(ctx, tx, kind)
			return err
		}
		if kind == PseudonymKey {
			if err := u.verify(kind, keys); err != nil {
				return err
			}
			event = KeysVerified
		} else {
			event = KeysNotChecked
		}
		kid = activeKid(keys)
		if kid == "" {
			return fmt.Errorf("%w: no active %s key", ErrKeyInconsistent, kind)
		}
		return nil
	})
	return kid, event, err
}

func (u BootstrapKeys) registerFirst(ctx context.Context, tx KeyRegistryTx, kind KeyKind) (string, KeyEvent, error) {
	event := KeyRegistered
	material, err := u.Files.Material(kind, FirstKeyID)
	if errors.Is(err, ErrKeyFileMissing) {
		event = KeyGenerated
		material, err = u.Files.Generate(kind, FirstKeyID)
	}
	if err != nil {
		return "", "", fmt.Errorf("preparing %s key %s: %w", kind, FirstKeyID, err)
	}
	if err := tx.RegisterActive(ctx, kind, FirstKeyID, material); err != nil {
		return "", "", fmt.Errorf("registering %s key %s: %w", kind, FirstKeyID, err)
	}
	return FirstKeyID, event, nil
}

func (u BootstrapKeys) verify(kind KeyKind, keys []RegisteredKey) error {
	for _, k := range keys {
		if k.Status != KeyActive && k.Status != KeyRetired {
			continue
		}
		material, err := u.Files.Material(kind, k.Kid)
		if errors.Is(err, ErrKeyFileMissing) {
			return fmt.Errorf("%w: file of %s key %s is missing", ErrKeyInconsistent, kind, k.Kid)
		}
		if err != nil {
			return fmt.Errorf("reading %s key %s: %w", kind, k.Kid, err)
		}
		if !bytes.Equal(material, k.Material) {
			return fmt.Errorf("%w: file of %s key %s does not match its fingerprint", ErrKeyInconsistent, kind, k.Kid)
		}
	}
	return nil
}

func activeKid(keys []RegisteredKey) string {
	for _, k := range keys {
		if k.Status == KeyActive {
			return k.Kid
		}
	}
	return ""
}
