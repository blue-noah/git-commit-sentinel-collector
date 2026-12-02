package usecase

import (
	"context"
	"errors"
	"testing"
)

type fakeKeyFiles struct {
	files       map[string][]byte
	generated   []string
	readErr     error
	generateErr error
}

func (f *fakeKeyFiles) Material(kind KeyKind, kid string) ([]byte, error) {
	if f.readErr != nil {
		return nil, f.readErr
	}
	m, ok := f.files[string(kind)+"/"+kid]
	if !ok {
		return nil, ErrKeyFileMissing
	}
	return m, nil
}

func (f *fakeKeyFiles) Generate(kind KeyKind, kid string) ([]byte, error) {
	if f.generateErr != nil {
		return nil, f.generateErr
	}
	m := []byte("generated-" + kid)
	if f.files == nil {
		f.files = map[string][]byte{}
	}
	f.files[string(kind)+"/"+kid] = m
	f.generated = append(f.generated, kid)
	return m, nil
}

type fakeKeyRegistry struct {
	keys        []RegisteredKey
	locked      bool
	readErr     error
	registerErr error
	retireErr   error
}

func (r *fakeKeyRegistry) InKeyLock(_ context.Context, fn func(KeyRegistryTx) error) error {
	r.locked = true
	defer func() { r.locked = false }()
	return fn(r)
}

func (r *fakeKeyRegistry) Keys(context.Context, KeyKind) ([]RegisteredKey, error) {
	return r.keys, r.readErr
}

func (r *fakeKeyRegistry) RegisterActive(_ context.Context, _ KeyKind, kid string, material []byte) error {
	if !r.locked {
		panic("RegisterActive called without the key lock")
	}
	if r.registerErr != nil {
		return r.registerErr
	}
	r.keys = append(r.keys, RegisteredKey{Kid: kid, Material: material, Status: KeyActive})
	return nil
}

func TestBootstrapKeysFirstStart(t *testing.T) {
	for _, kind := range []KeyKind{PseudonymKey, SigningKey} {
		t.Run("given an empty registry and no file when bootstrapping "+string(kind)+" keys then k1 is generated and registered", func(t *testing.T) {
			files, reg := &fakeKeyFiles{}, &fakeKeyRegistry{}
			kid, event, err := BootstrapKeys{Files: files, Registry: reg}.Execute(context.Background(), kind)
			if err != nil || kid != FirstKeyID || event != KeyGenerated {
				t.Fatalf("Execute() = %q, %q, %v", kid, event, err)
			}
			if len(files.generated) != 1 || len(reg.keys) != 1 || string(reg.keys[0].Material) != "generated-k1" {
				t.Errorf("generated = %v, registry = %+v", files.generated, reg.keys)
			}
		})
	}
	t.Run("given an empty registry and an existing k1 file when bootstrapping then the file is registered", func(t *testing.T) {
		files := &fakeKeyFiles{files: map[string][]byte{"pseudonym/k1": []byte("fp1")}}
		reg := &fakeKeyRegistry{}
		kid, event, err := BootstrapKeys{Files: files, Registry: reg}.Execute(context.Background(), PseudonymKey)
		if err != nil || kid != FirstKeyID || event != KeyRegistered {
			t.Fatalf("Execute() = %q, %q, %v", kid, event, err)
		}
		if len(files.generated) != 0 || string(reg.keys[0].Material) != "fp1" {
			t.Errorf("generated = %v, registry = %+v", files.generated, reg.keys)
		}
	})
	failures := []struct {
		name  string
		files *fakeKeyFiles
		reg   *fakeKeyRegistry
	}{
		{"given the registry cannot be read when bootstrapping then it fails", &fakeKeyFiles{}, &fakeKeyRegistry{readErr: errors.New("db")}},
		{"given the key file cannot be read when bootstrapping then it fails", &fakeKeyFiles{readErr: errors.New("perm")}, &fakeKeyRegistry{}},
		{"given the key cannot be generated when bootstrapping then it fails", &fakeKeyFiles{generateErr: errors.New("exists")}, &fakeKeyRegistry{}},
		{"given the key cannot be registered when bootstrapping then it fails", &fakeKeyFiles{}, &fakeKeyRegistry{registerErr: errors.New("db")}},
	}
	for _, c := range failures {
		t.Run(c.name, func(t *testing.T) {
			if _, _, err := (BootstrapKeys{Files: c.files, Registry: c.reg}).Execute(context.Background(), PseudonymKey); err == nil {
				t.Error("Execute() succeeded")
			}
		})
	}
}

func TestBootstrapKeysLaterStarts(t *testing.T) {
	registered := []RegisteredKey{
		{Kid: "k1", Material: []byte("fp1"), Status: KeyRetired},
		{Kid: "k2", Material: []byte("fp2"), Status: KeyActive},
		{Kid: "k0", Material: []byte("fp0"), Status: KeyDestroyed},
	}
	t.Run("given matching files when bootstrapping pseudonym keys then the active kid is returned", func(t *testing.T) {
		files := &fakeKeyFiles{files: map[string][]byte{"pseudonym/k1": []byte("fp1"), "pseudonym/k2": []byte("fp2")}}
		kid, event, err := BootstrapKeys{Files: files, Registry: &fakeKeyRegistry{keys: registered}}.Execute(context.Background(), PseudonymKey)
		if err != nil || kid != "k2" || event != KeysVerified {
			t.Errorf("Execute() = %q, %q, %v", kid, event, err)
		}
	})
	t.Run("given a registered signing key when bootstrapping then files are not checked", func(t *testing.T) {
		kid, event, err := BootstrapKeys{Files: &fakeKeyFiles{readErr: errors.New("never read")}, Registry: &fakeKeyRegistry{keys: registered}}.Execute(context.Background(), SigningKey)
		if err != nil || kid != "k2" || event != KeysNotChecked {
			t.Errorf("Execute() = %q, %q, %v", kid, event, err)
		}
	})
	inconsistent := []struct {
		name  string
		files map[string][]byte
		keys  []RegisteredKey
	}{
		{"given a missing file of a retired key when bootstrapping then it is inconsistent",
			map[string][]byte{"pseudonym/k2": []byte("fp2")}, registered},
		{"given a file that does not match its fingerprint when bootstrapping then it is inconsistent",
			map[string][]byte{"pseudonym/k1": []byte("fp1"), "pseudonym/k2": []byte("other")}, registered},
		{"given no active key when bootstrapping then it is inconsistent",
			map[string][]byte{"pseudonym/k1": []byte("fp1")}, registered[:1]},
	}
	for _, c := range inconsistent {
		t.Run(c.name, func(t *testing.T) {
			_, _, err := BootstrapKeys{Files: &fakeKeyFiles{files: c.files}, Registry: &fakeKeyRegistry{keys: c.keys}}.Execute(context.Background(), PseudonymKey)
			if !errors.Is(err, ErrKeyInconsistent) {
				t.Errorf("error = %v, want ErrKeyInconsistent", err)
			}
		})
	}
	t.Run("given an unreadable key file when bootstrapping then it fails without being inconsistent", func(t *testing.T) {
		_, _, err := BootstrapKeys{Files: &fakeKeyFiles{readErr: errors.New("perm")}, Registry: &fakeKeyRegistry{keys: registered}}.Execute(context.Background(), PseudonymKey)
		if err == nil || errors.Is(err, ErrKeyInconsistent) {
			t.Errorf("error = %v", err)
		}
	})
}
