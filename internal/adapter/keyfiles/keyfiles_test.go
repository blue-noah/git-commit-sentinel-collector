package keyfiles

import (
	"bytes"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/usecase"
)

func TestGenerateAndMaterial(t *testing.T) {
	for _, kind := range []usecase.KeyKind{usecase.PseudonymKey, usecase.SigningKey} {
		t.Run("given an empty dir when generating a "+string(kind)+" key then a 0400 file matches its material", func(t *testing.T) {
			d := Dir(t.TempDir())
			generated, err := d.Generate(kind, "k1")
			if err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(filepath.Join(string(d), string(kind)+"-k1.key"))
			if err != nil || info.Mode().Perm() != 0o400 || info.Size() != keySize {
				t.Fatalf("file = %v, %v", info, err)
			}
			read, err := d.Material(kind, "k1")
			if err != nil || !bytes.Equal(read, generated) || len(read) != 32 {
				t.Errorf("Material() = %x, %v; generated %x", read, err, generated)
			}
		})
	}
	t.Run("given an existing key when generating it again then it fails and the file is kept", func(t *testing.T) {
		d := Dir(t.TempDir())
		first, _ := d.Generate(usecase.PseudonymKey, "k1")
		if _, err := d.Generate(usecase.PseudonymKey, "k1"); !errors.Is(err, os.ErrExist) {
			t.Errorf("error = %v, want ErrExist", err)
		}
		if again, _ := d.Material(usecase.PseudonymKey, "k1"); !bytes.Equal(first, again) {
			t.Error("key file changed")
		}
	})
	t.Run("given a signing key when deriving material then it is the public key", func(t *testing.T) {
		d := Dir(t.TempDir())
		public, _ := d.Generate(usecase.SigningKey, "k1")
		private, err := d.SigningKey("k1")
		if err != nil || !bytes.Equal(private.Public().(ed25519.PublicKey), public) {
			t.Errorf("SigningKey() = %v", err)
		}
	})
}

func TestMaterialErrors(t *testing.T) {
	write := func(t *testing.T, d Dir, name string, content []byte, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(string(d), name), content, mode); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("given no file when reading then the key file is missing", func(t *testing.T) {
		if _, err := Dir(t.TempDir()).Material(usecase.PseudonymKey, "k1"); !errors.Is(err, usecase.ErrKeyFileMissing) {
			t.Errorf("error = %v", err)
		}
	})
	t.Run("given a file readable by others when reading then it is refused", func(t *testing.T) {
		d := Dir(t.TempDir())
		write(t, d, "pseudonym-k1.key", make([]byte, 32), 0o644)
		if _, err := d.Material(usecase.PseudonymKey, "k1"); !errors.Is(err, ErrInsecureFile) {
			t.Errorf("error = %v", err)
		}
	})
	t.Run("given a file of the wrong size when reading then it is refused", func(t *testing.T) {
		d := Dir(t.TempDir())
		write(t, d, "pseudonym-k1.key", make([]byte, 31), 0o400)
		if _, err := d.Material(usecase.PseudonymKey, "k1"); err == nil {
			t.Error("Material() succeeded")
		}
	})
	t.Run("given an unreadable file when reading then it fails", func(t *testing.T) {
		d := Dir(t.TempDir())
		write(t, d, "pseudonym-k1.key", make([]byte, 32), 0o000)
		if os.Geteuid() == 0 {
			t.Skip("root reads any file")
		}
		if _, err := d.Material(usecase.PseudonymKey, "k1"); err == nil || errors.Is(err, usecase.ErrKeyFileMissing) {
			t.Errorf("error = %v", err)
		}
	})
	t.Run("given an unreachable directory when reading then it fails", func(t *testing.T) {
		d := Dir(filepath.Join(t.TempDir(), "file"))
		write(t, Dir(filepath.Dir(string(d))), "file", nil, 0o600)
		if _, err := d.Material(usecase.PseudonymKey, "k1"); err == nil || errors.Is(err, usecase.ErrKeyFileMissing) {
			t.Errorf("error = %v", err)
		}
	})
	invalid := []struct {
		name string
		kind usecase.KeyKind
		kid  string
	}{
		{"given a kid with a path when reading then it is refused", usecase.PseudonymKey, "../k1"},
		{"given an empty kid when reading then it is refused", usecase.PseudonymKey, ""},
		{"given an unknown kind when reading then it is refused", usecase.KeyKind("other"), "k1"},
	}
	for _, c := range invalid {
		t.Run(c.name, func(t *testing.T) {
			if _, err := Dir(t.TempDir()).Material(c.kind, c.kid); err == nil {
				t.Error("Material() succeeded")
			}
			if _, err := Dir(t.TempDir()).Generate(c.kind, c.kid); err == nil {
				t.Error("Generate() succeeded")
			}
		})
	}
	t.Run("given a missing directory when generating then it fails", func(t *testing.T) {
		if _, err := Dir(filepath.Join(t.TempDir(), "missing")).Generate(usecase.PseudonymKey, "k1"); err == nil {
			t.Error("Generate() succeeded")
		}
	})
	t.Run("given a missing key when loading the pseudonymizer or signer then it fails", func(t *testing.T) {
		d := Dir(t.TempDir())
		if _, err := d.Pseudonymizer("k1"); !errors.Is(err, usecase.ErrKeyFileMissing) {
			t.Errorf("Pseudonymizer() = %v", err)
		}
		if _, err := d.SigningKey("k1"); !errors.Is(err, usecase.ErrKeyFileMissing) {
			t.Errorf("SigningKey() = %v", err)
		}
	})
}

func TestPseudonymizer(t *testing.T) {
	t.Run("given a key when pseudonymizing then the result is the HMAC-SHA256 hex with the kid", func(t *testing.T) {
		d := Dir(t.TempDir())
		secret := bytes.Repeat([]byte{7}, 32)
		if err := os.WriteFile(filepath.Join(string(d), "pseudonym-k3.key"), secret, 0o400); err != nil {
			t.Fatal(err)
		}
		p, err := d.Pseudonymizer("k3")
		if err != nil {
			t.Fatal(err)
		}
		mac := hmac.New(sha256.New, secret)
		mac.Write([]byte("dev@example.com"))
		digest, kid := p.Pseudonymize("dev@example.com")
		if digest != hex.EncodeToString(mac.Sum(nil)) || kid != "k3" {
			t.Errorf("Pseudonymize() = %s, %s", digest, kid)
		}
		if other, _ := p.Pseudonymize("other@example.com"); other == digest {
			t.Error("different emails share a pseudonym")
		}
	})
}
