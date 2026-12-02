package usecase

import (
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/entity"
)

var now = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

type fixedClock struct{}

func (fixedClock) Now() time.Time { return now.In(time.FixedZone("CET", 3600)) }

type seqIDs struct{ n int }

func (s *seqIDs) NewID() uuid.UUID {
	s.n++
	return uuid.MustParse(fmt.Sprintf("00000000-0000-7000-8000-%012d", s.n))
}

type fakeTenants struct {
	tenant entity.Tenant
	err    error
}

func (f fakeTenants) FindTenant(_ context.Context, slug string) (entity.Tenant, error) {
	if f.err != nil {
		return entity.Tenant{}, f.err
	}
	if slug != f.tenant.Slug {
		return entity.Tenant{}, ErrUnknownTenant
	}
	return f.tenant, nil
}

type fakeStore struct {
	got    Batch
	result SaveResult
	err    error
	calls  int
}

func (f *fakeStore) SaveBatch(_ context.Context, b Batch) (SaveResult, error) {
	f.calls++
	f.got = b
	if f.err != nil {
		return SaveResult{}, f.err
	}
	r := f.result
	if r == (SaveResult{}) {
		r.Inserted = len(b.Events)
	}
	return r, nil
}

type fakePseudonymizer struct{}

func (fakePseudonymizer) Pseudonymize(email string) (string, string) {
	return "hmac(" + email + ")", "k1"
}

var tenantID = uuid.MustParse("0193a5b0-0000-7000-8000-000000000001")

func newUseCase(mode entity.IdentityMode, store *fakeStore) IngestEvents {
	return IngestEvents{
		Tenants:       fakeTenants{tenant: entity.Tenant{ID: tenantID, Slug: "div-a", IdentityMode: mode}},
		Store:         store,
		Pseudonymizer: fakePseudonymizer{},
		Clock:         fixedClock{},
		IDs:           &seqIDs{},
		Window:        TimeWindow{FutureTolerance: 5 * time.Minute, MaxAge: 90 * 24 * time.Hour},
	}
}

var principal = Principal{Tenant: "div-a", Source: "git-commit-sentinel", Scope: ScopeEventsWrite}

func event(mutate func(map[string]any)) map[string]any {
	ev := map[string]any{
		"schema_version": 1,
		"event_id":       "0193a5b0-7c1e-7d2a-9f3b-4c5d6e7f8a9b",
		"ts":             now.Add(-time.Hour).Format(time.RFC3339),
		"actor":          map[string]any{"email": " Dev@Example.com", "installation_id": "0193a5b0-7c1e-7d2a-8f3b-4c5d6e7f8a9c"},
		"repo":           map[string]any{"kind": "local"},
		"result":         map[string]any{"outcome": "passed", "findings": []any{}},
		"tool":           map[string]any{"name": "git-commit-sentinel", "version": "1.4.0"},
		"environment":    map[string]any{"git_version": "2.52.0", "os": "linux", "arch": "amd64"},
	}
	if mutate != nil {
		mutate(ev)
	}
	return ev
}

func body(t *testing.T, events ...any) []byte {
	t.Helper()
	b, err := json.Marshal(events)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func request(b []byte) IngestRequest {
	return IngestRequest{TenantSlug: "div-a", Principal: principal, Body: b, BodySize: len(b)}
}

func TestIngestEventsAuthorization(t *testing.T) {
	cases := []struct {
		name      string
		slug      string
		principal Principal
	}{
		{"given a token for another tenant when ingesting then it is forbidden", "div-a", Principal{Tenant: "div-b", Source: "git-commit-sentinel", Scope: ScopeEventsWrite}},
		{"given a reports token when ingesting then it is forbidden", "div-a", Principal{Tenant: "div-a", Source: "git-commit-sentinel", Scope: "reports:read"}},
		{"given a token for an unknown tenant when ingesting then it is forbidden", "div-z", Principal{Tenant: "div-z", Source: "git-commit-sentinel", Scope: ScopeEventsWrite}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			store := &fakeStore{}
			_, err := newUseCase(entity.IdentityHMAC, store).Execute(context.Background(), IngestRequest{TenantSlug: c.slug, Principal: c.principal, Body: []byte(`[]`)})
			if !errors.Is(err, ErrForbidden) {
				t.Errorf("error = %v, want ErrForbidden", err)
			}
			if store.calls != 0 {
				t.Error("store was called")
			}
		})
	}
	t.Run("given the tenant lookup fails when ingesting then the store is unavailable", func(t *testing.T) {
		u := newUseCase(entity.IdentityHMAC, &fakeStore{})
		u.Tenants = fakeTenants{err: errors.New("db down")}
		_, err := u.Execute(context.Background(), request([]byte(`[]`)))
		if !errors.Is(err, ErrStoreUnavailable) || errors.Is(err, ErrForbidden) {
			t.Errorf("error = %v, want ErrStoreUnavailable", err)
		}
	})
}

func TestIngestEventsStoresValidEvents(t *testing.T) {
	t.Run("given a valid event when ingesting then it is stored with server id, received_at and pseudonym", func(t *testing.T) {
		store := &fakeStore{}
		res, err := newUseCase(entity.IdentityHMAC, store).Execute(context.Background(), request(body(t, event(nil))))
		if err != nil {
			t.Fatal(err)
		}
		if res.Accepted != 1 || res.Rejected != 0 || res.Duplicates != 0 {
			t.Errorf("result = %+v", res)
		}
		if store.got.TenantID != tenantID || len(store.got.Events) != 1 {
			t.Fatalf("batch = %+v", store.got)
		}
		se := store.got.Events[0]
		if se.ID.String() != "00000000-0000-7000-8000-000000000001" {
			t.Errorf("server id = %s", se.ID)
		}
		if !se.ReceivedAt.Equal(now) || se.ReceivedAt.Location() != time.UTC {
			t.Errorf("received_at = %v, want %v UTC", se.ReceivedAt, now)
		}
		if se.Identity != "hmac(dev@example.com)" || se.IdentityScheme != "hmac-sha256/k1" {
			t.Errorf("identity = %q %q", se.Identity, se.IdentityScheme)
		}
		if se.Event.Actor.Email != "" {
			t.Error("email kept in the stored event")
		}
		if strings.Contains(string(se.Payload), "@") || !strings.Contains(string(se.Payload), "installation_id") {
			t.Errorf("payload = %s", se.Payload)
		}
	})

	modes := []struct {
		name           string
		mode           entity.IdentityMode
		identity, sche string
	}{
		{"given identity mode clear when ingesting then the normalized email is stored", entity.IdentityClear, "dev@example.com", "clear"},
		{"given identity mode none when ingesting then no identity is stored", entity.IdentityNone, "", "none"},
	}
	for _, m := range modes {
		t.Run(m.name, func(t *testing.T) {
			store := &fakeStore{}
			if _, err := newUseCase(m.mode, store).Execute(context.Background(), request(body(t, event(nil)))); err != nil {
				t.Fatal(err)
			}
			if se := store.got.Events[0]; se.Identity != m.identity || se.IdentityScheme != m.sche {
				t.Errorf("identity = %q %q", se.Identity, se.IdentityScheme)
			}
		})
	}

	t.Run("given the same event twice in a batch when ingesting then it is stored once and counted as duplicate", func(t *testing.T) {
		store := &fakeStore{}
		res, _ := newUseCase(entity.IdentityHMAC, store).Execute(context.Background(), request(body(t, event(nil), event(nil))))
		if len(store.got.Events) != 1 || res.Accepted != 1 || res.Duplicates != 1 {
			t.Errorf("events = %d, result = %+v", len(store.got.Events), res)
		}
	})

	t.Run("given duplicates already stored when ingesting then the store counts are reported", func(t *testing.T) {
		store := &fakeStore{result: SaveResult{Inserted: 0, Duplicates: 1, Mismatched: 1}}
		res, _ := newUseCase(entity.IdentityHMAC, store).Execute(context.Background(), request(body(t, event(nil))))
		if res.Accepted != 0 || res.Duplicates != 1 || res.Mismatched != 1 || res.Rejected != 0 {
			t.Errorf("result = %+v", res)
		}
	})

	t.Run("given a rule reported twice when ingesting then one finding is kept with the higher level", func(t *testing.T) {
		store := &fakeStore{}
		ev := event(func(e map[string]any) {
			e["result"] = map[string]any{"outcome": "rejected", "findings": []any{
				map[string]any{"rule": "r1", "level": "warn"},
				map[string]any{"rule": "r2", "level": "error"},
				map[string]any{"rule": "r1", "level": "error"},
				map[string]any{"rule": "r2", "level": "warn"},
			}}
		})
		if _, err := newUseCase(entity.IdentityHMAC, store).Execute(context.Background(), request(body(t, ev))); err != nil {
			t.Fatal(err)
		}
		got := store.got.Events[0].Event.Result.Findings
		want := []entity.Finding{{Rule: "r1", Level: entity.LevelError}, {Rule: "r2", Level: entity.LevelError}}
		if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
			t.Errorf("findings = %+v, want %+v", got, want)
		}
	})

	t.Run("given the store fails when ingesting then the store is unavailable", func(t *testing.T) {
		_, err := newUseCase(entity.IdentityHMAC, &fakeStore{err: errors.New("timeout")}).Execute(context.Background(), request(body(t, event(nil))))
		if !errors.Is(err, ErrStoreUnavailable) {
			t.Errorf("error = %v, want ErrStoreUnavailable", err)
		}
	})
}

func TestIngestEventsRejects(t *testing.T) {
	cases := []struct {
		name    string
		req     func(t *testing.T) IngestRequest
		reason  RejectReason
		detail  string
		wantRaw bool
	}{
		{"given a body over the limit when ingesting then one rejection without raw is stored", func(t *testing.T) IngestRequest {
			r := request([]byte(`[{"actor":`))
			r.BodyTooLarge, r.BodySize = true, 3<<20
			return r
		}, RejectBodyTooLarge, "body over the size limit", false},
		{"given a body that is not an array when ingesting then one rejection without raw is stored", func(t *testing.T) IngestRequest {
			return request([]byte(`{"actor":{"email":"dev@example.com"}}`))
		}, RejectUndecodable, "body is not a JSON array", false},
		{"given an invalid event when ingesting then it is rejected with the field and the redacted raw", func(t *testing.T) IngestRequest {
			return request(body(t, event(func(e map[string]any) { e["schema_version"] = 2 })))
		}, RejectInvalidEvent, "schema_version: must be 1", true},
		{"given an event with an unknown member when ingesting then it is rejected without values in the detail", func(t *testing.T) IngestRequest {
			return request(body(t, event(func(e map[string]any) { e["secret"] = "dev@example.com" })))
		}, RejectInvalidEvent, "not decodable against the schema", true},
		{"given an element that is not an object when ingesting then it is rejected without raw", func(t *testing.T) IngestRequest {
			return request([]byte(`["dev@example.com"]`))
		}, RejectInvalidEvent, "not decodable against the schema", false},
		{"given an event from another tool when ingesting then it is rejected", func(t *testing.T) IngestRequest {
			return request(body(t, event(func(e map[string]any) {
				e["tool"] = map[string]any{"name": "scriptrunner-commit-check", "version": "1"}
			})))
		}, RejectSourceMismatch, "tool.name differs from the token source", true},
		{"given an event 6 minutes in the future when ingesting then it is rejected", func(t *testing.T) IngestRequest {
			return request(body(t, event(func(e map[string]any) { e["ts"] = now.Add(6 * time.Minute).Format(time.RFC3339) })))
		}, RejectOutOfWindow, "ts outside the accepted window", true},
		{"given an event 91 days old when ingesting then it is rejected", func(t *testing.T) IngestRequest {
			return request(body(t, event(func(e map[string]any) { e["ts"] = now.Add(-91 * 24 * time.Hour).Format(time.RFC3339) })))
		}, RejectOutOfWindow, "ts outside the accepted window", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			store := &fakeStore{}
			req := c.req(t)
			res, err := newUseCase(entity.IdentityHMAC, store).Execute(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			if res.Rejected != 1 || res.Accepted != 0 || res.Reasons[c.reason] != 1 {
				t.Errorf("result = %+v", res)
			}
			if len(store.got.Rejected) != 1 || len(store.got.Events) != 0 {
				t.Fatalf("batch = %+v", store.got)
			}
			r := store.got.Rejected[0]
			if r.Reason != c.reason || r.Detail != c.detail {
				t.Errorf("reason = %s %q, want %s %q", r.Reason, r.Detail, c.reason, c.detail)
			}
			if (r.Raw != nil) != c.wantRaw {
				t.Errorf("raw = %s, want raw: %v", r.Raw, c.wantRaw)
			}
			if strings.Contains(string(r.Raw), `"email"`) {
				t.Errorf("raw keeps the email: %s", r.Raw)
			}
			if r.BodySize != req.BodySize || r.BodySHA256 != sha256.Sum256(req.Body) {
				t.Errorf("size/sha = %d/%x", r.BodySize, r.BodySHA256)
			}
			if !r.ReceivedAt.Equal(now) || r.ID == (uuid.UUID{}) {
				t.Errorf("received_at/id = %v/%s", r.ReceivedAt, r.ID)
			}
		})
	}

	t.Run("given an event exactly at the window edges when ingesting then it is accepted", func(t *testing.T) {
		store := &fakeStore{}
		first := event(func(e map[string]any) { e["ts"] = now.Add(5 * time.Minute).Format(time.RFC3339) })
		second := event(func(e map[string]any) {
			e["ts"] = now.Add(-90 * 24 * time.Hour).Format(time.RFC3339)
			e["event_id"] = "0193a5b0-7c1e-7d2a-9f3b-4c5d6e7f8a9d"
		})
		res, _ := newUseCase(entity.IdentityHMAC, store).Execute(context.Background(), request(body(t, first, second)))
		if res.Accepted != 2 || res.Rejected != 0 {
			t.Errorf("result = %+v", res)
		}
	})

	t.Run("given a mixed batch when ingesting then valid events are stored and the others rejected", func(t *testing.T) {
		store := &fakeStore{}
		bad := event(func(e map[string]any) { e["schema_version"] = 2 })
		res, _ := newUseCase(entity.IdentityHMAC, store).Execute(context.Background(), request(body(t, bad, event(nil))))
		if res.Accepted != 1 || res.Rejected != 1 || len(store.got.Events) != 1 || len(store.got.Rejected) != 1 {
			t.Errorf("result = %+v", res)
		}
	})
}
