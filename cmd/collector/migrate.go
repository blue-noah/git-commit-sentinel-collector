package main

import (
	"io"
	"os"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/adapter/postgres"
	"github.com/blue-noah/git-commit-sentinel-collector/internal/config"
)

func migrate(stdout io.Writer) error {
	dsn, err := config.LoadMigrateDSN(os.Getenv, os.ReadFile)
	if err != nil {
		return err
	}
	return postgres.Migrate(dsn, stdout)
}
