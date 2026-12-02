// Package keyfiles keeps the secret keys as files, one per kid, readable only
// by the service user (ADR 0005, ADR 0008).
package keyfiles

import (
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/usecase"
)

const keySize = 32 // HMAC-SHA256 secret and Ed25519 seed

var kidPattern = regexp.MustCompile(`^k[1-9][0-9]{0,5}$`)

// ErrInsecureFile is returned for a key file readable by group or others.
var ErrInsecureFile = errors.New("key file is readable by group or others")

// Dir implements usecase.KeyFiles on a directory.
type Dir string

func (d Dir) path(kind usecase.KeyKind, kid string) (string, error) {
	if !kidPattern.MatchString(kid) {
		return "", fmt.Errorf("invalid kid %q", kid)
	}
	if kind != usecase.PseudonymKey && kind != usecase.SigningKey {
		return "", fmt.Errorf("invalid key kind %q", kind)
	}
	return filepath.Join(string(d), string(kind)+"-"+kid+".key"), nil
}

// Material implements usecase.KeyFiles.
func (d Dir) Material(kind usecase.KeyKind, kid string) ([]byte, error) {
	secret, err := d.secret(kind, kid)
	if err != nil {
		return nil, err
	}
	return material(kind, secret), nil
}

// Generate implements usecase.KeyFiles: the file is created exclusively with mode 0400.
func (d Dir) Generate(kind usecase.KeyKind, kid string) ([]byte, error) {
	path, err := d.path(kind, kid)
	if err != nil {
		return nil, err
	}
	secret := make([]byte, keySize)
	_, _ = rand.Read(secret) // crypto/rand.Read never fails (Go 1.24+).
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o400)
	if err != nil {
		return nil, fmt.Errorf("creating key file %s: %w", filepath.Base(path), err)
	}
	if _, err := f.Write(secret); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("writing key file %s: %w", filepath.Base(path), err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("syncing key file %s: %w", filepath.Base(path), err)
	}
	if err := f.Close(); err != nil {
		return nil, fmt.Errorf("closing key file %s: %w", filepath.Base(path), err)
	}
	return material(kind, secret), nil
}

// Pseudonymizer loads the HMAC key kid.
func (d Dir) Pseudonymizer(kid string) (*Pseudonymizer, error) {
	secret, err := d.secret(usecase.PseudonymKey, kid)
	if err != nil {
		return nil, err
	}
	return &Pseudonymizer{kid: kid, secret: secret}, nil
}

// SigningKey loads the Ed25519 private key kid, for the CLI only.
func (d Dir) SigningKey(kid string) (ed25519.PrivateKey, error) {
	seed, err := d.secret(usecase.SigningKey, kid)
	if err != nil {
		return nil, err
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

func (d Dir) secret(kind usecase.KeyKind, kid string) ([]byte, error) {
	path, err := d.path(kind, kid)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, usecase.ErrKeyFileMissing
	}
	if err != nil {
		return nil, fmt.Errorf("reading key file %s: %w", filepath.Base(path), err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%w: %s has mode %v", ErrInsecureFile, filepath.Base(path), info.Mode().Perm())
	}
	secret, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading key file %s: %w", filepath.Base(path), err)
	}
	if len(secret) != keySize {
		return nil, fmt.Errorf("key file %s: want %d bytes, got %d", filepath.Base(path), keySize, len(secret))
	}
	return secret, nil
}

// material is what the registry stores: the fingerprint of an HMAC secret or
// the public half of a signing key, never the secret.
func material(kind usecase.KeyKind, secret []byte) []byte {
	if kind == usecase.SigningKey {
		return ed25519.NewKeyFromSeed(secret).Public().(ed25519.PublicKey)
	}
	sum := sha256.Sum256(secret)
	return sum[:]
}

// Pseudonymizer implements usecase.Pseudonymizer with HMAC-SHA256 (ADR 0008).
type Pseudonymizer struct {
	kid    string
	secret []byte
}

// Pseudonymize implements usecase.Pseudonymizer.
func (p *Pseudonymizer) Pseudonymize(normalizedEmail string) (digestHex, kid string) {
	mac := hmac.New(sha256.New, p.secret)
	mac.Write([]byte(normalizedEmail))
	return hex.EncodeToString(mac.Sum(nil)), p.kid
}
