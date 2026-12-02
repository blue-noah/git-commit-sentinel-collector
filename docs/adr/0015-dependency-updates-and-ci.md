# 15. Dependency updates and CI

## Status

Accepted

## Context

The repo is on GitHub. Every check that can be automated must run on every PR, and dependencies must stay up to date without manual work.

## Decision

### Dependencies

- Weekly Dependabot for `gomod` and `github-actions`; minor and patch updates grouped in one PR.
- Actions pinned to a commit SHA.
- The Go version in `go.mod` follows the latest stable release; upgrading is a manual PR at every new minor.
- CI tools are installed at pinned versions; no `tool` directive in `go.mod`.

### Checks on every PR

| Check | Tool |
|---|---|
| Formatting | `gofmt -l` |
| Static analysis | `go vet`, `staticcheck` |
| Known vulnerabilities | `govulncheck` |
| Tests | `go test -race -shuffle=on` |
| Coverage | ADR 0016 thresholds, dependency-free script |
| Fuzzing | `-fuzztime=30s` per target |
| Mutation testing | gremlins (ADR 0016) |
| Module consistency | `go mod tidy` with no diff, `go mod verify` |
| Migrations | no changes to files already on `main` (ADR 0011) |
| SAST | CodeQL |
| Build | static Linux binaries |

### Repository

- GitHub secret scanning and push protection enabled.
- OpenSSF Scorecard.

## Consequences

- A PR does not pass if any check fails.
- `staticcheck` is effectively maintained by one person; it runs only in CI and never ships in the binary.
- Postgres tests do not run in CI (ADR 0012).
