# 18. Releases and versioning

## Status

Accepted

## Context

Deployment means copying two binaries (ADR 0014). Every binary must state which version of the code it comes from.

## Decision

- Semver tags `vX.Y.Z`; `0.x` versions until the first production use.
- Version read with `debug.ReadBuildInfo` (stamped by `go build` from the tag); exposed by `--version`, in the startup log and in `/livez`.
- On a tag push, a GitHub workflow:
  - builds static `collector` and `collector-admin` for the deployment machine's architecture;
  - publishes the binaries, the proxy files (ADR 0026) and `SHA256SUMS` in a release;
  - generates release notes from the conventional commits.
- A new major for incompatible changes to the `/v1` API or to the accepted schema. Additive migrations are not incompatible.

## Consequences

- Every binary in production can be traced to a tag and a commit.
- Deployment verifies checksums before copying the binaries.
