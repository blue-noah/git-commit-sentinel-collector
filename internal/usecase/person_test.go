package usecase

import (
	"context"
	"errors"
	"testing"
)

type fakePseudonymKeys struct {
	kids    []string
	listErr error
	hashErr error
}

func (f fakePseudonymKeys) UsableKids(context.Context) ([]string, error) { return f.kids, f.listErr }
func (f fakePseudonymKeys) Pseudonymize(kid, email string) (string, error) {
	return kid + "(" + email + ")", f.hashErr
}

type fakePersonStore struct {
	got     []Identity
	deleted int64
}

func (f *fakePersonStore) EventsOf(_ context.Context, ids []Identity) ([]PersonEvent, error) {
	f.got = ids
	return []PersonEvent{{Tenant: "div-a"}}, nil
}
func (f *fakePersonStore) DeleteEventsOf(_ context.Context, ids []Identity) (int64, error) {
	f.got = ids
	return f.deleted, nil
}

func TestPersonData(t *testing.T) {
	ctx := context.Background()
	t.Run("given two usable keys when exporting then clear and both pseudonyms are searched", func(t *testing.T) {
		store := &fakePersonStore{}
		events, err := PersonData{Keys: fakePseudonymKeys{kids: []string{"k1", "k2"}}, Store: store}.Export(ctx, " Dev@Example.com ")
		if err != nil || len(events) != 1 {
			t.Fatalf("Export() = %v, %v", events, err)
		}
		want := []Identity{{"dev@example.com", "clear"}, {"k1(dev@example.com)", "hmac-sha256/k1"}, {"k2(dev@example.com)", "hmac-sha256/k2"}}
		if len(store.got) != 3 || store.got[0] != want[0] || store.got[1] != want[1] || store.got[2] != want[2] {
			t.Errorf("identities = %+v", store.got)
		}
	})
	t.Run("given matching events when deleting then the count is returned", func(t *testing.T) {
		store := &fakePersonStore{deleted: 7}
		if n, err := (PersonData{Keys: fakePseudonymKeys{}, Store: store}).Delete(ctx, "dev@example.com"); err != nil || n != 7 {
			t.Errorf("Delete() = %d, %v", n, err)
		}
	})
	failures := []struct {
		name  string
		keys  fakePseudonymKeys
		email string
		want  error
	}{
		{"given an empty email when exporting then it is refused", fakePseudonymKeys{}, "  ", ErrNoEmail},
		{"given the keys cannot be listed when exporting then it fails", fakePseudonymKeys{listErr: errors.New("db")}, "a@b", nil},
		{"given a key file cannot be read when exporting then it fails", fakePseudonymKeys{kids: []string{"k1"}, hashErr: ErrKeyFileMissing}, "a@b", ErrKeyFileMissing},
	}
	for _, c := range failures {
		t.Run(c.name, func(t *testing.T) {
			u := PersonData{Keys: c.keys, Store: &fakePersonStore{}}
			if _, err := u.Export(ctx, c.email); err == nil || (c.want != nil && !errors.Is(err, c.want)) {
				t.Errorf("Export() = %v", err)
			}
			if _, err := u.Delete(ctx, c.email); err == nil {
				t.Error("Delete() succeeded")
			}
		})
	}
}
