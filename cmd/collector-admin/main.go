// Command collector-admin manages tokens, keys and retention of the collector.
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
	fmt.Fprintln(stderr, "usage: collector-admin --version")
	return 2
}
