package postgres

import (
	"context"
	"net/url"
	"testing"
)

func TestWithSchema(t *testing.T) {
	cases := []struct {
		name string
		dsn  string
	}{
		{"given a DSN without search_path when adding the schema then it is set", "postgres://u:p@db:5432/collector?sslmode=disable"},
		{"given a DSN with another search_path when adding the schema then it is replaced", "postgres://u:p@db/collector?search_path=public&sslmode=disable"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := withSchema(c.dsn)
			if err != nil {
				t.Fatal(err)
			}
			u, _ := url.Parse(got)
			if q := u.Query(); q["search_path"][0] != Schema || len(q["search_path"]) != 1 || q.Get("sslmode") != "disable" {
				t.Errorf("withSchema() = %s", got)
			}
		})
	}
	t.Run("given a DSN that is not a postgres URL when adding the schema then it is refused", func(t *testing.T) {
		if _, err := withSchema("host=db password=s3cret"); err == nil {
			t.Error("withSchema() accepted a key=value DSN")
		}
	})
}

func TestSchemaInDatabase(t *testing.T) {
	requireDB(t)
	ctx := context.Background()

	t.Run("given a connection of the ingest role when asking its schema then it is the collector schema", func(t *testing.T) {
		var got string
		if err := ingestDB.QueryRowContext(ctx, `SELECT current_schema()`).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != Schema {
			t.Errorf("current_schema() = %q, want %q", got, Schema)
		}
	})
	t.Run("given the migrations applied when listing the tables then none is outside the collector schema", func(t *testing.T) {
		var n int
		err := adminDB.QueryRowContext(ctx, `
			SELECT count(*) FROM pg_tables
			WHERE schemaname NOT IN ($1, 'pg_catalog', 'information_schema')`, Schema).Scan(&n)
		if err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Errorf("%d tables outside %s", n, Schema)
		}
	})
	t.Run("given the migrations applied when looking for the migrations table then it is in the collector schema", func(t *testing.T) {
		var found bool
		if err := adminDB.QueryRowContext(ctx, `SELECT to_regclass($1) IS NOT NULL`, Schema+".schema_migrations").Scan(&found); err != nil {
			t.Fatal(err)
		}
		if !found {
			t.Error("schema_migrations is not in the collector schema")
		}
	})
}
