package entity

import (
	"encoding/json/v2"
	"errors"
	"maps"
	"testing"
	"time"
)

func validEvent() map[string]any {
	return map[string]any{
		"schema_version": 1,
		"event_id":       "0193a5b0-7c1e-7d2a-9f3b-4c5d6e7f8a9b",
		"ts":             "2026-12-02T10:15:30.123+01:00",
		"actor": map[string]any{
			"email":           "dev@example.com",
			"installation_id": "0193a5b0-7c1e-7d2a-8f3b-4c5d6e7f8a9c",
		},
		"repo": map[string]any{"kind": "remote", "host": "github.com", "path": "blue-noah/git-commit-sentinel"},
		"result": map[string]any{
			"outcome":  "warned",
			"findings": []any{map[string]any{"rule": "subject-max-length", "level": "warn"}},
		},
		"tool":        map[string]any{"name": "git-commit-sentinel", "version": "1.4.0"},
		"environment": map[string]any{"git_version": "2.52.0", "os": "linux", "arch": "amd64"},
	}
}

func encode(t testing.TB, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// with returns a copy of the event with one nested member set (or removed when v is nil).
func with(path []string, v any) map[string]any {
	ev := validEvent()
	m := ev
	for _, k := range path[:len(path)-1] {
		child := maps.Clone(m[k].(map[string]any))
		m[k] = child
		m = child
	}
	last := path[len(path)-1]
	if v == nil {
		delete(m, last)
	} else {
		m[last] = v
	}
	return ev
}

func TestParseEvent(t *testing.T) {
	t.Run("given a valid event when parsing then every field is mapped", func(t *testing.T) {
		ev, err := ParseEvent(encode(t, validEvent()))
		if err != nil {
			t.Fatal(err)
		}
		if ev.ID.String() != "0193a5b0-7c1e-7d2a-9f3b-4c5d6e7f8a9b" || ev.SchemaVersion != 1 {
			t.Errorf("id/version = %s/%d", ev.ID, ev.SchemaVersion)
		}
		if want := time.Date(2026, 12, 2, 9, 15, 30, 123e6, time.UTC); !ev.TS.Equal(want) || ev.TS.Location() != time.UTC {
			t.Errorf("ts = %v, want %v in UTC", ev.TS, want)
		}
		if ev.Actor.Email != "dev@example.com" || ev.Actor.InstallationID.String() != "0193a5b0-7c1e-7d2a-8f3b-4c5d6e7f8a9c" {
			t.Errorf("actor = %+v", ev.Actor)
		}
		if ev.Repo != (Repo{Kind: RepoRemote, Host: "github.com", Path: "blue-noah/git-commit-sentinel"}) {
			t.Errorf("repo = %+v", ev.Repo)
		}
		if ev.Result.Outcome != OutcomeWarned || len(ev.Result.Findings) != 1 || ev.Result.Findings[0] != (Finding{Rule: "subject-max-length", Level: LevelWarn}) {
			t.Errorf("result = %+v", ev.Result)
		}
		if ev.Tool != (Tool{Name: "git-commit-sentinel", Version: "1.4.0"}) {
			t.Errorf("tool = %+v", ev.Tool)
		}
		if ev.Environment != (Environment{GitVersion: "2.52.0", OS: "linux", Arch: "amd64"}) {
			t.Errorf("environment = %+v", ev.Environment)
		}
	})

	valid := []struct {
		name string
		ev   map[string]any
	}{
		{"given a personal repo without host and path when parsing then it is accepted", with([]string{"repo"}, map[string]any{"kind": "personal"})},
		{"given a local repo without host and path when parsing then it is accepted", with([]string{"repo"}, map[string]any{"kind": "local"})},
		{"given no findings when parsing then it is accepted", with([]string{"result", "findings"}, []any{})},
		{"given a passed outcome when parsing then it is accepted", with([]string{"result", "outcome"}, "passed")},
		{"given a rejected outcome with an error finding when parsing then it is accepted", with([]string{"result"}, map[string]any{
			"outcome": "rejected", "findings": []any{map[string]any{"rule": "type-enum", "level": "error"}},
		})},
		{"given another producer name when parsing then it is accepted", with([]string{"tool", "name"}, "scriptrunner-commit-check")},
	}
	for _, c := range valid {
		t.Run(c.name, func(t *testing.T) {
			if _, err := ParseEvent(encode(t, c.ev)); err != nil {
				t.Errorf("ParseEvent() error = %v", err)
			}
		})
	}

	invalidCases := []struct {
		name  string
		ev    any
		field string
	}{
		{"given no schema_version when parsing then it is rejected", with([]string{"schema_version"}, nil), "schema_version"},
		{"given schema_version 2 when parsing then it is rejected", with([]string{"schema_version"}, 2), "schema_version"},
		{"given a U+0000 in a free-text field when parsing then it is rejected", with([]string{"tool", "version"}, "1.0\x00"), "tool.version"},
		{"given no event_id when parsing then it is rejected", with([]string{"event_id"}, nil), "event_id"},
		{"given a uuidv4 event_id when parsing then it is rejected", with([]string{"event_id"}, "0193a5b0-7c1e-4d2a-9f3b-4c5d6e7f8a9b"), "event_id"},
		{"given an uppercase event_id when parsing then it is rejected", with([]string{"event_id"}, "0193A5B0-7C1E-7D2A-9F3B-4C5D6E7F8A9B"), "event_id"},
		{"given no ts when parsing then it is rejected", with([]string{"ts"}, nil), "ts"},
		{"given a ts without offset when parsing then it is rejected", with([]string{"ts"}, "2026-12-02T10:15:30"), "ts"},
		{"given no actor when parsing then it is rejected", with([]string{"actor"}, nil), "actor"},
		{"given no actor email when parsing then it is rejected", with([]string{"actor", "email"}, nil), "actor.email"},
		{"given an empty actor email when parsing then it is rejected", with([]string{"actor", "email"}, ""), "actor.email"},
		{"given a bad installation_id when parsing then it is rejected", with([]string{"actor", "installation_id"}, "nope"), "actor.installation_id"},
		{"given no repo when parsing then it is rejected", with([]string{"repo"}, nil), "repo"},
		{"given no repo kind when parsing then it is rejected", with([]string{"repo", "kind"}, nil), "repo.kind"},
		{"given an unknown repo kind when parsing then it is rejected", with([]string{"repo", "kind"}, "cloud"), "repo.kind"},
		{"given a remote repo without host when parsing then it is rejected", with([]string{"repo", "host"}, nil), "repo.host"},
		{"given a remote repo with an uppercase host when parsing then it is rejected", with([]string{"repo", "host"}, "GitHub.com"), "repo.host"},
		{"given a remote repo without path when parsing then it is rejected", with([]string{"repo", "path"}, nil), "repo.path"},
		{"given a remote repo with a trailing slash path when parsing then it is rejected", with([]string{"repo", "path"}, "a/b/"), "repo.path"},
		{"given a personal repo with a host when parsing then it is rejected", with([]string{"repo"}, map[string]any{"kind": "personal", "host": "x"}), "repo"},
		{"given a local repo with a path when parsing then it is rejected", with([]string{"repo"}, map[string]any{"kind": "local", "path": "x"}), "repo"},
		{"given no result when parsing then it is rejected", with([]string{"result"}, nil), "result"},
		{"given no outcome when parsing then it is rejected", with([]string{"result", "outcome"}, nil), "result.outcome"},
		{"given an unknown outcome when parsing then it is rejected", with([]string{"result", "outcome"}, "failed"), "result.outcome"},
		{"given no findings when parsing then it is rejected", with([]string{"result", "findings"}, nil), "result.findings"},
		{"given a finding without rule when parsing then it is rejected", with([]string{"result", "findings"}, []any{map[string]any{"level": "warn"}}), "result.findings.rule"},
		{"given a finding without level when parsing then it is rejected", with([]string{"result", "findings"}, []any{map[string]any{"rule": "r"}}), "result.findings.level"},
		{"given a finding with an unknown level when parsing then it is rejected", with([]string{"result", "findings"}, []any{map[string]any{"rule": "r", "level": "info"}}), "result.findings.level"},
		{"given no tool when parsing then it is rejected", with([]string{"tool"}, nil), "tool"},
		{"given a tool name with spaces when parsing then it is rejected", with([]string{"tool", "name"}, "git commit"), "tool.name"},
		{"given no tool version when parsing then it is rejected", with([]string{"tool", "version"}, nil), "tool.version"},
		{"given no environment when parsing then it is rejected", with([]string{"environment"}, nil), "environment"},
		{"given no git_version when parsing then it is rejected", with([]string{"environment", "git_version"}, nil), "environment.git_version"},
		{"given an empty os when parsing then it is rejected", with([]string{"environment", "os"}, ""), "environment.os"},
		{"given no arch when parsing then it is rejected", with([]string{"environment", "arch"}, nil), "environment.arch"},
	}
	for _, c := range invalidCases {
		t.Run(c.name, func(t *testing.T) {
			_, err := ParseEvent(encode(t, c.ev))
			var ve *ValidationError
			if !errors.As(err, &ve) || ve.Field != c.field {
				t.Fatalf("ParseEvent() error = %v, want ValidationError on %q", err, c.field)
			}
			if !errors.Is(err, ErrInvalidEvent) {
				t.Errorf("error does not match ErrInvalidEvent")
			}
		})
	}

	undecodable := []struct {
		name string
		raw  string
	}{
		{"given an unknown top-level member when parsing then it is rejected", `{"schema_version":1,"extra":true}`},
		{"given an unknown nested member when parsing then it is rejected", string(encode(t, with([]string{"tool", "extra"}, "x")))},
		{"given a wrongly typed member when parsing then it is rejected", `{"schema_version":"1"}`},
		{"given a json array when parsing then it is rejected", `[]`},
		{"given broken json when parsing then it is rejected", `{`},
	}
	for _, c := range undecodable {
		t.Run(c.name, func(t *testing.T) {
			if _, err := ParseEvent([]byte(c.raw)); !errors.Is(err, ErrInvalidEvent) {
				t.Errorf("ParseEvent() error = %v, want ErrInvalidEvent", err)
			}
		})
	}
}

func TestSplitBatch(t *testing.T) {
	t.Run("given an array of two events when splitting then two raw values are returned", func(t *testing.T) {
		raws, err := SplitBatch([]byte(`[{"a":1}, 42]`))
		if err != nil || len(raws) != 2 {
			t.Fatalf("SplitBatch() = %d, %v", len(raws), err)
		}
	})
	t.Run("given an empty array when splitting then no values are returned", func(t *testing.T) {
		raws, err := SplitBatch([]byte(`[]`))
		if err != nil || len(raws) != 0 {
			t.Fatalf("SplitBatch() = %d, %v", len(raws), err)
		}
	})
	for _, body := range []string{`{}`, `[`, ``, `null`} {
		t.Run("given body "+body+" when splitting then it is undecodable", func(t *testing.T) {
			if _, err := SplitBatch([]byte(body)); !errors.Is(err, ErrUndecodableBody) {
				t.Errorf("SplitBatch() error = %v, want ErrUndecodableBody", err)
			}
		})
	}
}

func TestValidationError(t *testing.T) {
	t.Run("given a validation error when formatting then it names field and reason", func(t *testing.T) {
		err := invalid("repo.kind", "unknown value")
		if got, want := err.Error(), "invalid event: repo.kind: unknown value"; got != want {
			t.Errorf("Error() = %q, want %q", got, want)
		}
	})
	t.Run("given a validation error when matching another sentinel then it does not match", func(t *testing.T) {
		if errors.Is(invalid("f", "r"), ErrUndecodableBody) {
			t.Error("ValidationError matched ErrUndecodableBody")
		}
	})
}

func FuzzParseBatch(f *testing.F) {
	f.Add(encode(f, []any{validEvent()}))
	f.Add([]byte(`[{"schema_version":1}]`))
	f.Add([]byte(`[null, 1, "x", []]`))
	f.Add([]byte(`{}`))
	f.Fuzz(func(t *testing.T, body []byte) {
		raws, err := SplitBatch(body)
		if err != nil {
			if !errors.Is(err, ErrUndecodableBody) {
				t.Fatalf("SplitBatch() error = %v, want ErrUndecodableBody", err)
			}
			return
		}
		for _, raw := range raws {
			if _, err := ParseEvent(raw); err != nil && !errors.Is(err, ErrInvalidEvent) {
				t.Fatalf("ParseEvent() error = %v, want ErrInvalidEvent", err)
			}
		}
	})
}
