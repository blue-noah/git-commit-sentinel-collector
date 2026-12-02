package usecase

import (
	"context"
	"errors"
	"testing"
)

func (r *fakeKeyRegistry) RetireActive(context.Context, KeyKind) error {
	if r.retireErr != nil {
		return r.retireErr
	}
	for i := range r.keys {
		if r.keys[i].Status == KeyActive {
			r.keys[i].Status = KeyRetired
		}
	}
	return nil
}

func TestRotateKeys(t *testing.T) {
	ctx := context.Background()
	registered := func() []RegisteredKey {
		return []RegisteredKey{
			{Kid: "k1", Material: []byte("fp1"), Status: KeyRetired},
			{Kid: "k9", Material: []byte("fp9"), Status: KeyDestroyed},
			{Kid: "k2", Material: []byte("fp2"), Status: KeyActive},
		}
	}
	t.Run("given an active key when rotating then the next kid becomes active and the old one retired", func(t *testing.T) {
		files := &fakeKeyFiles{files: map[string][]byte{"signing/k2": []byte("fp2")}}
		reg := &fakeKeyRegistry{keys: registered()}
		kid, err := RotateKeys{Files: files, Registry: reg}.Execute(ctx, SigningKey)
		if err != nil || kid != "k10" {
			t.Fatalf("Execute() = %q, %v", kid, err)
		}
		if reg.keys[2].Status != KeyRetired || reg.keys[3].Kid != "k10" || reg.keys[3].Status != KeyActive || string(reg.keys[3].Material) != "generated-k10" {
			t.Errorf("registry = %+v", reg.keys)
		}
	})
	t.Run("given a file left by a failed rotation when rotating again then it is reused", func(t *testing.T) {
		files := &fakeKeyFiles{files: map[string][]byte{"signing/k2": []byte("fp2"), "signing/k10": []byte("orphan")}}
		reg := &fakeKeyRegistry{keys: registered()}
		kid, err := RotateKeys{Files: files, Registry: reg}.Execute(ctx, SigningKey)
		if err != nil || kid != "k10" || string(reg.keys[3].Material) != "orphan" || len(files.generated) != 0 {
			t.Errorf("Execute() = %q, %v; registry %+v, generated %v", kid, err, reg.keys, files.generated)
		}
	})
	t.Run("given an empty registry when rotating then k1 is created", func(t *testing.T) {
		reg := &fakeKeyRegistry{}
		if kid, err := (RotateKeys{Files: &fakeKeyFiles{}, Registry: reg}).Execute(ctx, PseudonymKey); err != nil || kid != "k1" {
			t.Errorf("Execute() = %q, %v", kid, err)
		}
	})
	t.Run("given a kid that is not numbered when rotating then it is ignored for numbering", func(t *testing.T) {
		if got := nextKid([]RegisteredKey{{Kid: "legacy"}, {Kid: "k3"}}); got != "k4" {
			t.Errorf("nextKid() = %s", got)
		}
	})
	failures := []struct {
		name  string
		files *fakeKeyFiles
		reg   *fakeKeyRegistry
		want  error
	}{
		{"given a missing active key file when rotating then it is inconsistent", &fakeKeyFiles{}, &fakeKeyRegistry{keys: registered()}, ErrKeyInconsistent},
		{"given an active key file that does not match when rotating then it is inconsistent",
			&fakeKeyFiles{files: map[string][]byte{"signing/k2": []byte("other")}}, &fakeKeyRegistry{keys: registered()}, ErrKeyInconsistent},
		{"given the registry cannot be read when rotating then it fails", &fakeKeyFiles{}, &fakeKeyRegistry{readErr: errors.New("db")}, nil},
		{"given the new key file cannot be read when rotating then it fails", &fakeKeyFiles{readErr: errors.New("perm")}, &fakeKeyRegistry{}, nil},
		{"given the key cannot be generated when rotating then it fails", &fakeKeyFiles{generateErr: errors.New("disk")}, &fakeKeyRegistry{}, nil},
		{"given the active key cannot be retired when rotating then it fails", &fakeKeyFiles{}, &fakeKeyRegistry{retireErr: errors.New("db")}, nil},
		{"given the new key cannot be registered when rotating then it fails", &fakeKeyFiles{}, &fakeKeyRegistry{registerErr: errors.New("db")}, nil},
	}
	for _, c := range failures {
		t.Run(c.name, func(t *testing.T) {
			_, err := RotateKeys{Files: c.files, Registry: c.reg}.Execute(ctx, SigningKey)
			if err == nil || (c.want != nil && !errors.Is(err, c.want)) {
				t.Errorf("error = %v, want %v", err, c.want)
			}
		})
	}
}
