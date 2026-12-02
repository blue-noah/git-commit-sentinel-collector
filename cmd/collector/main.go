// Command collector is the telemetry ingest server.
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/blue-noah/git-commit-sentinel-collector/internal/buildinfo"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 1 && args[0] == "--version" {
		fmt.Fprintln(stdout, buildinfo.Current())
		return 0
	}
	fmt.Fprintln(stderr, "usage: collector --version")
	return 2
}
