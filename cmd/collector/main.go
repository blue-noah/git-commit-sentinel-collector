// Command collector is the telemetry ingest server.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/buildinfo"
)

const usage = `usage:
  collector serve      run the server (configuration from COLLECTOR_* variables)
  collector migrate    apply pending database migrations (COLLECTOR_DB_MIGRATE_DSN)
  collector --version  print the version`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	switch args[0] {
	case "--version":
		fmt.Fprintln(stdout, buildinfo.Current())
		return 0
	case "serve":
		return exitCode(stderr, serve(ctx, stderr))
	case "migrate":
		return exitCode(stderr, migrate(stdout))
	default:
		fmt.Fprintln(stderr, usage)
		return 2
	}
}

func exitCode(stderr io.Writer, err error) int {
	if err != nil {
		fmt.Fprintln(stderr, "collector:", err)
		return 1
	}
	return 0
}
