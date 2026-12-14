package postgres

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"time"

	"github.com/amacneil/dbmate/v2/pkg/dbmate"
	// Registers the postgres driver for dbmate.
	_ "github.com/amacneil/dbmate/v2/pkg/driver/postgres"

	"github.com/blue-noah/git-commit-sentinel-collector/migrations"
)

// ErrPendingMigrations stops the server when the schema is behind the code (ADR 0011).
var ErrPendingMigrations = errors.New("pending database migrations: run `collector migrate`")

func newMigrator(dsn string, log io.Writer) (*dbmate.DB, error) {
	dsn, err := withSchema(dsn)
	if err != nil {
		return nil, errors.New("parsing the migration DSN: not a URL")
	}
	u, err := url.Parse(dsn)
	if err != nil {
		return nil, errors.New("parsing the migration DSN: not a URL")
	}
	db := dbmate.New(u)
	db.FS = migrations.FS
	db.MigrationsDir = []string{"."}
	db.MigrationsTableName = Schema + ".schema_migrations"
	db.AutoDumpSchema = false
	db.Strict = true
	db.UseMigrationLock = true
	db.MigrationLockTimeout = time.Minute
	if log == nil {
		log = io.Discard
	}
	db.Log = log
	return db, nil
}

// Migrate applies the pending migrations under the dbmate advisory lock.
func Migrate(dsn string, log io.Writer) error {
	db, err := newMigrator(dsn, log)
	if err != nil {
		return err
	}
	if err := db.Migrate(); err != nil {
		return fmt.Errorf("migrating: %w", err)
	}
	return nil
}

// CheckMigrations returns ErrPendingMigrations when a migration is not applied.
func CheckMigrations(dsn string) error {
	db, err := newMigrator(dsn, io.Discard)
	if err != nil {
		return err
	}
	all, err := db.FindMigrations()
	if err != nil {
		return fmt.Errorf("reading migrations: %w", err)
	}
	for _, m := range all {
		if !m.Applied {
			return ErrPendingMigrations
		}
	}
	return nil
}
