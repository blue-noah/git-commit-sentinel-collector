package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"testing"
)

// Tests in this package need PostgreSQL (ADR 0012): scripts/test-postgres.sh
// starts it with Podman and sets COLLECTOR_TEST_DSN (a superuser on a
// throwaway database). Each run resets the schema and applies the migrations,
// then the store is exercised as collector_ingest to check the grants too.
var (
	adminDB    *sql.DB
	ingestDB   *sql.DB
	ingestDSN  string
	reportsDB  *sql.DB
	reportsDSN string
)

const skipMessage = "COLLECTOR_TEST_DSN is not set: run scripts/test-postgres.sh to test against PostgreSQL"

func TestMain(m *testing.M) {
	dsn := os.Getenv("COLLECTOR_TEST_DSN")
	if dsn == "" {
		os.Exit(m.Run())
	}
	code, err := runWithDatabase(m, dsn)
	if err != nil {
		fmt.Fprintln(os.Stderr, "postgres test setup:", err)
		os.Exit(1)
	}
	os.Exit(code)
}

func runWithDatabase(m *testing.M, dsn string) (int, error) {
	var err error
	if adminDB, err = Open(dsn, 4); err != nil {
		return 0, err
	}
	defer adminDB.Close()
	setup := []string{
		`DROP SCHEMA IF EXISTS ` + Schema + ` CASCADE`,
		`CREATE SCHEMA ` + Schema,
		`DO $$ BEGIN
			IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'collector_ingest') THEN
				CREATE ROLE collector_ingest LOGIN PASSWORD 'ingest';
			END IF;
			IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'collector_reports') THEN
				CREATE ROLE collector_reports LOGIN PASSWORD 'reports';
			END IF;
		END $$`,
		`GRANT USAGE ON SCHEMA ` + Schema + ` TO collector_ingest, collector_reports`,
	}
	for _, q := range setup {
		if _, err := adminDB.Exec(q); err != nil {
			return 0, fmt.Errorf("%s: %w", q, err)
		}
	}
	if err := Migrate(dsn, io.Discard); err != nil {
		return 0, err
	}
	u, err := url.Parse(dsn)
	if err != nil {
		return 0, err
	}
	u.User = url.UserPassword("collector_ingest", "ingest")
	ingestDSN = u.String()
	if ingestDB, err = Open(ingestDSN, 4); err != nil {
		return 0, err
	}
	defer ingestDB.Close()
	u.User = url.UserPassword("collector_reports", "reports")
	reportsDSN = u.String()
	if reportsDB, err = OpenReports(reportsDSN, 4); err != nil {
		return 0, err
	}
	defer reportsDB.Close()
	return m.Run(), nil
}

// requireDB skips the test without PostgreSQL and empties every table.
func requireDB(t *testing.T) {
	t.Helper()
	if adminDB == nil {
		t.Skip(skipMessage)
	}
	_, err := adminDB.ExecContext(context.Background(),
		`TRUNCATE tenant, signing_key, issued_token, pseudonym_key, event, finding, rejected_event, admin_audit CASCADE`)
	if err != nil {
		t.Fatal(err)
	}
}

func testDSN() string { return os.Getenv("COLLECTOR_TEST_DSN") }

func containsSecret(s string) bool { return strings.Contains(s, "secret") }

// testLogger writes every level to the test output.
func testLogger(t *testing.T) *slog.Logger {
	return slog.New(slog.NewTextHandler(t.Output(), &slog.HandlerOptions{Level: slog.LevelDebug}))
}
