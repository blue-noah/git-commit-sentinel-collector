package entity

import (
	"encoding/json/v2"
	"os"
	"regexp"
	"testing"
)

// TestSchemaContract keeps the validation rules aligned with the copied schema (ADR 0009).
func TestSchemaContract(t *testing.T) {
	raw, err := os.ReadFile("../../schema/telemetry-event.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var schema map[string]any
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	patterns := []struct {
		name string
		path []string
		re   *regexp.Regexp
	}{
		{"uuidv7", []string{"$defs", "uuidv7", "pattern"}, uuidV7Pattern},
		{"repo host", []string{"properties", "repo", "properties", "host", "pattern"}, repoHostPattern},
		{"repo path", []string{"properties", "repo", "properties", "path", "pattern"}, repoPathPattern},
		{"tool name", []string{"properties", "tool", "properties", "name", "pattern"}, toolNamePattern},
	}
	for _, p := range patterns {
		t.Run("given the schema when reading the "+p.name+" pattern then it equals the code", func(t *testing.T) {
			if got := lookup(t, schema, p.path); got != p.re.String() {
				t.Errorf("schema pattern = %q, code = %q", got, p.re.String())
			}
		})
	}
	t.Run("given the schema when reading schema_version then it equals the code", func(t *testing.T) {
		if got := lookup(t, schema, []string{"properties", "schema_version", "const"}); got != float64(SchemaVersion) {
			t.Errorf("schema const = %v, code = %d", got, SchemaVersion)
		}
	})
	t.Run("given the schema when reading the required members then they match the code", func(t *testing.T) {
		got := lookup(t, schema, []string{"required"}).([]any)
		want := []any{"schema_version", "event_id", "ts", "actor", "repo", "result", "tool", "environment"}
		if len(got) != len(want) {
			t.Fatalf("required = %v, want %v", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("required = %v, want %v", got, want)
			}
		}
	})
}

func lookup(t *testing.T, node any, path []string) any {
	t.Helper()
	for _, k := range path {
		m, ok := node.(map[string]any)
		if !ok {
			t.Fatalf("schema path %v: %q is not an object", path, k)
		}
		node = m[k]
	}
	if node == nil {
		t.Fatalf("schema path %v not found", path)
	}
	return node
}
